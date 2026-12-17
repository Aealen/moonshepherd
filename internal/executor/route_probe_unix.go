//go:build unix

package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/aealen/moonshepherd/internal/protocol"
)

// route.probe 线路探测:对基准目标逐个执行路由追踪(tracepath 优先,traceroute 兜底),
// stdout 原文按目标分段回传,跳点 IP 解析与 ASN 判定在面板侧完成。
func (e *E) routeProbe(ctx context.Context, payload json.RawMessage, timeoutS int) Result {
	var p protocol.RouteProbePayload
	if err := json.Unmarshal(payload, &p); err != nil || len(p.Targets) == 0 {
		return fail(payload, "route.probe payload 非法:缺少 targets")
	}
	if timeoutS <= 0 {
		timeoutS = 120
	}
	tool := pickTraceTool()
	if len(tool) == 0 {
		return fail(payload, "节点缺少 tracepath/traceroute(iproute2/iputils),无法探测线路")
	}
	// 每目标平分超时,下限 20s
	perS := timeoutS / len(p.Targets)
	if perS < 20 {
		perS = 20
	}
	var sb strings.Builder
	for i, target := range p.Targets {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(fmt.Sprintf("=== %s ===\n", target))
		cctx, cancel := context.WithTimeout(ctx, time.Duration(perS)*time.Second)
		cmd := exec.CommandContext(cctx, tool[0], append(tool[1:], target)...)
		out, err := cmd.Output()
		cancel()
		if len(out) > 0 {
			sb.Write(out)
			if !strings.HasSuffix(string(out), "\n") {
				sb.WriteString("\n")
			}
		}
		if err != nil && len(out) == 0 {
			sb.WriteString(fmt.Sprintf("(探测失败: %v)\n", err))
		}
	}
	return Result{Reply: protocol.CommandResultPayload{
		Status: protocol.ResultSuccess, Stdout: sb.String()}}
}

// pickTraceTool 找可用的路由追踪工具:tracepath(iproute2,免 root)→ traceroute。
func pickTraceTool() []string {
	for _, c := range [][]string{{"tracepath", "-n"}, {"traceroute", "-n"}} {
		if _, err := exec.LookPath(c[0]); err == nil {
			return c
		}
	}
	return nil
}
