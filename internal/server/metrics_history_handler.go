package server

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/aealen/moonshepherd/internal/store"
)

type customHistoryOut struct {
	Key    string               `json:"key"`
	Name   string               `json:"name"`
	Unit   string               `json:"unit,omitempty"`
	Points []store.HistoryPoint `json:"points"`
}

// handleMetricHistory GET /nodes/{id}/metrics/history?window=1h|6h|24h|7d
// 节点资源历史分桶序列,概览趋势图数据源。窗口非法回退 1h(而非报错,图表兜底);
// 附带各启用自定义指标的同窗口序列。
func (s *Server) handleMetricHistory(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "id")
	window := r.URL.Query().Get("window")
	if _, ok := store.HistoryWindows[window]; !ok {
		window = "1h"
	}
	h, err := s.st.MetricHistory(r.Context(), nodeID, window)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	defs, err := s.st.ListCustomMetrics(r.Context(), nodeID)
	if err != nil {
		defs = nil // 历史主体不因自定义查询失败而失败
	}
	custom := make([]customHistoryOut, 0, len(defs))
	for _, d := range defs {
		if !d.Enabled {
			continue
		}
		pts, err := s.st.CustomKeyHistory(r.Context(), nodeID, d.Key, window)
		if err != nil {
			continue
		}
		custom = append(custom, customHistoryOut{Key: d.Key, Name: d.Name, Unit: d.Unit, Points: pts})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"window": h.Window, "bucket": h.Bucket,
		"cpu": h.CPU, "mem": h.Mem, "load1": h.Load1, "net": h.Net, "disks": h.Disks,
		"custom": custom,
	})
}

// ---------- 概览卡片顺序(面板级偏好) ----------

// handleGetDashboardLayout GET /system/dashboard-layout:未设置返回 null。
func (s *Server) handleGetDashboardLayout(w http.ResponseWriter, r *http.Request) {
	v, err := s.st.GetPanelKV(r.Context(), "dashboard_layout")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if v == "" {
		writeJSON(w, http.StatusOK, map[string]any{"data": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": json.RawMessage(v)})
}

// handlePutDashboardLayout PUT /system/dashboard-layout:全量保存卡片顺序数组。
func (s *Server) handlePutDashboardLayout(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Order []string `json:"order"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Order) > 64 {
		writeErr(w, http.StatusBadRequest, "validation_failed", "请求格式无效")
		return
	}
	b, _ := json.Marshal(body.Order)
	if err := s.st.PutPanelKV(r.Context(), "dashboard_layout", string(b)); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": true})
}
