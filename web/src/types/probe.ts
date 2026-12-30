export type NodeStatus = 'online' | 'anomaly' | 'offline'

export interface PingSlot {
  ts: number
  ms: number
  loss: number
  timeout?: boolean
  missing?: boolean
}

export interface ISPPingState {
  isp: 'CT' | 'CU' | 'CM'
  latest_ms?: number
  latest_loss?: number
  timeout: boolean
  history: PingSlot[]
}

export interface NodeCardDTO {
  id: number
  uuid?: string
  name: string
  sort_order: number
  status: NodeStatus
  guest_visible?: boolean
  country_code?: string
  os_id?: string
  has_ipv4?: boolean
  has_ipv6?: boolean
  ipv4?: string
  ipv6?: string
  cpu?: { usage_pct: number; cores?: number }
  memory?: { usage_pct: number; used_bytes?: number; total_bytes?: number }
  disk?: { usage_pct: number; used_bytes?: number; total_bytes?: number }
  load?: { load1: number; load5: number; load15: number; ratio: number }
  speed?: { rx_bps: number; tx_bps: number; rx_sparkline?: number[]; tx_sparkline?: number[] }
  traffic?: { bytes_in: number; bytes_out: number }
  quota?: {
    used_bytes: number
    quota_bytes: number
    remaining_bytes: number
    unlimited: boolean
    usage_pct: number
    mode: string
    days_until_reset: number
    reset_today: boolean
  }
  ping?: ISPPingState[]
  history_enabled?: boolean
  uptime_sec?: number
  expire_days?: number
  expired?: boolean
  price_label?: string
  price_cents?: number
  currency?: string
  alert_highlight?: boolean
  warning?: string
  anomaly_reasons?: string[]
}

export interface OverviewDTO {
  online?: {
    online: number
    total: number
    bars: { id: number; name: string; status: NodeStatus }[]
  }
  bandwidth?: {
    total_bps: number
    tx_bps: number
    rx_bps: number
    load_level: 'low' | 'medium' | 'high'
  }
  traffic?: {
    total_bytes: number
    bytes_out: number
    bytes_in: number
    can_reset: boolean
  }
  assets?: {
    currency: string
    annual_total: number
    monthly_avg: number
    remaining_value: number
    total_paid: number
    priced_count: number
    calculating: boolean
    stale: boolean
  }
}

export interface DashboardSnapshot {
  ts: number
  site_title: string
  is_admin: boolean
  overview: OverviewDTO
  nodes: NodeCardDTO[]
}

export interface Thresholds {
  ping_latency_yellow: number
  ping_latency_red: number
  ping_loss_yellow: number
  ping_loss_red: number
}

export interface AdminNode {
  id: number
  uuid: string
  name: string
  guest_alias: string
  country_code: string
  os_id: string
  cores: number
  ipv4: string
  ipv6: string
  price_cents: number
  currency: string
  billing_cycle: string
  expire_at: string | null
  auto_renew: boolean
  traffic_quota_bytes: number
  traffic_mode: string
  reset_day: number
  timezone: string
  sort_order: number
  guest_visible: boolean
  enabled: boolean
  last_seen_at: string | null
}

export interface FieldMeta {
  key: string
  group: string
  label: string
  default_allow: boolean
  node_scoped: boolean
}

export interface GuestVisibilityConfig {
  guest_enabled: boolean
  field_defaults: Record<string, boolean>
  node_overrides: Record<number, Record<string, number>>
  node_visibility: Record<number, boolean>
}

export interface PingTarget {
  id: number
  isp: 'CT' | 'CU' | 'CM'
  name: string
  host: string
  port: number
  method: 'tcp' | 'icmp'
  enabled: boolean
}

export interface AlertRule {
  id: number
  name: string
  type: string
  threshold: number
  duration_count: number
  recover_count: number
  silence_sec: number
  level: string
  enabled: boolean
}

export interface AlertEvent {
  id: number
  node_id: number
  node_name: string
  type: string
  level: string
  message: string
  started_at: string
  resolved_at: string | null
}

export interface NotifyChannel {
  id: number
  name: string
  type: 'telegram' | 'webhook' | 'email'
  config: Record<string, string>
  enabled: boolean
}

export interface SystemSettings {
  site_title: string
  default_currency: string
  email_enabled: boolean
  load_low_threshold: number
  load_high_threshold: number
  ping_latency_yellow: number
  ping_latency_red: number
  ping_loss_yellow: number
  ping_loss_red: number
  net_exclude_prefixes: string[]
  report_interval_sec: number
  ping_interval_sec: number
  ping_count: number
}
