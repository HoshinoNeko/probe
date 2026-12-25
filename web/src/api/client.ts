import { i18n } from '../i18n'

function readCookie(name: string): string {
  const m = document.cookie.match(new RegExp('(?:^|; )' + name + '=([^;]*)'))
  return m ? decodeURIComponent(m[1]) : ''
}

export async function apiFetch<T = any>(url: string, opts: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    'Accept-Language': i18n.global.locale.value,
    ...(opts.headers as Record<string, string> | undefined)
  }
  const method = (opts.method || 'GET').toUpperCase()
  if (method !== 'GET' && method !== 'HEAD') {
    const csrf = readCookie('probe_csrf')
    if (csrf) headers['X-CSRF-Token'] = csrf
  }
  const res = await fetch(url, { ...opts, headers, credentials: 'same-origin' })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new Error(data.error || `HTTP ${res.status}`)
  }
  return data as T
}

export class ProbeWS {
  private ws: WebSocket | null = null
  private timer: number | null = null
  private closed = false
  private currency = ''

  constructor(
    private onSnapshot: (snap: any) => void,
    private onStatus?: (connected: boolean) => void
  ) {}

  connect(currency = '') {
    this.closed = false
    this.currency = currency
    this.open()
  }

  setCurrency(currency: string) {
    this.currency = currency
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: 'set_currency', currency }))
    }
  }

  close() {
    this.closed = true
    if (this.timer) window.clearTimeout(this.timer)
    this.ws?.close()
    this.ws = null
  }

  private open() {
    if (this.closed) return
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const q = this.currency ? `?currency=${encodeURIComponent(this.currency)}` : ''
    const ws = new WebSocket(`${proto}//${location.host}/ws${q}`)
    this.ws = ws

    ws.onopen = () => this.onStatus?.(true)
    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data)
        if (msg.type === 'snapshot' && msg.data) {
          this.onSnapshot(msg.data)
        }
      } catch {
        // ignore malformed frames
      }
    }
    ws.onclose = () => {
      this.onStatus?.(false)
      if (!this.closed) {
        this.timer = window.setTimeout(() => this.open(), 3000)
      }
    }
    ws.onerror = () => ws.close()
  }
}
