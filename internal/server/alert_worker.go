package server

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/aealen/moonshepherd/internal/store"
)

const alertCatchupBatch = 500

// runAlertWorker drains durable metric samples and the SMTP outbox. It never runs on
// the Agent websocket read loop, keeping heartbeats responsive even when SMTP is slow.
func (s *Server) runAlertWorker(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	initialized := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.alertWake:
		case <-ticker.C:
		}
		if !initialized {
			if err := s.initializeAlertCursors(ctx); err != nil {
				slog.Error("初始化告警指标游标失败", "err", err)
				continue
			}
			initialized = true
		}
		if err := s.processAlertSamples(ctx); err != nil {
			slog.Error("告警样本处理失败", "err", err)
		}
		s.processAlertOutbox(ctx)
	}
}

// 首次启用/首次运行从最新指标开始，不把历史七天数据误报为新告警。
func (s *Server) initializeAlertCursors(ctx context.Context) error {
	cursors, err := s.st.GetAlertMetricCursors(ctx)
	if err != nil {
		return err
	}
	known := make(map[string]struct{}, len(cursors))
	for _, cursor := range cursors {
		known[cursor.NodeID] = struct{}{}
	}
	latest, err := s.st.LatestMetricTimestampPerNode(ctx)
	if err != nil {
		return err
	}
	for _, item := range latest {
		if _, ok := known[item.NodeID]; ok {
			continue
		}
		// Seed existing node history independently; a node registered later has no
		// cursor until its first heartbeat and will be monitored from that sample.
		if err := s.st.SetAlertMetricCursor(ctx, item.NodeID, item.LastSampleTS); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) processAlertSamples(ctx context.Context) error {
	cfg, err := s.st.GetGlobalAlertSettings(ctx)
	if err != nil {
		return err
	}
	if !cfg.Enabled {
		return nil
	}
	nodes, err := s.st.GetNodesForAlert(ctx)
	if err != nil {
		return err
	}
	cursorRows, err := s.st.GetAlertMetricCursors(ctx)
	if err != nil {
		return err
	}
	cursors := make(map[string]int64, len(cursorRows))
	for _, c := range cursorRows {
		cursors[c.NodeID] = c.LastSampleTS
	}
	for _, node := range nodes {
		batch, err := s.st.ListMetricsSinceForAlert(ctx, node.ID, cursors[node.ID], alertCatchupBatch)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			continue
		}
		overrides, err := s.st.GetNodeAlertOverrides(ctx, node.ID)
		if err != nil {
			return err
		}
		enabled := cfg.Enabled
		if overrides.Enabled != nil {
			enabled = *overrides.Enabled
		}
		cpuThreshold, memThreshold, diskThreshold := cfg.Rules.CPUThresholdPct, cfg.Rules.MemThresholdPct, cfg.Rules.DiskThresholdPct
		if overrides.CPUThresholdPct != nil {
			cpuThreshold = *overrides.CPUThresholdPct
		}
		if overrides.MemThresholdPct != nil {
			memThreshold = *overrides.MemThresholdPct
		}
		if overrides.DiskThresholdPct != nil {
			diskThreshold = *overrides.DiskThresholdPct
		}
		for _, sample := range batch {
			// 同一秒内可能写入多样本(补录/快速重连),用 metric_id 保证逐条推进;
			// 时间戳相同时仍按行序累计连续超阈次数。
			sampleSeq := sample.TS*1_000_000 + sample.MetricID%1_000_000
			if !enabled {
				if _, err := s.st.AdvanceAlertState(ctx, node.ID, "cpu", sampleSeq, 0, 0, 1); err != nil {
					return err
				}
				if _, err := s.st.AdvanceAlertState(ctx, node.ID, "memory", sampleSeq, 0, 0, 1); err != nil {
					return err
				}
				for _, disk := range sample.Disks {
					if _, err := s.st.AdvanceAlertState(ctx, node.ID, "disk:"+normalizeMountPath(disk.Path), sampleSeq, 0, 0, 1); err != nil {
						return err
					}
				}
			} else {
				if sample.CPUValid {
					if _, err := s.st.AdvanceAlertState(ctx, node.ID, "cpu", sampleSeq, sample.CPU, cpuThreshold, cfg.Rules.ConsecutiveSamples); err != nil {
						return err
					}
				}
				if sample.MemValid && sample.MemTotal > 0 {
					pct := float64(sample.MemUsed) * 100 / float64(sample.MemTotal)
					if _, err := s.st.AdvanceAlertState(ctx, node.ID, "memory", sampleSeq, pct, memThreshold, cfg.Rules.ConsecutiveSamples); err != nil {
						return err
					}
				}
				if sample.DiskValid {
					for _, disk := range sample.Disks {
						var used, total float64
						if disk.TotalBytes > 0 {
							used, total = float64(disk.UsedBytes), float64(disk.TotalBytes)
						} else {
							used, total = float64(disk.UsedGB), float64(disk.TotalGB)
						}
						if total <= 0 {
							continue
						}
						pct := used * 100 / total
						key := "disk:" + normalizeMountPath(disk.Path)
						if _, err := s.st.AdvanceAlertState(ctx, node.ID, key, sampleSeq, pct, diskThreshold, cfg.Rules.ConsecutiveSamples); err != nil {
							return err
						}
					}
				}
			}
			cursors[node.ID] = sample.TS
			if err := s.st.SetAlertMetricCursor(ctx, node.ID, sample.TS); err != nil {
				return err
			}
		}
	}
	return nil
}

func normalizeMountPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "/"
	}
	return path
}

func (s *Server) processAlertOutbox(ctx context.Context) {
	cfg, err := s.st.GetGlobalAlertSettings(ctx)
	if err != nil {
		slog.Error("读取 SMTP 设置失败", "err", err)
		return
	}
	if !cfg.Enabled {
		return
	}
	_, mailCfg, err := alertMailConfig(ctx, s)
	if err != nil {
		return
	}
	events, err := s.st.ListPendingAlertEvents(ctx, 20)
	if err != nil {
		slog.Error("读取告警邮件队列失败", "err", err)
		return
	}
	for _, event := range events {
		if event.Kind == store.AlertTransitionRecovered && !cfg.Rules.SendRecovery {
			if err := s.st.MarkAlertEventSent(ctx, event.ID); err != nil {
				slog.Error("跳过恢复告警失败", "id", event.ID, "err", err)
			}
			continue
		}
		body, subject := s.formatAlertEmail(ctx, event)
		ctxSend, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := s.alertMailer.Send(ctxSend, mailCfg, subject, body)
		cancel()
		if err == nil {
			if e := s.st.MarkAlertEventSent(ctx, event.ID); e != nil {
				slog.Error("标记告警邮件已发送失败", "id", event.ID, "err", e)
			}
			continue
		}
		retry := time.Now().Add(store.AlertOutboxRetryDelay(event.Attempts + 1)).Unix()
		if e := s.st.FailAlertEvent(ctx, event.ID, safeMailError(err), retry); e != nil {
			slog.Error("告警邮件失败并更新重试状态失败", "id", event.ID, "err", e)
		}
	}
}

func (s *Server) formatAlertEmail(ctx context.Context, e store.AlertEvent) (string, string) {
	nodeName := e.NodeID
	if n, err := s.st.GetNode(ctx, e.NodeID); err == nil && n.Name != "" {
		nodeName = n.Name
	}
	label := e.Key
	if e.Key == "cpu" {
		label = "CPU"
	} else if e.Key == "memory" {
		label = "内存"
	} else if strings.HasPrefix(e.Key, "disk:") {
		label = "磁盘 " + strings.TrimPrefix(e.Key, "disk:")
	}
	status := "超过阈值"
	if e.Kind == store.AlertTransitionRecovered {
		status = "已恢复"
	}
	subject := fmt.Sprintf("[牧云告警] %s - %s %s", nodeName, label, status)
	body := fmt.Sprintf("节点：%s (%s)\n指标：%s\n状态：%s\n当前值：%.1f%%\n阈值：%.1f%%\n时间：%s\n", nodeName, e.NodeID, label, status, e.ValuePct, e.ThresholdPct, time.Unix(e.CreatedAt, 0).Format(time.RFC3339))
	return body, subject
}
