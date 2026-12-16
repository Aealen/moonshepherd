package store

import (
	"context"
	"testing"
)

func TestCustomMetricsPutListReplace(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_cm")

	en := true
	ver, err := st.PutCustomMetrics(ctx, "n_cm", []CustomMetricUpsert{
		{Key: "traffic_left", Name: "剩余流量", Command: "curl -s api | jq .left", Unit: "GB", Enabled: &en},
		{Key: "pppoe_ip", Name: "公网IP变更计数", Command: "echo 3"},
	})
	if err != nil {
		t.Fatalf("PutCustomMetrics: %v", err)
	}
	if ver == 0 {
		t.Fatal("version should be > 0")
	}
	defs, err := st.ListCustomMetrics(ctx, "n_cm")
	if err != nil || len(defs) != 2 {
		t.Fatalf("ListCustomMetrics: %v, %d", err, len(defs))
	}
	if defs[0].Key != "traffic_left" || !defs[0].Enabled || defs[0].Unit != "GB" {
		t.Fatalf("def0: %+v", defs[0])
	}
	// 未传 Enabled 默认启用
	if !defs[1].Enabled {
		t.Fatalf("default enabled expected: %+v", defs[1])
	}
	// 全量替换:第二次只剩 1 条
	if _, err := st.PutCustomMetrics(ctx, "n_cm", []CustomMetricUpsert{
		{Key: "traffic_left", Name: "剩余流量", Command: "cmd2", Unit: "GB"},
	}); err != nil {
		t.Fatalf("PutCustomMetrics replace: %v", err)
	}
	defs, _ = st.ListCustomMetrics(ctx, "n_cm")
	if len(defs) != 1 || defs[0].Command != "cmd2" {
		t.Fatalf("replace failed: %+v", defs)
	}
	// 校验:重复 key / 空字段 / 超量
	if _, err := st.PutCustomMetrics(ctx, "n_cm", []CustomMetricUpsert{
		{Key: "a", Name: "x", Command: "c"}, {Key: "a", Name: "y", Command: "c"},
	}); err == nil {
		t.Fatal("duplicate key should error")
	}
	if _, err := st.PutCustomMetrics(ctx, "n_cm", []CustomMetricUpsert{{Key: "b", Name: "", Command: "c"}}); err == nil {
		t.Fatal("empty name should error")
	}
	many := make([]CustomMetricUpsert, CustomMetricsMaxPerNode+1)
	for i := range many {
		many[i] = CustomMetricUpsert{Key: string(rune('a' + i)), Name: "n", Command: "c"}
	}
	if _, err := st.PutCustomMetrics(ctx, "n_cm", many); err == nil {
		t.Fatal("over-limit should error")
	}
}

func TestCustomKeyHistory(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_ch")

	// 铺 4 条 30s 间隔样本(带自定义值)
	base := now() - 3*60
	for i := 0; i < 4; i++ {
		insertHistoryMetric(t, st, "n_ch", base-int64(i)*30, 1, 0, 0, 100, 0, 100)
	}
	var mid int64
	if err := st.DB.QueryRowContext(ctx, `SELECT id FROM metrics WHERE node_id='n_ch' ORDER BY ts DESC LIMIT 1`).Scan(&mid); err != nil {
		t.Fatalf("pick metric: %v", err)
	}
	if err := st.InsertMetricCustomValues(ctx, mid, map[string]float64{"traffic_left": 42.5}); err != nil {
		t.Fatalf("InsertMetricCustomValues: %v", err)
	}
	pts, err := st.CustomKeyHistory(ctx, "n_ch", "traffic_left", "1h")
	if err != nil {
		t.Fatalf("CustomKeyHistory: %v", err)
	}
	if len(pts) == 0 {
		t.Fatal("expect points")
	}
	found := false
	for _, p := range pts {
		if p.V > 42 && p.V < 43 {
			found = true
		}
	}
	if !found {
		t.Fatalf("value 42.5 not found in buckets: %+v", pts)
	}
	// 不存在的 key → 空序列
	if pts, _ := st.CustomKeyHistory(ctx, "n_ch", "missing", "1h"); len(pts) != 0 {
		t.Fatalf("missing key should be empty, got %d", len(pts))
	}
	// 非法窗口报错
	if _, err := st.CustomKeyHistory(ctx, "n_ch", "traffic_left", "99y"); err == nil {
		t.Fatal("invalid window should error")
	}
}

func TestPanelKVRoundTrip(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	if v, err := st.GetPanelKV(ctx, "dashboard_layout"); err != nil || v != "" {
		t.Fatalf("unset kv: %q %v", v, err)
	}
	if err := st.PutPanelKV(ctx, "dashboard_layout", `["cpu","mem"]`); err != nil {
		t.Fatalf("PutPanelKV: %v", err)
	}
	v, _ := st.GetPanelKV(ctx, "dashboard_layout")
	if v != `["cpu","mem"]` {
		t.Fatalf("roundtrip: %q", v)
	}
	// 覆盖
	_ = st.PutPanelKV(ctx, "dashboard_layout", `["mem","cpu"]`)
	v, _ = st.GetPanelKV(ctx, "dashboard_layout")
	if v != `["mem","cpu"]` {
		t.Fatalf("overwrite: %q", v)
	}
}
