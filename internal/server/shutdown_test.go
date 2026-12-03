package server

import (
	"context"
	"net"
	"testing"
	"time"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// 回归：ListenAndServe 必须感知 ctx 取消并优雅退出。
// 此前信号只取消了后台任务的 ctx,HTTP Server 无人关闭,
// 进程在 Ctrl+C / kill(SIGTERM) 后永久阻塞,只能 kill -9。
func TestListenAndServeGracefulShutdown(t *testing.T) {
	srv, _ := newTestServer(t)
	addr := freePort(t)
	srv.opt.Addr = addr
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe(ctx) }()

	// 等监听就绪
	deadline := time.Now().Add(5 * time.Second)
	var up bool
	for !up {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			up = true
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("服务未在期限内就绪: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("优雅退出应返回 nil, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消 ctx 后 ListenAndServe 未退出(回退到 Ctrl+C 无法关闭的旧行为)")
	}
}
