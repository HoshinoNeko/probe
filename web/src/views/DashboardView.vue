<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { apiFetch, ProbeWS } from '../api/client'
import HistoryModal from '../components/HistoryModal.vue'
import LangToggle from '../components/LangToggle.vue'
import NodeCard from '../components/NodeCard.vue'
import OverviewCards from '../components/OverviewCards.vue'
import TrafficModal from '../components/TrafficModal.vue'
import type { DashboardSnapshot, NodeCardDTO, Thresholds } from '../types/probe'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const guestDisabled = ref(false)
const wsConnected = ref(false)
const snapshot = ref<DashboardSnapshot>({
  ts: 0,
  site_title: '@probe',
  is_admin: false,
  overview: {},
  nodes: []
})
const thresholds = ref<Thresholds>({
  ping_latency_yellow: 150,
  ping_latency_red: 300,
  ping_loss_yellow: 1,
  ping_loss_red: 10
})

const currency = ref(localStorage.getItem('probe_currency') || 'CNY')
const compact = ref(localStorage.getItem('probe_compact') === '1')
const dark = ref(localStorage.getItem('probe_dark') === '1')

const selectedCountries = ref<string[]>(
  typeof route.query.country === 'string' && route.query.country
    ? route.query.country.split(',').filter(Boolean)
    : []
)
const sortBy = ref(String(route.query.sort || 'default'))
const sortDir = ref<'asc' | 'desc'>(route.query.dir === 'desc' ? 'desc' : 'asc')

const historyNode = ref<NodeCardDTO | null>(null)
const showTrafficModal = ref(false)

const sortOptions = computed(() => [
  { value: 'default', label: t('sort.default') },
  { value: 'name', label: t('sort.name') },
  { value: 'cpu', label: t('sort.cpu') },
  { value: 'memory', label: t('sort.memory') },
  { value: 'disk', label: t('sort.disk') },
  { value: 'tx', label: t('sort.tx') },
  { value: 'rx', label: t('sort.rx') },
  { value: 'quota', label: t('sort.quota') },
  { value: 'ping', label: t('sort.ping') },
  { value: 'uptime', label: t('sort.uptime') },
  { value: 'expire', label: t('sort.expire') },
  { value: 'price', label: t('sort.price') }
])

const countryCounts = computed(() => {
  const map = new Map<string, number>()
  for (const n of snapshot.value.nodes) {
    if (!n.country_code) continue
    map.set(n.country_code, (map.get(n.country_code) || 0) + 1)
  }
  return Array.from(map.entries()).map(([code, count]) => ({ code, count }))
})

function avgPing(n: NodeCardDTO): number {
  const vals = (n.ping || []).map((p) => p.latest_ms).filter((v): v is number => v !== undefined)
  if (!vals.length) return 999999
  return vals.reduce((a, b) => a + b, 0) / vals.length
}

const filteredNodes = computed(() => {
  let list = snapshot.value.nodes.slice()
  if (selectedCountries.value.length > 0) {
    const set = new Set(selectedCountries.value)
    list = list.filter((n) => n.country_code && set.has(n.country_code))
  }
  const dir = sortDir.value === 'asc' ? 1 : -1
  list.sort((a, b) => {
    switch (sortBy.value) {
      case 'name': return a.name.localeCompare(b.name) * dir
      case 'cpu': return ((a.cpu?.usage_pct ?? -1) - (b.cpu?.usage_pct ?? -1)) * dir
      case 'memory': return ((a.memory?.usage_pct ?? -1) - (b.memory?.usage_pct ?? -1)) * dir
      case 'disk': return ((a.disk?.usage_pct ?? -1) - (b.disk?.usage_pct ?? -1)) * dir
      case 'tx': return ((a.speed?.tx_bps ?? -1) - (b.speed?.tx_bps ?? -1)) * dir
      case 'rx': return ((a.speed?.rx_bps ?? -1) - (b.speed?.rx_bps ?? -1)) * dir
      case 'quota': return ((a.quota?.usage_pct ?? -1) - (b.quota?.usage_pct ?? -1)) * dir
      case 'ping': return (avgPing(a) - avgPing(b)) * dir
      case 'uptime': return ((a.uptime_sec ?? -1) - (b.uptime_sec ?? -1)) * dir
      case 'expire': return ((a.expire_days ?? 999999) - (b.expire_days ?? 999999)) * dir
      case 'price': return ((a.price_cents ?? -1) - (b.price_cents ?? -1)) * dir
      default: return (a.sort_order - b.sort_order || a.id - b.id) * dir
    }
  })
  return list
})

function toggleCountry(code: string) {
  const idx = selectedCountries.value.indexOf(code)
  if (idx >= 0) selectedCountries.value.splice(idx, 1)
  else selectedCountries.value.push(code)
}

function toggleCompact() {
  compact.value = !compact.value
  localStorage.setItem('probe_compact', compact.value ? '1' : '0')
}

function toggleDark() {
  dark.value = !dark.value
  localStorage.setItem('probe_dark', dark.value ? '1' : '0')
  document.documentElement.classList.toggle('dark', dark.value)
}

watch([selectedCountries, sortBy, sortDir], () => {
  router.replace({
    query: {
      ...(selectedCountries.value.length ? { country: selectedCountries.value.join(',') } : {}),
      ...(sortBy.value !== 'default' ? { sort: sortBy.value } : {}),
      ...(sortDir.value === 'desc' ? { dir: 'desc' } : {})
    }
  })
}, { deep: true })

const ws = new ProbeWS(
  (data: DashboardSnapshot) => {
    snapshot.value = data
    if (data.site_title) document.title = data.site_title
  },
  (connected) => {
    wsConnected.value = connected
  }
)

function changeCurrency(code: string) {
  currency.value = code
  localStorage.setItem('probe_currency', code)
  ws.setCurrency(code)
}

async function resetAllTraffic() {
  if (!confirm(t('overview.resetTrafficConfirm'))) return
  try {
    await apiFetch('/api/v1/admin/traffic/reset-all', { method: 'POST' })
  } catch (e: any) {
    alert(e.message)
  }
}

onMounted(async () => {
  document.documentElement.classList.toggle('dark', dark.value)
  try {
    const boot = await apiFetch(`/api/v1/public/bootstrap?currency=${encodeURIComponent(currency.value)}`)
    if (!boot.guest_enabled && !boot.is_admin) {
      guestDisabled.value = true
      router.replace('/login')
      return
    }
    if (boot.snapshot) {
      snapshot.value = boot.snapshot
      if (boot.snapshot.site_title) document.title = boot.snapshot.site_title
    }
    if (boot.thresholds) thresholds.value = boot.thresholds
    ws.connect(currency.value)
  } catch (e) {
    console.error(e)
  }
})

onBeforeUnmount(() => ws.close())
</script>

<template>
  <div v-if="!guestDisabled" class="min-h-dvh max-w-[1440px] mx-auto px-3.5 sm:px-6 py-4 space-y-3.5 sm:space-y-4">
    <!-- Topbar -->
    <header class="flex items-center justify-between gap-2">
      <div class="flex items-center gap-2 min-w-0">
        <span class="text-base font-bold tracking-tight text-[var(--text-main)] truncate">{{ snapshot.site_title }}</span>
        <span
          class="w-2 h-2 rounded-full shrink-0"
          :class="wsConnected ? 'bg-emerald-500' : 'bg-amber-400 animate-pulse'"
          :title="wsConnected ? t('nav.wsConnected') : t('nav.wsReconnecting')"
        />
      </div>
      <div class="flex items-center gap-2 shrink-0">
        <LangToggle />
        <button
          type="button"
          class="w-8 h-8 rounded-full probe-card flex items-center justify-center text-[var(--text-sub)] hover:text-[var(--text-main)] text-xs transition-colors"
          :title="dark ? t('nav.lightMode') : t('nav.darkMode')"
          @click="toggleDark"
        >
          {{ dark ? '☀️' : '🌙' }}
        </button>
        <button
          type="button"
          class="w-8 h-8 rounded-full probe-card flex items-center justify-center text-[var(--text-sub)] hover:text-[var(--text-main)] text-xs font-bold transition-colors"
          :title="compact ? t('nav.expandCards') : t('nav.compactMode')"
          @click="toggleCompact"
        >
          {{ compact ? '>' : '<' }}
        </button>
        <RouterLink
          :to="snapshot.is_admin ? '/admin' : '/login'"
          class="px-3.5 h-8 rounded-full probe-card inline-flex items-center text-xs font-medium text-[var(--text-main)] hover:border-blue-500 transition-colors whitespace-nowrap"
        >
          {{ snapshot.is_admin ? t('nav.adminPanel') : t('nav.login') }}
        </RouterLink>
      </div>
    </header>

    <!-- 4 Global Overview Cards -->
    <OverviewCards
      :overview="snapshot.overview"
      :currency="currency"
      @change-currency="changeCurrency"
      @open-traffic="showTrafficModal = true"
      @reset-traffic="resetAllTraffic"
    />

    <!-- Country Filter + Sort Bar -->
    <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
      <div v-if="countryCounts.length > 0" class="probe-card rounded-2xl px-3 py-2 flex flex-wrap items-center gap-1.5 flex-1">
        <button
          v-for="c in countryCounts"
          :key="c.code"
          type="button"
          class="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg text-xs font-medium transition-colors border"
          :class="
            selectedCountries.includes(c.code)
              ? 'bg-blue-500/12 border-blue-500 text-blue-600 dark:text-blue-300'
              : 'bg-[var(--bg-subtle)] border-transparent text-[var(--text-main)] hover:border-[var(--border-card)]'
          "
          @click="toggleCountry(c.code)"
        >
          <span class="fi rounded-[2px]" :class="`fi-${c.code.toLowerCase()}`" />
          <span>{{ c.code }}</span>
          <span class="text-[11px] text-[var(--text-sub)] tabular-nums">{{ c.count }}</span>
        </button>
        <button
          v-if="selectedCountries.length > 0"
          type="button"
          class="ml-auto text-xs text-blue-500 hover:underline px-1.5 py-0.5"
          @click="selectedCountries = []"
        >
          {{ t('common.clear') }}
        </button>
      </div>

      <div class="flex items-center justify-end gap-2 shrink-0">
        <select
          v-model="sortBy"
          class="probe-card rounded-xl pl-3 pr-7 py-1.5 text-xs text-[var(--text-main)] outline-none cursor-pointer"
          style="background-image: url(&quot;data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' fill='none' viewBox='0 0 20 20'%3E%3Cpath stroke='%2364748b' stroke-linecap='round' stroke-linejoin='round' stroke-width='1.5' d='M6 8l4 4 4-4'/%3E%3C/svg%3E&quot;); background-position: right 0.4rem center; background-repeat: no-repeat; background-size: 1rem 1rem;"
        >
          <option v-for="o in sortOptions" :key="o.value" :value="o.value">⇅ {{ o.label }}</option>
        </select>
        <button
          v-if="sortBy !== 'default'"
          type="button"
          class="probe-card rounded-xl px-2.5 py-1.5 text-xs text-[var(--text-main)] whitespace-nowrap"
          @click="sortDir = sortDir === 'asc' ? 'desc' : 'asc'"
        >
          {{ sortDir === 'asc' ? t('sort.asc') : t('sort.desc') }}
        </button>
      </div>
    </div>

    <!-- Node Grid (4 / 2 / 1 columns) -->
    <div v-if="filteredNodes.length > 0" class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-3.5 items-start">
      <NodeCard
        v-for="n in filteredNodes"
        :key="n.id"
        :node="n"
        :thresholds="thresholds"
        :compact="compact"
        @open-history="(node) => (historyNode = node)"
      />
    </div>
    <div v-else class="probe-card rounded-2xl py-16 text-center text-sm text-[var(--text-sub)]">
      {{ t('sort.noVisibleNodes') }}
    </div>

    <!-- Modals -->
    <HistoryModal v-if="historyNode" :node="historyNode" @close="historyNode = null" />
    <TrafficModal v-if="showTrafficModal" @close="showTrafficModal = false" />
  </div>
</template>
