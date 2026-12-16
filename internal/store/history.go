package store

import (
	"context"
	"database/sql"
	"fmt"
)

// 资源历史时序(节点详情概览趋势图)。
// 时间窗口 → 降采样桶宽:点数控制在 ~60-90,前端 SVG 折线一次渲染无压力。

type HistoryPoint struct {
	TS int64   `json:"ts"`
	V  float64 `json:"v"`
}

// NetHistoryPoint 网络速率分桶点(KB/s,心跳原值均值)。
type NetHistoryPoint struct {
	TS int64   `json:"ts"`
	Rx float64 `json:"rx"`
	Tx float64 `json:"tx"`
}

type DiskHistory struct {
	Path   string         `json:"path"`
	Points []HistoryPoint `json:"points"`
}

type MetricHistory struct {
	Window string            `json:"window"`
	Bucket int64             `json:"bucket"`
	CPU    []HistoryPoint    `json:"cpu"`
	Mem    []HistoryPoint    `json:"mem"` // 百分比(分桶内逐行 used/total 均值)
	Load1  []HistoryPoint    `json:"load1"`
	Net    []NetHistoryPoint `json:"net"`   // 网卡速率 KB/s(rx 下行/tx 上行)
	Disks  []DiskHistory     `json:"disks"` // 各挂载点使用率百分比
}

// HistoryWindows 时间段筛选档位,handler 与前端共用同一张表。
var HistoryWindows = map[string][2]int64{ // windowS, bucketS
	"1h":  {3600, 60},
	"6h":  {21600, 300},
	"24h": {86400, 1200},
	"7d":  {604800, 7200},
}

// MetricHistory 节点资源历史分桶序列。CPU/内存/负载取主表;
// 磁盘优先 metric_disks(多挂载点),窗口内无该表数据时回退主表根盘字段(旧版心跳兼容)。
func (s *Store) MetricHistory(ctx context.Context, nodeID, window string) (*MetricHistory, error) {
	wb, ok := HistoryWindows[window]
	if !ok {
		return nil, fmt.Errorf("无效的时间窗口 %q", window)
	}
	windowS, bucketS := wb[0], wb[1]
	h := &MetricHistory{Window: window, Bucket: bucketS}
	since := now() - windowS

	// 主序列:分桶均值。内存按行算比率再平均,避免 total 恒定时被均值失真(实际影响可忽略,取简单)。
	rows, err := s.DB.QueryContext(ctx, `
		SELECT (ts/?)*? AS bucket, AVG(cpu),
		       AVG(CASE WHEN mem_total > 0 THEN mem_used*100.0/mem_total END), AVG(load1),
		       AVG(net_rx), AVG(net_tx)
		FROM metrics WHERE node_id = ? AND ts >= ?
		GROUP BY bucket ORDER BY bucket`, bucketS, bucketS, nodeID, since)
	if err != nil {
		return nil, err
	}
	h.CPU = []HistoryPoint{}
	h.Mem = []HistoryPoint{}
	h.Load1 = []HistoryPoint{}
	h.Net = []NetHistoryPoint{}
	err = scanRows(rows, func(scan func(dest ...any) error) error {
		var ts int64
		var cpu, load, rx, tx float64
		var mem *float64
		if err := scan(&ts, &cpu, &mem, &load, &rx, &tx); err != nil {
			return err
		}
		h.CPU = append(h.CPU, HistoryPoint{ts, cpu})
		if mem != nil {
			h.Mem = append(h.Mem, HistoryPoint{ts, *mem})
		}
		h.Load1 = append(h.Load1, HistoryPoint{ts, load})
		h.Net = append(h.Net, NetHistoryPoint{TS: ts, Rx: rx, Tx: tx})
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 磁盘:多挂载点序列,按 path 分组(桶内均值;同 path 多块盘极罕见,均值即可)。
	diskRows, err := s.DB.QueryContext(ctx, `
		SELECT (m.ts/?)*? AS bucket, d.path, AVG(d.used_bytes*100.0/NULLIF(d.total_bytes,0))
		FROM metrics m JOIN metric_disks d ON d.metric_id = m.id
		WHERE m.node_id = ? AND m.ts >= ?
		GROUP BY bucket, d.path ORDER BY bucket`, bucketS, bucketS, nodeID, since)
	if err != nil {
		return nil, err
	}
	err = scanRows(diskRows, func(scan func(dest ...any) error) error {
		var ts int64
		var path string
		var pct *float64
		if err := scan(&ts, &path, &pct); err != nil {
			return err
		}
		if pct == nil {
			return nil
		}
		for i := range h.Disks {
			if h.Disks[i].Path == path {
				h.Disks[i].Points = append(h.Disks[i].Points, HistoryPoint{ts, *pct})
				return nil
			}
		}
		h.Disks = append(h.Disks, DiskHistory{Path: path, Points: []HistoryPoint{{ts, *pct}}})
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 旧版心跳兼容:窗口内 metric_disks 完全没有数据,但主表有根盘字段时,补一条 "/"。
	if len(h.Disks) == 0 {
		rootRows, err := s.DB.QueryContext(ctx, `
			SELECT (ts/?)*? AS bucket, AVG(disk_used*100.0/NULLIF(disk_total,0))
			FROM metrics WHERE node_id = ? AND ts >= ? AND disk_total > 0
			GROUP BY bucket ORDER BY bucket`, bucketS, bucketS, nodeID, since)
		if err != nil {
			return nil, err
		}
		var pts []HistoryPoint
		err = scanRows(rootRows, func(scan func(dest ...any) error) error {
			var ts int64
			var pct *float64
			if err := scan(&ts, &pct); err != nil {
				return err
			}
			if pct != nil {
				pts = append(pts, HistoryPoint{ts, *pct})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(pts) > 0 {
			h.Disks = append(h.Disks, DiskHistory{Path: "/", Points: pts})
		}
	}
	return h, nil
}

// scanRows 遍历行并逐行回调,收尾 Close + Err。
func scanRows(rows *sql.Rows, fn func(scan func(dest ...any) error) error) error {
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}
