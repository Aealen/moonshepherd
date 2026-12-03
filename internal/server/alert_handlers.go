package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/aealen/moonshepherd/internal/store"
)

type alertSettingsResponse struct {
	Enabled bool             `json:"enabled"`
	SMTP    smtpSettingsView `json:"smtp"`
	Rules   store.AlertRules `json:"rules"`
}

type smtpSettingsView struct {
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Security    string   `json:"security"`
	Username    string   `json:"username"`
	From        string   `json:"from"`
	Recipients  []string `json:"recipients"`
	HasPassword bool     `json:"has_password"`
}

type alertSettingsUpdate struct {
	Enabled bool `json:"enabled"`
	SMTP    struct {
		Host          string   `json:"host"`
		Port          int      `json:"port"`
		Security      string   `json:"security"`
		Username      string   `json:"username"`
		From          string   `json:"from"`
		Recipients    []string `json:"recipients"`
		Password      string   `json:"password"`
		ClearPassword bool     `json:"clear_password"`
	} `json:"smtp"`
	Rules store.AlertRules `json:"rules"`
}

func (s *Server) handleGetAlertSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.st.GetGlobalAlertSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "读取告警设置失败")
		return
	}
	writeJSON(w, http.StatusOK, alertSettingsResponse{
		Enabled: settings.Enabled,
		SMTP: smtpSettingsView{Host: settings.SMTP.Host, Port: settings.SMTP.Port, Security: settings.SMTP.Security,
			Username: settings.SMTP.Username, From: settings.SMTP.From, Recipients: settings.SMTP.Recipients,
			HasPassword: settings.SMTP.PasswordEnc != ""},
		Rules: settings.Rules,
	})
}

func (s *Server) handlePutAlertSettings(w http.ResponseWriter, r *http.Request) {
	var req alertSettingsUpdate
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "告警设置格式无效")
		return
	}
	if err := validateAlertRules(req.Rules); err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	old, err := s.st.GetGlobalAlertSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "读取当前设置失败")
		return
	}

	settings := store.GlobalAlertSettings{Enabled: req.Enabled, Rules: req.Rules}
	settings.SMTP = store.AlertSMTPSettings{Host: strings.TrimSpace(req.SMTP.Host), Port: req.SMTP.Port,
		Security: req.SMTP.Security, Username: strings.TrimSpace(req.SMTP.Username), From: strings.TrimSpace(req.SMTP.From),
		Recipients: normalizeRecipients(req.SMTP.Recipients)}
	switch {
	case req.SMTP.ClearPassword:
		settings.SMTP.PasswordEnc = ""
	case req.SMTP.Password != "":
		enc, err := s.box.Encrypt([]byte(req.SMTP.Password))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "internal", "SMTP 密码加密失败")
			return
		}
		settings.SMTP.PasswordEnc = enc
	default:
		settings.SMTP.PasswordEnc = old.SMTP.PasswordEnc
	}
	if req.Enabled {
		if err := validateSMTPSettings(settings.SMTP, true); err != nil {
			writeErr(w, http.StatusBadRequest, "validation_failed", err.Error())
			return
		}
	}
	if err := s.st.PutGlobalAlertSettings(r.Context(), settings); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "保存告警设置失败")
		return
	}
	s.audit(r, "alert.settings.update", "global", map[string]any{"enabled": req.Enabled, "smtp_host": settings.SMTP.Host, "smtp_port": settings.SMTP.Port, "recipients": settings.SMTP.Recipients, "rules": settings.Rules, "password_changed": req.SMTP.Password != "" || req.SMTP.ClearPassword})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTestAlertEmail(w http.ResponseWriter, r *http.Request) {
	settings, err := s.st.GetGlobalAlertSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "读取 SMTP 设置失败")
		return
	}
	if err := validateSMTPSettings(settings.SMTP, true); err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	password, err := s.smtpPassword(settings.SMTP.PasswordEnc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "smtp_password_missing", err.Error())
		return
	}
	settings.SMTP.PasswordEnc = ""
	sendSettings := mailSettings{Host: settings.SMTP.Host, Port: settings.SMTP.Port, Security: settings.SMTP.Security,
		Username: settings.SMTP.Username, Password: password, From: settings.SMTP.From, Recipients: settings.SMTP.Recipients}
	if err := s.alertMailer.Send(r.Context(), sendSettings, "牧云 SMTP 测试邮件", "这是 MoonShepherd 的 SMTP 测试邮件。\n若收到此邮件，SMTP 配置可正常发送告警。\n"); err != nil {
		writeErr(w, http.StatusBadGateway, "smtp_send_failed", safeMailError(err))
		return
	}
	s.audit(r, "alert.smtp.test", "global", map[string]any{"recipients": settings.SMTP.Recipients})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type nodeAlertOverridesResponse struct {
	Overrides        store.NodeAlertOverrides `json:"overrides"`
	Effective        store.AlertRules         `json:"effective"`
	Global           store.AlertRules         `json:"global"`
	GlobalEnabled    bool                     `json:"global_enabled"`
	EffectiveEnabled bool                     `json:"effective_enabled"`
}

func (s *Server) handleGetNodeAlertOverrides(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "id")
	if _, err := s.st.GetNode(r.Context(), nodeID); err != nil {
		writeErr(w, http.StatusNotFound, "node_not_found", "节点不存在")
		return
	}
	global, err := s.st.GetGlobalAlertSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "读取全局告警设置失败")
		return
	}
	overrides, err := s.st.GetNodeAlertOverrides(r.Context(), nodeID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "读取节点告警覆盖失败")
		return
	}
	effective := global.Rules
	effectiveEnabled := global.Enabled
	if overrides.Enabled != nil {
		effectiveEnabled = *overrides.Enabled
	}
	if overrides.CPUThresholdPct != nil {
		effective.CPUThresholdPct = *overrides.CPUThresholdPct
	}
	if overrides.MemThresholdPct != nil {
		effective.MemThresholdPct = *overrides.MemThresholdPct
	}
	if overrides.DiskThresholdPct != nil {
		effective.DiskThresholdPct = *overrides.DiskThresholdPct
	}
	writeJSON(w, http.StatusOK, nodeAlertOverridesResponse{Overrides: overrides, Effective: effective, Global: global.Rules, GlobalEnabled: global.Enabled, EffectiveEnabled: effectiveEnabled})
}

func (s *Server) handlePutNodeAlertOverrides(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "id")
	if _, err := s.st.GetNode(r.Context(), nodeID); err != nil {
		writeErr(w, http.StatusNotFound, "node_not_found", "节点不存在")
		return
	}
	var req store.NodeAlertOverrides
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "节点阈值格式无效")
		return
	}
	for _, item := range []struct {
		name  string
		value *float64
	}{{"CPU", req.CPUThresholdPct}, {"内存", req.MemThresholdPct}, {"磁盘", req.DiskThresholdPct}} {
		if item.value != nil && (*item.value < 1 || *item.value > 100) {
			writeErr(w, http.StatusBadRequest, "validation_failed", item.name+"阈值必须在 1 到 100 之间")
			return
		}
	}
	if err := s.st.PutNodeAlertOverrides(r.Context(), nodeID, req); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "保存节点告警覆盖失败")
		return
	}
	s.audit(r, "alert.node.update", nodeID, req)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func validateAlertRules(r store.AlertRules) error {
	for _, item := range []struct {
		name  string
		value float64
	}{{"CPU", r.CPUThresholdPct}, {"内存", r.MemThresholdPct}, {"磁盘", r.DiskThresholdPct}} {
		if item.value < 1 || item.value > 100 {
			return fmt.Errorf("%s阈值必须在 1 到 100 之间", item.name)
		}
	}
	if r.ConsecutiveSamples < 1 || r.ConsecutiveSamples > 20 {
		return fmt.Errorf("连续采样次数必须在 1 到 20 之间")
	}
	return nil
}

func normalizeRecipients(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, item := range in {
		v := strings.TrimSpace(item)
		if v == "" {
			continue
		}
		key := strings.ToLower(v)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, v)
	}
	return out
}

func validateSMTPSettings(c store.AlertSMTPSettings, requirePassword bool) error {
	cfg := mailSettings{Host: c.Host, Port: c.Port, Security: c.Security, Username: c.Username, From: c.From, Recipients: c.Recipients}
	if err := validateMailSettings(cfg); err != nil {
		return err
	}
	if strings.TrimSpace(c.Username) != "" && requirePassword && c.PasswordEnc == "" {
		return fmt.Errorf("SMTP 账号已填写,请填写 SMTP 密码")
	}
	return nil
}

func (s *Server) smtpPassword(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	plain, err := s.box.Decrypt(enc)
	if err != nil {
		return "", fmt.Errorf("SMTP 密码无法解密,请重新设置")
	}
	return string(plain), nil
}

func safeMailError(err error) string {
	if err == nil {
		return "邮件发送失败"
	}
	msg := strings.NewReplacer("\r", " ", "\n", " ").Replace(err.Error())
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

func alertMailConfig(ctx context.Context, s *Server) (store.GlobalAlertSettings, mailSettings, error) {
	settings, err := s.st.GetGlobalAlertSettings(ctx)
	if err != nil {
		return settings, mailSettings{}, err
	}
	if err := validateSMTPSettings(settings.SMTP, true); err != nil {
		return settings, mailSettings{}, err
	}
	password, err := s.smtpPassword(settings.SMTP.PasswordEnc)
	if err != nil {
		return settings, mailSettings{}, err
	}
	return settings, mailSettings{Host: settings.SMTP.Host, Port: settings.SMTP.Port, Security: settings.SMTP.Security,
		Username: settings.SMTP.Username, Password: password, From: settings.SMTP.From, Recipients: settings.SMTP.Recipients}, nil
}
