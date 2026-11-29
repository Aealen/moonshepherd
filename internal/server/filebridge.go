// fileBridge:MCP/内部调用方的 file.read / file.op 同步等待桥
// (复用 gateway 的 ack → events 转推路径,在此处多播一份给 pending)。
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/aealen/moonshepherd/internal/protocol"
)

// fileBridgeT struct:send 依赖注入(newFileBridge 后由 Server 设置)。
type fileBridgeT struct {
	send    func(nodeID string, env *protocol.Envelope) bool
	mu      sync.Mutex
	pending map[string]chan any
	cache   map[string]any // 早到回执:deliver 时 wait 尚未注册(send→wait 间窗口),缓存待认领
}

func newFileBridge() *fileBridgeT {
	return &fileBridgeT{pending: map[string]chan any{}, cache: map[string]any{}}
}

func (f *fileBridgeT) newRID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "fb_" + hex.EncodeToString(b)
}

func (f *fileBridgeT) sendRead(nodeID, path string) (string, error) {
	rid := f.newRID()
	if !f.send(nodeID, &protocol.Envelope{ID: newMsgID(), Type: protocol.TypeFileRead, TS: time.Now().Unix(),
		Payload: protocol.FileReadPayload{RequestID: rid, Path: path}}) {
		return "", fmt.Errorf("节点不在线")
	}
	return rid, nil
}

func (f *fileBridgeT) sendOp(nodeID string, p protocol.FileOpPayload) (string, error) {
	rid := f.newRID()
	p.RequestID = rid
	if !f.send(nodeID, &protocol.Envelope{ID: newMsgID(), Type: protocol.TypeFileOp, TS: time.Now().Unix(), Payload: p}) {
		return "", fmt.Errorf("节点不在线")
	}
	return rid, nil
}

// wait 阻塞等 ack(resolve 由 deliver 驱动);nil = 超时。
func (f *fileBridgeT) wait(ctx context.Context, rid string, timeout time.Duration) any {
	f.mu.Lock()
	if v, ok := f.cache[rid]; ok { // 回执早于 wait 注册到达,直接认领
		delete(f.cache, rid)
		f.mu.Unlock()
		return v
	}
	ch := make(chan any, 1)
	f.pending[rid] = ch
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.pending, rid)
		f.mu.Unlock()
	}()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case v := <-ch:
		return v
	case <-t.C:
		return nil
	case <-ctx.Done():
		return nil
	}
}

// deliver gateway ack 转推时匹配等待方;无人等待(早到)则入缓存池供稍后 wait 认领。
func (f *fileBridgeT) deliver(rid string, payload any) {
	f.mu.Lock()
	ch := f.pending[rid]
	if ch != nil {
		delete(f.pending, rid)
		f.mu.Unlock()
		ch <- payload
		return
	}
	f.cache[rid] = payload
	if len(f.cache) > 64 {
		for k := range f.cache { // 清一条即可(map 遍历序随机,淘汰语义足够)
			delete(f.cache, k)
			break
		}
	}
	f.mu.Unlock()
}
