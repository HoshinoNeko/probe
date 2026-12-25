<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ISPPingState, NodeCardDTO, Thresholds } from '../types/probe'
import {
  formatBytes,
  formatBytesShort,
  formatSpeed,
  formatUptime,
  ispLabel,
  localizeNodeName,
  localizePriceLabel,
  localizeServerText
} from '../utils/format'
import OsIcon from './OsIcon.vue'
import PingStrip from './PingStrip.vue'
import SegmentedBar from './SegmentedBar.vue'

const { t } = useI18n()

const props = defineProps<{
  node: NodeCardDTO
  thresholds: Thresholds
  compact?: boolean
}>()

const emit = defineEmits<{
  (e: 'open-history', node: NodeCardDTO): void
}>()

const isRedCard = computed(() =>
  Boolean(props.node.alert_highlight) && (props.node.status === 'anomaly' || props.node.status === 'offline')
)

const txFmt = computed(() => formatSpeed(props.node.speed?.tx_bps))
const rxFmt = computed(() => formatSpeed(props.node.speed?.rx_bps))

const loadPercent = computed(() => {
  const ratio = props.node.load?.ratio ?? 0
  return Math.min(100, ratio * 100)
})

const expireBadge = computed(() => {
  if (props.node.expired) return { text: t('node.expired'), cls: 'text-red-500 font-semibold' }
  if (props.node.expire_days === undefined || props.node.expire_days === null) {
    return { text: '—', cls: 'text-slate-400' }
  }
  const d = props.node.expire_days
  const txt = t('node.daysUnit', { n: d })
  if (d < 7) return { text: txt, cls: 'text-red-500 font-semibold' }
  if (d <= 30) return { text: txt, cls: 'text-amber-500 font-medium' }
  return { text: txt, cls: 'text-emerald-600 dark:text-emerald-400 font-medium' }
})

function pingLatencyColor(p: ISPPingState): string {
  if (p.latest_ms === undefined || p.timeout) return 'text-slate-400'
  if (p.latest_ms > props.thresholds.ping_latency_red) return 'text-red-500'
  if (p.latest_ms >= props.thresholds.ping_latency_yellow) return 'text-amber-500'
  return 'text-emerald-600 dark:text-emerald-400'
}

function pingLossColor(p: ISPPingState): string {
  if (p.latest_loss === undefined) return 'text-slate-400'
  if (p.latest_loss > props.thresholds.ping_loss_red) return 'text-red-500'
  if (p.latest_loss >= props.thresholds.ping_loss_yellow) return 'text-amber-500'
  return 'text-emerald-600 dark:text-emerald-400'
}

function dotLevel(val: number): string {
  if (val < 1024) return 'bg-emerald-500'
  if (val < 1024 * 1024) return 'bg-amber-400'
  return 'bg-orange-500'
}
</script>

<template>
  <div
    class="rounded-2xl p-4 transition-all flex flex-col gap-3"
    :class="isRedCard ? 'probe-card-anomaly' : 'probe-card'"
  >
    <!-- Header: Flag + Name + History + OS -->
    <div>
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-2 min-w-0">
          <span
            v-if="node.country_code"
            class="fi shrink-0 rounded-[2px] shadow-xs"
            :class="`fi-${node.country_code.toLowerCase()}`"
          />
          <h3
            class="font-semibold text-[15px] truncate"
            :class="isRedCard ? 'text-red-600 dark:text-red-400' : 'text-slate-900 dark:text-white'"
          >
            {{ localizeNodeName(node.name) }}
          </h3>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <button
            v-if="node.history_enabled"
            :title="t('node.viewHistory')"
            class="text-slate-400 hover:text-slate-700 dark:hover:text-slate-200 transition-colors"
            @click="emit('open-history', node)"
          >
            <svg viewBox="0 0 20 20" class="w-4 h-4 fill-current">
              <rect x="3" y="10" width="2.8" height="7" rx="1" />
              <rect x="8.6" y="6" width="2.8" height="11" rx="1" />
              <rect x="14.2" y="3" width="2.8" height="14" rx="1" />
            </svg>
          </button>
          <OsIcon v-if="node.os_id" :os-id="node.os_id" />
        </div>
      </div>

      <!-- V4 / V6 + IP + Warning/Anomaly tags -->
      <div class="flex flex-wrap items-center gap-1.5 mt-1.5">
        <span
          v-if="node.has_ipv4"
          class="px-1.5 py-0.5 rounded text-[10px] font-semibold bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300"
        >
          V4
        </span>
        <span
          v-if="node.has_ipv6"
          class="px-1.5 py-0.5 rounded text-[10px] font-semibold bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300"
        >
          V6
        </span>
        <span v-if="node.ipv4" class="text-[10px] text-[var(--text-sub)] font-mono">{{ node.ipv4 }}</span>
        <span
          v-if="node.warning"
          class="px-1.5 py-0.5 rounded text-[10px] font-medium bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300"
        >
          {{ localizeServerText(node.warning) }}
        </span>
      </div>

      <!-- Anomaly reasons when visible -->
      <div
        v-if="node.anomaly_reasons && node.anomaly_reasons.length > 0"
        class="mt-1.5 text-[11px] text-red-600 dark:text-red-300 bg-red-100/70 dark:bg-red-900/30 rounded-lg px-2 py-1"
      >
        {{ node.anomaly_reasons.map(localizeServerText).join(' · ') }}
      </div>
    </div>

    <!-- 2x2 Hardware Resources -->
    <div v-if="node.cpu || node.memory || node.disk || node.load" class="grid grid-cols-2 gap-x-3 gap-y-2.5 text-xs tabular-nums">
      <!-- CPU -->
      <div v-if="node.cpu" class="space-y-1">
        <div class="flex items-center justify-between">
          <span class="text-[var(--text-sub)]">CPU</span>
          <span class="font-semibold text-slate-800 dark:text-slate-100">{{ node.cpu.usage_pct.toFixed(2) }}%</span>
        </div>
        <div class="text-[10px] text-[var(--text-sub)] h-3.5">
          <span v-if="node.cpu.cores">{{ t('node.cores', { count: node.cpu.cores }) }}</span>
        </div>
        <SegmentedBar :percent="node.cpu.usage_pct" color="blue" />
      </div>

      <!-- Memory -->
      <div v-if="node.memory" class="space-y-1">
        <div class="flex items-center justify-between">
          <span class="text-[var(--text-sub)]">{{ t('node.memory') }}</span>
          <span class="font-semibold text-slate-800 dark:text-slate-100">{{ node.memory.usage_pct.toFixed(2) }}%</span>
        </div>
        <div class="text-[10px] text-[var(--text-sub)] truncate h-3.5">
          <span v-if="node.memory.total_bytes">{{ formatBytes(node.memory.used_bytes) }} / {{ formatBytes(node.memory.total_bytes) }}</span>
        </div>
        <SegmentedBar :percent="node.memory.usage_pct" color="purple" />
      </div>

      <!-- Disk -->
      <div v-if="node.disk" class="space-y-1">
        <div class="flex items-center justify-between">
          <span class="text-[var(--text-sub)]">{{ t('node.disk') }}</span>
          <span class="font-semibold text-slate-800 dark:text-slate-100">{{ node.disk.usage_pct.toFixed(1) }}%</span>
        </div>
        <div class="text-[10px] text-[var(--text-sub)] truncate h-3.5">
          <span v-if="node.disk.total_bytes">{{ formatBytes(node.disk.used_bytes) }} / {{ formatBytes(node.disk.total_bytes) }}</span>
        </div>
        <SegmentedBar :percent="node.disk.usage_pct" color="orange" />
      </div>

      <!-- Load -->
      <div v-if="node.load" class="space-y-1">
        <div class="flex items-center justify-between">
          <span class="text-[var(--text-sub)]">{{ t('node.load') }}</span>
          <span class="font-semibold text-slate-800 dark:text-slate-100">{{ node.load.load1.toFixed(2) }}</span>
        </div>
        <div class="text-[10px] text-[var(--text-sub)] h-3.5">
          {{ node.load.load5.toFixed(2) }} / {{ node.load.load15.toFixed(2) }}
        </div>
        <SegmentedBar :percent="loadPercent" color="pink" />
      </div>
    </div>

    <!-- Real-time Network Speed + Cumulative Traffic -->
    <div v-if="(node.speed || node.traffic) && !compact" class="pt-2 border-t border-slate-100 dark:border-slate-700/60 space-y-2 tabular-nums">
      <div v-if="node.speed" class="grid grid-cols-2 gap-3">
        <!-- Up -->
        <div>
          <div class="flex items-baseline justify-between">
            <span class="text-[11px] text-blue-500 font-medium">{{ t('node.up') }}</span>
            <div>
              <span class="text-[15px] font-bold" :class="txFmt.colorClass">{{ txFmt.value }}</span>
              <span class="text-[10px] text-[var(--text-sub)] ml-0.5">{{ txFmt.unit }}</span>
            </div>
          </div>
          <div class="flex items-center justify-end gap-1 mt-0.5">
            <span
              v-for="(v, i) in (node.speed.tx_sparkline || []).slice(-3)"
              :key="i"
              class="w-1.5 h-1.5 rounded-full"
              :class="dotLevel(v)"
            />
            <span class="text-[10px] text-slate-400">{{ t('node.live') }}</span>
          </div>
        </div>
        <!-- Down -->
        <div>
          <div class="flex items-baseline justify-between">
            <span class="text-[11px] text-emerald-500 font-medium">{{ t('node.down') }}</span>
            <div>
              <span class="text-[15px] font-bold" :class="rxFmt.colorClass">{{ rxFmt.value }}</span>
              <span class="text-[10px] text-[var(--text-sub)] ml-0.5">{{ rxFmt.unit }}</span>
            </div>
          </div>
          <div class="flex items-center justify-end gap-1 mt-0.5">
            <span
              v-for="(v, i) in (node.speed.rx_sparkline || []).slice(-3)"
              :key="i"
              class="w-1.5 h-1.5 rounded-full"
              :class="dotLevel(v)"
            />
            <span class="text-[10px] text-slate-400">{{ t('node.live') }}</span>
          </div>
        </div>
      </div>

      <div v-if="node.traffic" class="grid grid-cols-2 gap-3 text-xs">
        <div class="flex items-center justify-between">
          <span class="text-[var(--text-sub)]">{{ t('node.outbound') }}</span>
          <span class="font-medium text-slate-700 dark:text-slate-200">{{ formatBytes(node.traffic.bytes_out) }}</span>
        </div>
        <div class="flex items-center justify-between">
          <span class="text-[var(--text-sub)]">{{ t('node.inbound') }}</span>
          <span class="font-medium text-slate-700 dark:text-slate-200">{{ formatBytes(node.traffic.bytes_in) }}</span>
        </div>
      </div>
    </div>

    <!-- Monthly Traffic Quota -->
    <div v-if="node.quota && !compact" class="space-y-1 text-[11px] tabular-nums">
      <div class="flex items-center justify-between text-[var(--text-sub)]">
        <span>
          <template v-if="node.quota.unlimited">{{ t('node.remainingInf') }}</template>
          <template v-else>
            {{ t('node.remaining', { val: formatBytesShort(node.quota.remaining_bytes) }) }}
            · {{ node.quota.reset_today ? t('node.resetToday') : t('node.resetInDays', { days: node.quota.days_until_reset }) }}
          </template>
        </span>
        <span class="text-slate-700 dark:text-slate-300 font-medium">
          {{ formatBytes(node.quota.used_bytes) }} / {{ node.quota.unlimited ? '∞' : formatBytes(node.quota.quota_bytes) }}
        </span>
      </div>
      <div class="h-1.5 w-full rounded-full bg-[var(--seg-empty)] overflow-hidden">
        <div
          class="h-full rounded-full transition-all"
          :class="node.quota.usage_pct >= 95 ? 'bg-red-500' : node.quota.usage_pct >= 80 ? 'bg-amber-400' : 'bg-emerald-500'"
          :style="{ width: `${node.quota.unlimited ? 0 : Math.min(100, node.quota.usage_pct)}%` }"
        />
      </div>
    </div>

    <!-- Three-Network (CT/CU/CM) Dual Latency + Loss Strips -->
    <div v-if="node.ping && node.ping.length > 0 && !compact" class="pt-2 border-t border-slate-100 dark:border-slate-700/60 space-y-2 tabular-nums">
      <div v-for="p in node.ping" :key="p.isp" class="space-y-1">
        <div class="grid grid-cols-[2.2rem_1fr_1fr] items-center gap-2 text-[11px]">
          <span class="text-[var(--text-sub)] font-medium">{{ ispLabel(p.isp) }}</span>
          <div class="flex items-center justify-end font-semibold" :class="pingLatencyColor(p)">
            <span v-if="p.latest_ms !== undefined && !p.timeout">{{ p.latest_ms.toFixed(0) }}<span class="text-[10px] font-normal ml-0.5">ms</span></span>
            <span v-else>—</span>
          </div>
          <div class="flex items-center justify-end font-semibold" :class="pingLossColor(p)">
            <span v-if="p.latest_loss !== undefined">{{ p.latest_loss.toFixed(1) }}%</span>
            <span v-else>—</span>
          </div>
        </div>
        <div class="grid grid-cols-[2.2rem_1fr_1fr] items-center gap-2">
          <span />
          <PingStrip :slots="p.history" mode="latency" :thresholds="thresholds" />
          <PingStrip :slots="p.history" mode="loss" :thresholds="thresholds" />
        </div>
      </div>
    </div>

    <!-- Footer: Uptime & Expiry + Price Badge -->
    <div
      v-if="node.uptime_sec !== undefined || node.expire_days !== undefined || node.price_label"
      class="pt-2 border-t border-slate-100 dark:border-slate-700/60 space-y-2 text-xs tabular-nums"
    >
      <div class="grid grid-cols-2 gap-3">
        <div v-if="node.uptime_sec !== undefined" class="flex items-center justify-between">
          <span class="text-[var(--text-sub)]">{{ t('node.uptime') }}</span>
          <span class="text-blue-600 dark:text-blue-400 font-medium">{{ formatUptime(node.uptime_sec) }}</span>
        </div>
        <div v-if="node.expire_days !== undefined || node.expired !== undefined" class="flex items-center justify-between">
          <span class="text-[var(--text-sub)]">{{ t('node.expire') }}</span>
          <span :class="expireBadge.cls">{{ expireBadge.text }}</span>
        </div>
      </div>
      <div v-if="node.price_label">
        <span class="inline-flex items-center px-2 py-0.5 rounded-full text-[11px] font-medium bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300 border border-emerald-200/70 dark:border-emerald-800/60">
          {{ localizePriceLabel(node.price_label) }}
        </span>
      </div>
    </div>
  </div>
</template>
