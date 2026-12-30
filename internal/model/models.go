package model

import "time"

type NodeStatus string

const (
	StatusOnline  NodeStatus = "online"
	StatusAnomaly NodeStatus = "anomaly"
	StatusOffline NodeStatus = "offline"
)

type TrafficMode string

const (
	TrafficModeSum TrafficMode = "sum" // rx + tx
	TrafficModeOut TrafficMode = "out" // tx only
	TrafficModeMax TrafficMode = "max" // max(rx, tx)
)

type BillingCycle string

const (
	CycleMonthly    BillingCycle = "monthly"
	CycleQuarterly  BillingCycle = "quarterly"
	CycleSemiannual BillingCycle = "semiannual"
	CycleYearly     BillingCycle = "yearly"
	CycleBiennial   BillingCycle = "biennial"
	CycleTriennial  BillingCycle = "triennial"
	CycleOneTime    BillingCycle = "onetime"
)

func (c BillingCycle) Days() float64 {
	switch c {
	case CycleMonthly:
		return 30
	case CycleQuarterly:
		return 91.25
	case CycleSemiannual:
		return 182.5
	case CycleYearly:
		return 365
	case CycleBiennial:
		return 730
	case CycleTriennial:
		return 1095
	default:
		return 0
	}
}

func (c BillingCycle) LabelZH() string {
	switch c {
	case CycleMonthly:
		return "月"
	case CycleQuarterly:
		return "季"
	case CycleSemiannual:
		return "半年"
	case CycleYearly:
		return "年"
	case CycleBiennial:
		return "两年"
	case CycleTriennial:
		return "三年"
	case CycleOneTime:
		return "一次性"
	default:
		return ""
	}
}

type Node struct {
	ID                int64        `json:"id"`
	UUID              string       `json:"uuid"`
	Name              string       `json:"name"`
	GuestAlias        string       `json:"guest_alias"`
	SecretHash        string       `json:"-"`
	SecretEnc         string       `json:"-"`
	CountryCode       string       `json:"country_code"`
	OSID              string       `json:"os_id"`
	OSName            string       `json:"os_name"`
	Kernel            string       `json:"kernel"`
	Arch              string       `json:"arch"`
	Virt              string       `json:"virt"`
	CPUModel          string       `json:"cpu_model"`
	Cores             int          `json:"cores"`
	MemTotal          uint64       `json:"mem_total"`
	DiskTotal         uint64       `json:"disk_total"`
	HasIPv4           bool         `json:"has_ipv4"`
	HasIPv6           bool         `json:"has_ipv6"`
	IPv4              string       `json:"ipv4"`
	IPv6              string       `json:"ipv6"`
	PriceCents        int64        `json:"price_cents"`
	Currency          string       `json:"currency"`
	BillingCycle      BillingCycle `json:"billing_cycle"`
	ExpireAt          *time.Time   `json:"expire_at"`
	AutoRenew         bool         `json:"auto_renew"`
	TrafficQuotaBytes uint64       `json:"traffic_quota_bytes"`
	TrafficMode       TrafficMode  `json:"traffic_mode"`
	ResetDay          int          `json:"reset_day"`
	Timezone          string       `json:"timezone"`
	SortOrder         int          `json:"sort_order"`
	GuestVisible      bool         `json:"guest_visible"`
	Enabled           bool         `json:"enabled"`
	CreatedAt         time.Time    `json:"created_at"`
	LastSeenAt        *time.Time   `json:"last_seen_at"`
}

type TrafficPeriod struct {
	NodeID         int64     `json:"node_id"`
	PeriodStart    time.Time `json:"period_start"`
	PeriodEnd      time.Time `json:"period_end"`
	BytesIn        uint64    `json:"bytes_in"`
	BytesOut       uint64    `json:"bytes_out"`
	LastCounterIn  uint64    `json:"last_counter_in"`
	LastCounterOut uint64    `json:"last_counter_out"`
	BootID         string    `json:"boot_id"`
}

type TrafficDaily struct {
	NodeID   int64  `json:"node_id"`
	Date     string `json:"date"` // YYYY-MM-DD
	BytesIn  uint64 `json:"bytes_in"`
	BytesOut uint64 `json:"bytes_out"`
}

type PingTarget struct {
	ID      int64  `json:"id"`
	ISP     string `json:"isp"` // CT, CU, CM
	Name    string `json:"name"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Method  string `json:"method"` // tcp, icmp
	Enabled bool   `json:"enabled"`
}

type PingSlot struct {
	Timestamp int64   `json:"ts"`
	AvgMS     float64 `json:"ms"`
	LossPct   float64 `json:"loss"`
	Timeout   bool    `json:"timeout"`
	Missing   bool    `json:"missing"`
}

type ISPPingState struct {
	ISP        string     `json:"isp"` // CT, CU, CM
	LatestMS   *float64   `json:"latest_ms,omitempty"`
	LatestLoss *float64   `json:"latest_loss,omitempty"`
	Timeout    bool       `json:"timeout"`
	History    []PingSlot `json:"history"` // up to 24 recent rounds
}

type AlertRule struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Type          string  `json:"type"` // offline, anomaly, cpu, mem, disk, traffic, expire
	Threshold     float64 `json:"threshold"`
	DurationCount int     `json:"duration_count"` // N consecutive checks
	RecoverCount  int     `json:"recover_count"`  // M consecutive normal checks
	SilenceSec    int     `json:"silence_sec"`
	Level         string  `json:"level"` // critical, warning
	Enabled       bool    `json:"enabled"`
}

type AlertEvent struct {
	ID         int64      `json:"id"`
	NodeID     int64      `json:"node_id"`
	NodeName   string     `json:"node_name,omitempty"`
	Type       string     `json:"type"`
	Level      string     `json:"level"`
	Message    string     `json:"message"`
	StartedAt  time.Time  `json:"started_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
}

type NotifyChannel struct {
	ID              int64             `json:"id"`
	Name            string            `json:"name"`
	Type            string            `json:"type"` // telegram, webhook
	ConfigEncrypted string            `json:"-"`
	Config          map[string]string `json:"config,omitempty"`
	Enabled         bool              `json:"enabled"`
	CreatedAt       time.Time         `json:"created_at"`
}

type ExchangeRate struct {
	Currency  string    `json:"currency"`
	RateToUSD float64   `json:"rate_to_usd"` // 1 USD = RateToUSD <Currency>
	FetchedAt time.Time `json:"fetched_at"`
}

type OverrideMode int

const (
	OverrideInherit OverrideMode = 0
	OverrideShow    OverrideMode = 1
	OverrideHide    OverrideMode = 2
)

type NodeGuestOverride struct {
	NodeID int64        `json:"node_id"`
	Field  string       `json:"field"`
	Mode   OverrideMode `json:"mode"`
}

type GuestVisibilityConfig struct {
	GuestEnabled   bool                              `json:"guest_enabled"`
	FieldDefaults  map[string]bool                   `json:"field_defaults"`
	NodeOverrides  map[int64]map[string]OverrideMode `json:"node_overrides"`
	NodeVisibility map[int64]bool                    `json:"node_visibility"`
}

type SystemSettings struct {
	SiteTitle          string   `json:"site_title"`
	DefaultCurrency    string   `json:"default_currency"`
	EmailEnabled       bool     `json:"email_enabled"`
	LoadLowThreshold   float64  `json:"load_low_threshold"`
	LoadHighThreshold  float64  `json:"load_high_threshold"`
	PingLatencyYellow  float64  `json:"ping_latency_yellow"`
	PingLatencyRed     float64  `json:"ping_latency_red"`
	PingLossYellow     float64  `json:"ping_loss_yellow"`
	PingLossRed        float64  `json:"ping_loss_red"`
	NetExcludePrefixes []string `json:"net_exclude_prefixes"`
	ReportIntervalSec  int      `json:"report_interval_sec"`
	PingIntervalSec    int      `json:"ping_interval_sec"`
	PingCount          int      `json:"ping_count"`
}

func DefaultSystemSettings() SystemSettings {
	return SystemSettings{
		SiteTitle:         "@probe",
		DefaultCurrency:   "CNY",
		EmailEnabled:      true,
		LoadLowThreshold:  0.5,
		LoadHighThreshold: 1.0,
		PingLatencyYellow: 150,
		PingLatencyRed:    300,
		PingLossYellow:    1,
		PingLossRed:       10,
		NetExcludePrefixes: []string{
			"lo", "docker", "veth", "br-", "virbr", "tun", "tap", "wg", "tailscale", "flannel", "cni", "kube",
		},
		ReportIntervalSec: 2,
		PingIntervalSec:   60,
		PingCount:         10,
	}
}

type User struct {
	ID                 int64      `json:"id"`
	Username           string     `json:"username"`
	PasswordHash       string     `json:"-"`
	TOTPSecretEnc      string     `json:"-"`
	TOTPEnabled        bool       `json:"totp_enabled"`
	MustChangePassword bool       `json:"must_change_password"`
	Role               string     `json:"role"`
	FailedAttempts     int        `json:"-"`
	LockedUntil        *time.Time `json:"-"`
	CreatedAt          time.Time  `json:"created_at"`
}

type APIToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	Scope      string     `json:"scope"` // read, admin
	LastUsedAt *time.Time `json:"last_used_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

type AuditLog struct {
	ID        int64     `json:"id"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Detail    string    `json:"detail"`
	IP        string    `json:"ip"`
	CreatedAt time.Time `json:"created_at"`
}
