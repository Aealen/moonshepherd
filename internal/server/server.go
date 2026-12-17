package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aealen/moonshepherd/internal/credenc"
	"github.com/aealen/moonshepherd/internal/mcp"
	"github.com/aealen/moonshepherd/internal/store"
	"github.com/aealen/moonshepherd/web"
)

// Options 面板启动配置。
type Options struct {
	DataDir     string // 数据目录（herd.db + master.key）
	Addr        string // 监听地址，默认 :8080
	TLSCertFile string // 手动证书（可选；默认建议前置反代）
	TLSKeyFile  string
	DistDir     string // Agent 二进制分发目录（install.sh 下载源，docs/01 §4.2 通道③）
	Dev         bool   // 开发模式：等同放开明文访问（本地 http 调试）
	TrustProxy  bool   // 信任反代安全头：X-Forwarded-Proto=https 视为已 TLS（前置 Caddy/Nginx 时开启，docs/05 §3.1）
	// AccessMode 命令行/环境变量强制访问模式（逃生口）：非空时优先于数据库设置，
	// 用于「误设为强制加密后无法登录」的现场救援。取值见 store.ParseAccessMode。
	AccessMode string
}

// Server 牧云面板。
type Server struct {
	opt         Options
	st          *store.Store
	box         *credenc.Box
	hub         *agentHub
	sessions    *sessionStore    // 登录会话(Cookie)
	terms       *panelSessions   // 终端会话(Web 终端,docs/04 §8)
	logstream   *panelLogStreams // 容器日志流(docs/04 §9)
	fileBridge  *fileBridgeT     // MCP 文件同步等待桥
	mcpSrv      *mcp.Server      // MCP 服务(docs/07)
	limiter     *loginLimiter
	alertMailer alertMailSender
	alertWake   chan struct{}
	// accessMode 生效的访问模式缓存：启动时从库加载，PUT 时更新。
	// 每请求读库会与单连接 SQLite 争用，故只缓存字符串。
	accessMode atomic.Value // store.AccessMode
	router     http.Handler
}

// New 组装面板。
func New(opt Options, st *store.Store, box *credenc.Box) (*Server, error) {
	if opt.Addr == "" {
		opt.Addr = ":8080"
	}
	if opt.DistDir == "" {
		opt.DistDir = "distro-bin"
	}
	s := &Server{
		opt:         opt,
		st:          st,
		box:         box,
		hub:         newHub(),
		sessions:    newSessionStore(),
		terms:       newPanelSessions(),
		logstream:   newPanelLogStreams(),
		fileBridge:  newFileBridge(),
		limiter:     newLoginLimiter(),
		alertMailer: smtpAlertSender{},
		alertWake:   make(chan struct{}, 1),
	}
	// MCP 服务注入面板能力(PanelDeps 桥接见 mcp_bridge.go)。
	// 缺此赋值时 mcpSrv 为 nil,POST /mcp 触发 nil pointer panic(表现为 Empty reply)。
	s.mcpSrv = mcp.NewServer(mcpDeps{s})
	s.loadAccessMode(context.Background())
	s.router = s.buildRouter()
	return s, nil
}

// Handler 供测试与自定义 server 使用。
func (s *Server) Handler() http.Handler { return s.router }

// ListenAndServe 启动 HTTP(S) 服务；ctx 取消时优雅关闭：
// 停止接受新连接，等待在途请求完成（最长 10s），随后正常返回。
// 此前信号只取消了 ctx 而 HTTP Server 无人关闭，进程会永久阻塞，
// 表现为 Ctrl+C / kill 都退不出去，只能 kill -9。
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.opt.Addr,
		Handler:           s.router,
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", s.opt.Addr)
	if err != nil {
		return err
	}
	if s.opt.TLSCertFile != "" && s.opt.TLSKeyFile != "" {
		cert, err := tls.LoadX509KeyPair(s.opt.TLSCertFile, s.opt.TLSKeyFile)
		if err != nil {
			ln.Close()
			return fmt.Errorf("加载 TLS 证书失败: %w", err)
		}
		ln = tls.NewListener(ln, &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		})
		slog.Info("面板启动（TLS）", "addr", s.opt.Addr)
	} else if !s.opt.Dev {
		slog.Warn("面板以明文 HTTP 启动——仅建议本地调试；公网部署请启用 TLS 或前置反代（docs/05 §3.1）", "addr", s.opt.Addr)
	} else {
		slog.Info("面板启动（开发模式）", "addr", s.opt.Addr)
	}

	go func() {
		<-ctx.Done()
		slog.Info("收到退出信号，面板开始优雅关闭（最长 10s）")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			slog.Warn("面板关闭超时，存在未完成的在途请求", "err", err)
		}
	}()

	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		slog.Info("面板已退出")
		return nil
	}
	return err
}

// StartBackground 后台维护任务：过期指令清理 + metrics 保留策略。
func (s *Server) StartBackground(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.st.ExpireStaleCommands(ctx, 600)
				s.st.PurgeOldMetrics(ctx, 7*24*time.Hour)
			}
		}
	}()
	go s.runAlertWorker(ctx)
}

func (s *Server) buildRouter() http.Handler {
	r := chi.NewRouter()

	r.Use(s.securityHeaders)
	r.Use(s.requestLogger)

	// Agent WSS 网关（docs/04；路径 /agent）
	r.Get("/agent", newGateway(s).handler)

	// 一键安装与 Agent 二进制下发（docs/01 §4.2 通道③；公开——二进制无秘密,注册仍需 Token）
	r.Get("/install.sh", s.handleInstallSh)

	// MCP 入口(Key 自认证,不走会话;docs/07 §6)。
	// 携带 Key 凭据,同样受「访问安全」约束:强制加密时明文来源不许调用。
	r.Group(func(mcp chi.Router) {
		mcp.Use(s.enforceAccessMode)
		mcp.Post("/mcp", s.mcpSrv.HandleHTTP)
	})
	r.Get("/dist/herd-linux-{arch}", s.handleDistBinary)
	r.Get("/dist/herd-linux-{arch}/sha256", s.handleDistSHA256)

	// REST API（docs/06）
	r.Route("/api/v1", func(api chi.Router) {
		api.Use(s.enforceAccessMode)
		api.Post("/auth/login", s.handleLogin)
		api.Group(func(auth chi.Router) {
			auth.Use(s.requireSession)
			auth.Post("/auth/logout", s.handleLogout)
			auth.Get("/auth/me", s.handleMe)
			auth.Put("/auth/password", s.handleChangePassword)
			auth.Get("/system/access-security", s.handleGetAccessSecurity)
			auth.Put("/system/access-security", s.handlePutAccessSecurity)
			auth.Get("/system/alert-settings", s.handleGetAlertSettings)
			auth.Put("/system/alert-settings", s.handlePutAlertSettings)
			auth.Post("/system/alert-settings/test", s.handleTestAlertEmail)
			auth.Get("/system/update-check", s.handleUpdateCheck)
			auth.Post("/system/update-execute", s.handleUpdateExecute)
			auth.Get("/system/update-progress", s.handleUpdateProgress)
			auth.Get("/nodes/{id}/sessions", s.handleListTerminalSessions)

			auth.Get("/nodes", s.handleListNodes)
			auth.Get("/metrics/latest", s.handleMetricsLatest)
			auth.Post("/nodes/registration-tokens", s.handleCreateToken)
			auth.Get("/nodes/registration-tokens", s.handleListTokens)
			auth.Delete("/nodes/registration-tokens/{id}", s.handleRevokeToken)

			auth.Get("/nodes/{id}", s.handleGetNode)
			auth.Get("/nodes/{id}/alert-overrides", s.handleGetNodeAlertOverrides)
			auth.Put("/nodes/{id}/alert-overrides", s.handlePutNodeAlertOverrides)
			auth.Patch("/nodes/{id}", s.handlePatchNode)
			auth.Post("/nodes/{id}/disable", s.handleDisableNode)
			auth.Post("/nodes/{id}/enable", s.handleEnableNode)
			auth.Delete("/nodes/{id}", s.handleDeleteNode)
			auth.Post("/nodes/{id}/probe", s.handleProbeNode)
			auth.Post("/nodes/{id}/update", s.handleUpdateAgent)
			auth.Get("/nodes/{id}/apps", s.handleNodeApps)
			auth.Get("/nodes/{id}/metrics/history", s.handleMetricHistory)
			auth.Get("/nodes/{id}/custom-metrics", s.handleGetCustomMetrics)
			auth.Put("/nodes/{id}/custom-metrics", s.handlePutCustomMetrics)
			auth.Post("/nodes/{id}/route-probe", s.handleStartRouteProbe)
			auth.Get("/nodes/{id}/route-probe", s.handleGetRouteProbe)
			auth.Get("/system/dashboard-layout", s.handleGetDashboardLayout)
			auth.Put("/system/dashboard-layout", s.handlePutDashboardLayout)

			auth.Post("/nodes/{id}/commands", s.handleCreateCommand)
			auth.Post("/nodes/{id}/sessions", s.handleOpenTerminal)
			auth.Post("/nodes/{id}/logstream", s.handleOpenLogStream)
			auth.Post("/nodes/{id}/file/read", s.handleReadFile)
			auth.Post("/nodes/{id}/file/op", s.handleFileOp)
			auth.Get("/mcp/keys", s.handleMcpListKeys)
			auth.Post("/mcp/keys", s.handleMcpCreateKey)
			auth.Patch("/mcp/keys/{id}", s.handleMcpUpdateKey)
			auth.Delete("/mcp/keys/{id}", s.handleMcpDeleteKey)
			auth.Post("/nodes/{id}/file/upload", s.handleFileUpload)
			auth.Delete("/nodes/{id}/logstream/{sid}", s.handleCloseLogStream)
			auth.Delete("/nodes/{id}/sessions/{sid}", s.handleCloseTerminal)
			auth.Get("/nodes/{id}/configs", s.handleListConfigs)
			auth.Post("/nodes/{id}/configs", s.handleCreateConfig)

			auth.Get("/commands", s.handleListCommands)
			auth.Get("/commands/batches", s.handleListBatches)
			auth.Get("/commands/history-commands", s.handleHistoryCommands)
			auth.Get("/command-favorites", s.handleGetFavorites)
			auth.Put("/command-favorites", s.handlePutFavorites)
			auth.Post("/commands/batch", s.handleCreateCommandBatch)
			auth.Get("/commands/batch/{id}/stats", s.handleBatchStats)
			auth.Get("/commands/{id}", s.handleGetCommand)
			auth.Post("/commands/{id}/retry", s.handleRetryCommand)

			auth.Get("/configs/versions", s.handleListVersions)
			auth.Get("/configs/{versionID}", s.handleGetVersion)
			auth.Put("/configs/{versionID}", s.handleEditVersion)
			auth.Post("/configs/{versionID}/apply", s.handleApplyVersion)
			auth.Post("/configs/{versionID}/rollback", s.handleRollbackVersion)

			auth.Get("/apps", s.handleListApps)
			auth.Get("/audit-logs", s.handleAuditLogs)
			auth.Get("/system/info", s.handleSystemInfo)
			auth.Get("/events", s.handleEvents)
		})
	})

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		// 非 API 路径：先尝试 dist 根级静态文件（logo 等），再落前端 SPA 路由兜底
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			if web.TryServeStatic(w, r) {
				return
			}
			web.ServeIndex(w, r)
			return
		}
		writeErr(w, http.StatusNotFound, "not_found", "接口不存在")
	})

	// 静态资源与 SPA（embed，docs/02 §1.2）
	fs, err := web.Assets()
	if err == nil {
		r.Handle("/assets/*", http.StripPrefix("/", fs))
		r.Get("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
			if b, err := web.Favicon(); err == nil {
				w.Header().Set("Content-Type", "image/png")
				// no-cache：每次协商校验，LOGO 更新后 favicon 立即生效
				w.Header().Set("Cache-Control", "no-cache")
				_, _ = w.Write(b)
			}
		})
	}
	return r
}

// sessionCookie 构造会话 Cookie（HttpOnly/Secure/SameSite=Strict，docs/05 §3.2）。
// Secure 按"本次请求是否加密"决定：HTTPS 来源加 Secure；明文放行模式下不加，
// 否则浏览器会静默丢弃 Cookie，表现为登录后立即弹回登录页。
func (s *Server) sessionCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
	}
}

// ---------- 中间件 ----------

// isSecureRequest 判断连接是否受 TLS 保护：直连 TLS，或可信反代声明
// X-Forwarded-Proto: https（反代终结 TLS 后明文回源是标准形态，docs/05 §3.1）。
// TrustProxy 未开启时不认反代头，防直连伪造绕过；多级代理取首项（最外层协议）。
func (s *Server) isSecureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !s.opt.TrustProxy {
		return false
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i]
	}
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

// securityHeaders 安全响应头（docs/05 §3.2）。
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self' ws: wss:; frame-ancestors 'none'")
		if s.isSecureRequest(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if !strings.HasPrefix(r.URL.Path, "/assets") {
			slog.Debug("http", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start).Round(time.Millisecond))
		}
	})
}

// requireSession 会话认证中间件（docs/05 §3.2）。
func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie(sessionCookie)
		if err != nil || s.sessions.Get(ck.Value) == nil {
			slog.Warn("会话认证失败", "path", r.URL.Path, "has_cookie", err == nil,
				"is_ws", r.Header.Get("Upgrade") == "websocket")
			writeErr(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			return
		}
		sess := s.sessions.Get(ck.Value)
		ctx := context.WithValue(r.Context(), ctxSession, sess)
		ctx = context.WithValue(ctx, ctxClientIP, clientIP(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ---------- 响应辅助 ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

type pageResp struct {
	Data     any `json:"data"`
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}

func writePage(w http.ResponseWriter, page, pageSize, total int, data any) {
	if data == nil {
		data = []any{}
	}
	writeJSON(w, http.StatusOK, pageResp{Data: data, Page: page, PageSize: pageSize, Total: total})
}
