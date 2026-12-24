<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ osId?: string }>()

const info = computed(() => {
  const raw = (props.osId || 'linux').toLowerCase()
  if (raw.includes('openwrt') || raw.includes('immortalwrt') || raw.includes('lede')) return { id: 'openwrt', label: 'OpenWrt', color: '#00b5e2' }
  if (raw.includes('alpine')) return { id: 'alpine', label: 'Alpine Linux', color: '#0d597f' }
  if (raw.includes('ubuntu')) return { id: 'ubuntu', label: 'Ubuntu', color: '#e95420' }
  if (raw.includes('debian')) return { id: 'debian', label: 'Debian', color: '#d70a53' }
  if (raw.includes('rocky')) return { id: 'rocky', label: 'Rocky Linux', color: '#10b981' }
  if (raw.includes('alma')) return { id: 'almalinux', label: 'AlmaLinux', color: '#2563eb' }
  if (raw.includes('centos')) return { id: 'centos', label: 'CentOS', color: '#932279' }
  if (raw.includes('fedora')) return { id: 'fedora', label: 'Fedora', color: '#294172' }
  if (raw.includes('arch')) return { id: 'arch', label: 'Arch Linux', color: '#1793d1' }
  if (raw.includes('synology') || raw.includes('dsm')) return { id: 'synology', label: 'Synology DSM', color: '#0066cc' }
  return { id: 'linux', label: props.osId || 'Linux', color: '#475569' }
})
</script>

<template>
  <span
    :title="info.label"
    class="inline-flex items-center justify-center w-5 h-5 rounded-full text-white shrink-0 select-none"
    :style="{ backgroundColor: info.color }"
  >
    <!-- OpenWrt (wireless arcs + router dot) -->
    <svg v-if="info.id === 'openwrt'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-none stroke-current" stroke-width="2" stroke-linecap="round">
      <path d="M5.5 14.5a8.5 8.5 0 0 1 13 0" />
      <path d="M8.5 17a4.8 4.8 0 0 1 7 0" />
      <path d="M4 10.5a11.5 11.5 0 0 1 16 0" opacity="0.7" />
      <circle cx="12" cy="19.2" r="1.4" fill="currentColor" stroke="none" />
    </svg>

    <!-- Alpine Linux (twin mountain peaks) -->
    <svg v-else-if="info.id === 'alpine'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-current">
      <path d="M9.4 6.5L3 16.5h3.3l3.1-5 3.1 5h3.2L9.4 6.5zm6.1 3.1l-1.9 3 2.5 3.9H21l-5.5-6.9z" />
    </svg>

    <!-- Ubuntu -->
    <svg v-else-if="info.id === 'ubuntu'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-current">
      <circle cx="12" cy="12" r="4.5" fill="none" stroke="currentColor" stroke-width="2.2" />
      <circle cx="12" cy="4.2" r="1.8" />
      <circle cx="5.2" cy="16" r="1.8" />
      <circle cx="18.8" cy="16" r="1.8" />
    </svg>

    <!-- Debian -->
    <svg v-else-if="info.id === 'debian'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-none stroke-current" stroke-width="2.2">
      <path d="M12 18c-3.5 0-6-2.7-6-6 0-3.6 2.8-6.5 6.5-6.5 3.2 0 5.5 2.2 5.5 5 0 2.5-1.8 4.2-4 4.2-1.8 0-3-1.2-3-2.7 0-1.2.9-2 2-2" stroke-linecap="round" />
    </svg>

    <!-- Arch Linux -->
    <svg v-else-if="info.id === 'arch'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-current">
      <path d="M12 4L4.5 19.5c2.2-1.2 4.3-1.8 6.1-1.9-.3-.8-.5-1.6-.4-2.5.1-1.4.8-2.4 1.8-2.4s1.7 1 1.8 2.4c.1.9-.1 1.7-.4 2.5 1.8.1 3.9.7 6.1 1.9L12 4z" />
    </svg>

    <!-- Rocky Linux -->
    <svg v-else-if="info.id === 'rocky'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-current">
      <path d="M12 4.5a7.5 7.5 0 0 0-6.4 11.4l5.2-5.2a1.3 1.3 0 0 1 1.8 0l5.4 5.4A7.5 7.5 0 0 0 12 4.5zm-.3 8.4l-4.2 4.2a7.5 7.5 0 0 0 8.5.3l-4.3-4.5z" />
    </svg>

    <!-- Fedora -->
    <svg v-else-if="info.id === 'fedora'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-none stroke-current" stroke-width="2.2" stroke-linecap="round">
      <path d="M15.5 8.5a2.5 2.5 0 0 0-5 0V15a2.5 2.5 0 0 1-5 0c0-1.4 1.1-2.5 2.5-2.5h5" />
    </svg>

    <!-- CentOS -->
    <svg v-else-if="info.id === 'centos'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-current">
      <path d="M12 3.5l3 3h-2.2v3.3h-1.6V6.5H9l3-3zm8.5 8.5l-3 3v-2.2h-3.3v-1.6h3.3V9l3 3zM12 20.5l-3-3h2.2v-3.3h1.6v3.3H15l-3 3zM3.5 12l3-3v2.2h3.3v1.6H6.5V15l-3-3z" />
    </svg>

    <!-- AlmaLinux -->
    <svg v-else-if="info.id === 'almalinux'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-none stroke-current" stroke-width="2" stroke-linecap="round">
      <path d="M12 4v5m0 6v5M4 12h5m6 0h5M6.3 6.3l3.6 3.6m4.2 4.2l3.6 3.6m0-11.4l-3.6 3.6m-4.2 4.2l-3.6 3.6" />
    </svg>

    <!-- Synology DSM -->
    <svg v-else-if="info.id === 'synology'" viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-none stroke-current" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <rect x="4" y="5" width="16" height="6" rx="1.5" />
      <rect x="4" y="13" width="16" height="6" rx="1.5" />
      <circle cx="8" cy="8" r="0.8" fill="currentColor" />
      <circle cx="8" cy="16" r="0.8" fill="currentColor" />
    </svg>

    <!-- Generic Linux -->
    <svg v-else viewBox="0 0 24 24" class="w-3.5 h-3.5 fill-none stroke-current" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round">
      <polyline points="6 9 10 12 6 15" />
      <line x1="12" y1="15" x2="18" y2="15" />
    </svg>
  </span>
</template>
