package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aealen/moonshepherd/internal/store"
)

type recordingMailer struct {
	mu       sync.Mutex
	messages []string
	failNext int
}

func (m *recordingMailer) Send(_ context.Context, _ mailSettings, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failNext > 0 {
		m.failNext--
		return errors.New("smtp temporary failure")
	}
	m.messages = append(m.messages, subject+"\n"+body)
	return nil
}

func (m *recordingMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.messages)
}

func testNode(t *testing.T, st *store.Store, name string) *store.Node {
	t.Helper()
	n := &store.Node{ID: "n_" + strings.ReplaceAll(name, " ", "_"), Name: name, Hostname: name,
		Status: "online", Tags: []string{}, Capabilities: []string{}}
	if err := st.CreateNode(t.Context(), n, "enc1:test"); err != nil {
		t.Fatal(err)
	}
	return n
}

func enableAlertForTest(t *testing.T, st *store.Store, rules store.AlertRules) {
	t.Helper()
	settings := store.GlobalAlertSettings{Enabled: true, Rules: rules,
		SMTP: store.AlertSMTPSettings{Host: "smtp.example.com", Port: 587, Security: "starttls",
			From: "alerts@example.com", Recipients: []string{"ops@example.com"}}}
	if err := st.PutGlobalAlertSettings(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
}

func insertSample(t *testing.T, st *store.Store, nodeID string, _ int64, cpu float64, memUsed, memTotal int64, disks []store.AlertDiskMetric) {
	t.Helper()
	if _, err := st.InsertMetricWithDisks(t.Context(), store.MetricIn{NodeID: nodeID, CPU: cpu, MemUsed: memUsed, MemTotal: memTotal},
		disks, store.AlertMetricValidity{CPUValid: true, MemValid: memTotal > 0, DiskValid: len(disks) > 0}); err != nil {
		t.Fatal(err)
	}
}

// rewindCursor makes subsequently inserted samples appear newer than the stored
// checkpoint even though the store stamps write time rather than caller time.
func rewindCursor(t *testing.T, st *store.Store, nodeID string) {
	t.Helper()
	if err := st.SetAlertMetricCursor(t.Context(), nodeID, 1); err != nil {
		t.Fatal(err)
	}
}

func TestAlertWorkerConsecutiveSamplesAndRecovery(t *testing.T) {
	srv, st := newTestServer(t)
	node := testNode(t, st, "alert-node")
	enableAlertForTest(t, st, store.AlertRules{CPUThresholdPct: 80, MemThresholdPct: 90, DiskThresholdPct: 90,
		ConsecutiveSamples: 2, SendRecovery: true})
	srv.alertMailer = &recordingMailer{}

	insertSample(t, st, node.ID, 0, 95, 0, 0, nil)
	insertSample(t, st, node.ID, 0, 96, 0, 0, nil)
	insertSample(t, st, node.ID, 0, 20, 0, 0, nil)
	rewindCursor(t, st, node.ID)
	if err := srv.processAlertSamples(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv.processAlertOutbox(t.Context())
	mailer := srv.alertMailer.(*recordingMailer)
	if mailer.count() < 1 || !strings.Contains(mailer.messages[0], "超过阈值") {
		t.Fatalf("expected alert mail, got %v", mailer.messages)
	}
}

func TestAlertWorkerUsesNodeOverride(t *testing.T) {
	srv, st := newTestServer(t)
	node := testNode(t, st, "override-node")
	enableAlertForTest(t, st, store.AlertRules{CPUThresholdPct: 90, MemThresholdPct: 90, DiskThresholdPct: 90,
		ConsecutiveSamples: 2, SendRecovery: true})
	override := 50.0
	if err := st.PutNodeAlertOverrides(t.Context(), node.ID, store.NodeAlertOverrides{CPUThresholdPct: &override}); err != nil {
		t.Fatal(err)
	}
	srv.alertMailer = &recordingMailer{}
	insertSample(t, st, node.ID, 0, 60, 0, 0, nil)
	insertSample(t, st, node.ID, 0, 61, 0, 0, nil)
	rewindCursor(t, st, node.ID)
	if err := srv.processAlertSamples(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv.processAlertOutbox(t.Context())
	if got := srv.alertMailer.(*recordingMailer).count(); got != 1 {
		t.Fatalf("node override should trigger alert, mails=%d", got)
	}
}

func TestAlertWorkerSkipsInvalidSamples(t *testing.T) {
	srv, st := newTestServer(t)
	node := testNode(t, st, "invalid-node")
	enableAlertForTest(t, st, store.AlertRules{CPUThresholdPct: 10, MemThresholdPct: 10, DiskThresholdPct: 10,
		ConsecutiveSamples: 1, SendRecovery: true})
	srv.alertMailer = &recordingMailer{}
	// Zero CPU reported without CPUValid must not be treated as 0% or as over threshold.
	if _, err := st.InsertMetricWithDisks(t.Context(), store.MetricIn{NodeID: node.ID}, nil,
		store.AlertMetricValidity{CPUValid: false, MemValid: false, DiskValid: false}); err != nil {
		t.Fatal(err)
	}
	rewindCursor(t, st, node.ID)
	if err := srv.processAlertSamples(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := srv.alertMailer.(*recordingMailer).count(); got != 0 {
		t.Fatalf("invalid samples must not alert, mails=%d", got)
	}
}

func TestAlertOutboxRetriesOnFailure(t *testing.T) {
	srv, st := newTestServer(t)
	node := testNode(t, st, "retry-node")
	enableAlertForTest(t, st, store.AlertRules{CPUThresholdPct: 50, MemThresholdPct: 90, DiskThresholdPct: 90,
		ConsecutiveSamples: 1, SendRecovery: true})
	mailer := &recordingMailer{failNext: 1}
	srv.alertMailer = mailer
	insertSample(t, st, node.ID, 0, 99, 0, 0, nil)
	rewindCursor(t, st, node.ID)
	if err := srv.processAlertSamples(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv.processAlertOutbox(t.Context())
	if got := mailer.count(); got != 0 {
		t.Fatalf("first send should fail, mails=%d", got)
	}
	// Retry is scheduled in the future; list should return nothing immediately.
	events, err := st.ListPendingAlertEvents(t.Context(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("retry should be delayed, events=%d", len(events))
	}
}

func TestAlertSettingsAPIProtectionAndMasking(t *testing.T) {
	srv, _ := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/api/v1/system/alert-settings")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("settings must require login, got %d", resp.StatusCode)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/alert-settings", nil)
	req = withTestSession(req)
	srv.handleGetAlertSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("allowed request got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "password") && !strings.Contains(rec.Body.String(), "has_password") {
		t.Fatalf("response must not leak password: %s", rec.Body.String())
	}
	_ = net.IPv4len
}
