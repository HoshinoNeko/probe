package alert

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/hoshinoneko/probe/internal/model"
	"github.com/hoshinoneko/probe/internal/server/notify"
	"github.com/hoshinoneko/probe/internal/server/state"
	"github.com/hoshinoneko/probe/internal/server/store/pg"
)

type trackerKey struct {
	nodeID int64
	ruleID int64
}

type ruleTracker struct {
	failCount   int
	okCount     int
	firing      bool
	startedAt   time.Time
	lastAlertAt time.Time
}

type Engine struct {
	pg         *pg.Store
	state      *state.Manager
	dispatcher *notify.Dispatcher

	mu       sync.Mutex
	trackers map[trackerKey]*ruleTracker
}

func NewEngine(pgStore *pg.Store, stateMgr *state.Manager, dispatcher *notify.Dispatcher) *Engine {
	return &Engine{
		pg:         pgStore,
		state:      stateMgr,
		dispatcher: dispatcher,
		trackers:   make(map[trackerKey]*ruleTracker),
	}
}

func (e *Engine) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.Evaluate(ctx)
			}
		}
	}()
}

func (e *Engine) Evaluate(ctx context.Context) {
	if e.pg == nil {
		return
	}
	rules, err := e.pg.ListAlertRules(ctx)
	if err != nil {
		slog.Warn("alert list rules failed", "err", err)
		return
	}
	channels, err := e.pg.ListNotifyChannels(ctx)
	if err != nil {
		slog.Warn("alert list channels failed", "err", err)
	}
	if settings, sErr := e.pg.GetSystemSettings(ctx); sErr == nil && !settings.EmailEnabled {
		filtered := make([]model.NotifyChannel, 0, len(channels))
		for _, ch := range channels {
			if strings.EqualFold(ch.Type, "email") {
				continue
			}
			filtered = append(filtered, ch)
		}
		channels = filtered
	}
	nodes := e.state.GetEvalStates()
	now := time.Now()

	var triggered, renotified, resolved []notify.Message
	for _, ns := range nodes {
		for _, rule := range rules {
			if !rule.Enabled {
				continue
			}
			violated, msg, detail := checkRule(ns, rule)
			action, m := e.applyHysteresis(ctx, ns.Node, rule, violated, msg, detail, now)
			switch action {
			case "trigger":
				triggered = append(triggered, m)
			case "renotify":
				renotified = append(renotified, m)
			case "resolve":
				resolved = append(resolved, m)
			}
		}
	}

	// Send per-category batches (1 item -> single card + quote reply; >=2 items -> compact blockquote digest)
	if len(triggered) > 0 {
		e.dispatcher.SendBatch(ctx, channels, triggered)
	}
	if len(renotified) > 0 {
		e.dispatcher.SendBatch(ctx, channels, renotified)
	}
	if len(resolved) > 0 {
		e.dispatcher.SendBatch(ctx, channels, resolved)
	}
}

// checkRule returns (violated, fullDBMessage, conciseDetailForCard).
func checkRule(ns state.NodeEvalState, rule model.AlertRule) (bool, string, string) {
	switch rule.Type {
	case "offline":
		if ns.Status == model.StatusOffline && !ns.LastSeen.IsZero() {
			last := ns.LastSeen.Format("15:04:05")
			return true,
				fmt.Sprintf("节点 %s 已离线（最后上报 %s）", ns.Node.Name, last),
				fmt.Sprintf("最后上报 %s", last)
		}
	case "anomaly":
		if ns.Status == model.StatusAnomaly {
			detail := strings.Join(ns.AnomalyReasons, "；")
			if detail == "" {
				detail = "节点状态异常"
			}
			return true, fmt.Sprintf("节点 %s 异常：%s", ns.Node.Name, detail), detail
		}
	case "cpu":
		if ns.Status != model.StatusOffline && ns.CPU >= rule.Threshold {
			return true,
				fmt.Sprintf("节点 %s CPU 使用率 %.1f%% >= %.0f%%", ns.Node.Name, ns.CPU, rule.Threshold),
				fmt.Sprintf("CPU %.1f%% ≥ %.0f%%", ns.CPU, rule.Threshold)
		}
	case "mem":
		if ns.Status != model.StatusOffline && ns.MemPct >= rule.Threshold {
			return true,
				fmt.Sprintf("节点 %s 内存使用率 %.1f%% >= %.0f%%", ns.Node.Name, ns.MemPct, rule.Threshold),
				fmt.Sprintf("内存 %.1f%% ≥ %.0f%%", ns.MemPct, rule.Threshold)
		}
	case "disk":
		if ns.Status != model.StatusOffline && ns.DiskPct >= rule.Threshold {
			return true,
				fmt.Sprintf("节点 %s 磁盘使用率 %.1f%% >= %.0f%%", ns.Node.Name, ns.DiskPct, rule.Threshold),
				fmt.Sprintf("磁盘 %.1f%% ≥ %.0f%%", ns.DiskPct, rule.Threshold)
		}
	case "traffic":
		if ns.TrafficLimited && ns.TrafficPct >= rule.Threshold {
			return true,
				fmt.Sprintf("节点 %s 本周期流量已用 %.1f%% >= %.0f%%", ns.Node.Name, ns.TrafficPct, rule.Threshold),
				fmt.Sprintf("本周期已用 %.1f%% ≥ %.0f%%", ns.TrafficPct, rule.Threshold)
		}
	case "expire":
		if ns.ExpireDays != nil && float64(*ns.ExpireDays) <= rule.Threshold {
			if *ns.ExpireDays <= 0 {
				return true,
					fmt.Sprintf("节点 %s 已到期，请及时续费", ns.Node.Name),
					"已到期，请及时续费"
			}
			return true,
				fmt.Sprintf("节点 %s 将在 %d 天后到期", ns.Node.Name, *ns.ExpireDays),
				fmt.Sprintf("将于 %d 天后到期", *ns.ExpireDays)
		}
	}
	return false, "", ""
}

func nodePrimaryIP(n model.Node) string {
	if strings.TrimSpace(n.IPv4) != "" {
		return n.IPv4
	}
	return strings.TrimSpace(n.IPv6)
}

func (e *Engine) applyHysteresis(
	ctx context.Context,
	node model.Node,
	rule model.AlertRule,
	violated bool,
	msg string,
	detail string,
	now time.Time,
) (string, notify.Message) {
	key := trackerKey{nodeID: node.ID, ruleID: rule.ID}
	e.mu.Lock()
	tr := e.trackers[key]
	if tr == nil {
		tr = &ruleTracker{}
		e.trackers[key] = tr
	}

	durN := max(1, rule.DurationCount)
	recM := max(1, rule.RecoverCount)
	silence := time.Duration(max(60, rule.SilenceSec)) * time.Second

	var action string
	var startedAt time.Time
	if violated {
		tr.failCount++
		tr.okCount = 0
		if !tr.firing && tr.failCount >= durN {
			tr.firing = true
			tr.startedAt = now
			tr.lastAlertAt = now
			startedAt = now
			action = "trigger"
		} else if tr.firing && now.Sub(tr.lastAlertAt) >= silence {
			tr.lastAlertAt = now
			startedAt = tr.startedAt
			action = "renotify"
		}
	} else {
		tr.failCount = 0
		if tr.firing {
			tr.okCount++
			if tr.okCount >= recM {
				tr.firing = false
				tr.okCount = 0
				startedAt = tr.startedAt
				tr.startedAt = time.Time{}
				action = "resolve"
			}
		}
	}
	e.mu.Unlock()

	var durationSec int64
	if !startedAt.IsZero() && now.After(startedAt) {
		durationSec = int64(now.Sub(startedAt).Seconds())
	}
	ip := nodePrimaryIP(node)

	switch action {
	case "trigger":
		ev := &model.AlertEvent{
			NodeID:    node.ID,
			Type:      rule.Type,
			Level:     rule.Level,
			Message:   msg,
			StartedAt: now,
		}
		_ = e.pg.CreateAlertEvent(ctx, ev)
		return action, notify.Message{
			Event:       "alert_triggered",
			NodeID:      node.ID,
			NodeName:    node.Name,
			CountryCode: node.CountryCode,
			NodeIP:      ip,
			Type:        rule.Type,
			RuleName:    rule.Name,
			Level:       rule.Level,
			Title:       fmt.Sprintf("[%s] %s", rule.Name, node.Name),
			Body:        msg,
			Detail:      detail,
			StartedAt:   startedAt,
			Timestamp:   now,
		}
	case "renotify":
		return action, notify.Message{
			Event:       "alert_triggered",
			NodeID:      node.ID,
			NodeName:    node.Name,
			CountryCode: node.CountryCode,
			NodeIP:      ip,
			Type:        rule.Type,
			RuleName:    rule.Name,
			Level:       rule.Level,
			Title:       fmt.Sprintf("[持续告警] %s - %s", rule.Name, node.Name),
			Body:        msg,
			Detail:      detail,
			Renotify:    true,
			StartedAt:   startedAt,
			DurationSec: durationSec,
			Timestamp:   now,
		}
	case "resolve":
		_ = e.pg.ResolveAlertEvents(ctx, node.ID, rule.Type, now)
		return action, notify.Message{
			Event:       "alert_resolved",
			NodeID:      node.ID,
			NodeName:    node.Name,
			CountryCode: node.CountryCode,
			NodeIP:      ip,
			Type:        rule.Type,
			RuleName:    rule.Name,
			Level:       "info",
			Title:       fmt.Sprintf("[已恢复] %s - %s", rule.Name, node.Name),
			Body:        fmt.Sprintf("节点 %s 告警（%s）已恢复正常", node.Name, rule.Name),
			Detail:      "已恢复正常",
			StartedAt:   startedAt,
			DurationSec: durationSec,
			Timestamp:   now,
		}
	}
	return "", notify.Message{}
}
