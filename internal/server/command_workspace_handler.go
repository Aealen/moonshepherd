package server

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// handleListBatches GET /commands/batches?page=:批次审计聚合列表。
func (s *Server) handleListBatches(w http.ResponseWriter, r *http.Request) {
	page, pageSize := pageParams(r)
	batches, total, err := s.st.ListCommandBatches(r.Context(), page, pageSize)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writePage(w, page, pageSize, total, batches)
}

// handleHistoryCommands GET /commands/history-commands:历史命令回填(去重,最近优先)。
func (s *Server) handleHistoryCommands(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	cmds, err := s.st.DistinctExecCommands(r.Context(), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": cmds})
}

const favKey = "command_favorites"

// handleGetFavorites GET /command-favorites:收藏命令列表(panel_kv)。
func (s *Server) handleGetFavorites(w http.ResponseWriter, r *http.Request) {
	v, err := s.st.GetPanelKV(r.Context(), favKey)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if v == "" {
		writeJSON(w, http.StatusOK, map[string]any{"data": []string{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": json.RawMessage(v)})
}

// handlePutFavorites PUT /command-favorites:全量保存收藏。
func (s *Server) handlePutFavorites(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Data []string `json:"data"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Data) > 50 {
		writeErr(w, http.StatusBadRequest, "validation_failed", "请求格式无效")
		return
	}
	b, _ := json.Marshal(body.Data)
	if err := s.st.PutPanelKV(r.Context(), favKey, string(b)); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": true})
}
