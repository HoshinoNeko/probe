<script setup lang="ts">
import { computed, ref } from 'vue'
import type { OverviewDTO } from '../types/probe'
import { currencySymbol, formatBytes, formatSpeed } from '../utils/format'

const props = defineProps<{
  overview: OverviewDTO
  currency: string
}>()

const emit = defineEmits<{
  (e: 'change-currency', code: string): void
  (e: 'open-traffic'): void
  (e: 'reset-traffic'): void
}>()

const currencies = ['CNY', 'USD', 'EUR', 'HKD', 'JPY', 'GBP', 'SGD']
const showCurrencyMenu = ref(false)
const showAssetDetail = ref(false)

const totalSpeed = computed(() => formatSpeed(props.overview.bandwidth?.total_bps))
const txSpeed = computed(() => formatSpeed(props.overview.bandwidth?.tx_bps))
const rxSpeed = computed(() => formatSpeed(props.overview.bandwidth?.rx_bps))

const loadBadge = computed(() => {
  switch (props.overview.bandwidth?.load_level) {
    case 'high': return { text: '重载', cls: 'text-red-500 bg-red-500/10' }
    case 'medium': return { text: '中载', cls: 'text-amber-500 bg-amber-500/10' }
    default: return { text: '轻载', cls: 'text-blue-500 bg-blue-500/10' }
  }
})

function selectCurrency(code: string) {
  showCurrencyMenu.value = false
  emit('change-currency', code)
}
</script>

<template>
  <div class="grid grid-cols-2 lg:grid-cols-4 gap-2.5 sm:gap-3.5">
    <!-- 1. 在线节点 -->
    <div v-if="overview.online" class="probe-card rounded-2xl p-3.5 sm:p-4 flex flex-col justify-between min-h-[96px] sm:min-h-[108px]">
      <div class="text-xs text-[var(--text-sub)] font-medium">在线节点</div>
      <div class="flex items-baseline gap-1 mt-1 tabular-nums">
        <span class="text-xl sm:text-2xl font-bold text-[var(--text-main)]">{{ overview.online.online }}</span>
        <span class="text-xs sm:text-sm text-[var(--text-sub)]">/ {{ overview.online.total }}</span>
      </div>
      <div class="flex items-center gap-0.5 sm:gap-1 mt-2.5 h-2">
        <span
          v-for="bar in overview.online.bars"
          :key="bar.id"
          :title="`${bar.name}: ${bar.status === 'online' ? '在线' : bar.status === 'anomaly' ? '异常' : '离线'}`"
          class="flex-1 h-full rounded-[2px] transition-colors"
          :class="bar.status === 'online' ? 'bg-emerald-500' : 'bg-red-400'"
        />
        <span v-if="!overview.online.bars?.length" class="flex-1 h-full rounded-[2px] bg-[var(--seg-empty)]" />
      </div>
    </div>

    <!-- 2. 实时带宽 -->
    <div v-if="overview.bandwidth" class="probe-card rounded-2xl p-3.5 sm:p-4 flex flex-col justify-between min-h-[96px] sm:min-h-[108px]">
      <div class="flex items-center justify-between gap-1">
        <span class="text-xs text-[var(--text-sub)] font-medium">实时带宽</span>
        <span class="px-1.5 py-0.5 rounded-md text-[10px] font-medium shrink-0" :class="loadBadge.cls">{{ loadBadge.text }}</span>
      </div>
      <div class="flex items-baseline gap-1 mt-1 tabular-nums">
        <span class="text-xl sm:text-2xl font-bold" :class="totalSpeed.colorClass">{{ totalSpeed.value }}</span>
        <span class="text-[11px] sm:text-xs text-[var(--text-sub)]">{{ totalSpeed.unit }}</span>
      </div>
      <div class="mt-2 text-[11px] sm:text-xs text-[var(--text-sub)] tabular-nums truncate">
        ↑ {{ txSpeed.value }}{{ txSpeed.unit }} · ↓ {{ rxSpeed.value }}{{ rxSpeed.unit }}
      </div>
    </div>

    <!-- 3. 累计流量 -->
    <div v-if="overview.traffic" class="probe-card rounded-2xl p-3.5 sm:p-4 flex flex-col justify-between min-h-[96px] sm:min-h-[108px]">
      <div class="flex items-center justify-between">
        <span class="text-xs text-[var(--text-sub)] font-medium">累计流量</span>
        <button
          type="button"
          title="查看流量统计图表"
          class="w-6 h-6 rounded-lg flex items-center justify-center text-[var(--text-sub)] hover:text-[var(--text-main)] hover:bg-[var(--bg-subtle)] transition-colors"
          @click="emit('open-traffic')"
        >
          <svg viewBox="0 0 20 20" class="w-4 h-4 fill-current">
            <rect x="3" y="10" width="3" height="7" rx="1" />
            <rect x="8.5" y="6" width="3" height="11" rx="1" />
            <rect x="14" y="3" width="3" height="14" rx="1" />
          </svg>
        </button>
      </div>
      <div class="text-xl sm:text-2xl font-bold text-[var(--text-main)] mt-1 tabular-nums truncate">
        {{ formatBytes(overview.traffic.total_bytes) }}
      </div>
      <div class="flex items-center justify-between gap-1 mt-2 text-[11px] sm:text-xs text-[var(--text-sub)] tabular-nums">
        <span class="truncate">↑ {{ formatBytes(overview.traffic.bytes_out, 1) }} · ↓ {{ formatBytes(overview.traffic.bytes_in, 1) }}</span>
        <button
          v-if="overview.traffic.can_reset"
          type="button"
          class="shrink-0 text-blue-500 hover:text-blue-400 font-medium px-1.5 py-0.5 rounded hover:bg-blue-500/10 transition-colors"
          @click="emit('reset-traffic')"
        >
          重置
        </button>
      </div>
    </div>

    <!-- 4. 资产概览 -->
    <div
      v-if="overview.assets"
      class="probe-card rounded-2xl p-3.5 sm:p-4 flex flex-col justify-between min-h-[96px] sm:min-h-[108px] relative"
      @mouseenter="showAssetDetail = true"
      @mouseleave="showAssetDetail = false"
    >
      <div class="flex items-center justify-between">
        <span class="text-xs text-[var(--text-sub)] font-medium">资产概览</span>
        <div class="relative">
          <button
            type="button"
            class="w-6 h-6 rounded-full border border-[var(--border-card)] bg-[var(--bg-subtle)] text-[11px] font-medium flex items-center justify-center text-[var(--text-sub)] hover:text-[var(--text-main)] transition-colors"
            title="切换基准币种"
            @click.stop="showCurrencyMenu = !showCurrencyMenu"
          >
            {{ currencySymbol(overview.assets.currency || currency) }}
          </button>
          <div
            v-if="showCurrencyMenu"
            class="absolute right-0 mt-1 w-24 probe-card rounded-xl shadow-lg py-1 z-30"
          >
            <button
              v-for="c in currencies"
              :key="c"
              type="button"
              class="w-full px-3 py-1.5 text-left text-xs hover:bg-[var(--bg-subtle)] flex justify-between"
              :class="c === (overview.assets.currency || currency) ? 'font-bold text-blue-500' : ''"
              @click="selectCurrency(c)"
            >
              <span>{{ c }}</span>
              <span>{{ currencySymbol(c) }}</span>
            </button>
          </div>
        </div>
      </div>

      <div class="mt-1 tabular-nums truncate">
        <div v-if="overview.assets.calculating" class="text-xl sm:text-2xl font-bold text-[var(--text-main)]">
          计算中
        </div>
        <div v-else class="text-xl sm:text-2xl font-bold text-[var(--text-main)] truncate">
          {{ currencySymbol(overview.assets.currency) }}{{ overview.assets.annual_total.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 }) }}
          <span class="text-[11px] font-normal text-[var(--text-sub)]">/年</span>
        </div>
      </div>

      <div class="flex items-center justify-between gap-1 mt-2 text-[11px] sm:text-xs text-[var(--text-sub)] tabular-nums">
        <span v-if="overview.assets.stale" class="text-amber-500 truncate">汇率过期</span>
        <span v-else class="truncate">实时汇率</span>
        <span v-if="!overview.assets.calculating" class="shrink-0">
          月均 {{ currencySymbol(overview.assets.currency) }}{{ overview.assets.monthly_avg.toFixed(2) }}
        </span>
      </div>

      <!-- Hover asset breakdown -->
      <div
        v-if="showAssetDetail && !overview.assets.calculating"
        class="hidden sm:block absolute left-0 right-0 top-full mt-1.5 probe-card rounded-xl p-3 text-xs shadow-lg z-20 space-y-1 tabular-nums"
      >
        <div class="flex justify-between">
          <span class="text-[var(--text-sub)]">年化总成本</span>
          <span class="font-semibold">{{ currencySymbol(overview.assets.currency) }}{{ overview.assets.annual_total.toFixed(2) }}</span>
        </div>
        <div class="flex justify-between">
          <span class="text-[var(--text-sub)]">月均成本</span>
          <span class="font-semibold">{{ currencySymbol(overview.assets.currency) }}{{ overview.assets.monthly_avg.toFixed(2) }}</span>
        </div>
        <div class="flex justify-between">
          <span class="text-[var(--text-sub)]">剩余价值估算</span>
          <span class="font-semibold text-emerald-500">{{ currencySymbol(overview.assets.currency) }}{{ overview.assets.remaining_value.toFixed(2) }}</span>
        </div>
        <div class="flex justify-between">
          <span class="text-[var(--text-sub)]">已计价节点</span>
          <span>{{ overview.assets.priced_count }} 台</span>
        </div>
      </div>
    </div>
  </div>
</template>
