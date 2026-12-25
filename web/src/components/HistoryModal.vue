<script setup lang="ts">
import * as echarts from 'echarts'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiFetch } from '../api/client'
import type { NodeCardDTO } from '../types/probe'
import { formatBytes, localizeNodeName } from '../utils/format'

const { t, locale } = useI18n()

const props = defineProps<{ node: NodeCardDTO }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const rangeKeys = ['1h', '6h', '24h', '7d', '30d', '90d', '1y'] as const
const ranges = computed(() => rangeKeys.map((key) => ({ key, label: t(`history.ranges.${key}`) })))

const activeRange = ref('6h')
const loading = ref(false)
const error = ref('')
const lastData = ref<any>(null)

const cpuEl = ref<HTMLElement | null>(null)
const netEl = ref<HTMLElement | null>(null)
const pingEl = ref<HTMLElement | null>(null)
let charts: echarts.ECharts[] = []

function disposeCharts() {
  charts.forEach((c) => c.dispose())
  charts = []
}

function renderAll(data: any) {
  if (!data) return
  disposeCharts()
  renderResourceChart(data)
  renderNetChart(data)
  renderPingChart(data)
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await apiFetch(`/api/v1/public/nodes/${props.node.id}/history?range=${activeRange.value}`)
    lastData.value = data
    await nextTick()
    renderAll(data)
  } catch (e: any) {
    error.value = e.message || t('common.loadFailed')
  } finally {
    loading.value = false
  }
}

function toPairs(series: any[]): [number, number][] {
  if (!series || !series.length || !series[0].points) return []
  return series[0].points.map((p: any) => [p.ts * 1000, Number(p.v.toFixed(2))])
}

function renderResourceChart(data: any) {
  if (!cpuEl.value) return
  const c = echarts.init(cpuEl.value)
  charts.push(c)
  const cpuPairs = toPairs(data.cpu)
  const memTotal = data.mem_total?.[0]?.points?.[0]?.v || 0
  const memPairs = (data.mem_used?.[0]?.points || []).map((p: any) => [
    p.ts * 1000,
    memTotal > 0 ? Number(((p.v / memTotal) * 100).toFixed(2)) : 0
  ])
  c.setOption({
    title: { text: t('history.cpuMemChart'), textStyle: { fontSize: 13 } },
    tooltip: { trigger: 'axis' },
    legend: { right: 10 },
    grid: { left: 45, right: 20, top: 38, bottom: 28 },
    xAxis: { type: 'time' },
    yAxis: { type: 'value', min: 0, max: 100 },
    series: [
      { name: t('history.cpuSeries'), type: 'line', showSymbol: false, smooth: true, data: cpuPairs, itemStyle: { color: '#3b82f6' } },
      { name: t('history.memSeries'), type: 'line', showSymbol: false, smooth: true, data: memPairs, itemStyle: { color: '#a855f7' } }
    ]
  })
}

function renderNetChart(data: any) {
  if (!netEl.value) return
  const c = echarts.init(netEl.value)
  charts.push(c)
  c.setOption({
    title: { text: t('history.netChart'), textStyle: { fontSize: 13 } },
    tooltip: {
      trigger: 'axis',
      valueFormatter: (v: any) => `${formatBytes(Number(v))}/s`
    },
    legend: { right: 10 },
    grid: { left: 60, right: 20, top: 38, bottom: 28 },
    xAxis: { type: 'time' },
    yAxis: { type: 'value', axisLabel: { formatter: (v: number) => formatBytes(v, 0) } },
    series: [
      { name: t('history.upSeries'), type: 'line', showSymbol: false, smooth: true, data: toPairs(data.net_tx), itemStyle: { color: '#3b82f6' } },
      { name: t('history.downSeries'), type: 'line', showSymbol: false, smooth: true, data: toPairs(data.net_rx), itemStyle: { color: '#10b981' } }
    ]
  })
}

function renderPingChart(data: any) {
  if (!pingEl.value) return
  const c = echarts.init(pingEl.value)
  charts.push(c)
  const colorMap: Record<string, string> = { CT: '#3b82f6', CU: '#f59e0b', CM: '#10b981' }
  const series = (data.ping_latency || []).map((s: any) => {
    const isp = s.labels?.isp || ''
    const target = s.labels?.target || isp
    return {
      name: `${isp} ${target}`,
      type: 'line',
      showSymbol: false,
      smooth: true,
      itemStyle: colorMap[isp] ? { color: colorMap[isp] } : undefined,
      data: (s.points || []).map((p: any) => [p.ts * 1000, Number(p.v.toFixed(1))])
    }
  })
  c.setOption({
    title: { text: t('history.pingChart'), textStyle: { fontSize: 13 } },
    tooltip: { trigger: 'axis' },
    legend: { right: 10 },
    grid: { left: 45, right: 20, top: 38, bottom: 28 },
    xAxis: { type: 'time' },
    yAxis: { type: 'value' },
    series
  })
}

watch(activeRange, load)
watch(locale, () => renderAll(lastData.value))
onMounted(load)
onBeforeUnmount(disposeCharts)
</script>

<template>
  <div class="fixed inset-0 bg-black/50 z-50 flex items-center justify-center p-4" @click.self="emit('close')">
    <div class="probe-card rounded-2xl w-full max-w-4xl max-h-[90vh] overflow-y-auto p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 dark:border-slate-700 pb-3">
        <div>
          <h2 class="text-base font-bold">{{ t('history.title', { name: localizeNodeName(node.name) }) }}</h2>
          <p class="text-xs text-[var(--text-sub)]">{{ t('history.subtitle') }}</p>
        </div>
        <div class="flex items-center gap-1.5">
          <button
            v-for="r in ranges"
            :key="r.key"
            class="px-2.5 py-1 rounded-lg text-xs font-medium transition-colors"
            :class="activeRange === r.key ? 'bg-blue-600 text-white' : 'bg-slate-100 dark:bg-slate-700 text-slate-600 dark:text-slate-200 hover:bg-slate-200'"
            @click="activeRange = r.key"
          >
            {{ r.label }}
          </button>
          <button class="ml-2 px-2 py-1 text-slate-400 hover:text-slate-700" @click="emit('close')">✕</button>
        </div>
      </div>

      <div v-if="error" class="text-sm text-red-500 py-8 text-center">{{ error }}</div>
      <div v-else class="space-y-4">
        <div v-if="loading" class="text-xs text-[var(--text-sub)] text-center py-2">{{ t('history.loading') }}</div>
        <div ref="cpuEl" class="w-full h-56" />
        <div ref="netEl" class="w-full h-56" />
        <div ref="pingEl" class="w-full h-56" />
      </div>
    </div>
  </div>
</template>
