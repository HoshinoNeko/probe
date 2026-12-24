<script setup lang="ts">
import { computed } from 'vue'
import type { PingSlot, Thresholds } from '../types/probe'

const props = withDefaults(defineProps<{
  slots: PingSlot[]
  mode: 'latency' | 'loss'
  thresholds: Thresholds
  count?: number
}>(), {
  count: 24
})

const padded = computed<(PingSlot | null)[]>(() => {
  const src = props.slots || []
  const slice = src.slice(-props.count)
  const padLen = Math.max(0, props.count - slice.length)
  return [...Array(padLen).fill(null), ...slice]
})

function slotColor(slot: PingSlot | null): string {
  if (!slot || slot.missing) return 'bg-slate-200 dark:bg-slate-700'
  if (slot.timeout) return 'bg-red-500'
  if (props.mode === 'latency') {
    if (slot.ms > props.thresholds.ping_latency_red) return 'bg-red-500'
    if (slot.ms >= props.thresholds.ping_latency_yellow) return 'bg-amber-400'
    return 'bg-emerald-500'
  } else {
    if (slot.loss > props.thresholds.ping_loss_red) return 'bg-red-500'
    if (slot.loss >= props.thresholds.ping_loss_yellow) return 'bg-amber-400'
    return 'bg-emerald-500'
  }
}

function slotTitle(slot: PingSlot | null): string {
  if (!slot || slot.missing) return '无数据'
  const t = slot.ts ? new Date(slot.ts * 1000).toLocaleTimeString() : ''
  if (slot.timeout) return `${t} 超时 (丢包 100%)`
  return `${t} 延迟 ${slot.ms.toFixed(1)}ms · 丢包 ${slot.loss.toFixed(1)}%`
}
</script>

<template>
  <div class="flex items-center gap-[1.5px] h-2.5 w-full">
    <span
      v-for="(slot, idx) in padded"
      :key="idx"
      :title="slotTitle(slot)"
      class="flex-1 h-full rounded-[1.5px] transition-colors"
      :class="slotColor(slot)"
    />
  </div>
</template>
