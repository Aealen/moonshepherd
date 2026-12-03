package server

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aealen/moonshepherd/internal/store"
)

func reqFrom(remote, xff string, secure bool) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://panel.local/api/v1/auth/me", nil)
	r.RemoteAddr = remote
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	if secure {
		r.TLS = &tls.ConnectionState{}
	}
	return r
}

func setAccess(t *testing.T, srv *Server, mode store.AccessMode, cidrs ...string) {
	t.Helper()
	srv.opt.Dev = false
	srv.applyAccessSettings(store.AccessSettings{Mode: mode, PlaintextCIDRs: cidrs})
}

func TestAllowsPlaintextModes(t *testing.T) {
	cases := []struct {
		name    string
		mode    store.AccessMode
		trustXY bool
		cidrs   []string
		remote  string
		xff     string
		secure  bool
		expect  bool
	}{
		{"require_tls 拒绝私网明文", store.AccessRequireTLS, false, nil, "192.168.1.5:5000", "", false, false},
		{"require_tls 允许回环", store.AccessRequireTLS, false, nil, "127.0.0.1:5000", "", false, true},
		{"require_tls 忽略未信任的伪造 XFF", store.AccessRequireTLS, false, nil, "192.168.1.5:5000", "127.0.0.1", false, false},
		{"require_tls 已 TLS 放行", store.AccessRequireTLS, false, nil, "8.8.8.8:5000", "", true, true},
		{"lan 默认允许私网", store.AccessLANPlaintext, false, nil, "192.168.1.5:5000", "", false, true},
		{"lan 默认允许 10 段", store.AccessLANPlaintext, false, nil, "10.0.0.8:5000", "", false, true},
		{"lan 默认拒绝公网", store.AccessLANPlaintext, false, nil, "8.8.8.8:5000", "", false, false},
		{"lan 白名单内私网放行", store.AccessLANPlaintext, false, []string{"192.168.1.0/24"}, "192.168.1.5:5000", "", false, true},
		{"lan 白名单外私网拒绝", store.AccessLANPlaintext, false, []string{"192.168.1.0/24"}, "192.168.2.5:5000", "", false, false},
		{"lan 白名单外回环仍放行", store.AccessLANPlaintext, false, []string{"192.168.1.0/24"}, "127.0.0.1:5000", "", false, true},
		{"lan 信任反代时按 XFF 判定", store.AccessLANPlaintext, true, nil, "127.0.0.1:5000", "10.1.2.3", false, true},
		{"lan 信任反代时公网 XFF 仍拒绝", store.AccessLANPlaintext, true, nil, "127.0.0.1:5000", "8.8.8.8", false, false},
		{"allow 默认放行公网", store.AccessAllowPlaintext, false, nil, "8.8.8.8:5000", "", false, true},
		{"allow 白名单内公网放行", store.AccessAllowPlaintext, false, []string{"203.0.113.0/24"}, "203.0.113.9:5000", "", false, true},
		{"allow 白名单外公网拒绝", store.AccessAllowPlaintext, false, []string{"203.0.113.0/24"}, "8.8.8.8:5000", "", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := newTestServer(t)
			srv.opt.TrustProxy = c.trustXY
			setAccess(t, srv, c.mode, c.cidrs...)
			if got := srv.allowsPlaintext(reqFrom(c.remote, c.xff, c.secure)); got != c.expect {
				t.Fatalf("mode=%s cidrs=%v remote=%s xff=%s => %v, 期望 %v", c.mode, c.cidrs, c.remote, c.xff, got, c.expect)
			}
		})
	}
}

func TestEnforceAccessModeReturns417(t *testing.T) {
	srv, _ := newTestServer(t)
	setAccess(t, srv, store.AccessRequireTLS)

	h := srv.enforceAccessMode(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reqFrom("192.168.1.5:5000", "", false))
	if rec.Code != http.StatusUpgradeRequired || !strings.Contains(rec.Body.String(), "tls_required") {
		t.Fatalf("明文请求应被拒绝并说明原因, got %d %s", rec.Code, rec.Body.String())
	}

	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, reqFrom("192.168.1.5:5000", "", true))
	if rec2.Code != http.StatusOK {
		t.Fatalf("TLS 请求应放行, got %d", rec2.Code)
	}
}

// Cookie 的 Secure 必须跟随请求是否加密，否则明文部署下浏览器丢弃 Cookie 导致登录循环。
func TestSessionCookieSecureFollowsRequest(t *testing.T) {
	srv, _ := newTestServer(t)
	if ck := srv.sessionCookie(reqFrom("192.168.1.5:1", "", false), "s_x", 60); ck.Secure {
		t.Fatal("明文请求不应设置 Secure")
	}
	if ck := srv.sessionCookie(reqFrom("192.168.1.5:1", "", true), "s_x", 60); !ck.Secure {
		t.Fatal("TLS 请求应设置 Secure")
	}
}

func TestAccessSecurityAPI(t *testing.T) {
	srv, st := newTestServer(t)
	setAccess(t, srv, store.AccessRequireTLS)

	// 切到完全明文必须二次确认
	rec := httptest.NewRecorder()
	srv.handlePutAccessSecurity(rec, withTestSession(httptest.NewRequest(http.MethodPut, "/system/access-security",
		strings.NewReader(`{"mode":"allow_plaintext"}`))))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "confirmation_required") {
		t.Fatalf("缺少确认应拒绝, got %d %s", rec.Code, rec.Body.String())
	}

	// 网段非法拒绝
	rec = httptest.NewRecorder()
	srv.handlePutAccessSecurity(rec, withTestSession(httptest.NewRequest(http.MethodPut, "/system/access-security",
		strings.NewReader(`{"mode":"lan_plaintext","plaintext_cidrs":["192.168.1.0/24","bad"]}`))))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法网段应拒绝, got %d %s", rec.Code, rec.Body.String())
	}

	// 带网段切换成功，并立即生效
	rec = httptest.NewRecorder()
	srv.handlePutAccessSecurity(rec, withTestSession(httptest.NewRequest(http.MethodPut, "/system/access-security",
		strings.NewReader(`{"mode":"lan_plaintext","plaintext_cidrs":["192.168.1.0/24"]}`))))
	if rec.Code != http.StatusOK {
		t.Fatalf("切换 lan_plaintext 失败: %d %s", rec.Code, rec.Body.String())
	}
	if srv.accessModeNow() != store.AccessLANPlaintext {
		t.Fatalf("缓存未更新: %s", srv.accessModeNow())
	}
	settings, err := st.GetAccessSettings(t.Context())
	if err != nil || settings.Mode != store.AccessLANPlaintext || len(settings.PlaintextCIDRs) != 1 {
		t.Fatalf("库内未持久化: %v %+v", err, settings)
	}

	// GET 回读包含网段
	rec = httptest.NewRecorder()
	srv.handleGetAccessSecurity(rec, withTestSession(httptest.NewRequest(http.MethodGet, "/system/access-security", nil)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "192.168.1.0/24") {
		t.Fatalf("GET 未返回网段: %d %s", rec.Code, rec.Body.String())
	}

	// 非法模式拒绝
	rec = httptest.NewRecorder()
	srv.handlePutAccessSecurity(rec, withTestSession(httptest.NewRequest(http.MethodPut, "/system/access-security",
		strings.NewReader(`{"mode":"whatever"}`))))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法模式应拒绝, got %d", rec.Code)
	}
}

// 命令行覆盖优先于库内设置（现场救援路径）。
func TestAccessModeCLIOverride(t *testing.T) {
	srv, st := newTestServer(t)
	if err := st.PutAccessSettings(t.Context(), store.AccessSettings{Mode: store.AccessRequireTLS}); err != nil {
		t.Fatal(err)
	}
	srv.opt.Dev = false
	srv.opt.AccessMode = string(store.AccessAllowPlaintext)
	srv.loadAccessMode(t.Context())
	if srv.accessModeNow() != store.AccessAllowPlaintext {
		t.Fatalf("命令行覆盖未生效: %s", srv.accessModeNow())
	}
	if srv.accessOverridden() != "cli" {
		t.Fatalf("应标记为命令行覆盖: %q", srv.accessOverridden())
	}
}

func TestNormalizePlaintextCIDRs(t *testing.T) {
	got, err := store.NormalizePlaintextCIDRs([]string{" 192.168.1.7/24 ", "192.168.1.0/24", "", "10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "192.168.1.0/24" || got[1] != "10.0.0.0/8" {
		t.Fatalf("归一化结果异常: %v", got)
	}
	if _, err := store.NormalizePlaintextCIDRs([]string{"192.168.1.1"}); err == nil {
		t.Fatal("缺少掩码应报错")
	}
}

// 回归：通过系统页保存设置时不能把 --access-mode 逃生口冲掉。
func TestAccessModeCLIOverrideSurvivesPUT(t *testing.T) {
	srv, st := newTestServer(t)
	if err := st.PutAccessSettings(t.Context(), store.AccessSettings{Mode: store.AccessRequireTLS}); err != nil {
		t.Fatal(err)
	}
	srv.opt.Dev = false
	srv.opt.AccessMode = string(store.AccessAllowPlaintext)
	srv.loadAccessMode(t.Context())

	rec := httptest.NewRecorder()
	srv.handlePutAccessSecurity(rec, withTestSession(httptest.NewRequest(http.MethodPut, "/system/access-security",
		strings.NewReader(`{"mode":"require_tls"}`))))
	if rec.Code != http.StatusOK {
		t.Fatalf("保存失败: %d %s", rec.Code, rec.Body.String())
	}
	if srv.accessModeNow() != store.AccessAllowPlaintext {
		t.Fatalf("命令行逃生口被保存操作冲掉: %s", srv.accessModeNow())
	}
	if srv.accessOverridden() != "cli" {
		t.Fatalf("覆盖标记丢失: %q", srv.accessOverridden())
	}
}

// MCP 携带 Key 凭据，同样必须受访问模式约束。
func TestMCPBlockedOnPlaintextWhenRequireTLS(t *testing.T) {
	srv, _ := newTestServer(t)
	setAccess(t, srv, store.AccessRequireTLS)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// httptest 服务器收到的是回环来源,构造一个非回环请求无法直接走网络;
	// 因此直接验证中间件语义(与 /api/v1 共用同一函数)。
	blocked := httptest.NewRecorder()
	srv.enforceAccessMode(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(blocked, reqFrom("192.168.1.5:5000", "", false))
	if blocked.Code != http.StatusUpgradeRequired {
		t.Fatalf("/mcp 同款中间件应拒绝明文来源, got %d", blocked.Code)
	}
}

// 档位不同应返回对应提示，避免「已经是仅内网明文却让用户去改模式」的误导。
func TestEnforceMessageMatchesMode(t *testing.T) {
	srv, _ := newTestServer(t)
	setAccess(t, srv, store.AccessLANPlaintext, "192.168.1.0/24")
	rec := httptest.NewRecorder()
	srv.enforceAccessMode(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).ServeHTTP(
		rec, reqFrom("10.0.0.9:5000", "", false))
	if !strings.Contains(rec.Body.String(), "允许的网段") {
		t.Fatalf("提示应与当前档位匹配: %s", rec.Body.String())
	}
}
