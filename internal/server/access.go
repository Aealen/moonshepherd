package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/aealen/moonshepherd/internal/store"
)

// accessCache 生效的访问设置缓存：启动/更新时编译网段，避免每请求读库。
type accessCache struct {
	mode store.AccessMode
	nets []*net.IPNet
	raw  []string
}

// accessClientIP 返回用于访问控制判定的客户端 IP。
// 关键：不能无条件信任 X-Forwarded-For——未开启 TrustProxy 时请求头可被伪造，
// 伪造 127.0.0.1 即可绕过"仅内网明文"。因此仅在 TrustProxy 开启时采信代理头。
func (s *Server) accessClientIP(r *http.Request) string {
	if s.opt.TrustProxy {
		return clientIP(r)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isLoopbackIP(ip string) bool {
	parsed := net.ParseIP(strings.Trim(ip, "[]"))
	return parsed != nil && parsed.IsLoopback()
}

// isLoopbackHost 判断 Host/HostPort 是否指向本机（用于"本机调试除外"类规则）。
func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	return isLoopbackIP(host)
}

// isPrivateIP 回环或 RFC1918/ULA 私有地址（本机与可信内网）。
func isPrivateIP(ip string) bool {
	parsed := net.ParseIP(strings.Trim(ip, "[]"))
	if parsed == nil {
		return false
	}
	return parsed.IsLoopback() || parsed.IsPrivate() || parsed.IsLinkLocalUnicast()
}

// loadAccessMode 启动时加载生效设置：命令行覆盖 > 开发模式 > 数据库。
func (s *Server) loadAccessMode(ctx context.Context) {
	settings, err := s.st.GetAccessSettings(ctx)
	if err != nil {
		slog.Warn("读取访问安全设置失败，按强制加密处理", "err", err)
		settings = store.AccessSettings{Mode: store.AccessRequireTLS}
	}
	if v := strings.TrimSpace(s.opt.AccessMode); v != "" {
		if parsed, perr := store.ParseAccessMode(v); perr == nil {
			settings.Mode = parsed
		} else {
			slog.Warn("--access-mode 取值无效，已忽略", "value", v)
		}
	} else if s.opt.Dev {
		settings.Mode = store.AccessAllowPlaintext
	}
	s.applyAccessSettings(settings)
}

// applyAccessSettings 更新缓存（编译网段）。网段非法时忽略该条，不阻断启动。
func (s *Server) applyAccessSettings(settings store.AccessSettings) {
	nets := make([]*net.IPNet, 0, len(settings.PlaintextCIDRs))
	for _, raw := range settings.PlaintextCIDRs {
		if _, network, err := net.ParseCIDR(strings.TrimSpace(raw)); err == nil {
			nets = append(nets, network)
		}
	}
	s.accessMode.Store(accessCache{mode: settings.Mode, nets: nets, raw: settings.PlaintextCIDRs})
}

func (s *Server) accessCacheNow() accessCache {
	if v, ok := s.accessMode.Load().(accessCache); ok {
		return v
	}
	return accessCache{mode: store.AccessRequireTLS}
}

// accessModeNow 返回当前生效模式（缓存值）。
func (s *Server) accessModeNow() store.AccessMode { return s.accessCacheNow().mode }

// accessOverridden 说明当前模式是否被启动参数覆盖（界面据此提示"库内设置未生效"）。
// 仅当覆盖值有效时才报告，避免 --access-mode 写错后界面误报"已被覆盖"。
func (s *Server) accessOverridden() string {
	if v := strings.TrimSpace(s.opt.AccessMode); v != "" {
		if _, err := store.ParseAccessMode(v); err == nil {
			return "cli"
		}
	}
	if s.opt.Dev {
		return "dev"
	}
	return ""
}

// allowsPlaintext 判断该请求是否可以明文访问。
// 回环始终放行（本机救援）；已加密请求始终放行；
// 其余按模式与网段白名单判定，白名单留空时使用档位默认范围。
func (s *Server) allowsPlaintext(r *http.Request) bool {
	if s.isSecureRequest(r) {
		return true
	}
	clientIP := s.accessClientIP(r)
	if isLoopbackIP(clientIP) {
		return true
	}
	cache := s.accessCacheNow()
	ip := net.ParseIP(strings.Trim(clientIP, "[]"))
	if ip == nil {
		return false
	}
	switch cache.mode {
	case store.AccessAllowPlaintext:
		if len(cache.nets) == 0 {
			return true // 默认：任意来源
		}
		return ipInNets(ip, cache.nets)
	case store.AccessLANPlaintext:
		if len(cache.nets) == 0 {
			return isPrivateIP(clientIP) // 默认：回环 + 私网段
		}
		return ipInNets(ip, cache.nets)
	default: // require_tls
		return false
	}
}

func ipInNets(ip net.IP, nets []*net.IPNet) bool {
	for _, network := range nets {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// enforceAccessMode 在 API 层执行访问模式：明文请求不被允许时统一回 426，
// 携带与当前档位匹配的原因与处理方式（前端据此提示，而非静默跳登录页）。
func (s *Server) enforceAccessMode(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.allowsPlaintext(r) {
			next.ServeHTTP(w, r)
			return
		}
		msg := "面板已启用强制加密访问，当前为明文连接。请使用 HTTPS 访问，或前置反代并开启 --trust-proxy；" +
			"如确需内网明文，请在系统页「访问安全」改为「仅内网明文」并配置允许网段，或用 --access-mode=lan_plaintext 启动救援。"
		if s.accessModeNow() == store.AccessLANPlaintext {
			msg = "当前来源不在「仅内网明文」允许的网段内。请在系统页「访问安全」把该网段加入白名单，或改用 HTTPS 访问。"
		}
		writeErr(w, http.StatusUpgradeRequired, "tls_required", msg)
	})
}
