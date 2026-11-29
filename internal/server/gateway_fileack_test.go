package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aealen/moonshepherd/internal/protocol"
)

// TestGatewayFileAckForwarding file.op.ack 必须被 gateway 分发:
// 按 topic=file.op 转推 events(浏览器文件管理器按 request_id 匹配),
// 并唤醒 fileBridge 同步等待方(MCP file 工具)。
// 回归背景:此前 gateway 消息分发漏接 file.op.ack/file.read.ack,
// 回执无人消费,文件管理器 15s 超时空白,MCP file 工具 65s 超时。
func TestGatewayFileAckForwarding(t *testing.T) {
	srv, st := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 注册 + hello 上线一个节点
	_, plaintext, err := st.NewRegistrationToken(t.Context(), "", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	conn := dialAgent(t, ts.URL)
	writeEnv(t, conn, protocol.TypeRegister, protocol.RegisterPayload{
		RegistrationToken: plaintext, Hostname: "fm-node",
		OS: protocol.OSInfo{Name: "linux"}, ProtoVersion: protocol.ProtoVersion,
	})
	ack := readEnv(t, conn)
	var rap protocol.RegisterAckPayload
	if err := json.Unmarshal(ack.Payload, &rap); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	time.Sleep(100 * time.Millisecond)
	conn2 := dialAgent(t, ts.URL)
	defer conn2.Close()
	now := time.Now().Unix()
	nonce := "fm-nonce-1"
	writeEnv(t, conn2, protocol.TypeHello, protocol.HelloPayload{
		NodeID: rap.NodeID, TS: now, Nonce: nonce,
		Sig: protocol.HelloSig(rap.NodeSecret, rap.NodeID, now, nonce),
	})
	if he := readEnv(t, conn2); he.Type != protocol.TypeHelloAck {
		t.Fatalf("期望 hello_ack,收到 %s", he.Type)
	}

	// 浏览器侧订阅 events(file.op 转推目标)
	evCh := srv.hub.subscribe()
	defer srv.hub.unsubscribe(evCh)

	// 模拟等待方挂 pending(MCP fileBridge / 浏览器 pending 同语义)
	ch := make(chan any, 1)
	srv.fileBridge.mu.Lock()
	srv.fileBridge.pending["fo_test1"] = ch
	srv.fileBridge.mu.Unlock()

	// Agent 回 file.op.ack(list 结果)
	writeEnv(t, conn2, protocol.TypeFileOpAck, protocol.FileOpAckPayload{
		RequestID: "fo_test1", OK: true,
		Entries: []protocol.FileEntry{{Name: "etc", IsDir: true}},
	})

	// 1) fileBridge 被唤醒,payload 含条目
	select {
	case v := <-ch:
		b, _ := json.Marshal(v)
		if !strings.Contains(string(b), `"dir":true`) {
			t.Fatalf("ack payload 应含条目: %s", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fileBridge 未被唤醒(gateway 漏接 file.op.ack)")
	}

	// 2) events 收到 topic=file.op 转推(队列里可能先有 node.status 等,循环过滤)
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-evCh:
			if ev.Topic != "file.op" {
				continue
			}
			if ev.NodeID != rap.NodeID {
				t.Fatalf("期望 node=%s,收到 node=%s", rap.NodeID, ev.NodeID)
			}
			return
		case <-deadline:
			t.Fatal("events 未收到 file.op 转推")
		}
	}
}

// TestGatewayFileReadAckForwarding file.read.ack 同样必须被分发(读文件路径,
// MCP file read 与浏览器查看器共用 fileBridge 等待)。
func TestGatewayFileReadAckForwarding(t *testing.T) {
	srv, _ := newTestServer(t)

	ch := make(chan any, 1)
	srv.fileBridge.mu.Lock()
	srv.fileBridge.pending["fb_read1"] = ch
	srv.fileBridge.mu.Unlock()

	g := &gateway{srv: srv}
	g.onFileAck("n_test", &protocol.Envelope{
		ID: "m1", Type: protocol.TypeFileReadAck, TS: time.Now().Unix(),
		Payload: protocol.FileReadAckPayload{RequestID: "fb_read1", Content: "hello-fm"},
	})

	select {
	case v := <-ch:
		b, _ := json.Marshal(v)
		if !strings.Contains(string(b), "hello-fm") {
			t.Fatalf("read ack payload 应含内容: %s", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("file.read.ack 未唤醒 fileBridge")
	}
}
