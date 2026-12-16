package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aealen/moonshepherd/internal/protocol"
	"github.com/aealen/moonshepherd/internal/store"
)

// ---------- 自定义指标(节点级命令探测) ----------

type customMetricDefOut struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Command string `json:"command"`
	Unit    string `json:"unit"`
	Enabled bool   `json:"enabled"`
}

// handleGetCustomMetrics GET /nodes/{id}/custom-metrics
func (s *Server) handleGetCustomMetrics(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "id")
	defs, err := s.st.ListCustomMetrics(r.Context(), nodeID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	out := make([]customMetricDefOut, 0, len(defs))
	for _, d := range defs {
		out = append(out, customMetricDefOut{Key: d.Key, Name: d.Name, Command: d.Command, Unit: d.Unit, Enabled: d.Enabled})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out, "max": store.CustomMetricsMaxPerNode})
}

// handlePutCustomMetrics PUT /nodes/{id}/custom-metrics:全量替换并即时推送定义给在线 Agent。
func (s *Server) handlePutCustomMetrics(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "id")
	var body struct {
		Metrics []store.CustomMetricUpsert `json:"metrics"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "请求格式无效")
		return
	}
	ver, err := s.st.PutCustomMetrics(r.Context(), nodeID, body.Metrics)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	s.pushCustomMetricsDefs(r.Context(), nodeID)
	s.audit(r, "custom_metrics.update", nodeID, map[string]any{"count": len(body.Metrics), "version": ver})
	writeJSON(w, http.StatusOK, map[string]any{"version": ver})
}

// pushCustomMetricsDefs 向在线节点推送最新定义(离线节点重连时 enterSteady 会推)。
func (s *Server) pushCustomMetricsDefs(ctx context.Context, nodeID string) {
	defs, err := s.st.EnabledCustomMetrics(ctx, nodeID)
	if err != nil {
		return
	}
	ms := make([]protocol.CustomMetricDef, 0, len(defs))
	for _, d := range defs {
		ms = append(ms, protocol.CustomMetricDef{Key: d.Key, Name: d.Name, Command: d.Command, Unit: d.Unit})
	}
	ver, err := s.st.CustomMetricsVersion(ctx, nodeID)
	if err != nil {
		return
	}
	s.hub.sendTo(nodeID, &protocol.Envelope{ID: newMsgID(), Type: protocol.TypeCustomMetrics,
		TS: time.Now().Unix(), Payload: protocol.CustomMetricsPayload{Version: ver, Metrics: ms}})
}

// ---------- 线路探测 ----------

// handleStartRouteProbe POST /nodes/{id}/route-probe:下发 route.probe 指令(可排队,离线补投)。
func (s *Server) handleStartRouteProbe(w http.ResponseWriter, r *http.Request) {
	cmd, err := s.createCommandFor(r, chi.URLParam(r, "id"), protocol.CmdRouteProbe,
		protocol.RouteProbePayload{Targets: routeProbeTargets}, 150, "")
	if err != nil {
		writeCmdErr(w, err)
		return
	}
	s.audit(r, "route.probe", cmd.NodeID, map[string]string{"command_id": cmd.ID})
	writeJSON(w, http.StatusOK, map[string]any{"command_id": cmd.ID, "queued": cmd.Status != "sent"})
}

// handleGetRouteProbe GET /nodes/{id}/route-probe:最近一次探测结果(从未探测 → data:null)。
func (s *Server) handleGetRouteProbe(w http.ResponseWriter, r *http.Request) {
	res, err := s.st.GetRouteProbeResult(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if res == nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}
