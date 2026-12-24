<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(defineProps<{
  percent: number
  color?: 'blue' | 'purple' | 'orange' | 'pink' | 'green'
  segments?: number
}>(), {
  color: 'blue',
  segments: 20
})

const filled = computed(() => {
  const clamped = Math.max(0, Math.min(100, props.percent || 0))
  return Math.round((clamped / 100) * props.segments)
})

const fillClass = computed(() => {
  switch (props.color) {
    case 'blue': return 'bg-blue-500'
    case 'purple': return 'bg-purple-500'
    case 'orange': return 'bg-orange-500'
    case 'pink': return 'bg-pink-500'
    case 'green': return 'bg-emerald-500'
  }
})
</script>

<template>
  <div class="flex items-center gap-[2px] h-2 w-full">
    <span
      v-for="i in segments"
      :key="i"
      class="flex-1 h-full rounded-[1.5px] transition-colors duration-200"
      :class="i <= filled ? fillClass : 'bg-[var(--seg-empty)]'"
    />
  </div>
</template>
