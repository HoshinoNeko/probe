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
	nodes := e.state.GetEvalStates()
	now := time.Now()

	for _, ns := range nodes {
		for _, rule := range rules {
			if !rule.Enabled {
				continue
			}
			violated, msg := checkRule(ns, rule)
			e.applyHysteresis(ctx, ns.Node, rule, violated, msg, channels, now)
		}
	}
}

func checkRule(ns state.NodeEvalState, rule model.AlertRule) (bool, string) {
	switch rule.Type {
	case "offline":
		if ns.Status == model.StatusOffline && !ns.LastSeen.IsZero() {
			return true, fmt.Sprintf("节点 %s 已离线（最后上报 %s）", ns.Node.Name, ns.LastSeen.Format("15:04:05"))
		}
	case "anomaly":
		if ns.Status == model.StatusAnomaly {
			detail := strings.Join(ns.AnomalyReasons, "；")
			if detail == "" {
				detail = "节点状态异常"
			}
			return true, fmt.Sprintf("节点 %s 异常：%s", ns.Node.Name, detail)
		}
	case "cpu":
		if ns.Status != model.StatusOffline && ns.CPU >= rule.Threshold {
			return true, fmt.Sprintf("节点 %s CPU 使用率 %.1f%% >= %.0f%%", ns.Node.Name, ns.CPU, rule.Threshold)
		}
	case "mem":
		if ns.Status != model.StatusOffline && ns.MemPct >= rule.Threshold {
			return true, fmt.Sprintf("节点 %s 内存使用率 %.1f%% >= %.0f%%", ns.Node.Name, ns.MemPct, rule.Threshold)
		}
	case "disk":
		if ns.Status != model.StatusOffline && ns.DiskPct >= rule.Threshold {
			return true, fmt.Sprintf("节点 %s 磁盘使用率 %.1f%% >= %.0f%%", ns.Node.Name, ns.DiskPct, rule.Threshold)
		}
	case "traffic":
		if ns.TrafficLimited && ns.TrafficPct >= rule.Threshold {
			return true, fmt.Sprintf("节点 %s 本周期流量已用 %.1f%% >= %.0f%%", ns.Node.Name, ns.TrafficPct, rule.Threshold)
		}
	case "expire":
		if ns.ExpireDays != nil && float64(*ns.ExpireDays) <= rule.Threshold {
			if *ns.ExpireDays <= 0 {
				return true, fmt.Sprintf("节点 %s 已到期，请及时续费", ns.Node.Name)
			}
			return true, fmt.Sprintf("节点 %s 将在 %d 天后到期", ns.Node.Name, *ns.ExpireDays)
		}
	}
	return false, ""
}

func (e *Engine) applyHysteresis(
	ctx context.Context,
	node model.Node,
	rule model.AlertRule,
	violated bool,
	msg string,
	channels []model.NotifyChannel,
	now time.Time,
) {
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
	if violated {
		tr.failCount++
		tr.okCount = 0
		if !tr.firing && tr.failCount >= durN {
			tr.firing = true
			tr.lastAlertAt = now
			action = "trigger"
		} else if tr.firing && now.Sub(tr.lastAlertAt) >= silence {
			tr.lastAlertAt = now
			action = "renotify"
		}
	} else {
		tr.failCount = 0
		if tr.firing {
			tr.okCount++
			if tr.okCount >= recM {
				tr.firing = false
				tr.okCount = 0
				action = "resolve"
			}
		}
	}
	e.mu.Unlock()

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
		e.dispatcher.SendAll(ctx, channels, notify.Message{
			Event:     "alert_triggered",
			NodeID:    node.ID,
			NodeName:  node.Name,
			Type:      rule.Type,
			Level:     rule.Level,
			Title:     fmt.Sprintf("[%s] %s", rule.Name, node.Name),
			Body:      msg,
			Timestamp: now,
		})
	case "renotify":
		e.dispatcher.SendAll(ctx, channels, notify.Message{
			Event:     "alert_triggered",
			NodeID:    node.ID,
			NodeName:  node.Name,
			Type:      rule.Type,
			Level:     rule.Level,
			Title:     fmt.Sprintf("[持续告警] %s - %s", rule.Name, node.Name),
			Body:      msg,
			Timestamp: now,
		})
	case "resolve":
		_ = e.pg.ResolveAlertEvents(ctx, node.ID, rule.Type, now)
		e.dispatcher.SendAll(ctx, channels, notify.Message{
			Event:     "alert_resolved",
			NodeID:    node.ID,
			NodeName:  node.Name,
			Type:      rule.Type,
			Level:     "info",
			Title:     fmt.Sprintf("[已恢复] %s - %s", rule.Name, node.Name),
			Body:      fmt.Sprintf("节点 %s 告警（%s）已恢复正常", node.Name, rule.Name),
			Timestamp: now,
		})
	}
}
