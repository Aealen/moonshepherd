package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// 节点级自定义指标(命令探测):定义 CRUD + 心跳值入库 + 历史序列。
// 数量上限 16/节点(命令随心跳执行,过多会拖慢采集)。
const CustomMetricsMaxPerNode = 16

type CustomMetricDefRow struct {
	ID      int64  `json:"id"`
	NodeID  string `json:"node_id"`
	Key     string `json:"key"`
	Name    string `json:"name"`
	Command string `json:"command"`
	Unit    string `json:"unit"`
	Enabled bool   `json:"enabled"`
}

type CustomMetricUpsert struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Command string `json:"command"`
	Unit    string `json:"unit"`
	Enabled *bool  `json:"enabled,omitempty"` // 缺省视为 true
}

// ListCustomMetrics 节点全部定义,按 id 稳定排序。
func (s *Store) ListCustomMetrics(ctx context.Context, nodeID string) ([]CustomMetricDefRow, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, node_id, key, name, command, unit, enabled
		FROM node_custom_metrics WHERE node_id = ? ORDER BY id`, nodeID)
	if err != nil {
		return nil, err
	}
	out := []CustomMetricDefRow{}
	err = scanRows(rows, func(scan func(dest ...any) error) error {
		var r CustomMetricDefRow
		var enabled int
		if err := scan(&r.ID, &r.NodeID, &r.Key, &r.Name, &r.Command, &r.Unit, &enabled); err != nil {
			return err
		}
		r.Enabled = enabled != 0
		out = append(out, r)
		return nil
	})
	return out, err
}

// EnabledCustomMetrics 仅启用的定义(下发 Agent 与入库白名单用)。
func (s *Store) EnabledCustomMetrics(ctx context.Context, nodeID string) ([]CustomMetricDefRow, error) {
	all, err := s.ListCustomMetrics(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, r := range all {
		if r.Enabled {
			out = append(out, r)
		}
	}
	return out, nil
}

// CustomMetricsVersion 定义聚合版本(最大更新时间):WSS 下行推送的变更判定用。
func (s *Store) CustomMetricsVersion(ctx context.Context, nodeID string) (int64, error) {
	var v sql.NullInt64
	err := s.DB.QueryRowContext(ctx,
		`SELECT MAX(updated_at) FROM node_custom_metrics WHERE node_id = ?`, nodeID).Scan(&v)
	if err != nil {
		return 0, err
	}
	return v.Int64, nil
}

// PutCustomMetrics 全量替换节点定义。key 规范化:非空、去空白;冲突 key 报错。
// 返回新版本号。
func (s *Store) PutCustomMetrics(ctx context.Context, nodeID string, defs []CustomMetricUpsert) (int64, error) {
	if len(defs) > CustomMetricsMaxPerNode {
		return 0, fmt.Errorf("自定义指标最多 %d 个,当前 %d 个", CustomMetricsMaxPerNode, len(defs))
	}
	seen := map[string]bool{}
	for i := range defs {
		d := &defs[i]
		d.Key = strings.TrimSpace(d.Key)
		d.Name = strings.TrimSpace(d.Name)
		d.Command = strings.TrimSpace(d.Command)
		if d.Key == "" || d.Name == "" || d.Command == "" {
			return 0, errors.New("指标标识/名称/命令均不能为空")
		}
		if len(d.Key) > 64 || len(d.Command) > 512 {
			return 0, errors.New("指标标识超 64 字符或命令超 512 字符")
		}
		if seen[d.Key] {
			return 0, fmt.Errorf("指标标识重复: %s", d.Key)
		}
		seen[d.Key] = true
	}
	now := now()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_custom_metrics WHERE node_id = ?`, nodeID); err != nil {
		return 0, err
	}
	for _, d := range defs {
		enabled := d.Enabled == nil || *d.Enabled
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO node_custom_metrics (node_id, key, name, command, unit, enabled, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?)`, nodeID, d.Key, d.Name, d.Command, d.Unit, boolInt(enabled), now, now); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return now, nil
}

// InsertMetricCustomValues 自定义指标值入库(心跳值;key 不在启用定义内的丢弃)。
func (s *Store) InsertMetricCustomValues(ctx context.Context, metricID int64, values map[string]float64) error {
	if len(values) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range values {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO metric_custom (metric_id, key, value) VALUES (?,?,?)`, metricID, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CustomKeyHistory 单条自定义指标的分桶序列(复用 HistoryWindows 桶宽)。
func (s *Store) CustomKeyHistory(ctx context.Context, nodeID, key, window string) ([]HistoryPoint, error) {
	wb, ok := HistoryWindows[window]
	if !ok {
		return nil, fmt.Errorf("无效的时间窗口 %q", window)
	}
	windowS, bucketS := wb[0], wb[1]
	rows, err := s.DB.QueryContext(ctx, `
		SELECT (m.ts/?)*? AS bucket, AVG(c.value)
		FROM metrics m JOIN metric_custom c ON c.metric_id = m.id
		WHERE m.node_id = ? AND m.ts >= ? AND c.key = ?
		GROUP BY bucket ORDER BY bucket`, bucketS, bucketS, nodeID, now()-windowS, key)
	if err != nil {
		return nil, err
	}
	out := []HistoryPoint{}
	err = scanRows(rows, func(scan func(dest ...any) error) error {
		var ts int64
		var v float64
		if err := scan(&ts, &v); err != nil {
			return err
		}
		out = append(out, HistoryPoint{ts, v})
		return nil
	})
	return out, err
}

// ListCustomKeysWithValues 节点有历史数据的自定义指标 key 列表(卡片渲染顺序辅助)。
func (s *Store) ListCustomKeysWithValues(ctx context.Context, nodeID string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT c.key FROM metric_custom c
		JOIN metrics m ON m.id = c.metric_id WHERE m.node_id = ?`, nodeID)
	if err != nil {
		return nil, err
	}
	var keys []string
	err = scanRows(rows, func(scan func(dest ...any) error) error {
		var k string
		if err := scan(&k); err != nil {
			return err
		}
		keys = append(keys, k)
		return nil
	})
	sort.Strings(keys)
	return keys, err
}
