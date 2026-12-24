package state

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"sync"
	"time"

	probev1 "github.com/hoshinoneko/probe/gen/probe/v1"
	"github.com/hoshinoneko/probe/internal/model"
	"github.com/hoshinoneko/probe/internal/server/billing"
	"github.com/hoshinoneko/probe/internal/server/fx"
	"github.com/hoshinoneko/probe/internal/server/store/pg"
	"github.com/hoshinoneko/probe/internal/server/store/vm"
	"github.com/hoshinoneko/probe/internal/server/traffic"
	"github.com/hoshinoneko/probe/internal/server/visibility"
)

const (
	pingHistorySize = 24
	sparklineSize   = 8
	ringBufferCap   = 300 // 10 minutes at 2s interval
)

type MetricSample struct {
	Timestamp int64
	CPU       float64
	MemUsed   uint64
	MemTotal  uint64
	DiskUsed  uint64
	DiskTotal uint64
	Load1     float64
	Load5     float64
	Load15    float64
	RxBPS     uint64
	TxBPS     uint64
	RxTotal   uint64
	TxTotal   uint64
	UptimeSec uint64
}

type vmAggBucket struct {
	count      int
	cpuSum     float64
	load1Sum   float64
	load5Sum   float64
	load15Sum  float64
	memUsed    uint64
	memTotal   uint64
	diskUsed   uint64
	diskTotal  uint64
	rxBPSSum   uint64
	txBPSSum   uint64
	rxTotal    uint64
	txTotal    uint64
	lastFlush  time.Time
}

type nodeRuntime struct {
	node model.Node

	lastSeen    time.Time
	latest      MetricSample
	hasMetrics  bool
	ring        []MetricSample
	rxSparkline []uint64
	txSparkline []uint64

	// Frozen / anomaly trackers
	lastChangedAt       time.Time
	lastObservedCPU     float64
	lastObservedRxTotal uint64
	lastObservedTxTotal uint64
	invalidDataAt       time.Time
	cpuHighSince        time.Time
	missingPingRounds   int
	lastPingAt          time.Time

	// Traffic period state
	period        model.TrafficPeriod
	hasPeriod     bool
	pendingInDay  uint64
	pendingOutDay uint64
	dirtyTraffic  bool

	// Three-network ping ring buffers (keyed by ISP: CT, CU, CM)
	pings map[string][]model.PingSlot

	// 10s VM aggregation bucket
	agg vmAggBucket

	// Evaluated status
	status         model.NodeStatus
	warning        string
	anomalyReasons []string
}

type Manager struct {
	pg       *pg.Store
	vm       *vm.Client
	fx       *fx.Service
	vis      *visibility.Resolver
	settings model.SystemSettings

	mu    sync.RWMutex
	nodes map[int64]*nodeRuntime
	byUID map[string]int64
}

func NewManager(pgStore *pg.Store, vmClient *vm.Client, fxSvc *fx.Service, vis *visibility.Resolver) *Manager {
	return &Manager{
		pg:       pgStore,
		vm:       vmClient,
		fx:       fxSvc,
		vis:      vis,
		settings: model.DefaultSystemSettings(),
		nodes:    make(map[int64]*nodeRuntime),
		byUID:    make(map[string]int64),
	}
}

func (m *Manager) LoadFromDB(ctx context.Context) error {
	if m.pg == nil {
		return nil
	}
	if st, err := m.pg.GetSystemSettings(ctx); err == nil {
		m.mu.Lock()
		m.settings = st
		m.mu.Unlock()
	}
	if visCfg, err := m.pg.LoadGuestVisibility(ctx); err == nil {
		m.vis.Update(visCfg)
	}
	nodes, err := m.pg.ListNodes(ctx)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, n := range nodes {
		rt := m.nodes[n.ID]
		if rt == nil {
			rt = &nodeRuntime{
				node:   n,
				pings:  initPingMap(),
				status: model.StatusOffline,
			}
			if p, err := m.pg.GetLatestTrafficPeriod(ctx, n.ID); err == nil && p != nil {
				rt.period = *p
				rt.hasPeriod = true
			} else {
				start, end := traffic.ComputePeriodWindow(now, n.ResetDay, n.Timezone)
				rt.period = model.TrafficPeriod{NodeID: n.ID, PeriodStart: start, PeriodEnd: end}
			}
			if n.LastSeenAt != nil {
				rt.lastSeen = *n.LastSeenAt
			}
			m.nodes[n.ID] = rt
		} else {
			rt.node = n
		}
		m.byUID[n.UUID] = n.ID
	}
	return nil
}

func initPingMap() map[string][]model.PingSlot {
	return map[string][]model.PingSlot{
		"CT": make([]model.PingSlot, 0, pingHistorySize),
		"CU": make([]model.PingSlot, 0, pingHistorySize),
		"CM": make([]model.PingSlot, 0, pingHistorySize),
	}
}

func (m *Manager) Settings() model.SystemSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

func (m *Manager) UpdateSettings(st model.SystemSettings) {
	m.mu.Lock()
	m.settings = st
	m.mu.Unlock()
}

func (m *Manager) UpsertNodeMeta(n model.Node) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.nodes[n.ID]
	if rt == nil {
		start, end := traffic.ComputePeriodWindow(time.Now(), n.ResetDay, n.Timezone)
		rt = &nodeRuntime{
			node:   n,
			pings:  initPingMap(),
			status: model.StatusOffline,
			period: model.TrafficPeriod{NodeID: n.ID, PeriodStart: start, PeriodEnd: end},
		}
		m.nodes[n.ID] = rt
	} else {
		rt.node = n
	}
	m.byUID[n.UUID] = n.ID
}

func (m *Manager) RemoveNode(nodeID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt, ok := m.nodes[nodeID]; ok {
		delete(m.byUID, rt.node.UUID)
		delete(m.nodes, nodeID)
	}
}

func (m *Manager) ResetAllTraffic() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, rt := range m.nodes {
		start, end := traffic.ComputePeriodWindow(now, rt.node.ResetDay, rt.node.Timezone)
		rt.period.PeriodStart = start
		rt.period.PeriodEnd = end
		rt.period.BytesIn = 0
		rt.period.BytesOut = 0
		rt.dirtyTraffic = true
	}
}

func (m *Manager) ResetNodeTraffic(nodeID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt, ok := m.nodes[nodeID]; ok {
		rt.period.BytesIn = 0
		rt.period.BytesOut = 0
		rt.dirtyTraffic = true
	}
}

// StartBackgroundJobs runs status evaluation (5s), traffic persistence (60s), and uptime accounting.
func (m *Manager) StartBackgroundJobs(ctx context.Context) {
	go func() {
		evalTicker := time.NewTicker(5 * time.Second)
		persistTicker := time.NewTicker(60 * time.Second)
		defer evalTicker.Stop()
		defer persistTicker.Stop()

		for {
			select {
			case <-ctx.Done():
				m.persistTraffic(context.Background())
				return
			case <-evalTicker.C:
				m.evaluateAll(time.Now())
			case <-persistTicker.C:
				m.persistTraffic(ctx)
			}
		}
	}()
}

// HandleStaticInfo updates hardware/OS/IP metadata reported by an agent.
func (m *Manager) HandleStaticInfo(ctx context.Context, nodeID int64, info *probev1.StaticInfo) {
	m.mu.Lock()
	rt, ok := m.nodes[nodeID]
	if !ok {
		m.mu.Unlock()
		return
	}
	rt.node.OSID = info.OsId
	rt.node.OSName = info.OsName
	rt.node.Kernel = info.Kernel
	rt.node.Arch = info.Arch
	rt.node.Virt = info.Virt
	rt.node.CPUModel = info.CpuModel
	rt.node.Cores = int(info.CpuCores)
	rt.node.MemTotal = info.MemTotal
	rt.node.DiskTotal = info.DiskTotal
	rt.node.HasIPv4 = info.HasIpv4
	rt.node.HasIPv6 = info.HasIpv6
	rt.node.IPv4 = info.Ipv4
	rt.node.IPv6 = info.Ipv6
	rt.lastSeen = time.Now()
	nodeCopy := rt.node
	m.mu.Unlock()

	if m.pg != nil {
		if err := m.pg.UpdateNodeStaticInfo(ctx, &nodeCopy); err != nil {
			slog.Warn("update node static info failed", "node_id", nodeID, "err", err)
		}
	}
}

// HandleMetric ingests a metric report from an agent, updating live state, traffic, and 10s VM buffer.
func (m *Manager) HandleMetric(nodeID int64, rep *probev1.MetricReport) {
	now := time.Now()
	ts := rep.TimestampMs
	if ts <= 0 {
		ts = now.UnixMilli()
	}

	// Sanity validation
	invalid := false
	if rep.CpuUsage < 0 || rep.CpuUsage > 100.5 || math.IsNaN(rep.CpuUsage) ||
		rep.Load1 < 0 || math.IsNaN(rep.Load1) ||
		(rep.MemTotal > 0 && rep.MemUsed > rep.MemTotal*2) ||
		rep.NetRxBps > 100_000_000_000 || rep.NetTxBps > 100_000_000_000 { // > 800 Gbps
		invalid = true
	}

	m.mu.Lock()
	rt, ok := m.nodes[nodeID]
	if !ok {
		m.mu.Unlock()
		return
	}

	if invalid {
		rt.invalidDataAt = now
		m.mu.Unlock()
		return
	}

	sample := MetricSample{
		Timestamp: ts,
		CPU:       clampFloat(rep.CpuUsage, 0, 100),
		MemUsed:   rep.MemUsed,
		MemTotal:  rep.MemTotal,
		DiskUsed:  rep.DiskUsed,
		DiskTotal: rep.DiskTotal,
		Load1:     rep.Load1,
		Load5:     rep.Load5,
		Load15:    rep.Load15,
		RxBPS:     rep.NetRxBps,
		TxBPS:     rep.NetTxBps,
		RxTotal:   rep.NetRxBytesTotal,
		TxTotal:   rep.NetTxBytesTotal,
		UptimeSec: rep.UptimeSec,
	}

	if !rep.IsBackfill {
		rt.lastSeen = now
		if rt.hasMetrics {
			if math.Abs(sample.CPU-rt.lastObservedCPU) > 0.001 ||
				sample.RxTotal != rt.lastObservedRxTotal ||
				sample.TxTotal != rt.lastObservedTxTotal {
				rt.lastChangedAt = now
			}
		} else {
			rt.lastChangedAt = now
		}
		rt.lastObservedCPU = sample.CPU
		rt.lastObservedRxTotal = sample.RxTotal
		rt.lastObservedTxTotal = sample.TxTotal

		prevSampleTS := rt.latest.Timestamp
		rt.latest = sample
		rt.hasMetrics = true
		if sample.MemTotal > 0 {
			rt.node.MemTotal = sample.MemTotal
		}
		if sample.DiskTotal > 0 {
			rt.node.DiskTotal = sample.DiskTotal
		}

		// Ring buffer
		rt.ring = append(rt.ring, sample)
		if len(rt.ring) > ringBufferCap {
			rt.ring = rt.ring[len(rt.ring)-ringBufferCap:]
		}

		// Speed sparklines
		rt.rxSparkline = append(rt.rxSparkline, sample.RxBPS)
		if len(rt.rxSparkline) > sparklineSize {
			rt.rxSparkline = rt.rxSparkline[len(rt.rxSparkline)-sparklineSize:]
		}
		rt.txSparkline = append(rt.txSparkline, sample.TxBPS)
		if len(rt.txSparkline) > sparklineSize {
			rt.txSparkline = rt.txSparkline[len(rt.txSparkline)-sparklineSize:]
		}

		// Traffic period accounting (server-side delta)
		start, end := traffic.ComputePeriodWindow(now, rt.node.ResetDay, rt.node.Timezone)
		if !rt.period.PeriodStart.Equal(start) {
			rt.period.PeriodStart = start
			rt.period.PeriodEnd = end
			rt.period.BytesIn = 0
			rt.period.BytesOut = 0
		}
		dIn := traffic.ComputeDelta(rt.period.LastCounterIn, sample.RxTotal, rt.period.BootID, rep.BootId, rt.hasPeriod, sample.UptimeSec)
		dOut := traffic.ComputeDelta(rt.period.LastCounterOut, sample.TxTotal, rt.period.BootID, rep.BootId, rt.hasPeriod, sample.UptimeSec)
		elapsedSec := uint64(60)
		if prevSampleTS > 0 {
			if dtSec := (now.UnixMilli() - prevSampleTS) / 1000; dtSec > 0 {
				elapsedSec = uint64(dtSec)
			}
		}
		if elapsedSec < 2 {
			elapsedSec = 2
		}
		if elapsedSec > 86400 {
			elapsedSec = 86400
		}
		maxDelta := elapsedSec * traffic.MaxSaneRateBytesPerSec
		if dIn > maxDelta {
			slog.Warn("dropped anomalous inbound traffic delta", "node_id", nodeID, "delta", dIn, "max_delta", maxDelta)
			dIn = 0
		}
		if dOut > maxDelta {
			slog.Warn("dropped anomalous outbound traffic delta", "node_id", nodeID, "delta", dOut, "max_delta", maxDelta)
			dOut = 0
		}
		rt.period.BytesIn += dIn
		rt.period.BytesOut += dOut
		rt.period.LastCounterIn = sample.RxTotal
		rt.period.LastCounterOut = sample.TxTotal
		rt.period.BootID = rep.BootId
		rt.hasPeriod = true
		rt.pendingInDay += dIn
		rt.pendingOutDay += dOut
		if dIn > 0 || dOut > 0 {
			rt.dirtyTraffic = true
		}
	}

	// 10s aggregation into VictoriaMetrics
	rt.agg.count++
	rt.agg.cpuSum += sample.CPU
	rt.agg.load1Sum += sample.Load1
	rt.agg.load5Sum += sample.Load5
	rt.agg.load15Sum += sample.Load15
	rt.agg.memUsed = sample.MemUsed
	rt.agg.memTotal = sample.MemTotal
	rt.agg.diskUsed = sample.DiskUsed
	rt.agg.diskTotal = sample.DiskTotal
	rt.agg.rxBPSSum += sample.RxBPS
	rt.agg.txBPSSum += sample.TxBPS
	rt.agg.rxTotal = sample.RxTotal
	rt.agg.txTotal = sample.TxTotal

	if rt.agg.lastFlush.IsZero() {
		rt.agg.lastFlush = now
	}
	var vmSamples []vm.Sample
	if rep.IsBackfill || now.Sub(rt.agg.lastFlush) >= 10*time.Second {
		c := float64(rt.agg.count)
		lbl := map[string]string{"node": strconv.FormatInt(nodeID, 10)}
		vmSamples = []vm.Sample{
			{Metric: "probe_cpu_usage_percent", Labels: lbl, Value: rt.agg.cpuSum / c, Timestamp: ts},
			{Metric: "probe_load1", Labels: lbl, Value: rt.agg.load1Sum / c, Timestamp: ts},
			{Metric: "probe_load5", Labels: lbl, Value: rt.agg.load5Sum / c, Timestamp: ts},
			{Metric: "probe_load15", Labels: lbl, Value: rt.agg.load15Sum / c, Timestamp: ts},
			{Metric: "probe_mem_used_bytes", Labels: lbl, Value: float64(rt.agg.memUsed), Timestamp: ts},
			{Metric: "probe_mem_total_bytes", Labels: lbl, Value: float64(rt.agg.memTotal), Timestamp: ts},
			{Metric: "probe_disk_used_bytes", Labels: lbl, Value: float64(rt.agg.diskUsed), Timestamp: ts},
			{Metric: "probe_disk_total_bytes", Labels: lbl, Value: float64(rt.agg.diskTotal), Timestamp: ts},
			{Metric: "probe_net_rx_bps", Labels: lbl, Value: float64(rt.agg.rxBPSSum) / c, Timestamp: ts},
			{Metric: "probe_net_tx_bps", Labels: lbl, Value: float64(rt.agg.txBPSSum) / c, Timestamp: ts},
			{Metric: "probe_net_rx_bytes_total", Labels: lbl, Value: float64(rt.agg.rxTotal), Timestamp: ts},
			{Metric: "probe_net_tx_bytes_total", Labels: lbl, Value: float64(rt.agg.txTotal), Timestamp: ts},
			{Metric: "probe_up", Labels: lbl, Value: 1, Timestamp: ts},
		}
		rt.agg = vmAggBucket{lastFlush: now}
	}
	m.mu.Unlock()

	if m.vm != nil && len(vmSamples) > 0 {
		m.vm.Enqueue(vmSamples...)
	}
}

// HandlePingBatch ingests three-network probe results from an agent.
func (m *Manager) HandlePingBatch(ctx context.Context, nodeID int64, batch *probev1.PingBatch) {
	now := time.Now()
	ts := batch.TimestampMs
	if ts <= 0 {
		ts = now.UnixMilli()
	}

	// Group by ISP (if multiple targets configured per ISP, average them)
	type ispAgg struct {
		sumMS   float64
		sumLoss float64
		cnt     int
		okCnt   int
	}
	byISP := map[string]*ispAgg{}
	var vmSamples []vm.Sample
	nodeLbl := strconv.FormatInt(nodeID, 10)

	for _, r := range batch.Results {
		isp := r.Isp
		if isp != "CT" && isp != "CU" && isp != "CM" {
			continue
		}
		a := byISP[isp]
		if a == nil {
			a = &ispAgg{}
			byISP[isp] = a
		}
		a.cnt++
		a.sumLoss += r.LossPct
		if !r.Timeout {
			a.okCnt++
			a.sumMS += r.AvgMs
		}

		lbl := map[string]string{
			"node":   nodeLbl,
			"isp":    isp,
			"target": r.TargetName,
		}
		if !r.Timeout {
			vmSamples = append(vmSamples, vm.Sample{
				Metric: "probe_ping_latency_ms", Labels: lbl, Value: r.AvgMs, Timestamp: ts,
			})
		}
		vmSamples = append(vmSamples, vm.Sample{
			Metric: "probe_ping_loss_percent", Labels: lbl, Value: r.LossPct, Timestamp: ts,
		})
	}

	m.mu.Lock()
	rt, ok := m.nodes[nodeID]
	if ok {
		rt.lastPingAt = now
		allFailed := true
		for _, isp := range []string{"CT", "CU", "CM"} {
			a := byISP[isp]
			var slot model.PingSlot
			if a == nil || a.cnt == 0 {
				slot = model.PingSlot{Timestamp: ts / 1000, Missing: true, Timeout: true}
			} else if a.okCnt == 0 {
				slot = model.PingSlot{Timestamp: ts / 1000, LossPct: 100, Timeout: true}
			} else {
				allFailed = false
				slot = model.PingSlot{
					Timestamp: ts / 1000,
					AvgMS:     math.Round((a.sumMS/float64(a.okCnt))*10) / 10,
					LossPct:   math.Round((a.sumLoss/float64(a.cnt))*10) / 10,
				}
			}
			hist := append(rt.pings[isp], slot)
			if len(hist) > pingHistorySize {
				hist = hist[len(hist)-pingHistorySize:]
			}
			rt.pings[isp] = hist
		}
		if allFailed {
			rt.missingPingRounds++
		} else {
			rt.missingPingRounds = 0
		}
	}
	m.mu.Unlock()

	if m.vm != nil && len(vmSamples) > 0 {
		m.vm.Enqueue(vmSamples...)
	}
	if m.pg != nil {
		date := now.Format("2006-01-02")
		for isp, a := range byISP {
			if a.cnt == 0 {
				continue
			}
			avgMS := 0.0
			if a.okCnt > 0 {
				avgMS = a.sumMS / float64(a.okCnt)
			}
			_ = m.pg.RecordPingDaily(ctx, nodeID, isp, date, avgMS, a.sumLoss/float64(a.cnt))
		}
	}
}

func (m *Manager) evaluateAll(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, rt := range m.nodes {
		if !rt.node.Enabled {
			continue
		}
		var reasons []string
		warning := ""

		// 1. Offline check (> 30s without heartbeat)
		if rt.lastSeen.IsZero() || now.Sub(rt.lastSeen) > 30*time.Second {
			rt.status = model.StatusOffline
			rt.anomalyReasons = []string{"节点离线（超过 30 秒未收到上报）"}
			rt.warning = ""
			continue
		}

		// 2. Anomaly checks (note: three-network ping failures are displayed only in the ping status bar,
		// and intentionally do not mark the node card with a red anomaly border)
		if !rt.lastChangedAt.IsZero() && now.Sub(rt.lastChangedAt) > 5*time.Minute {
			reasons = append(reasons, "监控指标长时间无变化（数据停滞）")
		}
		if !rt.invalidDataAt.IsZero() && now.Sub(rt.invalidDataAt) < 2*time.Minute {
			reasons = append(reasons, "上报数据超出合理范围")
		}
		if rt.hasMetrics && rt.latest.DiskTotal > 0 {
			diskPct := float64(rt.latest.DiskUsed) / float64(rt.latest.DiskTotal) * 100
			if diskPct > 95 {
				reasons = append(reasons, fmt.Sprintf("磁盘占用过高 (%.1f%%)", diskPct))
			}
		}
		if rt.node.ExpireAt != nil && now.After(*rt.node.ExpireAt) {
			reasons = append(reasons, "节点已过期")
		}

		// 3. Warning checks (badge only, does not turn card red)
		if rt.hasMetrics {
			if rt.latest.CPU > 90 {
				if rt.cpuHighSince.IsZero() {
					rt.cpuHighSince = now
				} else if now.Sub(rt.cpuHighSince) >= 5*time.Minute {
					warning = fmt.Sprintf("CPU 持续高负载 (%.1f%%)", rt.latest.CPU)
				}
			} else {
				rt.cpuHighSince = time.Time{}
			}
			if rt.latest.MemTotal > 0 && float64(rt.latest.MemUsed)/float64(rt.latest.MemTotal)*100 > 95 {
				warning = "内存占用超过 95%"
			}
		}
		qSum := traffic.Summarize(rt.node, rt.period, now)
		if !qSum.Unlimited && qSum.UsagePct >= 95 {
			warning = fmt.Sprintf("月流量已用 %.1f%%", qSum.UsagePct)
		}

		if len(reasons) > 0 {
			rt.status = model.StatusAnomaly
			rt.anomalyReasons = reasons
		} else {
			rt.status = model.StatusOnline
			rt.anomalyReasons = nil
		}
		rt.warning = warning
	}
}

func (m *Manager) persistTraffic(ctx context.Context) {
	if m.pg == nil {
		return
	}
	type dirtyItem struct {
		nodeID   int64
		period   model.TrafficPeriod
		inDay    uint64
		outDay   uint64
		isOnline bool
		lastSeen time.Time
	}
	m.mu.Lock()
	var items []dirtyItem
	for _, rt := range m.nodes {
		isOn := rt.status == model.StatusOnline || rt.status == model.StatusAnomaly
		if rt.dirtyTraffic || isOn {
			items = append(items, dirtyItem{
				nodeID:   rt.node.ID,
				period:   rt.period,
				inDay:    rt.pendingInDay,
				outDay:   rt.pendingOutDay,
				isOnline: isOn,
				lastSeen: rt.lastSeen,
			})
			rt.pendingInDay = 0
			rt.pendingOutDay = 0
			rt.dirtyTraffic = false
		}
	}
	m.mu.Unlock()

	date := time.Now().Format("2006-01-02")
	for _, it := range items {
		if err := m.pg.UpsertTrafficPeriod(ctx, it.period); err != nil {
			slog.Warn("persist traffic_period failed", "node_id", it.nodeID, "err", err)
		}
		if it.inDay > 0 || it.outDay > 0 {
			_ = m.pg.AddTrafficDaily(ctx, it.nodeID, date, it.inDay, it.outDay)
		}
		if it.isOnline {
			_ = m.pg.AddUptimeDaily(ctx, it.nodeID, date, 60)
			if !it.lastSeen.IsZero() {
				_ = m.pg.TouchNodeLastSeen(ctx, it.nodeID, it.lastSeen)
			}
		}
	}
}

// NodeRuntimeSnapshot exposes evaluated node data to the alert engine.
type NodeEvalState struct {
	Node           model.Node
	Status         model.NodeStatus
	AnomalyReasons []string
	CPU            float64
	MemPct         float64
	DiskPct        float64
	TrafficPct     float64
	TrafficLimited bool
	ExpireDays     *int
	LastSeen       time.Time
}

func (m *Manager) GetEvalStates() []NodeEvalState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	now := time.Now()
	out := make([]NodeEvalState, 0, len(m.nodes))
	for _, rt := range m.nodes {
		if !rt.node.Enabled {
			continue
		}
		var memPct, diskPct float64
		if rt.latest.MemTotal > 0 {
			memPct = float64(rt.latest.MemUsed) / float64(rt.latest.MemTotal) * 100
		}
		if rt.latest.DiskTotal > 0 {
			diskPct = float64(rt.latest.DiskUsed) / float64(rt.latest.DiskTotal) * 100
		}
		q := traffic.Summarize(rt.node, rt.period, now)
		var expDays *int
		if rt.node.ExpireAt != nil {
			d := int(math.Ceil(rt.node.ExpireAt.Sub(now).Hours() / 24))
			expDays = &d
		}
		out = append(out, NodeEvalState{
			Node:           rt.node,
			Status:         rt.status,
			AnomalyReasons: append([]string(nil), rt.anomalyReasons...),
			CPU:            rt.latest.CPU,
			MemPct:         memPct,
			DiskPct:        diskPct,
			TrafficPct:     q.UsagePct,
			TrafficLimited: !q.Unlimited,
			ExpireDays:     expDays,
			LastSeen:       rt.lastSeen,
		})
	}
	return out
}

// BuildSnapshot constructs a complete (admin) or strictly visibility-pruned (guest) DashboardSnapshot.
func (m *Manager) BuildSnapshot(isAdmin bool, currency string) visibility.DashboardSnapshot {
	m.mu.RLock()
	now := time.Now()
	st := m.settings
	if currency == "" {
		currency = st.DefaultCurrency
	}

	rts := make([]*nodeRuntime, 0, len(m.nodes))
	for _, rt := range m.nodes {
		if rt.node.Enabled {
			rts = append(rts, rt)
		}
	}
	sort.Slice(rts, func(i, j int) bool {
		if rts[i].node.SortOrder != rts[j].node.SortOrder {
			return rts[i].node.SortOrder < rts[j].node.SortOrder
		}
		return rts[i].node.ID < rts[j].node.ID
	})

	snap := visibility.DashboardSnapshot{
		Timestamp: now.UnixMilli(),
		SiteTitle: st.SiteTitle,
		IsAdmin:   isAdmin,
		Nodes:     make([]visibility.NodeCardDTO, 0, len(rts)),
	}

	var visibleModels []model.Node
	var bars []visibility.NodeStatusBarItem
	onlineCount := 0
	var totalTxBPS, totalRxBPS uint64
	var totalBytesOut, totalBytesIn uint64
	var loadRatioSum float64
	loadRatioCnt := 0

	displayIdx := 0
	for _, rt := range rts {
		if !isAdmin && !m.vis.IsNodeVisibleToGuest(rt.node.ID, rt.node.GuestVisible) {
			continue
		}
		displayIdx++
		full := buildFullView(rt, now)
		visibleModels = append(visibleModels, rt.node)

		var card visibility.NodeCardDTO
		if isAdmin {
			card = visibility.AdminNodeCard(full)
		} else {
			mask := m.vis.NodeMask(rt.node.ID)
			card = visibility.PruneNodeCard(full, mask, displayIdx)
		}
		snap.Nodes = append(snap.Nodes, card)

		bars = append(bars, visibility.NodeStatusBarItem{
			ID:     card.ID,
			Name:   card.Name,
			Status: card.Status,
		})
		if rt.status == model.StatusOnline {
			onlineCount++
			totalTxBPS += rt.latest.TxBPS
			totalRxBPS += rt.latest.RxBPS
			if full.LoadRatio >= 0 {
				loadRatioSum += full.LoadRatio
				loadRatioCnt++
			}
		} else if rt.status == model.StatusAnomaly {
			totalTxBPS += rt.latest.TxBPS
			totalRxBPS += rt.latest.RxBPS
		}
		totalBytesIn += rt.period.BytesIn
		totalBytesOut += rt.period.BytesOut
	}
	m.mu.RUnlock()

	// Overview cards (strictly computed over visible nodes only)
	if isAdmin || m.vis.AllowOverview(visibility.FieldOverviewOnline) {
		snap.Overview.Online = &visibility.OverviewOnlineDTO{
			Online: onlineCount,
			Total:  len(visibleModels),
			Bars:   bars,
		}
	}
	if isAdmin || m.vis.AllowOverview(visibility.FieldOverviewBandwidth) {
		avgRatio := 0.0
		if loadRatioCnt > 0 {
			avgRatio = loadRatioSum / float64(loadRatioCnt)
		}
		level := "low"
		if avgRatio >= st.LoadHighThreshold {
			level = "high"
		} else if avgRatio >= st.LoadLowThreshold {
			level = "medium"
		}
		snap.Overview.Bandwidth = &visibility.OverviewBandwidthDTO{
			TotalBPS:  totalTxBPS + totalRxBPS,
			TxBPS:     totalTxBPS,
			RxBPS:     totalRxBPS,
			LoadLevel: level,
		}
	}
	if isAdmin || m.vis.AllowOverview(visibility.FieldOverviewTraffic) {
		snap.Overview.Traffic = &visibility.OverviewTrafficDTO{
			TotalBytes: totalBytesIn + totalBytesOut,
			BytesOut:   totalBytesOut,
			BytesIn:    totalBytesIn,
			CanReset:   isAdmin,
		}
	}
	if isAdmin || m.vis.AllowOverview(visibility.FieldOverviewAssets) {
		var fxSnap fx.Snapshot
		if m.fx != nil {
			fxSnap = m.fx.Snapshot()
		} else {
			fxSnap = fx.Snapshot{Calculating: true}
		}
		assets := billing.Calculate(visibleModels, currency, fxSnap, now)
		snap.Overview.Assets = &visibility.OverviewAssetsDTO{
			Currency:       assets.Currency,
			AnnualTotal:    assets.AnnualTotal,
			MonthlyAvg:     assets.MonthlyAvg,
			RemainingValue: assets.RemainingValue,
			TotalPaid:      assets.TotalPaid,
			PricedCount:    assets.PricedCount,
			Calculating:    assets.Calculating,
			Stale:          assets.Stale,
		}
	}

	return snap
}

func buildFullView(rt *nodeRuntime, now time.Time) visibility.FullNodeView {
	n := rt.node
	memTotal := rt.latest.MemTotal
	if memTotal == 0 {
		memTotal = n.MemTotal
	}
	diskTotal := rt.latest.DiskTotal
	if diskTotal == 0 {
		diskTotal = n.DiskTotal
	}
	var memPct, diskPct float64
	if memTotal > 0 {
		memPct = clampFloat(float64(rt.latest.MemUsed)/float64(memTotal)*100, 0, 100)
	}
	if diskTotal > 0 {
		diskPct = clampFloat(float64(rt.latest.DiskUsed)/float64(diskTotal)*100, 0, 100)
	}
	cores := n.Cores
	if cores <= 0 {
		cores = 1
	}
	loadRatio := rt.latest.Load1 / float64(cores)

	q := traffic.Summarize(n, rt.period, now)

	pings := make([]model.ISPPingState, 0, 3)
	for _, isp := range []string{"CT", "CU", "CM"} {
		hist := append([]model.PingSlot(nil), rt.pings[isp]...)
		ps := model.ISPPingState{ISP: isp, History: hist}
		if len(hist) > 0 {
			last := hist[len(hist)-1]
			ps.Timeout = last.Timeout
			if !last.Missing && !last.Timeout {
				ms := last.AvgMS
				loss := last.LossPct
				ps.LatestMS = &ms
				ps.LatestLoss = &loss
			} else if !last.Missing {
				loss := last.LossPct
				ps.LatestLoss = &loss
			}
		}
		pings = append(pings, ps)
	}

	var expDays *int
	expired := false
	if n.ExpireAt != nil {
		diff := n.ExpireAt.Sub(now)
		if diff < 0 {
			expired = true
			z := 0
			expDays = &z
		} else {
			d := int(math.Ceil(diff.Hours() / 24))
			expDays = &d
		}
	}

	priceLabel := ""
	if n.PriceCents > 0 {
		sym := currencySymbol(n.Currency)
		val := float64(n.PriceCents) / 100.0
		cycleLbl := n.BillingCycle.LabelZH()
		if cycleLbl != "" {
			priceLabel = fmt.Sprintf("%s%.2f/%s", sym, val, cycleLbl)
		} else {
			priceLabel = fmt.Sprintf("%s%.2f", sym, val)
		}
	}

	return visibility.FullNodeView{
		ID:                  n.ID,
		UUID:                n.UUID,
		Name:                n.Name,
		GuestAlias:          n.GuestAlias,
		GuestVisible:        n.GuestVisible,
		SortOrder:           n.SortOrder,
		CountryCode:         n.CountryCode,
		OSID:                n.OSID,
		HasIPv4:             n.HasIPv4,
		HasIPv6:             n.HasIPv6,
		IPv4:                n.IPv4,
		IPv6:                n.IPv6,
		Status:              rt.status,
		Warning:             rt.warning,
		AnomalyReasons:      append([]string(nil), rt.anomalyReasons...),
		Cores:               n.Cores,
		CPUUsage:            round2(rt.latest.CPU),
		MemUsed:             rt.latest.MemUsed,
		MemTotal:            memTotal,
		MemPct:              round2(memPct),
		DiskUsed:            rt.latest.DiskUsed,
		DiskTotal:           diskTotal,
		DiskPct:             round2(diskPct),
		Load1:               round2(rt.latest.Load1),
		Load5:               round2(rt.latest.Load5),
		Load15:              round2(rt.latest.Load15),
		LoadRatio:           round2(loadRatio),
		NetRxBPS:            rt.latest.RxBPS,
		NetTxBPS:            rt.latest.TxBPS,
		RxSparkline:         append([]uint64(nil), rt.rxSparkline...),
		TxSparkline:         append([]uint64(nil), rt.txSparkline...),
		TrafficBytesIn:      rt.period.BytesIn,
		TrafficBytesOut:     rt.period.BytesOut,
		TrafficMode:         n.TrafficMode,
		QuotaUsedBytes:      q.UsedBytes,
		QuotaTotalBytes:     q.QuotaBytes,
		QuotaRemainingBytes: q.RemainingBytes,
		QuotaUnlimited:      q.Unlimited,
		QuotaUsagePct:       round2(q.UsagePct),
		DaysUntilReset:      q.DaysUntilReset,
		ResetToday:          q.ResetToday,
		Ping:                pings,
		UptimeSec:           rt.latest.UptimeSec,
		ExpireDays:          expDays,
		Expired:             expired,
		PriceCents:          n.PriceCents,
		Currency:            n.Currency,
		PriceLabel:          priceLabel,
	}
}

func currencySymbol(code string) string {
	switch code {
	case "USD":
		return "$"
	case "CNY", "JPY":
		return "¥"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "HKD":
		return "HK$"
	case "SGD":
		return "S$"
	default:
		return code + " "
	}
}

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
