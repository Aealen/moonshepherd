package store

import (
	"context"
	"testing"
	"time"
)

// 直接插指定 ts 的 metrics 行(MetricHistory 测试需要可控时间轴)。
func insertHistoryMetric(t *testing.T, st *Store, nodeID string, ts int64, cpu, load float64, memUsed, memTotal, diskUsed, diskTotal int64) {
	t.Helper()
	_, err := st.DB.ExecContext(context.Background(),
		`INSERT INTO metrics (node_id, ts, cpu, mem_used, mem_total, disk_used, disk_total, net_rx, net_tx, load1)
		 VALUES (?,?,?,?,?,?,?,?,0,?)`, nodeID, ts, cpu, memUsed, memTotal, diskUsed, diskTotal, 0, load)
	if err != nil {
		t.Fatalf("insert metrics row: %v", err)
	}
}

func insertHistoryMetricDisk(t *testing.T, st *Store, metricID int64, path string, used, total int64) {
	t.Helper()
	_, err := st.DB.ExecContext(context.Background(),
		`INSERT INTO metric_disks (metric_id, path, used_bytes, total_bytes) VALUES (?,?,?,?)`,
		metricID, path, used, total)
	if err != nil {
		t.Fatalf("insert metric_disks row: %v", err)
	}
}

func TestMetricHistoryBucketsAndWindow(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_h1")

	// 现在起往前铺 10 条样本,每条隔 30s(同桶合并),另有一条 2h 前的(窗口外)
	base := now() - 5*60
	for i := 0; i < 10; i++ {
		insertHistoryMetric(t, st, "n_h1", base-int64(i)*30, float64(10+i), 0.5, 40*1_000_000, 100*1_000_000, 20*1_000_000_000, 100*1_000_000_000)
	}
	insertHistoryMetric(t, st, "n_h1", now()-2*3600, 99, 9.9, 90*1_000_000, 100*1_000_000, 90*1_000_000_000, 100*1_000_000_000)

	h, err := st.MetricHistory(ctx, "n_h1", "1h")
	if err != nil {
		t.Fatalf("MetricHistory: %v", err)
	}
	if h.Window != "1h" || h.Bucket != 60 {
		t.Fatalf("window/bucket: %+v", h)
	}
	// 10 条 30s 间隔样本应落进 ≤6 个 60s 桶;2h 前那条必须被窗口过滤掉
	if len(h.CPU) == 0 || len(h.CPU) > 6 {
		t.Fatalf("cpu buckets = %d, want 1..6", len(h.CPU))
	}
	if len(h.Mem) != len(h.CPU) || len(h.Load1) != len(h.CPU) {
		t.Fatalf("series length mismatch: cpu=%d mem=%d load=%d", len(h.CPU), len(h.Mem), len(h.Load1))
	}
	// 内存 40/100 → 40%
	for _, p := range h.Mem {
		if p.V < 39 || p.V > 41 {
			t.Fatalf("mem pct %v, want ~40", p.V)
		}
	}
	// 主表带根盘字段且无 metric_disks 行 → 回退出一条 "/" 序列(20/100GB → 20%)
	if len(h.Disks) != 1 || h.Disks[0].Path != "/" {
		t.Fatalf("fallback disks: %+v, want one '/' series", h.Disks)
	}
	for _, p := range h.Disks[0].Points {
		if p.V < 19 || p.V > 21 {
			t.Fatalf("fallback root pct %v, want ~20", p.V)
		}
	}
}

func TestMetricHistoryDiskSeriesAndFallback(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_h2")
	createAlertTestNode(t, st, "n_h3")

	// n_h2:新版心跳,带 metric_disks 双挂载点
	for i := 0; i < 4; i++ {
		insertHistoryMetric(t, st, "n_h2", now()-int64(i)*60, 5, 1, 10, 100, 0, 0)
	}
	// 拿最新一条的 id 挂两块盘
	var mid int64
	if err := st.DB.QueryRowContext(ctx, `SELECT id FROM metrics WHERE node_id='n_h2' ORDER BY ts DESC LIMIT 1`).Scan(&mid); err != nil {
		t.Fatalf("pick metric id: %v", err)
	}
	insertHistoryMetricDisk(t, st, mid, "/", 30*1_000_000_000, 100*1_000_000_000)
	insertHistoryMetricDisk(t, st, mid, "/mnt/data", 50*1_000_000_000, 100*1_000_000_000)

	h, err := st.MetricHistory(ctx, "n_h2", "1h")
	if err != nil {
		t.Fatalf("MetricHistory: %v", err)
	}
	if len(h.Disks) != 2 {
		t.Fatalf("disks = %d, want 2", len(h.Disks))
	}
	if h.Disks[0].Path != "/" || h.Disks[1].Path != "/mnt/data" {
		t.Fatalf("disk paths: %s, %s", h.Disks[0].Path, h.Disks[1].Path)
	}
	if h.Disks[0].Points[0].V < 29 || h.Disks[0].Points[0].V > 31 {
		t.Fatalf("root disk pct %v, want ~30", h.Disks[0].Points[0].V)
	}

	// n_h3:旧版心跳,只有主表根盘字段 → 回退出 "/" 序列
	insertHistoryMetric(t, st, "n_h3", now()-60, 3, 0.2, 10, 100, 75*1_000_000_000, 100*1_000_000_000)
	h3, err := st.MetricHistory(ctx, "n_h3", "1h")
	if err != nil {
		t.Fatalf("MetricHistory(n_h3): %v", err)
	}
	if len(h3.Disks) != 1 || h3.Disks[0].Path != "/" {
		t.Fatalf("fallback disks: %+v, want one '/' series", h3.Disks)
	}
	if h3.Disks[0].Points[0].V < 74 || h3.Disks[0].Points[0].V > 76 {
		t.Fatalf("fallback root pct %v, want ~75", h3.Disks[0].Points[0].V)
	}
}

func TestMetricHistoryInvalidWindow(t *testing.T) {
	st := openAlertTestStore(t)
	if _, err := st.MetricHistory(context.Background(), "n_x", "13m"); err == nil {
		t.Fatal("invalid window should error")
	}
}

func TestMetricHistoryEmptyNode(t *testing.T) {
	st := openAlertTestStore(t)
	h, err := st.MetricHistory(context.Background(), "n_missing", "24h")
	if err != nil {
		t.Fatalf("MetricHistory: %v", err)
	}
	if len(h.CPU) != 0 || len(h.Mem) != 0 || len(h.Load1) != 0 || len(h.Disks) != 0 {
		t.Fatalf("expect empty series, got %+v", h)
	}
}

// 防止时间倒挂:样本 ts 全部早于窗口时无点,now()-windowS 边界不含未来。
func TestMetricHistoryWindowBoundary(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()
	createAlertTestNode(t, st, "n_h4")
	// 恰好踩在窗口起点:2h 前 vs 1h 窗口 → 排除
	insertHistoryMetric(t, st, "n_h4", now()-2*3600, 1, 0, 0, 100, 0, 100)
	h, err := st.MetricHistory(ctx, "n_h4", "1h")
	if err != nil {
		t.Fatalf("MetricHistory: %v", err)
	}
	if len(h.CPU) != 0 {
		t.Fatalf("sample outside 1h window leaked, got %d points", len(h.CPU))
	}
	_ = time.Now
}
