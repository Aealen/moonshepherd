//go:build !linux

package agentd

import "runtime"

// 非 Linux 平台硬件信息兜底:仅物理核用逻辑核数填充,型号/虚拟化/内核留空。
func hwProbe() (cpuModel string, cores int, virt string) {
	return "", runtime.NumCPU(), ""
}

func kernelRelease() string {
	return ""
}
