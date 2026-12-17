//go:build windows

package executor

import (
	"context"
	"encoding/json"
)

// Windows 无 tracepath/traceroute 语义工具(tracert 输出不可靠解析),
// 线路探测明确不支持,回执失败提示。
func (e *E) routeProbe(ctx context.Context, payload json.RawMessage, timeoutS int) Result {
	return fail(payload, "Windows 节点暂不支持线路探测(需 Linux tracepath)")
}
