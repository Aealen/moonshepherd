package agentd

// 网卡与地址采集(net 标准库跨平台):仅 UP 且非回环接口,地址 CIDR 形式。

import (
	"net"

	"github.com/aealen/moonshepherd/internal/protocol"
)

// collectNetIfaces 列出活跃网卡;失败返回 nil(面板按未知处理)。
func collectNetIfaces() []protocol.NetIface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]protocol.NetIface, 0, len(ifaces))
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		var list []string
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				list = append(list, ipn.String())
			}
		}
		if len(list) == 0 {
			continue
		}
		out = append(out, protocol.NetIface{Name: ifc.Name, MAC: ifc.HardwareAddr.String(), Addrs: list})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
