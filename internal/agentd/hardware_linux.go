//go:build linux

package agentd

// 硬件/虚拟化信息采集(节点详情"硬件信息"展示)。
// 任何一项失败即留空/零,面板按未知处理;均为只读文件探测,无外部命令依赖。

import (
	"os"
	"runtime"
	"strings"
	"syscall"
)

func hwProbe() (cpuModel string, cores int, virt string) {
	cpuModel, cores = parseCPUInfo()
	virt = detectVirt()
	if cores <= 0 {
		cores = runtime.NumCPU() // cpuinfo 缺 core id(部分虚拟机)时兜底逻辑核
	}
	return
}

func kernelRelease() string {
	var uts syscall.Utsname
	if err := syscall.Uname(&uts); err != nil {
		return ""
	}
	// Release 元素类型随 Go 版本/平台在 int8/uint8 间变化,统一 byte 转换
	b := make([]byte, 0, len(uts.Release))
	for _, c := range uts.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}

// parseCPUInfo 型号与物理核心:/proc/cpuinfo 按处理器块解析。
// 物理核 = unique(physical id, core id) 组合;老格式无 physical id 时取 unique core id;全无 → 0。
func parseCPUInfo() (string, int) {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "", 0
	}
	model := ""
	combos := map[string]bool{}
	coreOnly := map[string]bool{}
	hasPkg := false
	for _, block := range strings.Split(string(b), "\n\n") {
		var pkg, core string
		for _, line := range strings.Split(block, "\n") {
			idx := strings.IndexByte(line, ':')
			if idx < 0 {
				continue
			}
			k := strings.TrimSpace(line[:idx])
			v := strings.TrimSpace(line[idx+1:])
			switch k {
			case "model name":
				if model == "" {
					model = v
				}
			case "physical id":
				pkg, hasPkg = v, true
			case "core id":
				core = v
			}
		}
		if pkg != "" && core != "" {
			combos[pkg+":"+core] = true
		} else if core != "" {
			coreOnly[core] = true
		}
	}
	if hasPkg && len(combos) > 0 {
		return model, len(combos)
	}
	if len(coreOnly) > 0 {
		return model, len(coreOnly)
	}
	return model, 0
}

// detectVirt 虚拟化类型:docker/lxc 标记 → DMI product_name 匹配 → CPU hypervisor flag 兜底。
func detectVirt() string {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "docker"
	}
	if b, err := os.ReadFile("/proc/1/cgroup"); err == nil && strings.Contains(string(b), "lxc") {
		return "lxc"
	}
	if b, err := os.ReadFile("/sys/class/dmi/id/product_name"); err == nil {
		name := strings.TrimSpace(string(b))
		up := strings.ToLower(name)
		switch {
		case strings.Contains(up, "kvm"), strings.Contains(up, "qemu"),
			strings.Contains(up, "alibaba cloud"), strings.Contains(up, "tencent"):
			return "kvm"
		case strings.Contains(up, "vmware"):
			return "vmware"
		case strings.Contains(up, "virtualbox"):
			return "virtualbox"
		case strings.Contains(up, "virtual machine"), strings.Contains(up, "hyper-v"), strings.Contains(up, "microsoft"):
			return "hyper-v"
		case strings.Contains(up, "xen"):
			return "xen"
		case strings.Contains(up, "bhyve"):
			return "bhyve"
		case name != "":
			return "物理机" // DMI 存在且非已知虚拟平台 → 裸金属
		}
	}
	// DMI 不可读(部分容器/云镜像):cpuinfo 的 hypervisor flag 兜底
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil && strings.Contains(string(b), "hypervisor") {
		return "kvm"
	}
	return ""
}
