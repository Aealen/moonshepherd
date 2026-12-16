package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// 线路探测结果存取 + IP→ASN 缓存。

type RouteHop struct {
	IP    string `json:"ip"`               // 空串 = 该跳无响应(*)
	ASN   int64  `json:"asn"`              // 0 = 未判定
	Org   string `json:"org,omitempty"`    // ASN 归属组织(cymru 或规则表标注)
	Line  string `json:"line,omitempty"`   // 线路标签(如 CN2/9929/NTT),规则表命中时填
	IsDNS bool   `json:"is_dns,omitempty"` // 目标跳(终点)
}

type RouteTargetResult struct {
	Target string     `json:"target"` // "IP 描述"(如 "202.96.209.5 电信")
	Hops   []RouteHop `json:"hops"`
	Line   string     `json:"line,omitempty"` // 该目标路径的判定结论(如 "CN2")
}

type RouteProbeResult struct {
	NodeID   string              `json:"node_id"`
	Lines    []string            `json:"lines"` // 全部目标的判定结论去重(前端徽章)
	Targets  []RouteTargetResult `json:"targets"`
	Raw      string              `json:"raw,omitempty"` // tracepath 原文(排障用)
	ProbedAt int64               `json:"probed_at"`
}

// linesFromTargets 各目标判定结论去重(保持顺序)。
func linesFromTargets(targets []RouteTargetResult) []string {
	seen := map[string]bool{}
	var lines []string
	for _, t := range targets {
		if t.Line != "" && !seen[t.Line] {
			seen[t.Line] = true
			lines = append(lines, t.Line)
		}
	}
	return lines
}

// PutRouteProbeResult 覆盖保存探测结果(一次探测含全部目标)。
func (s *Store) PutRouteProbeResult(ctx context.Context, r RouteProbeResult) error {
	hops, err := json.Marshal(r.Targets)
	if err != nil {
		return err
	}
	lines, _ := json.Marshal(linesFromTargets(r.Targets))
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO node_routes (node_id, lines, hops, raw, probed_at) VALUES (?,?,?,?,?)
		ON CONFLICT (node_id) DO UPDATE SET lines=excluded.lines, hops=excluded.hops,
		  raw=excluded.raw, probed_at=excluded.probed_at`,
		r.NodeID, string(lines), string(hops), r.Raw, r.ProbedAt)
	return err
}

// GetRouteProbeResult 最近一次探测结果;从未探测返回 nil,nil。
func (s *Store) GetRouteProbeResult(ctx context.Context, nodeID string) (*RouteProbeResult, error) {
	var lines, hops, raw string
	var probedAt int64
	err := s.DB.QueryRowContext(ctx,
		`SELECT lines, hops, raw, probed_at FROM node_routes WHERE node_id = ?`, nodeID).
		Scan(&lines, &hops, &raw, &probedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &RouteProbeResult{NodeID: nodeID, Raw: raw, ProbedAt: probedAt}
	if err := json.Unmarshal([]byte(hops), &out.Targets); err != nil {
		out.Targets = nil
	}
	_ = json.Unmarshal([]byte(lines), &out.Lines)
	return out, nil
}

// IPASN 单 IP 的归属判定结果。
type IPASN struct {
	ASN    int64
	Org    string
	Source string
}

// GetIPASN 读 IP 的 ASN 缓存;未命中返回 nil,nil。
func (s *Store) GetIPASN(ctx context.Context, ip string) (*IPASN, error) {
	var asn int64
	var org, source string
	err := s.DB.QueryRowContext(ctx,
		`SELECT asn, org, source FROM ip_asn_cache WHERE ip = ?`, ip).Scan(&asn, &org, &source)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &IPASN{ASN: asn, Org: org, Source: source}, nil
}

// PutIPASN 写缓存(同 IP 覆盖;缓存判定规则不变时永久复用)。
func (s *Store) PutIPASN(ctx context.Context, ip string, asn int64, org, source string) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO ip_asn_cache (ip, asn, org, source, queried_at) VALUES (?,?,?,?,?)
		ON CONFLICT (ip) DO UPDATE SET asn=excluded.asn, org=excluded.org,
		  source=excluded.source, queried_at=excluded.queried_at`,
		ip, asn, org, source, now())
	return err
}
