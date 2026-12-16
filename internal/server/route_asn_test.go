package server

import (
	"context"
	"strings"
	"testing"

	"github.com/aealen/moonshepherd/internal/store"
)

// 模拟 tracepath -n 的分段输出(两目标,含 CN2 特征跳、普通跳、无响应跳、reached 终点)。
const fakeTraceStdout = `
=== 202.96.209.5 电信(上海) ===
 1?: [LOCALHOST]                      0.030ms
 1:  gateway.lan                      0.523ms
 2:  59.43.130.145                    1.2ms
 3:  59.43.182.102                    8.4ms
 4:  111.8.55.77                      9.9ms
 5:  202.96.209.5                        45.1ms reached
=== 202.106.0.20 联通(北京) ===
 1:  gateway.lan                      0.511ms
 2:  219.158.14.66                    2.2ms
 3:  219.158.99.1                     9.8ms
 4:  202.106.0.20                       10.4ms reached
`

func TestBuildRouteProbeResult(t *testing.T) {
	srv, _ := newTestServer(t)
	res, err := buildRouteProbeResult(context.Background(), srv, "n_r", fakeTraceStdout)
	if err != nil {
		t.Fatalf("buildRouteProbeResult: %v", err)
	}
	if len(res.Targets) != 2 {
		t.Fatalf("targets = %d, want 2", len(res.Targets))
	}
	tel := res.Targets[0]
	if !strings.Contains(tel.Target, "202.96.209.5") {
		t.Fatalf("target: %q", tel.Target)
	}
	// CN2 特征段直判:59.43.x.x 两跳应带 CN2 标签(规则判定,无需 DNS/缓存)
	foundCN2 := false
	for _, h := range tel.Hops {
		if h.IP == "59.43.130.145" && h.Line == "CN2" {
			foundCN2 = true
		}
	}
	if !foundCN2 {
		t.Fatalf("CN2 hop not tagged: %+v", tel.Hops)
	}
	// 终点跳标记 IsDNS 且不参与结论
	last := tel.Hops[len(tel.Hops)-1]
	if last.IP != "202.96.209.5" || !last.IsDNS {
		t.Fatalf("last hop: %+v", last)
	}
	if tel.Line != "CN2" {
		t.Fatalf("target line = %q, want CN2", tel.Line)
	}
	// 联通段:219.158.x.x 命中特征网段表(219.158.0.0/17)直判 169 骨干
	uni := res.Targets[1]
	if uni.Line != "联通169" {
		t.Fatalf("unicom line = %q, want 联通169", uni.Line)
	}
	// 结论去重列表
	if len(res.Lines) != 2 || res.Lines[0] != "CN2" || res.Lines[1] != "联通169" {
		t.Fatalf("lines: %v", res.Lines)
	}
}

func TestBuildRouteProbeResultEmpty(t *testing.T) {
	srv, _ := newTestServer(t)
	if _, err := buildRouteProbeResult(context.Background(), srv, "n_r", "   "); err == nil {
		t.Fatal("empty stdout should error")
	}
}

func TestPutGetRouteProbeResult(t *testing.T) {
	srv, st := newTestServer(t)
	_ = srv
	ctx := context.Background()
	res := store.RouteProbeResult{
		NodeID: "n_rt", ProbedAt: 1700000000,
		Targets: []store.RouteTargetResult{{
			Target: "202.96.209.5 电信(上海)", Line: "CN2",
			Hops: []store.RouteHop{{IP: "59.43.1.1", Line: "CN2"}, {IP: "202.96.209.5", IsDNS: true}},
		}},
	}
	if err := st.PutRouteProbeResult(ctx, res); err != nil {
		t.Fatalf("PutRouteProbeResult: %v", err)
	}
	got, err := st.GetRouteProbeResult(ctx, "n_rt")
	if err != nil || got == nil {
		t.Fatalf("GetRouteProbeResult: %v %v", got, err)
	}
	if len(got.Lines) != 1 || got.Lines[0] != "CN2" {
		t.Fatalf("lines rebuilt: %v", got.Lines)
	}
	if len(got.Targets) != 1 || got.Targets[0].Line != "CN2" || got.Targets[0].Hops[0].IP != "59.43.1.1" {
		t.Fatalf("targets: %+v", got.Targets)
	}
	// 从未探测 → nil,nil
	if r, _ := st.GetRouteProbeResult(ctx, "n_none"); r != nil {
		t.Fatalf("unknown node should return nil, got %+v", r)
	}
}
