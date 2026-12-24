<script setup lang="ts">
import * as echarts from 'echarts'
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { apiFetch } from '../api/client'
import type { NodeCardDTO } from '../types/probe'
import { formatBytes } from '../utils/format'

const props = defineProps<{ node: NodeCardDTO }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const ranges = [
  { key: '1h', label: '1小时' },
  { key: '6h', label: '6小时' },
  { key: '24h', label: '24小时' },
  { key: '7d', label: '7天' },
  { key: '30d', label: '30天' },
  { key: '90d', label: '90天' },
  { key: '1y', label: '1年' }
]

const activeRange = ref('6h')
const loading = ref(false)
const error = ref('')

const cpuEl = ref<HTMLElement | null>(null)
const netEl = ref<HTMLElement | null>(null)
const pingEl = ref<HTMLElement | null>(null)
let charts: echarts.ECharts[] = []

function disposeCharts() {
  charts.forEach((c) => c.dispose())
  charts = []
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await apiFetch(`/api/v1/public/nodes/${props.node.id}/history?range=${activeRange.value}`)
    await nextTick()
    disposeCharts()
    renderResourceChart(data)
    renderNetChart(data)
    renderPingChart(data)
  } catch (e: any) {
    error.value = e.message || '加载失败'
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
    title: { text: 'CPU / 内存占用 (%)', textStyle: { fontSize: 13 } },
    tooltip: { trigger: 'axis' },
    legend: { right: 10 },
    grid: { left: 45, right: 20, top: 38, bottom: 28 },
    xAxis: { type: 'time' },
    yAxis: { type: 'value', min: 0, max: 100 },
    series: [
      { name: 'CPU %', type: 'line', showSymbol: false, smooth: true, data: cpuPairs, itemStyle: { color: '#3b82f6' } },
      { name: '内存 %', type: 'line', showSymbol: false, smooth: true, data: memPairs, itemStyle: { color: '#a855f7' } }
    ]
  })
}

function renderNetChart(data: any) {
  if (!netEl.value) return
  const c = echarts.init(netEl.value)
  charts.push(c)
  c.setOption({
    title: { text: '实时网速 (Bytes/s)', textStyle: { fontSize: 13 } },
    tooltip: {
      trigger: 'axis',
      valueFormatter: (v: any) => `${formatBytes(Number(v))}/s`
    },
    legend: { right: 10 },
    grid: { left: 60, right: 20, top: 38, bottom: 28 },
    xAxis: { type: 'time' },
    yAxis: { type: 'value', axisLabel: { formatter: (v: number) => formatBytes(v, 0) } },
    series: [
      { name: '上行', type: 'line', showSymbol: false, smooth: true, data: toPairs(data.net_tx), itemStyle: { color: '#3b82f6' } },
      { name: '下行', type: 'line', showSymbol: false, smooth: true, data: toPairs(data.net_rx), itemStyle: { color: '#10b981' } }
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
    title: { text: '三网延迟 (ms)', textStyle: { fontSize: 13 } },
    tooltip: { trigger: 'axis' },
    legend: { right: 10 },
    grid: { left: 45, right: 20, top: 38, bottom: 28 },
    xAxis: { type: 'time' },
    yAxis: { type: 'value' },
    series
  })
}

watch(activeRange, load)
onMounted(load)
onBeforeUnmount(disposeCharts)
</script>

<template>
  <div class="fixed inset-0 bg-black/50 z-50 flex items-center justify-center p-4" @click.self="emit('close')">
    <div class="probe-card rounded-2xl w-full max-w-4xl max-h-[90vh] overflow-y-auto p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 dark:border-slate-700 pb-3">
        <div>
          <h2 class="text-base font-bold">{{ node.name }} · 历史监控图表</h2>
          <p class="text-xs text-[var(--text-sub)]">≤ 7 天查询热库 (10s 精度)，&gt; 7 天自动路由至归档库 (5m 降采样)</p>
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
        <div v-if="loading" class="text-xs text-[var(--text-sub)] text-center py-2">加载历史数据中...</div>
        <div ref="cpuEl" class="w-full h-56" />
        <div ref="netEl" class="w-full h-56" />
        <div ref="pingEl" class="w-full h-56" />
      </div>
    </div>
  </div>
</template>
