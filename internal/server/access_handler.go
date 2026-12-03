package server

import (
	"encoding/json"
	"net/http"

	"github.com/aealen/moonshepherd/internal/store"
)

type accessSecurityView struct {
	Mode             store.AccessMode `json:"mode"`              // 库内保存的模式
	EffectiveMode    store.AccessMode `json:"effective_mode"`    // 实际生效（含启动参数覆盖）
	Overridden       string           `json:"overridden"`        // "" | "cli" | "dev"
	PlaintextCIDRs   []string         `json:"plaintext_cidrs"`   // 明文白名单；空=档位默认范围
	SecureRequest    bool             `json:"secure_request"`    // 当前请求是否加密
	PlaintextAllowed bool             `json:"plaintext_allowed"` // 当前请求是否被允许明文
}

// handleGetAccessSecurity GET /system/access-security。
func (s *Server) handleGetAccessSecurity(w http.ResponseWriter, r *http.Request) {
	settings, err := s.st.GetAccessSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "读取访问安全设置失败")
		return
	}
	if settings.PlaintextCIDRs == nil {
		settings.PlaintextCIDRs = []string{}
	}
	writeJSON(w, http.StatusOK, accessSecurityView{
		Mode:             settings.Mode,
		EffectiveMode:    s.accessModeNow(),
		Overridden:       s.accessOverridden(),
		PlaintextCIDRs:   settings.PlaintextCIDRs,
		SecureRequest:    s.isSecureRequest(r),
		PlaintextAllowed: s.allowsPlaintext(r),
	})
}

// handlePutAccessSecurity PUT /system/access-security {mode, plaintext_cidrs, confirm}。
// 切到「完全明文」需 confirm 等于 PLAINTEXT，避免误改或脚本静默降级。
func (s *Server) handlePutAccessSecurity(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode           string   `json:"mode"`
		PlaintextCIDRs []string `json:"plaintext_cidrs"`
		Confirm        string   `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "请求格式无效")
		return
	}
	mode, err := store.ParseAccessMode(req.Mode)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	cidrs, err := store.NormalizePlaintextCIDRs(req.PlaintextCIDRs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	if mode == store.AccessAllowPlaintext && req.Confirm != "PLAINTEXT" {
		writeErr(w, http.StatusBadRequest, "confirmation_required", "切换为完全明文需二次确认（输入 PLAINTEXT）")
		return
	}
	previous, _ := s.st.GetAccessSettings(r.Context())
	settings := store.AccessSettings{Mode: mode, PlaintextCIDRs: cidrs}
	if err := s.st.PutAccessSettings(r.Context(), settings); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "保存访问安全设置失败")
		return
	}
	// 缓存同步：重新走 loadAccessMode，保留 --access-mode / --dev 的覆盖优先级。
	// （若直接 applyAccessSettings，会把命令行逃生口冲掉，导致救援失效。）
	s.loadAccessMode(r.Context())
	s.audit(r, "access.mode.update", "panel", map[string]any{
		"from": string(previous.Mode), "to": string(mode),
		"from_cidrs": previous.PlaintextCIDRs, "to_cidrs": cidrs,
	})

	// 降级时 Cookie 的 Secure 属性会变化，已有会话在明文侧不被浏览器带上，需重新登录。
	needsRelogin := previous.Mode == store.AccessRequireTLS && mode != store.AccessRequireTLS
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"mode":           mode,
		"effective_mode": s.accessModeNow(),
		"overridden":     s.accessOverridden(),
		"needs_relogin":  needsRelogin,
	})
}
