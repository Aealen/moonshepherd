package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
)

// AccessMode 面板访问安全模式。
//
//   - AccessRequireTLS：非加密来源一律拒绝（默认，生产推荐）
//   - AccessLANPlaintext：默认放行回环与私网段，公网来源仍要求 TLS
//   - AccessAllowPlaintext：默认任何来源都允许明文（不推荐，需显式确认）
//
// 两种明文模式下都可通过 PlaintextCIDRs 进一步收窄放行范围；
// 留空表示使用该档位的默认最大范围。
type AccessMode string

const (
	AccessRequireTLS     AccessMode = "require_tls"
	AccessLANPlaintext   AccessMode = "lan_plaintext"
	AccessAllowPlaintext AccessMode = "allow_plaintext"
)

// ParseAccessMode 校验并归一化模式取值。
func ParseAccessMode(v string) (AccessMode, error) {
	switch AccessMode(v) {
	case AccessRequireTLS, AccessLANPlaintext, AccessAllowPlaintext:
		return AccessMode(v), nil
	}
	return "", fmt.Errorf("无效的访问模式 %q", v)
}

// AccessSettings 面板访问安全设置。
type AccessSettings struct {
	Mode           AccessMode `json:"mode"`
	PlaintextCIDRs []string   `json:"plaintext_cidrs"`
}

// NormalizePlaintextCIDRs 校验并归一化网段列表（去空白、去重、转网络地址）。
// 空列表合法（表示沿用档位默认最大范围）。
func NormalizePlaintextCIDRs(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		_, network, err := net.ParseCIDR(v)
		if err != nil {
			return nil, fmt.Errorf("网段格式无效: %q（示例 192.168.1.0/24）", v)
		}
		n := network.String()
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out, nil
}

// GetPanelKV 读面板级 KV 偏好;未设置返回 ("", nil)。
func (s *Store) GetPanelKV(ctx context.Context, key string) (string, error) {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM panel_kv WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// PutPanelKV 写面板级 KV 偏好。
func (s *Store) PutPanelKV(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO panel_kv (key, value, updated_at) VALUES (?,?,?)
		ON CONFLICT (key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, value, now())
	return err
}

// GetAccessSettings 读取访问设置；首次使用时写入默认值。
func (s *Store) GetAccessSettings(ctx context.Context) (AccessSettings, error) {
	if _, err := s.DB.ExecContext(ctx,
		`INSERT OR IGNORE INTO server_settings (id, access_mode, plaintext_cidrs, updated_at) VALUES (1, ?, '[]', ?)`,
		string(AccessRequireTLS), now()); err != nil {
		return AccessSettings{Mode: AccessRequireTLS}, err
	}
	var mode, cidrs string
	err := s.DB.QueryRowContext(ctx, "SELECT access_mode, plaintext_cidrs FROM server_settings WHERE id = 1").Scan(&mode, &cidrs)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AccessSettings{Mode: AccessRequireTLS}, nil
		}
		return AccessSettings{Mode: AccessRequireTLS}, err
	}
	parsed, perr := ParseAccessMode(mode)
	if perr != nil {
		parsed = AccessRequireTLS // 库内值异常时按最严格处理
	}
	settings := AccessSettings{Mode: parsed}
	if cidrs != "" {
		_ = json.Unmarshal([]byte(cidrs), &settings.PlaintextCIDRs)
	}
	if settings.PlaintextCIDRs == nil {
		settings.PlaintextCIDRs = []string{}
	}
	return settings, nil
}

// PutAccessSettings 保存访问设置（网段列表会先归一化校验）。
func (s *Store) PutAccessSettings(ctx context.Context, settings AccessSettings) error {
	if _, err := ParseAccessMode(string(settings.Mode)); err != nil {
		return err
	}
	cidrs, err := NormalizePlaintextCIDRs(settings.PlaintextCIDRs)
	if err != nil {
		return err
	}
	b, err := json.Marshal(cidrs)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO server_settings (id, access_mode, plaintext_cidrs, updated_at)
		VALUES (1, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET access_mode = excluded.access_mode,
		plaintext_cidrs = excluded.plaintext_cidrs, updated_at = excluded.updated_at`,
		string(settings.Mode), string(b), now())
	return err
}
