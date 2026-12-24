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
  if (!sec || sec <= 0) return '0天'
  const days = Math.floor(sec / 86400)
  if (days >= 1) return `${days}天`
  const hrs = Math.floor(sec / 3600)
  if (hrs >= 1) return `${hrs}小时`
  const mins = Math.floor(sec / 60)
  return `${mins}分`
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
  switch (isp) {
    case 'CT': return '电信'
    case 'CU': return '联通'
    case 'CM': return '移动'
    default: return isp
  }
}
