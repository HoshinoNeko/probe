import { createI18n } from 'vue-i18n'
import enUS from './locales/en-US'
import zhCN from './locales/zh-CN'

export type AppLocale = 'zh-CN' | 'en-US'

const STORAGE_KEY = 'probe_locale'

export function detectInitialLocale(): AppLocale {
  const saved = localStorage.getItem(STORAGE_KEY)
  if (saved === 'zh-CN' || saved === 'en-US') {
    return saved
  }
  const navLang = (navigator.language || '').toLowerCase()
  return navLang.startsWith('zh') ? 'zh-CN' : 'en-US'
}

const initialLocale = detectInitialLocale()
if (typeof document !== 'undefined') {
  document.documentElement.lang = initialLocale
}

export const i18n = createI18n({
  legacy: false,
  locale: initialLocale,
  fallbackLocale: 'en-US',
  messages: {
    'zh-CN': zhCN,
    'en-US': enUS
  }
})

export function setAppLocale(locale: AppLocale) {
  i18n.global.locale.value = locale
  localStorage.setItem(STORAGE_KEY, locale)
  if (typeof document !== 'undefined') {
    document.documentElement.lang = locale
  }
}

export function toggleAppLocale() {
  const next: AppLocale = i18n.global.locale.value === 'zh-CN' ? 'en-US' : 'zh-CN'
  setAppLocale(next)
}
