package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func openAlertTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func createAlertTestNode(t *testing.T, st *Store, id string) {
	t.Helper()
	if err := st.CreateNode(context.Background(), &Node{ID: id, Name: id}, "credential-ciphertext"); err != nil {
		t.Fatalf("CreateNode: %v", err)
	}
}

func TestGlobalAlertSettingsRoundTripAndDefaults(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	got, err := st.GetGlobalAlertSettings(ctx)
	if err != nil {
		t.Fatalf("GetGlobalAlertSettings defaults: %v", err)
	}
	if got.Enabled || got.Rules.CPUThresholdPct != 85 || got.Rules.MemThresholdPct != 90 ||
		got.Rules.DiskThresholdPct != 90 || got.Rules.ConsecutiveSamples != 2 || !got.Rules.SendRecovery {
		t.Fatalf("unexpected default settings: %+v", got)
	}

	want := GlobalAlertSettings{
		Enabled: true,
		SMTP: AlertSMTPSettings{
			Host: "smtp.example.test", Port: 465, Security: "tls", Username: "alerts",
			From: "alerts@example.test", Recipients: []string{"ops@example.test", "oncall@example.test"},
			PasswordEnc: "enc:v1:secret-ciphertext",
		},
		Rules: AlertRules{
			CPUThresholdPct: 81.5, MemThresholdPct: 92, DiskThresholdPct: 94,
			ConsecutiveSamples: 4, SendRecovery: false,
		},
	}
	if err := st.PutGlobalAlertSettings(ctx, want); err != nil {
		t.Fatalf("PutGlobalAlertSettings: %v", err)
	}
	got, err = st.GetGlobalAlertSettings(ctx)
	if err != nil {
		t.Fatalf("GetGlobalAlertSettings: %v", err)
	}
	if got.Enabled != want.Enabled || got.SMTP.Host != want.SMTP.Host || got.SMTP.Port != want.SMTP.Port ||
		got.SMTP.Security != want.SMTP.Security || got.SMTP.Username != want.SMTP.Username || got.SMTP.From != want.SMTP.From ||
		got.SMTP.PasswordEnc != want.SMTP.PasswordEnc || len(got.SMTP.Recipients) != len(want.SMTP.Recipients) ||
		got.Rules != want.Rules {
		t.Fatalf("round trip mismatch: got %+v, want %+v", got, want)
	}
	for i := range want.SMTP.Recipients {
		if got.SMTP.Recipients[i] != want.SMTP.Recipients[i] {
			t.Fatalf("recipient[%d] = %q, want %q", i, got.SMTP.Recipients[i], want.SMTP.Recipients[i])
		}
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	if strings.Contains(string(encoded), want.SMTP.PasswordEnc) || strings.Contains(string(encoded), "PasswordEnc") {
		t.Fatalf("encrypted password leaked in JSON: %s", encoded)
	}
}

func TestNodeAlertOverridesNullableRoundTrip(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_alert_override")

	cpu, disk := 73.5, 88.0
	want := NodeAlertOverrides{CPUThresholdPct: &cpu, DiskThresholdPct: &disk}
	if err := st.PutNodeAlertOverrides(ctx, "n_alert_override", want); err != nil {
		t.Fatalf("PutNodeAlertOverrides: %v", err)
	}
	got, err := st.GetNodeAlertOverrides(ctx, "n_alert_override")
	if err != nil {
		t.Fatalf("GetNodeAlertOverrides: %v", err)
	}
	if got.CPUThresholdPct == nil || *got.CPUThresholdPct != cpu || got.MemThresholdPct != nil ||
		got.DiskThresholdPct == nil || *got.DiskThresholdPct != disk {
		t.Fatalf("nullable override mismatch: %+v", got)
	}

	if err := st.PutNodeAlertOverrides(ctx, "n_alert_override", NodeAlertOverrides{}); err != nil {
		t.Fatalf("clear overrides: %v", err)
	}
	got, err = st.GetNodeAlertOverrides(ctx, "n_alert_override")
	if err != nil {
		t.Fatalf("GetNodeAlertOverrides after clear: %v", err)
	}
	if got.CPUThresholdPct != nil || got.MemThresholdPct != nil || got.DiskThresholdPct != nil {
		t.Fatalf("expected inherited nil thresholds after clear, got %+v", got)
	}
}

func TestAdvanceAlertStateTransitionsAndOutbox(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_alert_state")

	transition, err := st.AdvanceAlertState(ctx, "n_alert_state", "cpu", 100, 88, 85, 2)
	if err != nil || transition != AlertTransitionNone {
		t.Fatalf("first sample = %q, %v; want no transition", transition, err)
	}
	state, err := st.GetAlertState(ctx, "n_alert_state", "cpu")
	if err != nil || state.OverCount != 1 || state.Active || state.LastSampleTS != 100 {
		t.Fatalf("state after first sample = %+v, %v", state, err)
	}

	// Same timestamps are idempotent and cannot satisfy the consecutive sample requirement.
	transition, err = st.AdvanceAlertState(ctx, "n_alert_state", "cpu", 100, 99, 85, 2)
	if err != nil || transition != AlertTransitionNone {
		t.Fatalf("duplicate sample = %q, %v; want no transition", transition, err)
	}
	state, err = st.GetAlertState(ctx, "n_alert_state", "cpu")
	if err != nil || state.OverCount != 1 {
		t.Fatalf("duplicate sample changed state: %+v, %v", state, err)
	}

	transition, err = st.AdvanceAlertState(ctx, "n_alert_state", "cpu", 101, 86, 85, 2)
	if err != nil || transition != AlertTransitionTriggered {
		t.Fatalf("second sample = %q, %v; want triggered", transition, err)
	}
	state, err = st.GetAlertState(ctx, "n_alert_state", "cpu")
	if err != nil || !state.Active || state.OverCount != 0 || state.LastSampleTS != 101 {
		t.Fatalf("state after trigger = %+v, %v", state, err)
	}

	transition, err = st.AdvanceAlertState(ctx, "n_alert_state", "cpu", 102, 84, 85, 2)
	if err != nil || transition != AlertTransitionRecovered {
		t.Fatalf("recovery sample = %q, %v; want recovered", transition, err)
	}
	state, err = st.GetAlertState(ctx, "n_alert_state", "cpu")
	if err != nil || state.Active || state.OverCount != 0 || state.LastSampleTS != 102 {
		t.Fatalf("state after recovery = %+v, %v", state, err)
	}

	events, err := st.ListPendingAlertEvents(ctx, 10)
	if err != nil {
		t.Fatalf("ListPendingAlertEvents: %v", err)
	}
	if len(events) != 2 || events[0].Kind != AlertTransitionTriggered || events[1].Kind != AlertTransitionRecovered {
		t.Fatalf("outbox transitions = %+v", events)
	}
	if events[0].ValuePct != 86 || events[0].ThresholdPct != 85 || events[0].NodeID != "n_alert_state" {
		t.Fatalf("trigger event lost sample data: %+v", events[0])
	}

	if err := st.FailAlertEvent(ctx, events[0].ID, "smtp unavailable", now()-1); err != nil {
		t.Fatalf("FailAlertEvent: %v", err)
	}
	events, err = st.ListPendingAlertEvents(ctx, 10)
	if err != nil || len(events) != 2 || events[0].Attempts != 1 || events[0].LastError != "smtp unavailable" {
		t.Fatalf("failed delivery was not retryable: %+v, %v", events, err)
	}
	if err := st.MarkAlertEventSent(ctx, events[0].ID); err != nil {
		t.Fatalf("MarkAlertEventSent: %v", err)
	}
	if err := st.MarkAlertEventSent(ctx, events[0].ID); err != nil {
		t.Fatalf("MarkAlertEventSent should be idempotent: %v", err)
	}
	events, err = st.ListPendingAlertEvents(ctx, 10)
	if err != nil || len(events) != 1 || events[0].Kind != AlertTransitionRecovered {
		t.Fatalf("sent event should not be pending: %+v, %v", events, err)
	}

	// Disabled thresholds reset active state without queueing another notification.
	transition, err = st.AdvanceAlertState(ctx, "n_alert_state", "cpu", 103, 99, 0, 2)
	if err != nil || transition != AlertTransitionNone {
		t.Fatalf("disabled threshold transition = %q, %v", transition, err)
	}
	state, err = st.GetAlertState(ctx, "n_alert_state", "cpu")
	if err != nil || state.Active || state.OverCount != 0 {
		t.Fatalf("disabled threshold should clear state: %+v, %v", state, err)
	}
	if err := st.FailAlertEvent(ctx, 999999, "missing", now()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("FailAlertEvent missing id error = %v, want sql.ErrNoRows", err)
	}
}

func TestListMetricsSinceForAlertGroupsMountsWithoutBreakingLimit(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_alert_catchup")

	for _, sample := range []struct {
		ts    int64
		paths []string
	}{
		{ts: 100, paths: []string{"/", "/data"}},
		{ts: 101, paths: []string{"/"}},
		{ts: 102, paths: []string{"/"}},
	} {
		res, err := st.DB.ExecContext(ctx, `INSERT INTO metrics (node_id, ts, cpu, mem_used, mem_total, disk_used, disk_total)
			VALUES ('n_alert_catchup', ?, 50, 5, 10, 1, 2)`, sample.ts)
		if err != nil {
			t.Fatalf("insert sample at %d: %v", sample.ts, err)
		}
		metricID, err := res.LastInsertId()
		if err != nil {
			t.Fatalf("LastInsertId: %v", err)
		}
		for _, path := range sample.paths {
			if _, err := st.DB.ExecContext(ctx, `INSERT INTO metric_disks (metric_id, path, used_bytes, total_bytes)
				VALUES (?, ?, 100, 200)`, metricID, path); err != nil {
				t.Fatalf("insert mount: %v", err)
			}
		}
	}

	got, err := st.ListMetricsSinceForAlert(ctx, "n_alert_catchup", 99, 2)
	if err != nil {
		t.Fatalf("ListMetricsSinceForAlert: %v", err)
	}
	if len(got) != 2 || got[0].TS != 100 || got[1].TS != 101 {
		t.Fatalf("catch-up samples = %+v; want timestamps [100 101]", got)
	}
	if len(got[0].Disks) != 2 || got[0].Disks[0].Path != "/" || got[0].Disks[1].Path != "/data" {
		t.Fatalf("limit split or lost a sample's disk rows: %+v", got[0])
	}
	if !got[0].CPUValid || !got[0].MemValid || !got[0].DiskValid {
		t.Fatalf("legacy nonzero values should be treated as present: %+v", got[0])
	}
	got, err = st.ListMetricsSinceForAlert(ctx, "n_alert_catchup", 100, 10)
	if err != nil || len(got) != 2 || got[0].TS != 101 || got[1].TS != 102 {
		t.Fatalf("catch-up cursor should return strictly newer samples: %+v, %v", got, err)
	}
}

func TestAlertMetricCursors(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_alert_cursor")

	if err := st.SetAlertMetricCursor(ctx, "n_alert_cursor", 100); err != nil {
		t.Fatalf("SetAlertMetricCursor: %v", err)
	}
	if err := st.SetAlertMetricCursor(ctx, "n_alert_cursor", 80); err != nil {
		t.Fatalf("SetAlertMetricCursor backwards: %v", err)
	}
	cursors, err := st.GetAlertMetricCursors(ctx)
	if err != nil || len(cursors) != 1 || cursors[0].NodeID != "n_alert_cursor" || cursors[0].LastSampleTS != 100 {
		t.Fatalf("cursor should only advance: %+v, %v", cursors, err)
	}

	for _, ts := range []int64{100, 101} {
		if _, err := st.DB.ExecContext(ctx, `INSERT INTO metrics (node_id, ts) VALUES ('n_alert_cursor', ?)`, ts); err != nil {
			t.Fatalf("insert metric timestamp: %v", err)
		}
	}
	latest, err := st.LatestMetricTimestampPerNode(ctx)
	if err != nil || len(latest) != 1 || latest[0].LastSampleTS != 101 {
		t.Fatalf("latest metric timestamp per node: %+v, %v", latest, err)
	}
}

func TestListAlertStatesAndMetricValidity(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_alert_validity")

	if _, err := st.AdvanceAlertState(ctx, "n_alert_validity", "cpu", 22, 90, 85, 3); err != nil {
		t.Fatalf("AdvanceAlertState: %v", err)
	}
	states, err := st.ListAlertStates(ctx)
	if err != nil || len(states) != 1 || states[0].Key != "cpu" || states[0].OverCount != 1 || states[0].LastSampleTS != 22 {
		t.Fatalf("ListAlertStates = %+v, %v", states, err)
	}

	_, err = st.InsertMetricWithDisks(ctx, MetricIn{NodeID: "n_alert_validity"}, nil,
		AlertMetricValidity{CPUValid: true, MemValid: false, DiskValid: false})
	if err != nil {
		t.Fatalf("InsertMetricWithDisks with explicit validity: %v", err)
	}
	latest, err := st.GetLatestMetricsForAlert(ctx)
	if err != nil || len(latest) != 1 || !latest[0].CPUValid || latest[0].MemValid || latest[0].DiskValid {
		t.Fatalf("explicit metric validity = %+v, %v", latest, err)
	}
}

func TestInsertMetricWithDisksAndLatestMetricsForAlert(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_alert_disks")

	metric := MetricIn{NodeID: "n_alert_disks", CPU: 42, MemUsed: 500, MemTotal: 1000, DiskUsed: 9, DiskTotal: 10}
	disks := []AlertDiskMetric{
		{Path: "/", UsedGB: 9, TotalGB: 10, UsedBytes: 9_000_000_000, TotalBytes: 10_000_000_000},
		{Path: "/data", UsedGB: 20, TotalGB: 30, UsedBytes: 20_000_000_000, TotalBytes: 30_000_000_000},
	}
	metricID, err := st.InsertMetricWithDisks(ctx, metric, disks)
	if err != nil || metricID <= 0 {
		t.Fatalf("InsertMetricWithDisks = %d, %v", metricID, err)
	}
	// Invalid mount paths must roll back the parent metrics row too.
	if _, err := st.InsertMetricWithDisks(ctx, metric, []AlertDiskMetric{{Path: " "}}); err == nil {
		t.Fatal("InsertMetricWithDisks accepted an empty disk path")
	}
	var count int
	if err := st.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM metrics WHERE node_id = ?", metric.NodeID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("failed disk insert left partial metrics row: count=%d, err=%v", count, err)
	}

	// Older metrics contain scalar root disk columns without child mount rows.
	createAlertTestNode(t, st, "n_alert_legacy_disk")
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO metrics (node_id, ts, disk_used, disk_total)
		VALUES ('n_alert_legacy_disk', ?, 4, 8)`, now()); err != nil {
		t.Fatalf("insert legacy metrics row: %v", err)
	}

	snapshots, err := st.GetLatestMetricsForAlert(ctx)
	if err != nil {
		t.Fatalf("GetLatestMetricsForAlert: %v", err)
	}
	if len(snapshots) != 2 {
		t.Fatalf("got %d snapshots, want 2: %+v", len(snapshots), snapshots)
	}
	var current, legacy *AlertMetricSnapshot
	for i := range snapshots {
		switch snapshots[i].NodeID {
		case "n_alert_disks":
			current = &snapshots[i]
		case "n_alert_legacy_disk":
			legacy = &snapshots[i]
		}
	}
	if current == nil || current.CPU != 42 || current.MemUsed != 500 || len(current.Disks) != 2 {
		t.Fatalf("latest mount metrics mismatch: %+v", current)
	}
	if current.Disks[0].Path != "/" || current.Disks[0].UsedBytes != 9_000_000_000 ||
		current.Disks[1].Path != "/data" || current.Disks[1].TotalBytes != 30_000_000_000 {
		t.Fatalf("mount values mismatch: %+v", current.Disks)
	}
	if legacy == nil || len(legacy.Disks) != 1 || legacy.Disks[0].Path != "/" || legacy.Disks[0].UsedGB != 4 || legacy.Disks[0].TotalGB != 8 {
		t.Fatalf("legacy scalar root disk was not used as fallback: %+v", legacy)
	}
}
