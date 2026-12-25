<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { toggleAppLocale } from '../i18n'

const { locale, t } = useI18n()
</script>

<template>
  <button
    type="button"
    class="px-2.5 h-8 rounded-full probe-card inline-flex items-center justify-center text-xs font-semibold text-[var(--text-sub)] hover:text-[var(--text-main)] transition-colors whitespace-nowrap"
    :title="t('nav.switchLang')"
    @click="toggleAppLocale"
  >
    {{ locale === 'zh-CN' ? 'EN' : '中文' }}
  </button>
</template>
