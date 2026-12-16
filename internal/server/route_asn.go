package server

// 线路探测的解析与判定:tracepath 输出 → 跳点 IP → ASN 归属 → 线路标签。
// 判定口径:节点发出的"去程"路径,基于特征骨干的倾向性标注(严格 GIA/GC 区分需回程数据,不做)。

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aealen/moonshepherd/internal/store"
)

// 三网基准目标(固定初版;描述随 target 一起回传展示)。
var routeProbeTargets = []string{
	"202.96.209.5 电信(上海)",
	"202.106.0.20 联通(北京)",
	"221.131.143.69 移动(南京)",
}

// 特征网段直判(无需 DNS):圈内公认骨干段。
var knownCIDRLines = map[string]string{
	"59.43.0.0/16":   "CN2",   // 电信 CN2 骨干 AS4809
	"202.97.0.0/16":  "163",   // 电信 163 骨干(普通线路)
	"219.158.0.0/17": "联通169", // 联通 169 骨干 AS4837
}

// ASN → 线路标签(特征骨干;查不到的 ASN 不打标)。
var knownASNLines = map[int64]string{
	4809:  "CN2",     // 电信 CN2
	4134:  "163",     // 电信 163 骨干
	9929:  "9929",    // 联通精品网
	4837:  "联通169",   // 联通 169
	10099: "CUII",    // 联通 9929 上联(A 联通国际)
	9808:  "移动CMNET", // 移动 CMNET
	56040: "移动CMI",   // 移动 CMI 骨干
	58453: "移动CMI",   // 移动国际 CMI
	2914:  "NTT",     // NTT 骨干
	2497:  "IIJ",
	6453:  "Cogent",
	174:   "Cogent",
	3356:  "Level3",
	1299:  "Arelion", // 原 Telia
	6939:  "HE",
	9009:  "GTT",
	3257:  "GTT",
	693:   "Venusline",
}

// 结论标签优先级(同一路径多特征时取优先级最高者;CN2/GIA 系优先于普通骨干)。
var linePriority = []string{"CN2", "9929", "CUII", "NTT", "移动CMI", "移动CMNET", "163", "联通169"}

// hopIPRe 从 tracepath/traceroute -n 行提取首个 IPv4(无 IP 的行自然跳过)。
var hopIPRe = regexp.MustCompile(`(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})`)

// buildRouteProbeResult 解析 Agent 回传的 tracepath 原文并完成 ASN 判定。
// Agent 输出按 "=== target ===" 行分段,段内是单次 tracepath -n 的输出。
func buildRouteProbeResult(ctx context.Context, s *Server, nodeID, stdout string) (store.RouteProbeResult, error) {
	res := store.RouteProbeResult{NodeID: nodeID, ProbedAt: time.Now().Unix(), Raw: stdout}
	var cur *store.RouteTargetResult
	flush := func() {
		if cur != nil {
			cur.Line = judgeTargetLine(*cur, cur.Target)
			res.Targets = append(res.Targets, *cur)
			cur = nil
		}
	}
	for _, ln := range strings.Split(stdout, "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "===") && strings.HasSuffix(ln, "===") {
			flush()
			target := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(ln, "==="), "==="))
			if target != "" {
				cur = &store.RouteTargetResult{Target: target, Hops: []store.RouteHop{}}
			}
			continue
		}
		if cur == nil || ln == "" || strings.Contains(ln, "探测失败") {
			continue
		}
		m := hopIPRe.FindStringSubmatch(ln)
		ip := ""
		if m != nil {
			ip = m[1]
		}
		isDNS := strings.Contains(ln, "reached") || (ip != "" && strings.HasPrefix(cur.Target, ip))
		hop := store.RouteHop{IP: ip, IsDNS: isDNS}
		if ip != "" {
			hop.ASN, hop.Org, hop.Line = s.lookupIPASN(ctx, ip)
		}
		cur.Hops = append(cur.Hops, hop)
	}
	flush()
	if len(res.Targets) == 0 {
		return res, fmt.Errorf("未解析到任何探测分段")
	}
	res.Lines = dedupeLines(res.Targets)
	return res, nil
}

// lookupIPASN 单 IP 判定:特征网段直判 → 缓存 → cymru DNS → 回写缓存。
func (s *Server) lookupIPASN(ctx context.Context, ip string) (asn int64, org, line string) {
	// 1) 特征网段直判(优先级最高,圈内公认段不依赖外部数据)
	for cidr, l := range knownCIDRLines {
		if _, n, err := net.ParseCIDR(cidr); err == nil && n.Contains(net.ParseIP(ip)) {
			return 0, "", l
		}
	}
	// 2) 本地缓存
	if c, err := s.st.GetIPASN(ctx, ip); err == nil && c != nil {
		if l, ok := knownASNLines[c.ASN]; ok {
			return c.ASN, c.Org, l
		}
		return c.ASN, c.Org, ""
	}
	// 3) cymru DNS 查询(3s 超时;失败不致命,该跳不打标)
	asnNum, org := cymruLookup(ip)
	if asnNum > 0 {
		_ = s.st.PutIPASN(ctx, ip, asnNum, org, "cymru")
	}
	if l, ok := knownASNLines[asnNum]; ok {
		return asnNum, org, l
	}
	return asnNum, org, ""
}

// cymruLookup Team Cymru origin.asn.cymru.com TXT 反查:"AS15169 | US | 8.8.8.0/24 | GOOGLE | ..."。
func cymruLookup(ip string) (int64, string) {
	rip := strings.Join(reverseStringSlice(strings.Split(ip, ".")), ".")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	txts, err := net.DefaultResolver.LookupTXT(ctx, rip+".origin.asn.cymru.com")
	if err != nil || len(txts) == 0 {
		return 0, ""
	}
	fields := strings.Split(txts[0], "|")
	if len(fields) == 0 {
		return 0, ""
	}
	asnStr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(fields[0]), "AS"))
	n, err := strconv.ParseInt(asnStr, 10, 64)
	if err != nil {
		return 0, ""
	}
	org := ""
	if len(fields) >= 4 {
		org = strings.TrimSpace(fields[3])
	}
	return n, org
}

func reverseStringSlice(xs []string) []string {
	for i, j := 0, len(xs)-1; i < j; i, j = i+1, j-1 {
		xs[i], xs[j] = xs[j], xs[i]
	}
	return xs
}

// judgeTargetLine 单目标路径的结论:出现过的特征标签按优先级取最高;
// 无特征标签时回退目标 ISP(电信/联通/移动)+ "普通"。
func judgeTargetLine(tr store.RouteTargetResult, target string) string {
	seen := map[string]bool{}
	for _, h := range tr.Hops {
		if h.Line != "" && !h.IsDNS {
			seen[h.Line] = true
		}
	}
	for _, l := range linePriority {
		if seen[l] {
			return l
		}
	}
	// 目标侧 ISP 兜底(202.96.209.5 电信(上海) → 电信)
	if i := strings.Index(target, " "); i > 0 {
		desc := target[i+1:]
		for _, isp := range []string{"电信", "联通", "移动"} {
			if strings.Contains(desc, isp) {
				return isp + "普通"
			}
		}
	}
	return ""
}

func dedupeLines(targets []store.RouteTargetResult) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range targets {
		if t.Line != "" && !seen[t.Line] {
			seen[t.Line] = true
			out = append(out, t.Line)
		}
	}
	return out
}
