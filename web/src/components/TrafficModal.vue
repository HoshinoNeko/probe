<script setup lang="ts">
import * as echarts from 'echarts'
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { apiFetch } from '../api/client'
import { formatBytes } from '../utils/format'

const emit = defineEmits<{ (e: 'close'): void }>()
const days = ref(30)
const chartEl = ref<HTMLElement | null>(null)
const error = ref('')
let chart: echarts.ECharts | null = null

async function load() {
  error.value = ''
  try {
    const res = await apiFetch(`/api/v1/public/traffic/stats?days=${days.value}`)
    await nextTick()
    if (!chartEl.value) return
    chart?.dispose()
    chart = echarts.init(chartEl.value)
    const daily = res.daily || []
    chart.setOption({
      tooltip: {
        trigger: 'axis',
        axisPointer: { type: 'shadow' },
        valueFormatter: (v: any) => formatBytes(Number(v))
      },
      legend: { top: 0 },
      grid: { left: 65, right: 20, top: 35, bottom: 30 },
      xAxis: { type: 'category', data: daily.map((d: any) => d.date) },
      yAxis: { type: 'value', axisLabel: { formatter: (v: number) => formatBytes(v, 0) } },
      series: [
        { name: '出站', type: 'bar', stack: 'total', data: daily.map((d: any) => d.bytes_out), itemStyle: { color: '#3b82f6' } },
        { name: '入站', type: 'bar', stack: 'total', data: daily.map((d: any) => d.bytes_in), itemStyle: { color: '#10b981' } }
      ]
    })
  } catch (e: any) {
    error.value = e.message || '加载流量统计失败'
  }
}

watch(days, load)
onMounted(load)
onBeforeUnmount(() => chart?.dispose())
</script>

<template>
  <div class="fixed inset-0 bg-black/50 z-50 flex items-center justify-center p-4" @click.self="emit('close')">
    <div class="probe-card rounded-2xl w-full max-w-3xl p-5 space-y-4">
      <div class="flex items-center justify-between border-b border-slate-100 dark:border-slate-700 pb-3">
        <h2 class="text-base font-bold">每日流量统计（永久日汇总）</h2>
        <div class="flex items-center gap-1.5">
          <button
            v-for="d in [7, 30, 90]"
            :key="d"
            class="px-2.5 py-1 rounded-lg text-xs font-medium"
            :class="days === d ? 'bg-blue-600 text-white' : 'bg-slate-100 dark:bg-slate-700'"
            @click="days = d"
          >
            最近 {{ d }} 天
          </button>
          <button class="ml-2 text-slate-400 hover:text-slate-700" @click="emit('close')">✕</button>
        </div>
      </div>
      <div v-if="error" class="text-sm text-red-500 text-center py-8">{{ error }}</div>
      <div v-else ref="chartEl" class="w-full h-72" />
    </div>
  </div>
</template>
