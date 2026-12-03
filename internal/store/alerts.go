package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// GlobalAlertSettings contains the singleton global alert configuration.
// PasswordEnc is ciphertext managed by the caller; it is never serialized to JSON.
type GlobalAlertSettings struct {
	Enabled bool              `json:"enabled"`
	SMTP    AlertSMTPSettings `json:"smtp"`
	Rules   AlertRules        `json:"rules"`
}

// AlertSMTPSettings is the SMTP destination and credential configuration.
type AlertSMTPSettings struct {
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Security    string   `json:"security"`
	Username    string   `json:"username"`
	From        string   `json:"from"`
	Recipients  []string `json:"recipients"`
	PasswordEnc string   `json:"-"`
}

// AlertRules contains global thresholds and notification behavior.
type AlertRules struct {
	CPUThresholdPct    float64 `json:"cpu_threshold_pct"`
	MemThresholdPct    float64 `json:"mem_threshold_pct"`
	DiskThresholdPct   float64 `json:"disk_threshold_pct"`
	ConsecutiveSamples int     `json:"consecutive_samples"`
	SendRecovery       bool    `json:"send_recovery"`
}

// NodeAlertOverrides contains nullable per-node threshold overrides.
// A nil pointer means inherit the corresponding global threshold.
type NodeAlertOverrides struct {
	Enabled          *bool    `json:"enabled"`
	CPUThresholdPct  *float64 `json:"cpu_threshold_pct"`
	MemThresholdPct  *float64 `json:"mem_threshold_pct"`
	DiskThresholdPct *float64 `json:"disk_threshold_pct"`
}

// GetGlobalAlertSettings reads the singleton settings, inserting defaults on first use.
func (s *Store) GetGlobalAlertSettings(ctx context.Context) (GlobalAlertSettings, error) {
	_, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO global_alert_settings
		(id, enabled, smtp_host, smtp_port, smtp_security, smtp_username, smtp_from, smtp_recipients, smtp_password_enc,
		 cpu_threshold_pct, mem_threshold_pct, disk_threshold_pct, consecutive_samples, send_recovery, updated_at)
		VALUES (1, 0, '', 587, 'starttls', '', '', '[]', '', 85, 90, 90, 2, 1, ?)`, now())
	if err != nil {
		return GlobalAlertSettings{}, err
	}
	return scanGlobalAlertSettings(s.DB.QueryRowContext(ctx, `SELECT enabled, smtp_host, smtp_port, smtp_security,
		smtp_username, smtp_from, smtp_recipients, smtp_password_enc, cpu_threshold_pct, mem_threshold_pct,
		disk_threshold_pct, consecutive_samples, send_recovery FROM global_alert_settings WHERE id = 1`))
}

// PutGlobalAlertSettings replaces all persisted settings while retaining the encrypted password as supplied.
func (s *Store) PutGlobalAlertSettings(ctx context.Context, settings GlobalAlertSettings) error {
	recipients := settings.SMTP.Recipients
	if recipients == nil {
		recipients = []string{}
	}
	recipientsJSON, err := json.Marshal(recipients)
	if err != nil {
		return fmt.Errorf("marshal alert recipients: %w", err)
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO global_alert_settings
		(id, enabled, smtp_host, smtp_port, smtp_security, smtp_username, smtp_from, smtp_recipients, smtp_password_enc,
		 cpu_threshold_pct, mem_threshold_pct, disk_threshold_pct, consecutive_samples, send_recovery, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled, smtp_host=excluded.smtp_host,
		smtp_port=excluded.smtp_port, smtp_security=excluded.smtp_security, smtp_username=excluded.smtp_username,
		smtp_from=excluded.smtp_from, smtp_recipients=excluded.smtp_recipients,
		smtp_password_enc=excluded.smtp_password_enc, cpu_threshold_pct=excluded.cpu_threshold_pct,
		mem_threshold_pct=excluded.mem_threshold_pct, disk_threshold_pct=excluded.disk_threshold_pct,
		consecutive_samples=excluded.consecutive_samples, send_recovery=excluded.send_recovery, updated_at=excluded.updated_at`,
		boolInt(settings.Enabled), settings.SMTP.Host, settings.SMTP.Port, settings.SMTP.Security,
		settings.SMTP.Username, settings.SMTP.From, string(recipientsJSON), settings.SMTP.PasswordEnc,
		settings.Rules.CPUThresholdPct, settings.Rules.MemThresholdPct, settings.Rules.DiskThresholdPct,
		settings.Rules.ConsecutiveSamples, boolInt(settings.Rules.SendRecovery), now())
	return err
}

func scanGlobalAlertSettings(row *sql.Row) (GlobalAlertSettings, error) {
	var settings GlobalAlertSettings
	var enabled, sendRecovery int
	var recipientsJSON string
	err := row.Scan(&enabled, &settings.SMTP.Host, &settings.SMTP.Port, &settings.SMTP.Security,
		&settings.SMTP.Username, &settings.SMTP.From, &recipientsJSON, &settings.SMTP.PasswordEnc,
		&settings.Rules.CPUThresholdPct, &settings.Rules.MemThresholdPct, &settings.Rules.DiskThresholdPct,
		&settings.Rules.ConsecutiveSamples, &sendRecovery)
	if err != nil {
		return GlobalAlertSettings{}, err
	}
	if err := json.Unmarshal([]byte(recipientsJSON), &settings.SMTP.Recipients); err != nil {
		return GlobalAlertSettings{}, fmt.Errorf("decode alert recipients: %w", err)
	}
	if settings.SMTP.Recipients == nil {
		settings.SMTP.Recipients = []string{}
	}
	settings.Enabled = enabled != 0
	settings.Rules.SendRecovery = sendRecovery != 0
	return settings, nil
}

// GetNodeAlertOverrides returns nil overrides for a node without a saved override row.
func (s *Store) GetNodeAlertOverrides(ctx context.Context, nodeID string) (NodeAlertOverrides, error) {
	var overrides NodeAlertOverrides
	var enabled sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT enabled, cpu_threshold_pct, mem_threshold_pct, disk_threshold_pct
		FROM node_alert_overrides WHERE node_id = ?`, nodeID).Scan(&enabled,
		sqlNullableFloat{value: &overrides.CPUThresholdPct},
		sqlNullableFloat{value: &overrides.MemThresholdPct},
		sqlNullableFloat{value: &overrides.DiskThresholdPct})
	if enabled.Valid {
		v := enabled.Int64 != 0
		overrides.Enabled = &v
	}
	if errors.Is(err, sql.ErrNoRows) {
		return overrides, nil
	}
	return overrides, err
}

// sqlNullableFloat scans SQLite REAL/NULL values into optional float pointers.
type sqlNullableFloat struct {
	value **float64
}

func (f sqlNullableFloat) Scan(src any) error {
	if src == nil {
		*f.value = nil
		return nil
	}
	var v float64
	switch n := src.(type) {
	case float64:
		v = n
	case int64:
		v = float64(n)
	default:
		return fmt.Errorf("cannot scan %T into *float64", src)
	}
	*f.value = &v
	return nil
}

// PutNodeAlertOverrides replaces nullable per-node threshold overrides.
// Passing nil for every threshold removes the override row (the effective result is inheritance).
func (s *Store) PutNodeAlertOverrides(ctx context.Context, nodeID string, overrides NodeAlertOverrides) error {
	if strings.TrimSpace(nodeID) == "" {
		return errors.New("node ID is required")
	}
	if overrides.Enabled == nil && overrides.CPUThresholdPct == nil && overrides.MemThresholdPct == nil && overrides.DiskThresholdPct == nil {
		_, err := s.DB.ExecContext(ctx, "DELETE FROM node_alert_overrides WHERE node_id = ?", nodeID)
		return err
	}
	var enabled any
	if overrides.Enabled != nil {
		enabled = boolInt(*overrides.Enabled)
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO node_alert_overrides
		(node_id, enabled, cpu_threshold_pct, mem_threshold_pct, disk_threshold_pct, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id) DO UPDATE SET enabled=excluded.enabled,
		cpu_threshold_pct=excluded.cpu_threshold_pct, mem_threshold_pct=excluded.mem_threshold_pct,
		disk_threshold_pct=excluded.disk_threshold_pct, updated_at=excluded.updated_at`,
		nodeID, enabled, overrides.CPUThresholdPct, overrides.MemThresholdPct, overrides.DiskThresholdPct, now())
	return err
}

// GetNodesForAlert returns enabled nodes; callers can merge node overrides and global settings.
func (s *Store) GetNodesForAlert(ctx context.Context) ([]Node, error) {
	rows, err := s.DB.QueryContext(ctx, nodeCols+" WHERE enabled = 1 ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Node, 0)
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// AlertDiskMetric mirrors the disk fields in protocol.DiskSnapshot so callers can convert directly.
type AlertDiskMetric struct {
	Path       string `json:"path"`
	UsedGB     int64  `json:"used_gb"`
	TotalGB    int64  `json:"total_gb"`
	UsedBytes  uint64 `json:"used_bytes,omitempty"`
	TotalBytes uint64 `json:"total_bytes,omitempty"`
}

// AlertMetricValidity records which samples were present in the source heartbeat.
type AlertMetricValidity struct {
	CPUValid  bool `json:"cpu_valid"`
	MemValid  bool `json:"mem_valid"`
	DiskValid bool `json:"disk_valid"`
}

// AlertMetricSnapshot is the latest saved resource metric for a node, including all saved mounts.
type AlertMetricSnapshot struct {
	MetricID  int64             `json:"metric_id"`
	NodeID    string            `json:"node_id"`
	TS        int64             `json:"ts"`
	CPU       float64           `json:"cpu"`
	CPUValid  bool              `json:"cpu_valid"`
	MemUsed   int64             `json:"mem_used"`
	MemTotal  int64             `json:"mem_total"`
	MemValid  bool              `json:"mem_valid"`
	DiskUsed  int64             `json:"disk_used"`
	DiskTotal int64             `json:"disk_total"`
	DiskValid bool              `json:"disk_valid"`
	Disks     []AlertDiskMetric `json:"disks"`
}

// InsertMetricWithDisks inserts the scalar resource snapshot and all mount snapshots atomically.
// It returns the new metrics row ID so callers may correlate follow-up work if needed.
// With no explicit validity argument, non-zero scalar metrics are considered present.
func (s *Store) InsertMetricWithDisks(ctx context.Context, m MetricIn, disks []AlertDiskMetric, validity ...AlertMetricValidity) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO metrics
		(node_id, ts, cpu, mem_used, mem_total, disk_used, disk_total, net_rx, net_tx, load1)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, m.NodeID, now(), m.CPU, m.MemUsed, m.MemTotal,
		m.DiskUsed, m.DiskTotal, m.NetRx, m.NetTx, m.Load1)
	if err != nil {
		return 0, err
	}
	metricID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	present := AlertMetricValidity{
		CPUValid: m.CPU != 0, MemValid: m.MemUsed != 0 || m.MemTotal != 0,
		DiskValid: m.DiskUsed != 0 || m.DiskTotal != 0,
	}
	if len(validity) > 0 {
		present = validity[0]
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO metric_alert_validity (metric_id, cpu_valid, mem_valid, disk_valid)
		VALUES (?, ?, ?, ?)`, metricID, boolInt(present.CPUValid), boolInt(present.MemValid), boolInt(present.DiskValid)); err != nil {
		return 0, err
	}
	if len(disks) == 0 && present.DiskValid && m.DiskTotal > 0 {
		disks = []AlertDiskMetric{{Path: "/", UsedGB: m.DiskUsed, TotalGB: m.DiskTotal}}
	}
	for _, disk := range disks {
		if strings.TrimSpace(disk.Path) == "" {
			return 0, errors.New("disk path is required")
		}
		if disk.UsedBytes == 0 && disk.UsedGB > 0 {
			if disk.UsedGB > math.MaxInt64/1_000_000_000 {
				return 0, fmt.Errorf("disk used GB exceeds SQLite integer range for %q", disk.Path)
			}
			disk.UsedBytes = uint64(disk.UsedGB * 1_000_000_000)
		}
		if disk.TotalBytes == 0 && disk.TotalGB > 0 {
			if disk.TotalGB > math.MaxInt64/1_000_000_000 {
				return 0, fmt.Errorf("disk total GB exceeds SQLite integer range for %q", disk.Path)
			}
			disk.TotalBytes = uint64(disk.TotalGB * 1_000_000_000)
		}
		if disk.UsedBytes > math.MaxInt64 || disk.TotalBytes > math.MaxInt64 {
			return 0, fmt.Errorf("disk byte count exceeds SQLite integer range for %q", disk.Path)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO metric_disks (metric_id, path, used_bytes, total_bytes)
			VALUES (?, ?, ?, ?)`, metricID, disk.Path, int64(disk.UsedBytes), int64(disk.TotalBytes)); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return metricID, nil
}

// GetLatestMetricsForAlert returns one latest metrics row per node and its metric_disks mounts.
func (s *Store) GetLatestMetricsForAlert(ctx context.Context) ([]AlertMetricSnapshot, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT m.id, m.node_id, m.ts, m.cpu, m.mem_used, m.mem_total,
		m.disk_used, m.disk_total, COALESCE(v.cpu_valid, CASE WHEN m.cpu != 0 THEN 1 ELSE 0 END),
		COALESCE(v.mem_valid, CASE WHEN m.mem_used != 0 OR m.mem_total != 0 THEN 1 ELSE 0 END),
		COALESCE(v.disk_valid, CASE WHEN m.disk_used != 0 OR m.disk_total != 0 THEN 1 ELSE 0 END),
		d.path, d.used_bytes, d.total_bytes
		FROM metrics AS m
		LEFT JOIN metric_alert_validity AS v ON v.metric_id = m.id
		LEFT JOIN metric_disks AS d ON d.metric_id = m.id
		WHERE m.id = (
			SELECT m2.id FROM metrics AS m2 WHERE m2.node_id = m.node_id
			ORDER BY m2.ts DESC, m2.id DESC LIMIT 1
		)
		ORDER BY m.node_id, d.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAlertMetricRows(rows)
}

// ListMetricsSinceForAlert returns all metric samples newer than afterTS for one node,
// ordered by sample timestamp and row ID so workers can catch up without skipping heartbeats.
func (s *Store) ListMetricsSinceForAlert(ctx context.Context, nodeID string, afterTS int64, limit int) ([]AlertMetricSnapshot, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, errors.New("node ID is required")
	}
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT m.id, m.node_id, m.ts, m.cpu, m.mem_used, m.mem_total,
		m.disk_used, m.disk_total, COALESCE(v.cpu_valid, CASE WHEN m.cpu != 0 THEN 1 ELSE 0 END),
		COALESCE(v.mem_valid, CASE WHEN m.mem_used != 0 OR m.mem_total != 0 THEN 1 ELSE 0 END),
		COALESCE(v.disk_valid, CASE WHEN m.disk_used != 0 OR m.disk_total != 0 THEN 1 ELSE 0 END),
		d.path, d.used_bytes, d.total_bytes
		FROM (
			SELECT * FROM metrics WHERE node_id = ? AND ts > ? ORDER BY ts, id LIMIT ?
		) AS m
		LEFT JOIN metric_alert_validity AS v ON v.metric_id = m.id
		LEFT JOIN metric_disks AS d ON d.metric_id = m.id
		ORDER BY m.ts, m.id, d.path`, nodeID, afterTS, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAlertMetricRows(rows)
}

func scanAlertMetricRows(rows *sql.Rows) ([]AlertMetricSnapshot, error) {
	out := make([]AlertMetricSnapshot, 0)
	byMetric := make(map[int64]int)
	for rows.Next() {
		var metricID int64
		var snapshot AlertMetricSnapshot
		var cpuValid, memValid, diskValid int
		var path sql.NullString
		var usedBytes, totalBytes sql.NullInt64
		if err := rows.Scan(&metricID, &snapshot.NodeID, &snapshot.TS, &snapshot.CPU, &snapshot.MemUsed,
			&snapshot.MemTotal, &snapshot.DiskUsed, &snapshot.DiskTotal, &cpuValid, &memValid, &diskValid,
			&path, &usedBytes, &totalBytes); err != nil {
			return nil, err
		}
		idx, ok := byMetric[metricID]
		if !ok {
			snapshot.MetricID = metricID
			snapshot.CPUValid = cpuValid != 0
			snapshot.MemValid = memValid != 0
			snapshot.DiskValid = diskValid != 0
			snapshot.Disks = make([]AlertDiskMetric, 0)
			out = append(out, snapshot)
			idx = len(out) - 1
			byMetric[metricID] = idx
		}
		if path.Valid {
			used := uint64(maxInt64(usedBytes.Int64, 0))
			total := uint64(maxInt64(totalBytes.Int64, 0))
			out[idx].Disks = append(out[idx].Disks, AlertDiskMetric{
				Path: path.String, UsedGB: int64(used / 1_000_000_000), TotalGB: int64(total / 1_000_000_000),
				UsedBytes: used, TotalBytes: total,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		// Metrics written by older versions have no metric_disks children. Preserve
		// the legacy scalar root disk as a synthetic mount for alert evaluation.
		if len(out[i].Disks) == 0 && out[i].DiskValid && out[i].DiskTotal > 0 {
			out[i].Disks = append(out[i].Disks, AlertDiskMetric{
				Path: "/", UsedGB: out[i].DiskUsed, TotalGB: out[i].DiskTotal,
			})
		}
	}
	return out, nil
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// AlertMetricCursor is the processing checkpoint for a node's alert sample stream.
type AlertMetricCursor struct {
	NodeID       string `json:"node_id"`
	LastSampleTS int64  `json:"last_sample_ts"`
}

// GetAlertMetricCursors returns durable processing checkpoints for enabled alert scanning.
func (s *Store) GetAlertMetricCursors(ctx context.Context) ([]AlertMetricCursor, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT node_id, last_sample_ts FROM alert_metric_cursors ORDER BY node_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AlertMetricCursor, 0)
	for rows.Next() {
		var cursor AlertMetricCursor
		if err := rows.Scan(&cursor.NodeID, &cursor.LastSampleTS); err != nil {
			return nil, err
		}
		out = append(out, cursor)
	}
	return out, rows.Err()
}

// SetAlertMetricCursor advances a node checkpoint monotonically.
func (s *Store) SetAlertMetricCursor(ctx context.Context, nodeID string, sampleTS int64) error {
	if strings.TrimSpace(nodeID) == "" || sampleTS < 0 {
		return errors.New("valid node ID and sample timestamp are required")
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO alert_metric_cursors (node_id, last_sample_ts)
		VALUES (?, ?) ON CONFLICT(node_id) DO UPDATE SET last_sample_ts = MAX(last_sample_ts, excluded.last_sample_ts)`, nodeID, sampleTS)
	return err
}

// LatestMetricTimestampPerNode returns each node's latest stored metric timestamp.
func (s *Store) LatestMetricTimestampPerNode(ctx context.Context) ([]AlertMetricCursor, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT node_id, MAX(ts) FROM metrics GROUP BY node_id ORDER BY node_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AlertMetricCursor, 0)
	for rows.Next() {
		var cursor AlertMetricCursor
		if err := rows.Scan(&cursor.NodeID, &cursor.LastSampleTS); err != nil {
			return nil, err
		}
		out = append(out, cursor)
	}
	return out, rows.Err()
}

// AlertState is the persisted consecutive-sample state for one node and metric key.
type AlertState struct {
	NodeID       string `json:"node_id"`
	Key          string `json:"key"`
	Active       bool   `json:"active"`
	OverCount    int    `json:"over_count"`
	LastSampleTS int64  `json:"last_sample_ts"`
}

// AlertTransition describes a state change that queued a durable notification.
type AlertTransition string

const (
	AlertTransitionNone      AlertTransition = ""
	AlertTransitionTriggered AlertTransition = "triggered"
	AlertTransitionRecovered AlertTransition = "recovered"
)

// AdvanceAlertState records one sample and atomically queues triggered/recovered events.
// Samples at or before the last timestamp are ignored. Non-positive thresholds reset state silently.
func (s *Store) AdvanceAlertState(ctx context.Context, nodeID, key string, sampleTS int64, valuePct, thresholdPct float64, consecutive int) (AlertTransition, error) {
	if strings.TrimSpace(nodeID) == "" || strings.TrimSpace(key) == "" {
		return AlertTransitionNone, errors.New("node ID and alert key are required")
	}
	if sampleTS < 0 || math.IsNaN(valuePct) || math.IsInf(valuePct, 0) || math.IsNaN(thresholdPct) || math.IsInf(thresholdPct, 0) {
		return AlertTransitionNone, errors.New("invalid alert sample")
	}
	if consecutive < 1 {
		consecutive = 1
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return AlertTransitionNone, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO alert_states (node_id, alert_key) VALUES (?, ?)
		ON CONFLICT(node_id, alert_key) DO NOTHING`, nodeID, key); err != nil {
		return AlertTransitionNone, err
	}
	var active bool
	var overCount int
	var lastSampleTS int64
	if err := tx.QueryRowContext(ctx, `SELECT active, over_count, last_sample_ts FROM alert_states
		WHERE node_id = ? AND alert_key = ?`, nodeID, key).Scan(&active, &overCount, &lastSampleTS); err != nil {
		return AlertTransitionNone, err
	}
	if sampleTS <= lastSampleTS {
		return AlertTransitionNone, tx.Commit()
	}

	transition := AlertTransitionNone
	if thresholdPct <= 0 {
		active = false
		overCount = 0
	} else if active {
		if valuePct < thresholdPct {
			active = false
			overCount = 0
			transition = AlertTransitionRecovered
		} else {
			overCount = 0
		}
	} else if valuePct >= thresholdPct {
		overCount++
		if overCount >= consecutive {
			active = true
			overCount = 0
			transition = AlertTransitionTriggered
		}
	} else {
		overCount = 0
	}

	if _, err := tx.ExecContext(ctx, `UPDATE alert_states SET active = ?, over_count = ?, last_sample_ts = ?
		WHERE node_id = ? AND alert_key = ?`, boolInt(active), overCount, sampleTS, nodeID, key); err != nil {
		return AlertTransitionNone, err
	}
	if transition != AlertTransitionNone {
		if _, err := tx.ExecContext(ctx, `INSERT INTO alert_outbox
			(node_id, alert_key, kind, value_pct, threshold_pct, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, nodeID, key, string(transition), valuePct, thresholdPct, now()); err != nil {
			return AlertTransitionNone, err
		}
	}
	if err := tx.Commit(); err != nil {
		return AlertTransitionNone, err
	}
	return transition, nil
}

// GetAlertState returns the current persisted state, or a zero state if none exists.
func (s *Store) GetAlertState(ctx context.Context, nodeID, key string) (AlertState, error) {
	state := AlertState{NodeID: nodeID, Key: key}
	var active int
	err := s.DB.QueryRowContext(ctx, `SELECT active, over_count, last_sample_ts FROM alert_states
		WHERE node_id = ? AND alert_key = ?`, nodeID, key).Scan(&active, &state.OverCount, &state.LastSampleTS)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	state.Active = active != 0
	return state, err
}

// ListAlertStates returns all persisted node/metric states in stable key order.
func (s *Store) ListAlertStates(ctx context.Context) ([]AlertState, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT node_id, alert_key, active, over_count, last_sample_ts
		FROM alert_states ORDER BY node_id, alert_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AlertState, 0)
	for rows.Next() {
		var state AlertState
		var active int
		if err := rows.Scan(&state.NodeID, &state.Key, &active, &state.OverCount, &state.LastSampleTS); err != nil {
			return nil, err
		}
		state.Active = active != 0
		out = append(out, state)
	}
	return out, rows.Err()
}

// AlertEvent is an unsent or sent durable outbox notification.
type AlertEvent struct {
	ID            int64           `json:"id"`
	NodeID        string          `json:"node_id"`
	Key           string          `json:"key"`
	Kind          AlertTransition `json:"kind"`
	ValuePct      float64         `json:"value_pct"`
	ThresholdPct  float64         `json:"threshold_pct"`
	CreatedAt     int64           `json:"created_at"`
	Attempts      int             `json:"attempts"`
	NextAttemptAt int64           `json:"next_attempt_at"`
	LastError     string          `json:"last_error"`
}

// ListPendingAlertEvents returns due, unsent events ordered by insertion ID.
func (s *Store) ListPendingAlertEvents(ctx context.Context, limit int) ([]AlertEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, node_id, alert_key, kind, value_pct, threshold_pct,
		created_at, attempts, next_attempt_at, last_error FROM alert_outbox
		WHERE sent_at = 0 AND next_attempt_at <= ? ORDER BY id LIMIT ?`, now(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AlertEvent, 0)
	for rows.Next() {
		var event AlertEvent
		if err := rows.Scan(&event.ID, &event.NodeID, &event.Key, &event.Kind, &event.ValuePct,
			&event.ThresholdPct, &event.CreatedAt, &event.Attempts, &event.NextAttemptAt, &event.LastError); err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

// MarkAlertEventSent marks an outbox event delivered. Repeated calls are idempotent.
func (s *Store) MarkAlertEventSent(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE alert_outbox SET sent_at = ?, next_attempt_at = 0, last_error = ''
		WHERE id = ? AND sent_at = 0`, now(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 0 {
		return nil
	}
	var exists int
	if err := s.DB.QueryRowContext(ctx, "SELECT 1 FROM alert_outbox WHERE id = ?", id).Scan(&exists); err != nil {
		return err
	}
	return nil
}

// FailAlertEvent schedules a retry and records the most recent delivery error.
func (s *Store) FailAlertEvent(ctx context.Context, id int64, sendErr string, retryAt int64) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE alert_outbox SET attempts = attempts + 1, next_attempt_at = ?, last_error = ?
		WHERE id = ? AND sent_at = 0`, retryAt, sendErr, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 0 {
		return nil
	}
	var exists int
	if err := s.DB.QueryRowContext(ctx, "SELECT 1 FROM alert_outbox WHERE id = ? AND sent_at = 0", id).Scan(&exists); err != nil {
		return err
	}
	return sql.ErrNoRows
}

// AlertOutboxRetryDelay returns an exponential retry delay with a one-hour cap.
func AlertOutboxRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt >= 12 {
		return time.Hour
	}
	return time.Second * time.Duration(1<<uint(attempt-1))
}
