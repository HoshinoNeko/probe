package visibility

import (
	"fmt"
	"sync"

	"github.com/hoshinoneko/probe/internal/model"
)

// All controllable visibility fields matching §5.2 of the design spec.
const (
	FieldOverviewOnline    = "overview.online"
	FieldOverviewBandwidth = "overview.bandwidth"
	FieldOverviewTraffic   = "overview.traffic"
	FieldOverviewAssets    = "overview.assets"

	FieldNodeName      = "node.name"
	FieldNodeCountry   = "node.country"
	FieldNodeOS        = "node.os"
	FieldNodeIPStack   = "node.ip_stack"
	FieldNodeIPAddress = "node.ip_address"
	FieldNodeCPU       = "node.cpu"
	FieldNodeMemory    = "node.memory"
	FieldNodeDisk      = "node.disk"
	FieldNodeLoad      = "node.load"
	FieldNodeHWSpec    = "node.hw_spec"
	FieldNodeSpeed     = "node.speed"
	FieldNodeTraffic   = "node.traffic"
	FieldNodeQuota     = "node.quota"
	FieldNodePing      = "node.ping"
	FieldNodeHistory   = "node.history"
	FieldNodeUptime    = "node.uptime"
	FieldNodeExpire    = "node.expire"
	FieldNodePrice     = "node.price"
	FieldNodeAlert     = "node.alert"
	FieldNodeAlertText = "node.alert_reason"
)

type FieldMeta struct {
	Key          string `json:"key"`
	Group        string `json:"group"`
	Label        string `json:"label"`
	DefaultAllow bool   `json:"default_allow"`
	NodeScoped   bool   `json:"node_scoped"`
}

// AllFields defines the canonical ordered list of guest visibility fields.
var AllFields = []FieldMeta{
	{Key: FieldOverviewOnline, Group: "overview", Label: "在线节点概览", DefaultAllow: true, NodeScoped: false},
	{Key: FieldOverviewBandwidth, Group: "overview", Label: "实时带宽概览", DefaultAllow: true, NodeScoped: false},
	{Key: FieldOverviewTraffic, Group: "overview", Label: "累计流量概览", DefaultAllow: true, NodeScoped: false},
	{Key: FieldOverviewAssets, Group: "overview", Label: "资产概览", DefaultAllow: false, NodeScoped: false},

	{Key: FieldNodeName, Group: "identity", Label: "节点名称", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeCountry, Group: "identity", Label: "国家/地区", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeOS, Group: "identity", Label: "系统图标", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeIPStack, Group: "network_id", Label: "V4/V6 标签", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeIPAddress, Group: "network_id", Label: "具体 IP 地址", DefaultAllow: false, NodeScoped: true},
	{Key: FieldNodeCPU, Group: "resource", Label: "CPU 占用", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeMemory, Group: "resource", Label: "内存占用", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeDisk, Group: "resource", Label: "磁盘占用", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeLoad, Group: "resource", Label: "系统负载", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeHWSpec, Group: "resource", Label: "硬件规格(核数/总量)", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeSpeed, Group: "network", Label: "实时网速", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeTraffic, Group: "network", Label: "出入站流量", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeQuota, Group: "network", Label: "流量配额与重置", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodePing, Group: "ping", Label: "三网拨测", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeHistory, Group: "history", Label: "历史图表", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeUptime, Group: "lifecycle", Label: "在线天数", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeExpire, Group: "lifecycle", Label: "到期时间", DefaultAllow: false, NodeScoped: true},
	{Key: FieldNodePrice, Group: "lifecycle", Label: "续费价格", DefaultAllow: false, NodeScoped: true},
	{Key: FieldNodeAlert, Group: "status", Label: "异常红卡高亮", DefaultAllow: true, NodeScoped: true},
	{Key: FieldNodeAlertText, Group: "status", Label: "异常原因详情", DefaultAllow: false, NodeScoped: true},
}

var fieldBitIndex = func() map[string]uint {
	m := make(map[string]uint, len(AllFields))
	for i, f := range AllFields {
		m[f.Key] = uint(i)
	}
	return m
}()

func DefaultFieldDefaults() map[string]bool {
	m := make(map[string]bool, len(AllFields))
	for _, f := range AllFields {
		m[f.Key] = f.DefaultAllow
	}
	return m
}

func DefaultConfig() model.GuestVisibilityConfig {
	return model.GuestVisibilityConfig{
		GuestEnabled:   true,
		FieldDefaults:  DefaultFieldDefaults(),
		NodeOverrides:  map[int64]map[string]model.OverrideMode{},
		NodeVisibility: map[int64]bool{},
	}
}

// Resolver precomputes per-node field bitmasks for fast server-side pruning.
type Resolver struct {
	mu           sync.RWMutex
	cfg          model.GuestVisibilityConfig
	globalMask   uint64
	nodeMasks    map[int64]uint64
	nodeVisible  map[int64]bool
	guestEnabled bool
}

func NewResolver(cfg model.GuestVisibilityConfig) *Resolver {
	r := &Resolver{}
	r.Update(cfg)
	return r
}

func (r *Resolver) Update(cfg model.GuestVisibilityConfig) {
	defaults := DefaultFieldDefaults()
	for k, v := range cfg.FieldDefaults {
		if _, ok := fieldBitIndex[k]; ok {
			defaults[k] = v
		}
	}
	cfg.FieldDefaults = defaults

	var gMask uint64
	for k, allow := range defaults {
		if allow {
			gMask |= 1 << fieldBitIndex[k]
		}
	}

	nodeMasks := make(map[int64]uint64, len(cfg.NodeOverrides))
	for nodeID, ovs := range cfg.NodeOverrides {
		mask := gMask
		for field, mode := range ovs {
			bit, ok := fieldBitIndex[field]
			if !ok {
				continue
			}
			switch mode {
			case model.OverrideShow:
				mask |= 1 << bit
			case model.OverrideHide:
				mask &^= 1 << bit
			}
		}
		nodeMasks[nodeID] = mask
	}

	nodeVis := make(map[int64]bool, len(cfg.NodeVisibility))
	for id, v := range cfg.NodeVisibility {
		nodeVis[id] = v
	}

	r.mu.Lock()
	r.cfg = cfg
	r.globalMask = gMask
	r.nodeMasks = nodeMasks
	r.nodeVisible = nodeVis
	r.guestEnabled = cfg.GuestEnabled
	r.mu.Unlock()
}

func (r *Resolver) Config() model.GuestVisibilityConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

func (r *Resolver) GuestEnabled() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.guestEnabled
}

func (r *Resolver) IsNodeVisibleToGuest(nodeID int64, fallback bool) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.guestEnabled {
		return false
	}
	if v, ok := r.nodeVisible[nodeID]; ok {
		return v
	}
	return fallback
}

func (r *Resolver) AllowOverview(field string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.guestEnabled {
		return false
	}
	bit, ok := fieldBitIndex[field]
	if !ok {
		return false
	}
	return (r.globalMask & (1 << bit)) != 0
}

func (r *Resolver) NodeMask(nodeID int64) uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.guestEnabled {
		return 0
	}
	if m, ok := r.nodeMasks[nodeID]; ok {
		return m
	}
	return r.globalMask
}

func HasField(mask uint64, field string) bool {
	bit, ok := fieldBitIndex[field]
	if !ok {
		return false
	}
	return (mask & (1 << bit)) != 0
}

func (r *Resolver) CanGuestViewField(nodeID int64, nodeGuestVisible bool, field string) bool {
	if !r.IsNodeVisibleToGuest(nodeID, nodeGuestVisible) {
		return false
	}
	return HasField(r.NodeMask(nodeID), field)
}

// PruneNodeCard returns a strictly pruned NodeCardDTO for guests; hidden fields are nil and omitted in JSON.
func PruneNodeCard(full FullNodeView, mask uint64, displayIdx int) NodeCardDTO {
	dto := NodeCardDTO{
		ID:        full.ID,
		SortOrder: full.SortOrder,
		Status:    full.Status,
	}

	if HasField(mask, FieldNodeName) {
		dto.Name = full.Name
	} else if full.GuestAlias != "" {
		dto.Name = full.GuestAlias
	} else {
		dto.Name = fmt.Sprintf("节点 #%d", displayIdx)
	}

	if HasField(mask, FieldNodeCountry) && full.CountryCode != "" {
		v := full.CountryCode
		dto.CountryCode = &v
	}
	if HasField(mask, FieldNodeOS) && full.OSID != "" {
		v := full.OSID
		dto.OSID = &v
	}
	if HasField(mask, FieldNodeIPStack) {
		v4, v6 := full.HasIPv4, full.HasIPv6
		dto.HasIPv4 = &v4
		dto.HasIPv6 = &v6
	}
	if HasField(mask, FieldNodeIPAddress) {
		if full.IPv4 != "" {
			v := full.IPv4
			dto.IPv4 = &v
		}
		if full.IPv6 != "" {
			v := full.IPv6
			dto.IPv6 = &v
		}
	}

	showSpec := HasField(mask, FieldNodeHWSpec)
	if HasField(mask, FieldNodeCPU) {
		cpu := &CPUDTO{UsagePct: full.CPUUsage}
		if showSpec {
			c := full.Cores
			cpu.Cores = &c
		}
		dto.CPU = cpu
	}
	if HasField(mask, FieldNodeMemory) {
		mem := &UsageDTO{UsagePct: full.MemPct}
		if showSpec {
			u, t := full.MemUsed, full.MemTotal
			mem.UsedBytes = &u
			mem.TotalBytes = &t
		}
		dto.Memory = mem
	}
	if HasField(mask, FieldNodeDisk) {
		dsk := &UsageDTO{UsagePct: full.DiskPct}
		if showSpec {
			u, t := full.DiskUsed, full.DiskTotal
			dsk.UsedBytes = &u
			dsk.TotalBytes = &t
		}
		dto.Disk = dsk
	}
	if HasField(mask, FieldNodeLoad) {
		ld := &LoadDTO{
			Load1:  full.Load1,
			Load5:  full.Load5,
			Load15: full.Load15,
			Ratio:  full.LoadRatio,
		}
		dto.Load = ld
	}
	if HasField(mask, FieldNodeSpeed) {
		dto.Speed = &SpeedDTO{
			RxBPS:       full.NetRxBPS,
			TxBPS:       full.NetTxBPS,
			RxSparkline: full.RxSparkline,
			TxSparkline: full.TxSparkline,
		}
	}
	if HasField(mask, FieldNodeTraffic) {
		dto.Traffic = &TrafficDTO{
			BytesIn:  full.TrafficBytesIn,
			BytesOut: full.TrafficBytesOut,
		}
	}
	if HasField(mask, FieldNodeQuota) {
		dto.Quota = &QuotaDTO{
			UsedBytes:      full.QuotaUsedBytes,
			QuotaBytes:     full.QuotaTotalBytes,
			RemainingBytes: full.QuotaRemainingBytes,
			Unlimited:      full.QuotaUnlimited,
			UsagePct:       full.QuotaUsagePct,
			Mode:           string(full.TrafficMode),
			DaysUntilReset: full.DaysUntilReset,
			ResetToday:     full.ResetToday,
		}
	}
	if HasField(mask, FieldNodePing) {
		dto.Ping = full.Ping
	}
	if HasField(mask, FieldNodeHistory) {
		t := true
		dto.HistoryEnabled = &t
	}
	if HasField(mask, FieldNodeUptime) {
		u := full.UptimeSec
		dto.UptimeSec = &u
	}
	if HasField(mask, FieldNodeExpire) && full.ExpireDays != nil {
		d := *full.ExpireDays
		dto.ExpireDays = &d
		exp := full.Expired
		dto.Expired = &exp
	}
	if HasField(mask, FieldNodePrice) && full.PriceLabel != "" {
		p := full.PriceLabel
		dto.PriceLabel = &p
		c := full.PriceCents
		dto.PriceCents = &c
		cur := full.Currency
		dto.Currency = &cur
	}
	if HasField(mask, FieldNodeAlert) {
		hl := full.Status == model.StatusAnomaly || full.Status == model.StatusOffline
		dto.AlertHighlight = &hl
		if full.Warning != "" {
			w := full.Warning
			dto.Warning = &w
		}
	}
	if HasField(mask, FieldNodeAlertText) && len(full.AnomalyReasons) > 0 {
		dto.AnomalyReasons = full.AnomalyReasons
	}
	return dto
}

// AdminNodeCard returns the complete unpruned DTO for authenticated admins.
func AdminNodeCard(full FullNodeView) NodeCardDTO {
	var allMask uint64 = ^uint64(0)
	dto := PruneNodeCard(full, allMask, 0)
	dto.UUID = full.UUID
	dto.GuestVisible = &full.GuestVisible
	return dto
}

// FullNodeView is the server-internal complete view of a node before visibility pruning.
type FullNodeView struct {
	ID                  int64
	UUID                string
	Name                string
	GuestAlias          string
	GuestVisible        bool
	SortOrder           int
	CountryCode         string
	OSID                string
	HasIPv4             bool
	HasIPv6             bool
	IPv4                string
	IPv6                string
	Status              model.NodeStatus
	Warning             string
	AnomalyReasons      []string
	Cores               int
	CPUUsage            float64
	MemUsed             uint64
	MemTotal            uint64
	MemPct              float64
	DiskUsed            uint64
	DiskTotal           uint64
	DiskPct             float64
	Load1               float64
	Load5               float64
	Load15              float64
	LoadRatio           float64
	NetRxBPS            uint64
	NetTxBPS            uint64
	RxSparkline         []uint64
	TxSparkline         []uint64
	TrafficBytesIn      uint64
	TrafficBytesOut     uint64
	TrafficMode         model.TrafficMode
	QuotaUsedBytes      uint64
	QuotaTotalBytes     uint64
	QuotaRemainingBytes uint64
	QuotaUnlimited      bool
	QuotaUsagePct       float64
	DaysUntilReset      int
	ResetToday          bool
	Ping                []model.ISPPingState
	UptimeSec           uint64
	ExpireDays          *int
	Expired             bool
	PriceCents          int64
	Currency            string
	PriceLabel          string
}

type CPUDTO struct {
	UsagePct float64 `json:"usage_pct"`
	Cores    *int    `json:"cores,omitempty"`
}

type UsageDTO struct {
	UsagePct   float64 `json:"usage_pct"`
	UsedBytes  *uint64 `json:"used_bytes,omitempty"`
	TotalBytes *uint64 `json:"total_bytes,omitempty"`
}

type LoadDTO struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
	Ratio  float64 `json:"ratio"`
}

type SpeedDTO struct {
	RxBPS       uint64   `json:"rx_bps"`
	TxBPS       uint64   `json:"tx_bps"`
	RxSparkline []uint64 `json:"rx_sparkline,omitempty"`
	TxSparkline []uint64 `json:"tx_sparkline,omitempty"`
}

type TrafficDTO struct {
	BytesIn  uint64 `json:"bytes_in"`
	BytesOut uint64 `json:"bytes_out"`
}

type QuotaDTO struct {
	UsedBytes      uint64  `json:"used_bytes"`
	QuotaBytes     uint64  `json:"quota_bytes"`
	RemainingBytes uint64  `json:"remaining_bytes"`
	Unlimited      bool    `json:"unlimited"`
	UsagePct       float64 `json:"usage_pct"`
	Mode           string  `json:"mode"`
	DaysUntilReset int     `json:"days_until_reset"`
	ResetToday     bool    `json:"reset_today"`
}

type NodeCardDTO struct {
	ID             int64                `json:"id"`
	UUID           string               `json:"uuid,omitempty"`
	Name           string               `json:"name"`
	SortOrder      int                  `json:"sort_order"`
	Status         model.NodeStatus     `json:"status"`
	GuestVisible   *bool                `json:"guest_visible,omitempty"`
	CountryCode    *string              `json:"country_code,omitempty"`
	OSID           *string              `json:"os_id,omitempty"`
	HasIPv4        *bool                `json:"has_ipv4,omitempty"`
	HasIPv6        *bool                `json:"has_ipv6,omitempty"`
	IPv4           *string              `json:"ipv4,omitempty"`
	IPv6           *string              `json:"ipv6,omitempty"`
	CPU            *CPUDTO              `json:"cpu,omitempty"`
	Memory         *UsageDTO            `json:"memory,omitempty"`
	Disk           *UsageDTO            `json:"disk,omitempty"`
	Load           *LoadDTO             `json:"load,omitempty"`
	Speed          *SpeedDTO            `json:"speed,omitempty"`
	Traffic        *TrafficDTO          `json:"traffic,omitempty"`
	Quota          *QuotaDTO            `json:"quota,omitempty"`
	Ping           []model.ISPPingState `json:"ping,omitempty"`
	HistoryEnabled *bool                `json:"history_enabled,omitempty"`
	UptimeSec      *uint64              `json:"uptime_sec,omitempty"`
	ExpireDays     *int                 `json:"expire_days,omitempty"`
	Expired        *bool                `json:"expired,omitempty"`
	PriceLabel     *string              `json:"price_label,omitempty"`
	PriceCents     *int64               `json:"price_cents,omitempty"`
	Currency       *string              `json:"currency,omitempty"`
	AlertHighlight *bool                `json:"alert_highlight,omitempty"`
	Warning        *string              `json:"warning,omitempty"`
	AnomalyReasons []string             `json:"anomaly_reasons,omitempty"`
}

type NodeStatusBarItem struct {
	ID     int64            `json:"id"`
	Name   string           `json:"name"`
	Status model.NodeStatus `json:"status"`
}

type OverviewOnlineDTO struct {
	Online int                 `json:"online"`
	Total  int                 `json:"total"`
	Bars   []NodeStatusBarItem `json:"bars"`
}

type OverviewBandwidthDTO struct {
	TotalBPS  uint64 `json:"total_bps"`
	TxBPS     uint64 `json:"tx_bps"`
	RxBPS     uint64 `json:"rx_bps"`
	LoadLevel string `json:"load_level"` // low, medium, high
}

type OverviewTrafficDTO struct {
	TotalBytes uint64 `json:"total_bytes"`
	BytesOut   uint64 `json:"bytes_out"`
	BytesIn    uint64 `json:"bytes_in"`
	CanReset   bool   `json:"can_reset"`
}

type OverviewAssetsDTO struct {
	Currency       string  `json:"currency"`
	AnnualTotal    float64 `json:"annual_total"`
	MonthlyAvg     float64 `json:"monthly_avg"`
	RemainingValue float64 `json:"remaining_value"`
	TotalPaid      float64 `json:"total_paid"`
	PricedCount    int     `json:"priced_count"`
	Calculating    bool    `json:"calculating"`
	Stale          bool    `json:"stale"`
}

type OverviewDTO struct {
	Online    *OverviewOnlineDTO    `json:"online,omitempty"`
	Bandwidth *OverviewBandwidthDTO `json:"bandwidth,omitempty"`
	Traffic   *OverviewTrafficDTO   `json:"traffic,omitempty"`
	Assets    *OverviewAssetsDTO    `json:"assets,omitempty"`
}

type DashboardSnapshot struct {
	Timestamp int64         `json:"ts"`
	SiteTitle string        `json:"site_title"`
	IsAdmin   bool          `json:"is_admin"`
	Overview  OverviewDTO   `json:"overview"`
	Nodes     []NodeCardDTO `json:"nodes"`
}
