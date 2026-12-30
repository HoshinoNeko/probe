<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { apiFetch } from '../api/client'
import LangToggle from '../components/LangToggle.vue'
import type {
  AdminNode,
  AlertEvent,
  AlertRule,
  FieldMeta,
  GuestVisibilityConfig,
  NotifyChannel,
  PingTarget,
  SystemSettings
} from '../types/probe'
import { formatBytes } from '../utils/format'

const { t, te } = useI18n()
const router = useRouter()
const tab = ref<'nodes' | 'visibility' | 'ping' | 'alerts' | 'system'>('nodes')
const dark = ref(localStorage.getItem('probe_dark') === '1')
const user = ref<any>(null)
const notice = ref('')

const tabs = computed(() => [
  { k: 'nodes', l: t('admin.tabs.nodes') },
  { k: 'visibility', l: t('admin.tabs.visibility') },
  { k: 'ping', l: t('admin.tabs.ping') },
  { k: 'alerts', l: t('admin.tabs.alerts') },
  { k: 'system', l: t('admin.tabs.system') }
])

function fieldLabel(f: FieldMeta): string {
  const key = `visibilityFields.${f.key}`
  return te(key) ? t(key) : f.label
}

function billingLabel(cycle: string): string {
  const key = `billing.${cycle}`
  return te(key) ? t(key) : cycle
}

// Nodes
const nodes = ref<AdminNode[]>([])
const showNodeModal = ref(false)
const editingNodeId = ref<number | null>(null)
const installCmdModal = ref('')
const nodeForm = ref({
  name: '',
  guest_alias: '',
  country_code: 'US',
  price_yuan: 0,
  currency: 'USD',
  billing_cycle: 'yearly',
  expire_at: '',
  auto_renew: false,
  quota_gb: 0,
  traffic_mode: 'sum',
  reset_day: 1,
  timezone: 'Asia/Shanghai',
  sort_order: 0,
  guest_visible: true,
  enabled: true
})

// Visibility Matrix
const visFields = ref<FieldMeta[]>([])
const visConfig = ref<GuestVisibilityConfig>({
  guest_enabled: true,
  field_defaults: {},
  node_overrides: {},
  node_visibility: {}
})

// Ping targets
const pingTargets = ref<PingTarget[]>([])
const newTarget = ref({ isp: 'CT', name: '', host: '', port: 443, method: 'tcp', enabled: true })

// Alerts & Notify
const alertRules = ref<AlertRule[]>([])
const alertEvents = ref<AlertEvent[]>([])
const channels = ref<NotifyChannel[]>([])
const newChannel = ref({
  name: '',
  type: 'telegram' as 'telegram' | 'webhook' | 'email',
  bot_token: '',
  chat_id: '',
  url: '',
  secret: '',
  provider: 'resend',
  from: '',
  to: '',
  api_key: '',
  api_secret: '',
  domain: '',
  region: 'us',
  api_base: '',
  smtp_host: '',
  smtp_port: '587',
  smtp_tls: 'starttls',
  smtp_username: '',
  smtp_password: '',
  enabled: true
})

// System & Security
const settings = ref<SystemSettings | null>(null)
const excludeText = ref('')
const pwdForm = ref({ current_password: '', new_password: '' })
const totpSetup = ref<{ secret: string; otpauth_url: string; code: string } | null>(null)
const apiTokens = ref<any[]>([])
const newTokenName = ref('')
const newTokenScope = ref('read')
const createdTokenPlain = ref('')
const auditLogs = ref<any[]>([])

function toggleDark() {
  dark.value = !dark.value
  localStorage.setItem('probe_dark', dark.value ? '1' : '0')
  document.documentElement.classList.toggle('dark', dark.value)
}

function flash(msg: string) {
  notice.value = msg
  setTimeout(() => { if (notice.value === msg) notice.value = '' }, 4000)
}

async function loadAll() {
  document.documentElement.classList.toggle('dark', dark.value)
  const me = await apiFetch('/api/v1/auth/me')
  if (!me.authenticated) {
    router.replace('/login')
    return
  }
  user.value = me.user
  await Promise.all([loadNodes(), loadVisibility(), loadPingTargets(), loadAlerts(), loadSystem()])
}

async function loadNodes() {
  const res = await apiFetch('/api/v1/admin/nodes')
  nodes.value = res.nodes || []
}

function openCreateNode() {
  editingNodeId.value = null
  nodeForm.value = {
    name: '', guest_alias: '', country_code: 'US', price_yuan: 0, currency: 'USD',
    billing_cycle: 'yearly', expire_at: '', auto_renew: false, quota_gb: 0,
    traffic_mode: 'sum', reset_day: 1, timezone: 'Asia/Shanghai', sort_order: nodes.value.length,
    guest_visible: true, enabled: true
  }
  showNodeModal.value = true
}

function openEditNode(n: AdminNode) {
  editingNodeId.value = n.id
  nodeForm.value = {
    name: n.name,
    guest_alias: n.guest_alias,
    country_code: n.country_code || '',
    price_yuan: Number((n.price_cents / 100).toFixed(2)),
    currency: n.currency || 'USD',
    billing_cycle: n.billing_cycle || 'yearly',
    expire_at: n.expire_at ? n.expire_at.slice(0, 10) : '',
    auto_renew: n.auto_renew,
    quota_gb: Number((n.traffic_quota_bytes / (1024 ** 3)).toFixed(2)),
    traffic_mode: n.traffic_mode || 'sum',
    reset_day: n.reset_day || 1,
    timezone: n.timezone || 'Asia/Shanghai',
    sort_order: n.sort_order,
    guest_visible: n.guest_visible,
    enabled: n.enabled
  }
  showNodeModal.value = true
}

async function saveNode() {
  const payload = {
    name: nodeForm.value.name,
    guest_alias: nodeForm.value.guest_alias,
    country_code: nodeForm.value.country_code,
    price_cents: Math.round(Number(nodeForm.value.price_yuan || 0) * 100),
    currency: nodeForm.value.currency,
    billing_cycle: nodeForm.value.billing_cycle,
    expire_at: nodeForm.value.expire_at || null,
    auto_renew: nodeForm.value.auto_renew,
    traffic_quota_bytes: Math.round(Number(nodeForm.value.quota_gb || 0) * (1024 ** 3)),
    traffic_mode: nodeForm.value.traffic_mode,
    reset_day: Number(nodeForm.value.reset_day || 1),
    timezone: nodeForm.value.timezone,
    sort_order: Number(nodeForm.value.sort_order || 0),
    guest_visible: nodeForm.value.guest_visible,
    enabled: nodeForm.value.enabled
  }
  if (editingNodeId.value) {
    await apiFetch(`/api/v1/admin/nodes/${editingNodeId.value}`, { method: 'PUT', body: JSON.stringify(payload) })
    flash(t('admin.nodes.updated'))
  } else {
    const res = await apiFetch('/api/v1/admin/nodes', { method: 'POST', body: JSON.stringify(payload) })
    installCmdModal.value = res.install_command
    flash(t('admin.nodes.created'))
  }
  showNodeModal.value = false
  await loadNodes()
  await loadVisibility()
}

async function deleteNode(n: AdminNode) {
  if (!confirm(t('admin.nodes.confirmDelete', { name: n.name }))) return
  await apiFetch(`/api/v1/admin/nodes/${n.id}`, { method: 'DELETE' })
  flash(t('admin.nodes.deleted'))
  await loadNodes()
  await loadVisibility()
}

async function rotateSecret(n: AdminNode) {
  if (!confirm(t('admin.nodes.confirmRotate', { name: n.name }))) return
  const res = await apiFetch(`/api/v1/admin/nodes/${n.id}/rotate-secret`, { method: 'POST' })
  installCmdModal.value = res.install_command
}

// Visibility Matrix
async function loadVisibility() {
  const res = await apiFetch('/api/v1/admin/visibility')
  visFields.value = res.fields || []
  visConfig.value = res.config
}

function getOverride(nodeId: number, field: string): number {
  return visConfig.value.node_overrides?.[nodeId]?.[field] ?? 0
}

function cycleOverride(nodeId: number, field: string) {
  if (!visConfig.value.node_overrides) visConfig.value.node_overrides = {}
  if (!visConfig.value.node_overrides[nodeId]) visConfig.value.node_overrides[nodeId] = {}
  const cur = visConfig.value.node_overrides[nodeId][field] ?? 0
  visConfig.value.node_overrides[nodeId][field] = (cur + 1) % 3
}

async function saveVisibility() {
  await apiFetch('/api/v1/admin/visibility', { method: 'PUT', body: JSON.stringify(visConfig.value) })
  flash(t('admin.visibility.saved'))
}

// Ping Targets
async function loadPingTargets() {
  const res = await apiFetch('/api/v1/admin/ping-targets')
  pingTargets.value = res.targets || []
}

async function addPingTarget() {
  if (!newTarget.value.name || !newTarget.value.host) return
  await apiFetch('/api/v1/admin/ping-targets', { method: 'POST', body: JSON.stringify(newTarget.value) })
  newTarget.value = { isp: 'CT', name: '', host: '', port: 443, method: 'tcp', enabled: true }
  flash(t('admin.ping.added'))
  await loadPingTargets()
}

async function togglePingTarget(tItem: PingTarget) {
  await apiFetch(`/api/v1/admin/ping-targets/${tItem.id}`, {
    method: 'PUT',
    body: JSON.stringify({ ...tItem, enabled: !tItem.enabled })
  })
  await loadPingTargets()
}

async function removePingTarget(id: number) {
  await apiFetch(`/api/v1/admin/ping-targets/${id}`, { method: 'DELETE' })
  await loadPingTargets()
}

// Alerts & Channels
async function loadAlerts() {
  const [r, e, c] = await Promise.all([
    apiFetch('/api/v1/admin/alert-rules'),
    apiFetch('/api/v1/admin/alert-events?limit=50'),
    apiFetch('/api/v1/admin/notify-channels')
  ])
  alertRules.value = r.rules || []
  alertEvents.value = e.events || []
  channels.value = c.channels || []
}

async function saveRule(rule: AlertRule) {
  await apiFetch(`/api/v1/admin/alert-rules/${rule.id}`, { method: 'PUT', body: JSON.stringify(rule) })
  flash(t('admin.alerts.ruleSaved', { name: rule.name }))
}

function buildChannelConfig(): Record<string, string> {
  const c = newChannel.value
  if (c.type === 'telegram') {
    return { bot_token: c.bot_token, chat_id: c.chat_id }
  }
  if (c.type === 'webhook') {
    return { url: c.url, secret: c.secret }
  }
  const base: Record<string, string> = {
    provider: c.provider,
    from: c.from,
    to: c.to
  }
  if (c.api_base.trim()) base.api_base = c.api_base.trim()
  if (c.provider === 'smtp') {
    base.smtp_host = c.smtp_host
    base.smtp_port = String(c.smtp_port || '587')
    base.smtp_tls = c.smtp_tls
    base.smtp_username = c.smtp_username
    base.smtp_password = c.smtp_password
  } else {
    base.api_key = c.api_key
    if (c.provider === 'mailgun') {
      base.domain = c.domain
      base.region = c.region === 'eu' ? 'eu' : 'us'
    } else if (c.provider === 'mailjet') {
      base.api_secret = c.api_secret
    } else if (c.provider === 'aliyun') {
      base.api_secret = c.api_secret
      base.region = c.region || 'cn-hangzhou'
    }
  }
  return base
}

async function addChannel() {
  try {
    const cfg = buildChannelConfig()
    await apiFetch('/api/v1/admin/notify-channels', {
      method: 'POST',
      body: JSON.stringify({
        name: newChannel.value.name || (newChannel.value.type === 'email' ? `Email (${newChannel.value.provider})` : newChannel.value.type),
        type: newChannel.value.type,
        config: cfg,
        enabled: newChannel.value.enabled
      })
    })
    newChannel.value = {
      name: '', type: newChannel.value.type, bot_token: '', chat_id: '', url: '', secret: '',
      provider: newChannel.value.provider, from: '', to: '', api_key: '', api_secret: '',
      domain: '', region: newChannel.value.provider === 'aliyun' ? 'cn-hangzhou' : 'us',
      api_base: '', smtp_host: '', smtp_port: '587', smtp_tls: 'starttls',
      smtp_username: '', smtp_password: '', enabled: true
    }
    flash(t('admin.alerts.channelAdded'))
    await loadAlerts()
  } catch (e: any) {
    alert(t('admin.alerts.channelAddFailed', { msg: e.message }))
  }
}

async function toggleChannel(ch: NotifyChannel) {
  const next = !ch.enabled
  await apiFetch(`/api/v1/admin/notify-channels/${ch.id}/toggle`, {
    method: 'POST',
    body: JSON.stringify({ enabled: next })
  })
  ch.enabled = next
  flash(t('admin.alerts.channelToggled', { name: ch.name, state: next ? t('common.on') : t('common.off') }))
}

async function toggleEmailMaster() {
  if (!settings.value) return
  settings.value.email_enabled = !settings.value.email_enabled
  await apiFetch('/api/v1/admin/settings', { method: 'PUT', body: JSON.stringify(settings.value) })
  flash(settings.value.email_enabled ? t('admin.alerts.emailMasterEnabled') : t('admin.alerts.emailMasterDisabled'))
}

function onEmailProviderChange() {
  if (newChannel.value.provider === 'aliyun') {
    newChannel.value.region = 'cn-hangzhou'
  } else if (newChannel.value.provider === 'mailgun') {
    newChannel.value.region = 'us'
  }
}

async function testChannel(id: number) {
  try {
    await apiFetch(`/api/v1/admin/notify-channels/${id}/test`, { method: 'POST' })
    flash(t('admin.alerts.testSent'))
  } catch (e: any) {
    alert(t('admin.alerts.testFailed', { msg: e.message }))
  }
}

async function deleteChannel(id: number) {
  await apiFetch(`/api/v1/admin/notify-channels/${id}`, { method: 'DELETE' })
  await loadAlerts()
}

// System & Security
async function loadSystem() {
  const [s, tk, a] = await Promise.all([
    apiFetch('/api/v1/admin/settings'),
    apiFetch('/api/v1/admin/tokens'),
    apiFetch('/api/v1/admin/audit-logs?limit=50')
  ])
  settings.value = s.settings
  excludeText.value = (s.settings.net_exclude_prefixes || []).join(', ')
  apiTokens.value = tk.tokens || []
  auditLogs.value = a.logs || []
}

async function saveSettings() {
  if (!settings.value) return
  settings.value.net_exclude_prefixes = excludeText.value.split(',').map((s) => s.trim()).filter(Boolean)
  await apiFetch('/api/v1/admin/settings', { method: 'PUT', body: JSON.stringify(settings.value) })
  flash(t('admin.system.settingsSaved'))
}

async function changePassword() {
  try {
    await apiFetch('/api/v1/auth/password', { method: 'POST', body: JSON.stringify(pwdForm.value) })
    pwdForm.value = { current_password: '', new_password: '' }
    user.value.must_change_password = false
    flash(t('admin.system.passwordChanged'))
  } catch (e: any) {
    alert(e.message)
  }
}

async function startTOTP() {
  const res = await apiFetch('/api/v1/auth/totp/setup', { method: 'POST' })
  totpSetup.value = { ...res, code: '' }
}

async function confirmTOTP() {
  if (!totpSetup.value) return
  try {
    await apiFetch('/api/v1/auth/totp/enable', {
      method: 'POST',
      body: JSON.stringify({ secret: totpSetup.value.secret, code: totpSetup.value.code })
    })
    user.value.totp_enabled = true
    totpSetup.value = null
    flash(t('admin.system.totpEnabled'))
  } catch (e: any) {
    alert(e.message)
  }
}

async function disableTOTP() {
  const pw = prompt(t('admin.system.totpDisablePrompt'))
  if (!pw) return
  try {
    await apiFetch('/api/v1/auth/totp/disable', {
      method: 'POST',
      body: JSON.stringify({ current_password: pw })
    })
    user.value.totp_enabled = false
    flash(t('admin.system.totpDisabled'))
  } catch (e: any) {
    alert(e.message || t('admin.system.totpDisableFailed'))
  }
}

async function createToken() {
  if (!newTokenName.value) return
  const res = await apiFetch('/api/v1/admin/tokens', {
    method: 'POST',
    body: JSON.stringify({ name: newTokenName.value, scope: newTokenScope.value })
  })
  createdTokenPlain.value = res.plaintext
  newTokenName.value = ''
  await loadSystem()
}

async function deleteToken(id: number) {
  await apiFetch(`/api/v1/admin/tokens/${id}`, { method: 'DELETE' })
  await loadSystem()
}

async function logout() {
  await apiFetch('/api/v1/auth/logout', { method: 'POST' })
  router.replace('/')
}

function copyText(txt: string) {
  navigator.clipboard?.writeText(txt)
  flash(t('common.copied'))
}

onMounted(loadAll)
</script>

<template>
  <div class="min-h-dvh max-w-[1440px] mx-auto px-3.5 sm:px-6 py-4 space-y-4">
    <!-- Clean Responsive Header -->
    <header class="flex items-center justify-between gap-2">
      <div class="flex items-center gap-2.5 min-w-0">
        <RouterLink
          to="/"
          class="inline-flex items-center gap-1 px-3 h-8 rounded-full probe-card text-xs font-medium text-[var(--text-main)] hover:border-blue-500 transition-colors shrink-0"
        >
          {{ t('nav.backToPanel') }}
        </RouterLink>
        <h1 class="text-sm sm:text-base font-bold text-[var(--text-main)] truncate">{{ t('nav.adminTitle') }}</h1>
      </div>
      <div class="flex items-center gap-2 shrink-0 text-xs">
        <LangToggle />
        <button
          type="button"
          class="w-8 h-8 rounded-full probe-card flex items-center justify-center text-[var(--text-sub)] hover:text-[var(--text-main)]"
          :title="dark ? t('nav.lightMode') : t('nav.darkMode')"
          @click="toggleDark"
        >
          {{ dark ? '☀️' : '🌙' }}
        </button>
        <span v-if="user" class="hidden sm:inline text-[var(--text-sub)]">{{ user.username }}</span>
        <button
          type="button"
          class="px-3 h-8 rounded-full probe-card text-xs font-medium text-[var(--text-main)] hover:text-red-500 transition-colors whitespace-nowrap"
          @click="logout"
        >
          {{ t('nav.logout') }}
        </button>
      </div>
    </header>

    <!-- Initial Password Warning Banner -->
    <div
      v-if="user?.must_change_password"
      class="rounded-2xl bg-amber-500/12 border border-amber-500/35 text-amber-800 dark:text-amber-200 px-4 py-3 text-xs flex items-center justify-between gap-3"
    >
      <span class="leading-relaxed">{{ t('admin.initPwdWarning') }}</span>
      <button
        type="button"
        class="shrink-0 whitespace-nowrap px-3 py-1.5 rounded-lg bg-amber-500 text-white font-medium hover:bg-amber-600 transition-colors"
        @click="tab = 'system'"
      >
        {{ t('admin.setupNow') }}
      </button>
    </div>

    <div
      v-if="notice"
      class="rounded-2xl bg-emerald-500/12 border border-emerald-500/35 text-emerald-700 dark:text-emerald-300 px-4 py-2.5 text-xs"
    >
      {{ notice }}
    </div>

    <!-- Navigation Tabs -->
    <nav class="flex flex-wrap gap-2">
      <button
        v-for="item in tabs"
        :key="item.k"
        type="button"
        class="px-3.5 py-2 rounded-xl text-xs font-medium transition-colors whitespace-nowrap"
        :class="tab === item.k ? 'bg-blue-600 text-white shadow-sm' : 'probe-card text-[var(--text-sub)] hover:text-[var(--text-main)]'"
        @click="tab = item.k as any"
      >
        {{ item.l }}
      </button>
    </nav>

    <!-- TAB 1: Nodes -->
    <section v-if="tab === 'nodes'" class="probe-card rounded-2xl p-4 space-y-4">
      <div class="flex items-center justify-between gap-2">
        <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.nodes.title', { count: nodes.length }) }}</h2>
        <button
          type="button"
          class="px-3.5 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium whitespace-nowrap transition-colors"
          @click="openCreateNode"
        >
          {{ t('admin.nodes.add') }}
        </button>
      </div>

      <!-- Mobile Card List (< md) -->
      <div class="md:hidden space-y-2.5">
        <div
          v-for="n in nodes"
          :key="n.id"
          class="rounded-xl border border-[var(--border-card)] bg-[var(--bg-page)] p-3.5 space-y-2.5 text-xs"
        >
          <div class="flex items-start justify-between gap-2">
            <div class="min-w-0">
              <div class="font-bold text-sm text-[var(--text-main)] truncate">{{ n.name }}</div>
              <div class="text-[11px] text-[var(--text-sub)] mt-0.5">
                {{ n.country_code || '-' }} · {{ n.os_id || t('common.pendingReport') }} · {{ t('admin.nodes.sortPrefix', { order: n.sort_order }) }}
              </div>
            </div>
            <span
              class="shrink-0 px-2 py-0.5 rounded-full text-[11px] font-medium"
              :class="n.guest_visible ? 'bg-emerald-500/12 text-emerald-600 dark:text-emerald-400' : 'bg-slate-500/15 text-[var(--text-sub)]'"
            >
              {{ n.guest_visible ? t('common.guestVisible') : t('common.adminOnly') }}
            </span>
          </div>

          <div class="grid grid-cols-2 gap-2 text-[11px] text-[var(--text-sub)]">
            <div class="truncate">{{ t('admin.nodes.ipLabel') }}<span class="font-mono text-[var(--text-main)]">{{ n.ipv4 || '—' }}</span></div>
            <div class="truncate">{{ t('admin.nodes.quotaLabel') }}<span class="text-[var(--text-main)]">{{ n.traffic_quota_bytes ? formatBytes(n.traffic_quota_bytes) : t('common.unlimited') }}</span></div>
            <div class="truncate">{{ t('admin.nodes.billingLabel') }}<span class="text-[var(--text-main)]">{{ n.traffic_mode }} / {{ t('admin.nodes.dayOfMonth', { day: n.reset_day }) }}</span></div>
            <div class="truncate">{{ t('admin.nodes.expireLabel') }}<span class="text-[var(--text-main)]">{{ n.expire_at ? n.expire_at.slice(0, 10) : t('common.notSet') }}</span></div>
          </div>

          <div class="flex items-center justify-end gap-2 pt-2 border-t border-[var(--border-card)]">
            <button type="button" class="px-2.5 py-1 rounded-lg bg-blue-500/10 text-blue-600 dark:text-blue-400 font-medium" @click="openEditNode(n)">{{ t('common.edit') }}</button>
            <button type="button" class="px-2.5 py-1 rounded-lg bg-amber-500/10 text-amber-600 dark:text-amber-400 font-medium" @click="rotateSecret(n)">{{ t('admin.nodes.rotateSecret') }}</button>
            <button type="button" class="px-2.5 py-1 rounded-lg bg-red-500/10 text-red-600 dark:text-red-400 font-medium" @click="deleteNode(n)">{{ t('common.delete') }}</button>
          </div>
        </div>
      </div>

      <!-- Desktop Table (md+) -->
      <div class="hidden md:block overflow-x-auto">
        <table class="w-full min-w-[740px] text-xs text-left">
          <thead>
            <tr class="border-b border-[var(--border-card)] text-[var(--text-sub)]">
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.nodes.colSort') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.nodes.colNameRegion') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.nodes.colIP') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.nodes.colQuotaBilling') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.nodes.colPriceExpire') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.nodes.colGuestVisible') }}</th>
              <th class="py-2.5 text-right whitespace-nowrap">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in nodes" :key="n.id" class="border-b border-[var(--border-card)]/60">
              <td class="py-2.5 pr-3 tabular-nums whitespace-nowrap">{{ n.sort_order }}</td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                <div class="font-semibold text-[var(--text-main)]">{{ n.name }}</div>
                <div class="text-[11px] text-[var(--text-sub)]">{{ n.country_code || '-' }} · {{ n.os_id || t('common.pendingReport') }}</div>
              </td>
              <td class="py-2.5 pr-3 font-mono text-[11px] whitespace-nowrap">{{ n.ipv4 || '—' }}</td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                {{ n.traffic_quota_bytes ? formatBytes(n.traffic_quota_bytes) : t('common.unlimited') }}
                <span class="text-[var(--text-sub)]">({{ n.traffic_mode }} / {{ t('admin.nodes.dayOfMonth', { day: n.reset_day }) }})</span>
              </td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                {{ n.price_cents ? `${n.currency} ${(n.price_cents / 100).toFixed(2)}/${billingLabel(n.billing_cycle)}` : '—' }}
                <div class="text-[11px] text-[var(--text-sub)]">{{ n.expire_at ? n.expire_at.slice(0, 10) : t('common.notSetExpire') }}</div>
              </td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                <span
                  class="px-2 py-0.5 rounded-full text-[11px] font-medium"
                  :class="n.guest_visible ? 'bg-emerald-500/12 text-emerald-600 dark:text-emerald-400' : 'bg-slate-500/15 text-[var(--text-sub)]'"
                >
                  {{ n.guest_visible ? t('common.visible') : t('common.hidden') }}
                </span>
              </td>
              <td class="py-2.5 text-right whitespace-nowrap space-x-2">
                <button type="button" class="px-2 py-1 rounded-lg hover:bg-blue-500/10 text-blue-600 dark:text-blue-400 font-medium" @click="openEditNode(n)">{{ t('common.edit') }}</button>
                <button type="button" class="px-2 py-1 rounded-lg hover:bg-amber-500/10 text-amber-600 dark:text-amber-400 font-medium" @click="rotateSecret(n)">{{ t('admin.nodes.rotateSecret') }}</button>
                <button type="button" class="px-2 py-1 rounded-lg hover:bg-red-500/10 text-red-600 dark:text-red-400 font-medium" @click="deleteNode(n)">{{ t('common.delete') }}</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <!-- TAB 2: Guest Visibility Matrix -->
    <section v-if="tab === 'visibility'" class="probe-card rounded-2xl p-4 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="space-y-0.5">
          <label class="flex items-center gap-2 text-sm font-bold text-[var(--text-main)] cursor-pointer">
            <input v-model="visConfig.guest_enabled" type="checkbox" class="w-4 h-4 accent-blue-600" />
            <span>{{ t('admin.visibility.masterSwitch') }}</span>
          </label>
          <p class="text-xs text-[var(--text-sub)]">{{ t('admin.visibility.masterHint') }}</p>
        </div>
        <button
          type="button"
          class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium whitespace-nowrap"
          @click="saveVisibility"
        >
          {{ t('admin.visibility.saveBtn') }}
        </button>
      </div>

      <!-- Overview fields -->
      <div class="space-y-2">
        <div class="text-xs font-semibold text-[var(--text-sub)]">{{ t('admin.visibility.overviewTitle') }}</div>
        <div class="flex flex-wrap gap-2">
          <label
            v-for="f in visFields.filter(x => !x.node_scoped)"
            :key="f.key"
            class="flex items-center gap-2 px-3 py-2 rounded-xl bg-[var(--bg-subtle)] text-xs cursor-pointer"
          >
            <input v-model="visConfig.field_defaults[f.key]" type="checkbox" class="w-3.5 h-3.5 accent-blue-600" />
            <span>{{ fieldLabel(f) }}</span>
          </label>
        </div>
      </div>

      <!-- Node-Field Matrix -->
      <div class="space-y-2">
        <div class="text-xs text-[var(--text-sub)] leading-relaxed">
          {{ t('admin.visibility.matrixHintPrefix') }}<b>{{ t('admin.visibility.matrixHintInherit') }}</b>{{ t('admin.visibility.matrixHintInheritDesc') }}<b>{{ t('admin.visibility.matrixHintShow') }}</b>{{ t('admin.visibility.matrixHintShowDesc') }}<b>{{ t('admin.visibility.matrixHintHide') }}</b>{{ t('admin.visibility.matrixHintHideDesc') }}
        </div>
        <div class="overflow-x-auto border border-[var(--border-card)] rounded-xl">
          <table class="w-full text-[11px]">
            <thead>
              <tr class="border-b border-[var(--border-card)] bg-[var(--bg-subtle)]">
                <th class="py-2.5 px-3 text-left sticky left-0 z-10 bg-[var(--bg-subtle)] min-w-[120px] whitespace-nowrap">{{ t('admin.visibility.colNodeField') }}</th>
                <th class="py-2.5 px-2 text-center whitespace-nowrap">{{ t('admin.visibility.colCardVisible') }}</th>
                <th v-for="f in visFields.filter(x => x.node_scoped)" :key="f.key" class="py-2 px-2 text-center whitespace-nowrap">
                  <div class="font-medium">{{ fieldLabel(f) }}</div>
                  <label class="inline-flex items-center gap-1 mt-1 text-[10px] text-[var(--text-sub)] cursor-pointer">
                    <input v-model="visConfig.field_defaults[f.key]" type="checkbox" class="accent-blue-600" />
                    <span>{{ t('admin.visibility.defaultLabel') }}</span>
                  </label>
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="n in nodes" :key="n.id" class="border-b border-[var(--border-card)]/60">
                <td class="py-2 px-3 font-medium sticky left-0 z-10 bg-[var(--bg-card)] whitespace-nowrap">{{ n.name }}</td>
                <td class="py-2 px-2 text-center">
                  <input v-model="visConfig.node_visibility[n.id]" type="checkbox" class="w-3.5 h-3.5 accent-blue-600" />
                </td>
                <td v-for="f in visFields.filter(x => x.node_scoped)" :key="f.key" class="py-1.5 px-1.5 text-center whitespace-nowrap">
                  <button
                    type="button"
                    class="px-2 py-1 rounded-md text-[10px] font-medium transition-colors"
                    :class="
                      getOverride(n.id, f.key) === 1
                        ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                        : getOverride(n.id, f.key) === 2
                          ? 'bg-red-500/15 text-red-600 dark:text-red-400'
                          : 'bg-[var(--bg-subtle)] text-[var(--text-sub)]'
                    "
                    @click="cycleOverride(n.id, f.key)"
                  >
                    {{ getOverride(n.id, f.key) === 1 ? t('admin.visibility.stateShow') : getOverride(n.id, f.key) === 2 ? t('admin.visibility.stateHide') : t('admin.visibility.stateInherit') }}
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </section>

    <!-- TAB 3: Ping Targets -->
    <section v-if="tab === 'ping'" class="probe-card rounded-2xl p-4 space-y-4">
      <div>
        <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.ping.title') }}</h2>
        <p class="text-xs text-[var(--text-sub)] mt-0.5">{{ t('admin.ping.subtitle') }}</p>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-6 gap-2.5">
        <select v-model="newTarget.isp" class="probe-input">
          <option value="CT">{{ t('admin.ping.ispCT') }}</option>
          <option value="CU">{{ t('admin.ping.ispCU') }}</option>
          <option value="CM">{{ t('admin.ping.ispCM') }}</option>
        </select>
        <input v-model="newTarget.name" :placeholder="t('admin.ping.namePlaceholder')" class="probe-input" />
        <input v-model="newTarget.host" :placeholder="t('admin.ping.hostPlaceholder')" class="probe-input" />
        <input v-model.number="newTarget.port" type="number" :placeholder="t('admin.ping.portPlaceholder')" class="probe-input" />
        <select v-model="newTarget.method" class="probe-input">
          <option value="tcp">TCP Ping</option>
          <option value="icmp">ICMP</option>
        </select>
        <button
          type="button"
          class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-sm font-medium whitespace-nowrap transition-colors"
          @click="addPingTarget"
        >
          {{ t('admin.ping.addBtn') }}
        </button>
      </div>

      <div class="overflow-x-auto">
        <table class="w-full min-w-[520px] text-xs text-left">
          <thead>
            <tr class="border-b border-[var(--border-card)] text-[var(--text-sub)]">
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.ping.colISP') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.ping.colName') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.ping.colAddress') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('admin.ping.colProto') }}</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">{{ t('common.enabled') }}</th>
              <th class="py-2.5 text-right whitespace-nowrap">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="pt in pingTargets" :key="pt.id" class="border-b border-[var(--border-card)]/60">
              <td class="py-2.5 pr-3 font-semibold whitespace-nowrap">{{ pt.isp }}</td>
              <td class="py-2.5 pr-3 whitespace-nowrap">{{ pt.name }}</td>
              <td class="py-2.5 pr-3 font-mono whitespace-nowrap">{{ pt.host }}:{{ pt.port }}</td>
              <td class="py-2.5 pr-3 uppercase whitespace-nowrap">{{ pt.method }}</td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                <input type="checkbox" :checked="pt.enabled" class="w-4 h-4 accent-blue-600" @change="togglePingTarget(pt)" />
              </td>
              <td class="py-2.5 text-right whitespace-nowrap">
                <button
                  type="button"
                  class="px-2.5 py-1 rounded-lg bg-red-500/10 text-red-600 dark:text-red-400 font-medium hover:bg-red-500/20"
                  @click="removePingTarget(pt.id)"
                >
                  {{ t('common.delete') }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <!-- TAB 4: Alerts & Notify -->
    <section v-if="tab === 'alerts'" class="space-y-4">
      <div class="probe-card rounded-2xl p-4 space-y-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.alerts.channelsTitle') }}</h2>
          <label
            v-if="settings"
            class="inline-flex items-center gap-2 px-3 py-1.5 rounded-full bg-[var(--bg-subtle)] text-xs cursor-pointer select-none"
          >
            <span class="font-medium text-[var(--text-main)]">{{ t('admin.alerts.emailMasterToggle') }}</span>
            <button
              type="button"
              role="switch"
              :aria-checked="settings.email_enabled"
              class="relative inline-flex h-5 w-9 shrink-0 rounded-full transition-colors"
              :class="settings.email_enabled ? 'bg-blue-600' : 'bg-slate-400/50'"
              @click="toggleEmailMaster"
            >
              <span
                class="pointer-events-none inline-block h-4 w-4 rounded-full bg-white shadow transform transition-transform mt-0.5"
                :class="settings.email_enabled ? 'translate-x-4.5' : 'translate-x-0.5'"
              />
            </button>
          </label>
        </div>

        <div class="space-y-2.5">
          <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-2.5">
            <input v-model="newChannel.name" :placeholder="t('admin.alerts.channelNamePlaceholder')" class="probe-input" />
            <select v-model="newChannel.type" class="probe-input">
              <option value="telegram">Telegram Bot</option>
              <option value="email">{{ t('admin.alerts.typeEmail') }}</option>
              <option value="webhook">Webhook</option>
            </select>
            <template v-if="newChannel.type === 'telegram'">
              <input v-model="newChannel.bot_token" placeholder="Bot Token" class="probe-input" />
              <input v-model="newChannel.chat_id" placeholder="Chat ID" class="probe-input" />
            </template>
            <template v-else-if="newChannel.type === 'webhook'">
              <input v-model="newChannel.url" placeholder="Webhook URL" class="probe-input" />
              <input v-model="newChannel.secret" :placeholder="t('admin.alerts.webhookSecretPlaceholder')" class="probe-input" />
            </template>
            <template v-else>
              <select v-model="newChannel.provider" class="probe-input lg:col-span-2" @change="onEmailProviderChange">
                <option value="resend">Resend API</option>
                <option value="sendgrid">SendGrid API</option>
                <option value="mailgun">Mailgun API</option>
                <option value="brevo">Brevo (Sendinblue) API</option>
                <option value="postmark">Postmark API</option>
                <option value="mailjet">Mailjet API</option>
                <option value="mailersend">MailerSend API</option>
                <option value="aliyun">{{ t('admin.alerts.emailProviderAliyun') }}</option>
                <option value="smtp">{{ t('admin.alerts.emailProviderSmtp') }}</option>
              </select>
            </template>
            <button
              type="button"
              class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-sm font-medium whitespace-nowrap"
              @click="addChannel"
            >
              {{ t('admin.alerts.addChannelBtn') }}
            </button>
          </div>

          <!-- Email Provider Details -->
          <div v-if="newChannel.type === 'email'" class="p-3 rounded-xl bg-[var(--bg-subtle)] space-y-2.5">
            <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2.5">
              <input v-model="newChannel.from" :placeholder="t('admin.alerts.emailFromPlaceholder')" class="probe-input" />
              <input v-model="newChannel.to" :placeholder="t('admin.alerts.emailToPlaceholder')" class="probe-input" />

              <!-- SMTP fields -->
              <template v-if="newChannel.provider === 'smtp'">
                <input v-model="newChannel.smtp_host" :placeholder="t('admin.alerts.smtpHostPlaceholder')" class="probe-input" />
                <div class="grid grid-cols-2 gap-2">
                  <input v-model="newChannel.smtp_port" :placeholder="t('admin.alerts.smtpPortPlaceholder')" class="probe-input" />
                  <select v-model="newChannel.smtp_tls" class="probe-input">
                    <option value="starttls">{{ t('admin.alerts.smtpTlsStarttls') }}</option>
                    <option value="ssl">{{ t('admin.alerts.smtpTlsSsl') }}</option>
                    <option value="none">{{ t('admin.alerts.smtpTlsNone') }}</option>
                  </select>
                </div>
                <input v-model="newChannel.smtp_username" :placeholder="t('admin.alerts.smtpUserPlaceholder')" class="probe-input" />
                <input v-model="newChannel.smtp_password" type="password" :placeholder="t('admin.alerts.smtpPassPlaceholder')" class="probe-input" />
              </template>

              <!-- HTTP API provider fields -->
              <template v-else>
                <input
                  v-model="newChannel.api_key"
                  type="password"
                  :placeholder="newChannel.provider === 'aliyun' ? t('admin.alerts.emailAliyunKeyPlaceholder') : t('admin.alerts.emailApiKeyPlaceholder')"
                  class="probe-input"
                />
                <input
                  v-if="newChannel.provider === 'mailjet' || newChannel.provider === 'aliyun'"
                  v-model="newChannel.api_secret"
                  type="password"
                  :placeholder="newChannel.provider === 'aliyun' ? t('admin.alerts.emailAliyunSecretPlaceholder') : t('admin.alerts.emailApiSecretPlaceholder')"
                  class="probe-input"
                />
                <input
                  v-if="newChannel.provider === 'mailgun'"
                  v-model="newChannel.domain"
                  :placeholder="t('admin.alerts.emailMailgunDomainPlaceholder')"
                  class="probe-input"
                />
                <select v-if="newChannel.provider === 'mailgun'" v-model="newChannel.region" class="probe-input">
                  <option value="us">{{ t('admin.alerts.regionUS') }}</option>
                  <option value="eu">{{ t('admin.alerts.regionEU') }}</option>
                </select>
                <select v-if="newChannel.provider === 'aliyun'" v-model="newChannel.region" class="probe-input">
                  <option value="cn-hangzhou">{{ t('admin.alerts.regionAliyunHZ') }}</option>
                  <option value="ap-southeast-1">{{ t('admin.alerts.regionAliyunSG') }}</option>
                  <option value="ap-southeast-2">{{ t('admin.alerts.regionAliyunAU') }}</option>
                </select>
                <input v-model="newChannel.api_base" :placeholder="t('admin.alerts.emailApiBasePlaceholder')" class="probe-input" />
              </template>
            </div>
          </div>
        </div>

        <div class="space-y-1.5 text-xs">
          <div
            v-for="c in channels"
            :key="c.id"
            class="flex items-center justify-between gap-2 py-2.5 border-b border-[var(--border-card)]/60"
            :class="!c.enabled ? 'opacity-60' : ''"
          >
            <div class="min-w-0 truncate flex items-center gap-1.5">
              <span class="font-semibold truncate">{{ c.name }}</span>
              <span class="px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] uppercase text-[10px] shrink-0">
                {{ c.type === 'email' && c.config?.provider ? `email · ${c.config.provider}` : c.type }}
              </span>
              <span v-if="c.type === 'email' && c.config?.to" class="text-[11px] text-[var(--text-sub)] truncate hidden sm:inline">
                → {{ c.config.to }}
              </span>
            </div>
            <div class="flex items-center gap-2 shrink-0">
              <button
                type="button"
                role="switch"
                :aria-checked="c.enabled"
                :title="c.enabled ? t('common.on') : t('common.off')"
                class="relative inline-flex h-5 w-9 shrink-0 rounded-full transition-colors"
                :class="c.enabled ? 'bg-emerald-500' : 'bg-slate-400/50'"
                @click="toggleChannel(c)"
              >
                <span
                  class="pointer-events-none inline-block h-4 w-4 rounded-full bg-white shadow transform transition-transform mt-0.5"
                  :class="c.enabled ? 'translate-x-4.5' : 'translate-x-0.5'"
                />
              </button>
              <button type="button" class="px-2.5 py-1 rounded-lg bg-blue-500/10 text-blue-600 dark:text-blue-400 font-medium" @click="testChannel(c.id)">{{ t('admin.alerts.testBtn') }}</button>
              <button type="button" class="px-2.5 py-1 rounded-lg bg-red-500/10 text-red-600 dark:text-red-400 font-medium" @click="deleteChannel(c.id)">{{ t('common.delete') }}</button>
            </div>
          </div>
        </div>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-3">
        <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.alerts.rulesTitle') }}</h2>
        <div class="overflow-x-auto">
          <table class="w-full min-w-[600px] text-xs text-left">
            <thead>
              <tr class="border-b border-[var(--border-card)] text-[var(--text-sub)]">
                <th class="py-2 pr-3 whitespace-nowrap">{{ t('admin.alerts.colRule') }}</th>
                <th class="py-2 pr-3 whitespace-nowrap">{{ t('admin.alerts.colThreshold') }}</th>
                <th class="py-2 pr-3 whitespace-nowrap">{{ t('admin.alerts.colTriggerCount') }}</th>
                <th class="py-2 pr-3 whitespace-nowrap">{{ t('admin.alerts.colRecoverCount') }}</th>
                <th class="py-2 pr-3 whitespace-nowrap">{{ t('admin.alerts.colSilence') }}</th>
                <th class="py-2 pr-3 whitespace-nowrap">{{ t('common.enabled') }}</th>
                <th class="py-2 text-right whitespace-nowrap">{{ t('common.actions') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in alertRules" :key="r.id" class="border-b border-[var(--border-card)]/60">
                <td class="py-2 pr-3 font-medium whitespace-nowrap">{{ r.name }} <span class="text-[var(--text-sub)]">({{ r.type }})</span></td>
                <td class="py-2 pr-3"><input v-model.number="r.threshold" type="number" class="probe-input !w-20 !py-1 !px-2" /></td>
                <td class="py-2 pr-3"><input v-model.number="r.duration_count" type="number" class="probe-input !w-16 !py-1 !px-2" /></td>
                <td class="py-2 pr-3"><input v-model.number="r.recover_count" type="number" class="probe-input !w-16 !py-1 !px-2" /></td>
                <td class="py-2 pr-3"><input v-model.number="r.silence_sec" type="number" class="probe-input !w-24 !py-1 !px-2" /></td>
                <td class="py-2 pr-3"><input v-model="r.enabled" type="checkbox" class="w-4 h-4 accent-blue-600" /></td>
                <td class="py-2 text-right whitespace-nowrap">
                  <button type="button" class="px-2.5 py-1 rounded-lg bg-blue-500/10 text-blue-600 dark:text-blue-400 font-medium" @click="saveRule(r)">{{ t('common.save') }}</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-2">
        <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.alerts.eventsTitle') }}</h2>
        <div
          v-for="ev in alertEvents"
          :key="ev.id"
          class="flex flex-col sm:flex-row sm:items-center justify-between gap-1 text-xs py-2 border-b border-[var(--border-card)]/60"
        >
          <div>
            <span class="font-semibold" :class="ev.resolved_at ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-500'">
              {{ ev.resolved_at ? t('admin.alerts.resolvedTag') : t('admin.alerts.firingTag') }}
            </span>
            <span class="ml-1.5">{{ ev.message }}</span>
          </div>
          <span class="text-[var(--text-sub)] shrink-0">{{ new Date(ev.started_at).toLocaleString() }}</span>
        </div>
        <div v-if="!alertEvents.length" class="text-xs text-[var(--text-sub)] py-4 text-center">{{ t('admin.alerts.noEvents') }}</div>
      </div>
    </section>

    <!-- TAB 5: System & Security -->
    <section v-if="tab === 'system' && settings" class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <div class="probe-card rounded-2xl p-4 space-y-4">
        <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.system.siteTitle') }}</h2>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 text-xs">
          <label class="block space-y-1.5">
            <span class="block text-[var(--text-sub)] font-medium">{{ t('admin.system.labelSiteTitle') }}</span>
            <input v-model="settings.site_title" class="probe-input" />
          </label>
          <label class="block space-y-1.5">
            <span class="block text-[var(--text-sub)] font-medium">{{ t('admin.system.labelDefaultCurrency') }}</span>
            <select v-model="settings.default_currency" class="probe-input">
              <option>CNY</option><option>USD</option><option>EUR</option><option>HKD</option><option>JPY</option><option>GBP</option><option>SGD</option>
            </select>
          </label>
          <div class="space-y-1.5">
            <span class="block text-[var(--text-sub)] font-medium">{{ t('admin.system.labelLatencyThreshold') }}</span>
            <div class="grid grid-cols-2 gap-2">
              <input v-model.number="settings.ping_latency_yellow" type="number" class="probe-input" />
              <input v-model.number="settings.ping_latency_red" type="number" class="probe-input" />
            </div>
          </div>
          <div class="space-y-1.5">
            <span class="block text-[var(--text-sub)] font-medium">{{ t('admin.system.labelLossThreshold') }}</span>
            <div class="grid grid-cols-2 gap-2">
              <input v-model.number="settings.ping_loss_yellow" type="number" class="probe-input" />
              <input v-model.number="settings.ping_loss_red" type="number" class="probe-input" />
            </div>
          </div>
        </div>
        <label class="block space-y-1.5 text-xs">
          <span class="block text-[var(--text-sub)] font-medium">{{ t('admin.system.labelNetExclude') }}</span>
          <input v-model="excludeText" class="probe-input font-mono" />
        </label>
        <button
          type="button"
          class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium transition-colors"
          @click="saveSettings"
        >
          {{ t('admin.system.saveSettings') }}
        </button>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-4">
        <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.system.securityTitle') }}</h2>
        <div class="flex flex-col sm:flex-row gap-2.5">
          <input v-model="pwdForm.current_password" type="password" :placeholder="t('admin.system.currentPasswordPlaceholder')" class="probe-input flex-1" />
          <input v-model="pwdForm.new_password" type="password" :placeholder="t('admin.system.newPasswordPlaceholder')" class="probe-input flex-1" />
          <button
            type="button"
            class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shrink-0 whitespace-nowrap transition-colors"
            @click="changePassword"
          >
            {{ t('admin.system.changePasswordBtn') }}
          </button>
        </div>

        <div class="pt-3 border-t border-[var(--border-card)] space-y-3 text-xs">
          <div class="flex items-center justify-between gap-2">
            <span>{{ t('admin.system.totpStatus') }}<b>{{ user?.totp_enabled ? t('common.on') : t('common.off') }}</b></span>
            <button
              v-if="!user?.totp_enabled"
              type="button"
              class="px-3.5 py-1.5 rounded-xl bg-emerald-600 hover:bg-emerald-700 text-white font-medium whitespace-nowrap"
              @click="startTOTP"
            >
              {{ t('admin.system.setupTOTP') }}
            </button>
            <button
              v-else
              type="button"
              class="px-3.5 py-1.5 rounded-xl bg-red-500 hover:bg-red-600 text-white font-medium whitespace-nowrap"
              @click="disableTOTP"
            >
              {{ t('admin.system.disableTOTP') }}
            </button>
          </div>
          <div v-if="totpSetup" class="p-3.5 rounded-xl bg-[var(--bg-subtle)] space-y-2.5">
            <div>{{ t('admin.system.totpSecretLabel') }}<code class="font-mono font-bold break-all">{{ totpSetup.secret }}</code></div>
            <div class="break-all text-[11px] text-[var(--text-sub)]">{{ totpSetup.otpauth_url }}</div>
            <div class="flex flex-col sm:flex-row gap-2">
              <input v-model="totpSetup.code" inputmode="numeric" :placeholder="t('admin.system.totpCodePlaceholder')" class="probe-input flex-1" />
              <button type="button" class="px-4 py-2 rounded-xl bg-blue-600 text-white font-medium shrink-0 whitespace-nowrap" @click="confirmTOTP">
                {{ t('admin.system.confirmEnableTOTP') }}
              </button>
            </div>
          </div>
        </div>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-3">
        <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.system.apiTokensTitle') }}</h2>
        <div class="flex flex-col sm:flex-row gap-2.5">
          <input v-model="newTokenName" :placeholder="t('admin.system.tokenNamePlaceholder')" class="probe-input flex-1" />
          <select v-model="newTokenScope" class="probe-input sm:!w-36">
            <option value="read">{{ t('admin.system.scopeRead') }}</option>
            <option value="admin">{{ t('admin.system.scopeAdmin') }}</option>
          </select>
          <button
            type="button"
            class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shrink-0 whitespace-nowrap"
            @click="createToken"
          >
            {{ t('common.create') }}
          </button>
        </div>
        <div v-if="createdTokenPlain" class="p-3 rounded-xl bg-emerald-500/12 border border-emerald-500/30 text-emerald-700 dark:text-emerald-300 font-mono text-xs break-all">
          {{ t('admin.system.tokenOnceWarning') }}{{ createdTokenPlain }}
        </div>
        <div v-for="tk in apiTokens" :key="tk.id" class="flex items-center justify-between text-xs py-2 border-b border-[var(--border-card)]/60">
          <span>{{ tk.name }} <span class="text-[var(--text-sub)]">({{ tk.scope }})</span></span>
          <button type="button" class="px-2.5 py-1 rounded-lg bg-red-500/10 text-red-600 dark:text-red-400 font-medium" @click="deleteToken(tk.id)">{{ t('common.revoke') }}</button>
        </div>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-2 max-h-80 overflow-y-auto">
        <h2 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.system.auditLogsTitle') }}</h2>
        <div
          v-for="l in auditLogs"
          :key="l.id"
          class="flex flex-col sm:flex-row sm:items-center justify-between gap-1 text-xs py-1.5 border-b border-[var(--border-card)]/60"
        >
          <span class="break-all"><b>{{ l.actor }}</b> · {{ l.action }} · {{ l.target }} <span class="text-[var(--text-sub)]">{{ l.detail }}</span></span>
          <span class="text-[var(--text-sub)] shrink-0 font-mono text-[11px]">{{ l.ip }}</span>
        </div>
      </div>
    </section>

    <!-- Node Add/Edit Modal -->
    <div v-if="showNodeModal" class="fixed inset-0 bg-black/55 z-50 flex items-center justify-center p-4" @click.self="showNodeModal = false">
      <form class="probe-card rounded-2xl w-full max-w-lg max-h-[90dvh] overflow-y-auto p-5 space-y-4 text-xs" @submit.prevent="saveNode">
        <h3 class="text-sm font-bold text-[var(--text-main)]">{{ editingNodeId ? t('admin.nodes.modalEdit') : t('admin.nodes.modalAdd') }}</h3>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldName') }}</span><input v-model="nodeForm.name" required class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldAlias') }}</span><input v-model="nodeForm.guest_alias" class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldCountry') }}</span><input v-model="nodeForm.country_code" class="probe-input uppercase" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldSort') }}</span><input v-model.number="nodeForm.sort_order" type="number" class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldPrice') }}</span><input v-model.number="nodeForm.price_yuan" type="number" step="0.01" class="probe-input" /></label>
          <div class="space-y-1">
            <span class="block text-[var(--text-sub)]">{{ t('admin.nodes.fieldCurrencyCycle') }}</span>
            <div class="grid grid-cols-2 gap-2">
              <select v-model="nodeForm.currency" class="probe-input">
                <option>USD</option><option>CNY</option><option>EUR</option><option>HKD</option><option>JPY</option><option>GBP</option>
              </select>
              <select v-model="nodeForm.billing_cycle" class="probe-input">
                <option value="monthly">{{ t('billing.monthly') }}</option>
                <option value="quarterly">{{ t('billing.quarterly') }}</option>
                <option value="semiannual">{{ t('billing.semiannual') }}</option>
                <option value="yearly">{{ t('billing.yearly') }}</option>
                <option value="biennial">{{ t('billing.biennial') }}</option>
                <option value="triennial">{{ t('billing.triennial') }}</option>
                <option value="onetime">{{ t('billing.onetime') }}</option>
              </select>
            </div>
          </div>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldExpire') }}</span><input v-model="nodeForm.expire_at" type="date" class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldQuota') }}</span><input v-model.number="nodeForm.quota_gb" type="number" step="0.1" class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldTrafficMode') }}</span>
            <select v-model="nodeForm.traffic_mode" class="probe-input">
              <option value="sum">{{ t('admin.nodes.modeSum') }}</option>
              <option value="out">{{ t('admin.nodes.modeOut') }}</option>
              <option value="max">{{ t('admin.nodes.modeMax') }}</option>
            </select>
          </label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">{{ t('admin.nodes.fieldResetDay') }}</span><input v-model.number="nodeForm.reset_day" type="number" min="1" max="31" class="probe-input" /></label>
        </div>
        <div class="flex items-center gap-5 pt-1">
          <label class="flex items-center gap-2 cursor-pointer"><input v-model="nodeForm.guest_visible" type="checkbox" class="w-4 h-4 accent-blue-600" /> {{ t('common.guestVisible') }}</label>
          <label class="flex items-center gap-2 cursor-pointer"><input v-model="nodeForm.enabled" type="checkbox" class="w-4 h-4 accent-blue-600" /> {{ t('admin.nodes.fieldEnableNode') }}</label>
        </div>
        <div class="flex justify-end gap-2 pt-2">
          <button type="button" class="px-4 py-2 rounded-xl border border-[var(--border-card)] text-[var(--text-main)]" @click="showNodeModal = false">{{ t('common.cancel') }}</button>
          <button type="submit" class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white font-medium">{{ t('common.save') }}</button>
        </div>
      </form>
    </div>

    <!-- One-click Agent Install Command Modal -->
    <div v-if="installCmdModal" class="fixed inset-0 bg-black/55 z-50 flex items-center justify-center p-4" @click.self="installCmdModal = ''">
      <div class="probe-card rounded-2xl w-full max-w-2xl p-5 space-y-3">
        <h3 class="text-sm font-bold text-[var(--text-main)]">{{ t('admin.nodes.installModalTitle') }}</h3>
        <pre class="p-3.5 rounded-xl bg-slate-900 text-emerald-300 text-xs overflow-x-auto whitespace-pre-wrap break-all">{{ installCmdModal }}</pre>
        <div class="flex justify-end gap-2 text-xs">
          <button type="button" class="px-4 py-2 rounded-xl bg-blue-600 text-white font-medium" @click="copyText(installCmdModal)">{{ t('admin.nodes.copyCmd') }}</button>
          <button type="button" class="px-4 py-2 rounded-xl border border-[var(--border-card)]" @click="installCmdModal = ''">{{ t('common.close') }}</button>
        </div>
      </div>
    </div>
  </div>
</template>
