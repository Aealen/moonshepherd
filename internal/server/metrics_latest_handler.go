package server

import (
	"net/http"
)

// handleMetricsLatest GET /metrics/latest:每节点最新资源快照(CPU/内存百分比 + 最高挂载点磁盘使用率)。
// 牧群资源热点卡数据源;复用告警侧的最新指标查询,零新增采集。
func (s *Server) handleMetricsLatest(w http.ResponseWriter, r *http.Request) {
	snaps, err := s.st.GetLatestMetricsForAlert(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	type diskPt struct {
		Path string  `json:"path"`
		Pct  float64 `json:"pct"`
	}
	type nodeLatest struct {
		NodeID string   `json:"node_id"`
		TS     int64    `json:"ts"`
		CPU    float64  `json:"cpu"`
		MemPct float64  `json:"mem_pct"`
		Disks  []diskPt `json:"disks"`
		Load1  float64  `json:"load1"`
	}
	out := make([]nodeLatest, 0, len(snaps))
	for _, sn := range snaps {
		n := nodeLatest{NodeID: sn.NodeID, TS: sn.TS, CPU: sn.CPU}
		if sn.MemTotal > 0 {
			n.MemPct = float64(sn.MemUsed) / float64(sn.MemTotal) * 100
		}
		for _, d := range sn.Disks {
			if d.TotalGB <= 0 {
				continue
			}
			n.Disks = append(n.Disks, diskPt{Path: d.Path, Pct: float64(d.UsedGB) / float64(d.TotalGB) * 100})
		}
		if len(n.Disks) == 0 && sn.DiskTotal > 0 {
			n.Disks = append(n.Disks, diskPt{Path: "/", Pct: float64(sn.DiskUsed) / float64(sn.DiskTotal) * 100})
		}
		out = append(out, n)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}
