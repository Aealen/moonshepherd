//go:build linux || darwin || freebsd

package agentd

import (
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"github.com/aealen/moonshepherd/internal/protocol"
)

// 自定义指标采集:按面板下发的定义随心跳执行命令,stdout 首个数值即指标值。
// 单条命令 5s 超时;失败/无数值时省略该条(面板按缺样本处理),不阻塞心跳。

var customMetricTimeout = 5 * time.Second

// numericRe 从 stdout 提取首个数值(支持小数/负数/科学计数)。
var numericRe = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?`)

// collectCustomMetrics 执行全部已下发定义并解析数值。
func (a *Agent) collectCustomMetrics() []protocol.CustomMetricValue {
	a.customMu.Lock()
	defs := a.customDefs
	a.customMu.Unlock()
	if len(defs) == 0 {
		return nil
	}
	out := make([]protocol.CustomMetricValue, 0, len(defs))
	for _, d := range defs {
		if v, ok := runMetricCommand(d.Command); ok {
			out = append(out, protocol.CustomMetricValue{Key: d.Key, Value: v})
		}
	}
	return out
}

// runMetricCommand sh -c 执行并解析 stdout 首个数值。
func runMetricCommand(command string) (float64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), customMetricTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/sh", "-c", command).Output()
	if err != nil || ctx.Err() == context.DeadlineExceeded {
		return 0, false
	}
	m := numericRe.FindSubmatch(out)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(string(m[0]), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
