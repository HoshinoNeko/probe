import { i18n } from '../i18n'

export function formatBytes(bytes: number | undefined, decimals = 2): string {
  if (bytes === undefined || bytes === null || isNaN(bytes)) return '0 B'
  if (bytes === 0) return '0 B'
  const k = 1024
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  const i = Math.min(units.length - 1, Math.floor(Math.log(Math.abs(bytes)) / Math.log(k)))
  const val = bytes / Math.pow(k, i)
  const d = val >= 100 ? 1 : decimals
  return `${val.toFixed(i === 0 ? 0 : d)} ${units[i]}`
}

export function formatBytesShort(bytes: number | undefined): string {
  if (!bytes) return '0G'
  const k = 1024
  const units = ['B', 'K', 'M', 'G', 'T', 'P']
  const i = Math.min(units.length - 1, Math.floor(Math.log(Math.abs(bytes)) / Math.log(k)))
  const val = bytes / Math.pow(k, i)
  const str = val >= 100 ? val.toFixed(0) : val >= 10 ? val.toFixed(1).replace(/\.0$/, '') : val.toFixed(2).replace(/\.?0+$/, '')
  return `${str}${units[i]}`
}

export function formatSpeed(bps: number | undefined): { value: string; unit: string; colorClass: string } {
  const b = bps || 0
  if (b < 1024) {
    return { value: `${Math.round(b)}`, unit: 'B/s', colorClass: 'text-emerald-600 dark:text-emerald-400' }
  }
  if (b < 1024 * 1024) {
    const v = b / 1024
    return {
      value: v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2),
      unit: 'KB/s',
      colorClass: 'text-amber-500 dark:text-amber-400'
    }
  }
  if (b < 1024 * 1024 * 1024) {
    const v = b / (1024 * 1024)
    return {
      value: v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2),
      unit: 'MB/s',
      colorClass: 'text-orange-500 dark:text-orange-400'
    }
  }
  const v = b / (1024 * 1024 * 1024)
  return {
    value: v.toFixed(2),
    unit: 'GB/s',
    colorClass: 'text-rose-500 dark:text-rose-400'
  }
}

export function formatUptime(sec: number | undefined): string {
  const t = i18n.global.t
  if (!sec || sec <= 0) return t('node.daysUnit', { n: 0 })
  const days = Math.floor(sec / 86400)
  if (days >= 1) return t('node.daysUnit', { n: days })
  const hrs = Math.floor(sec / 3600)
  if (hrs >= 1) return t('node.hoursUnit', { n: hrs })
  const mins = Math.floor(sec / 60)
  return t('node.minsUnit', { n: mins })
}

export function currencySymbol(code: string): string {
  switch (code?.toUpperCase()) {
    case 'USD': return '$'
    case 'CNY':
    case 'JPY': return '¥'
    case 'EUR': return '€'
    case 'GBP': return '£'
    case 'HKD': return 'HK$'
    case 'SGD': return 'S$'
    default: return code ? `${code} ` : '¥'
  }
}

export function ispLabel(isp: string): string {
  const t = i18n.global.t
  switch (isp) {
    case 'CT': return t('node.ispCT')
    case 'CU': return t('node.ispCU')
    case 'CM': return t('node.ispCM')
    default: return isp
  }
}

export function localizeNodeName(name: string): string {
  const m = name.match(/^节点 #(\d+)$/)
  if (m) return i18n.global.t('node.maskedName', { n: m[1] })
  return name
}

export function localizePriceLabel(label: string): string {
  const t = i18n.global.t
  const map: Record<string, string> = {
    '/月': `/${t('billing.unitMonthly')}`,
    '/季': `/${t('billing.unitQuarterly')}`,
    '/半年': `/${t('billing.unitSemiannual')}`,
    '/年': `/${t('billing.unitYearly')}`,
    '/2年': `/${t('billing.unitBiennial')}`,
    '/3年': `/${t('billing.unitTriennial')}`,
    '/一次性': `/${t('billing.unitOnetime')}`
  }
  for (const [zhSuffix, localized] of Object.entries(map)) {
    if (label.endsWith(zhSuffix)) {
      return label.slice(0, -zhSuffix.length) + localized
    }
  }
  return label
}

export function localizeServerText(msg: string): string {
  const t = i18n.global.t
  if (msg === '节点离线（超过 30 秒未收到上报）') return t('serverMsg.offline')
  if (msg === '监控指标长时间无变化（数据停滞）') return t('serverMsg.stale')
  if (msg === '上报数据超出合理范围') return t('serverMsg.outOfRange')
  if (msg === '节点已过期') return t('serverMsg.expired')
  if (msg === '内存占用超过 95%') return t('serverMsg.memHigh')
  let m = msg.match(/^磁盘占用过高 \(([\d.]+)%\)$/)
  if (m) return t('serverMsg.diskHigh', { pct: m[1] })
  m = msg.match(/^CPU 持续高负载 \(([\d.]+)%\)$/)
  if (m) return t('serverMsg.cpuHigh', { pct: m[1] })
  m = msg.match(/^月流量已用 ([\d.]+)%$/)
  if (m) return t('serverMsg.quotaHigh', { pct: m[1] })
  return msg
}
