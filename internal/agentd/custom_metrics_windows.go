//go:build windows

package agentd

import (
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"github.com/aealen/moonshepherd/internal/protocol"
)

// Windows 版自定义指标采集:cmd /c 执行,其余语义与 Unix 版一致。

var customMetricTimeout = 5 * time.Second

var numericRe = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?`)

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

func runMetricCommand(command string) (float64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), customMetricTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "cmd", "/c", command).Output()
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
