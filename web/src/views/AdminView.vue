<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { apiFetch } from '../api/client'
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

const router = useRouter()
const tab = ref<'nodes' | 'visibility' | 'ping' | 'alerts' | 'system'>('nodes')
const dark = ref(localStorage.getItem('probe_dark') === '1')
const user = ref<any>(null)
const notice = ref('')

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
  type: 'telegram' as 'telegram' | 'webhook',
  bot_token: '',
  chat_id: '',
  url: '',
  secret: '',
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
    flash('节点已更新')
  } else {
    const res = await apiFetch('/api/v1/admin/nodes', { method: 'POST', body: JSON.stringify(payload) })
    installCmdModal.value = res.install_command
    flash('节点已创建，请复制一键安装命令（密钥仅展示一次）')
  }
  showNodeModal.value = false
  await loadNodes()
  await loadVisibility()
}

async function deleteNode(n: AdminNode) {
  if (!confirm(`确认删除节点「${n.name}」及其全部记录吗？`)) return
  await apiFetch(`/api/v1/admin/nodes/${n.id}`, { method: 'DELETE' })
  flash('节点已删除')
  await loadNodes()
  await loadVisibility()
}

async function rotateSecret(n: AdminNode) {
  if (!confirm(`轮换「${n.name}」密钥后，旧 Agent 将立即断开并需重新配置，继续吗？`)) return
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
  flash('访客可见性配置已生效（服务端立即裁剪推送）')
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
  flash('拨测目标已添加并下发至所有在线节点')
  await loadPingTargets()
}

async function togglePingTarget(t: PingTarget) {
  await apiFetch(`/api/v1/admin/ping-targets/${t.id}`, {
    method: 'PUT',
    body: JSON.stringify({ ...t, enabled: !t.enabled })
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
  flash(`规则「${rule.name}」已保存`)
}

async function addChannel() {
  const cfg = newChannel.value.type === 'telegram'
    ? { bot_token: newChannel.value.bot_token, chat_id: newChannel.value.chat_id }
    : { url: newChannel.value.url, secret: newChannel.value.secret }
  await apiFetch('/api/v1/admin/notify-channels', {
    method: 'POST',
    body: JSON.stringify({ name: newChannel.value.name, type: newChannel.value.type, config: cfg, enabled: newChannel.value.enabled })
  })
  newChannel.value = { name: '', type: 'telegram', bot_token: '', chat_id: '', url: '', secret: '', enabled: true }
  flash('通知渠道已添加')
  await loadAlerts()
}

async function testChannel(id: number) {
  try {
    await apiFetch(`/api/v1/admin/notify-channels/${id}/test`, { method: 'POST' })
    flash('测试通知已发送')
  } catch (e: any) {
    alert(`发送失败: ${e.message}`)
  }
}

async function deleteChannel(id: number) {
  await apiFetch(`/api/v1/admin/notify-channels/${id}`, { method: 'DELETE' })
  await loadAlerts()
}

// System & Security
async function loadSystem() {
  const [s, t, a] = await Promise.all([
    apiFetch('/api/v1/admin/settings'),
    apiFetch('/api/v1/admin/tokens'),
    apiFetch('/api/v1/admin/audit-logs?limit=50')
  ])
  settings.value = s.settings
  excludeText.value = (s.settings.net_exclude_prefixes || []).join(', ')
  apiTokens.value = t.tokens || []
  auditLogs.value = a.logs || []
}

async function saveSettings() {
  if (!settings.value) return
  settings.value.net_exclude_prefixes = excludeText.value.split(',').map((s) => s.trim()).filter(Boolean)
  await apiFetch('/api/v1/admin/settings', { method: 'PUT', body: JSON.stringify(settings.value) })
  flash('系统设置已保存')
}

async function changePassword() {
  try {
    await apiFetch('/api/v1/auth/password', { method: 'POST', body: JSON.stringify(pwdForm.value) })
    pwdForm.value = { current_password: '', new_password: '' }
    user.value.must_change_password = false
    flash('密码修改成功')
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
    flash('二步验证 (TOTP) 已开启')
  } catch (e: any) {
    alert(e.message)
  }
}

async function disableTOTP() {
  const pw = prompt('请输入当前管理员密码以确认关闭二步验证：')
  if (!pw) return
  try {
    await apiFetch('/api/v1/auth/totp/disable', {
      method: 'POST',
      body: JSON.stringify({ current_password: pw })
    })
    user.value.totp_enabled = false
    flash('二步验证已关闭')
  } catch (e: any) {
    alert(e.message || '关闭失败')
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
  flash('已复制到剪贴板')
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
          ← 面板
        </RouterLink>
        <h1 class="text-sm sm:text-base font-bold text-[var(--text-main)] truncate">Probe 管理后台</h1>
      </div>
      <div class="flex items-center gap-2 shrink-0 text-xs">
        <button
          type="button"
          class="w-8 h-8 rounded-full probe-card flex items-center justify-center text-[var(--text-sub)] hover:text-[var(--text-main)]"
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
          退出
        </button>
      </div>
    </header>

    <!-- Initial Password Warning Banner -->
    <div
      v-if="user?.must_change_password"
      class="rounded-2xl bg-amber-500/12 border border-amber-500/35 text-amber-800 dark:text-amber-200 px-4 py-3 text-xs flex items-center justify-between gap-3"
    >
      <span class="leading-relaxed">当前仍在使用初始密码，请尽快在「系统与安全」中修改密码并开启 TOTP 二步验证。</span>
      <button
        type="button"
        class="shrink-0 whitespace-nowrap px-3 py-1.5 rounded-lg bg-amber-500 text-white font-medium hover:bg-amber-600 transition-colors"
        @click="tab = 'system'"
      >
        立即设置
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
        v-for="t in [
          { k: 'nodes', l: '节点管理' },
          { k: 'visibility', l: '访客权限矩阵' },
          { k: 'ping', l: '三网拨测目标' },
          { k: 'alerts', l: '告警与通知' },
          { k: 'system', l: '系统与安全' }
        ]"
        :key="t.k"
        type="button"
        class="px-3.5 py-2 rounded-xl text-xs font-medium transition-colors whitespace-nowrap"
        :class="tab === t.k ? 'bg-blue-600 text-white shadow-sm' : 'probe-card text-[var(--text-sub)] hover:text-[var(--text-main)]'"
        @click="tab = t.k as any"
      >
        {{ t.l }}
      </button>
    </nav>

    <!-- TAB 1: Nodes -->
    <section v-if="tab === 'nodes'" class="probe-card rounded-2xl p-4 space-y-4">
      <div class="flex items-center justify-between gap-2">
        <h2 class="text-sm font-bold text-[var(--text-main)]">服务器节点 ({{ nodes.length }})</h2>
        <button
          type="button"
          class="px-3.5 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium whitespace-nowrap transition-colors"
          @click="openCreateNode"
        >
          + 添加节点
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
                {{ n.country_code || '-' }} · {{ n.os_id || '待上报' }} · 排序 {{ n.sort_order }}
              </div>
            </div>
            <span
              class="shrink-0 px-2 py-0.5 rounded-full text-[11px] font-medium"
              :class="n.guest_visible ? 'bg-emerald-500/12 text-emerald-600 dark:text-emerald-400' : 'bg-slate-500/15 text-[var(--text-sub)]'"
            >
              {{ n.guest_visible ? '访客可见' : '仅管理员' }}
            </span>
          </div>

          <div class="grid grid-cols-2 gap-2 text-[11px] text-[var(--text-sub)]">
            <div class="truncate">IP：<span class="font-mono text-[var(--text-main)]">{{ n.ipv4 || '—' }}</span></div>
            <div class="truncate">配额：<span class="text-[var(--text-main)]">{{ n.traffic_quota_bytes ? formatBytes(n.traffic_quota_bytes) : '不限' }}</span></div>
            <div class="truncate">计费：<span class="text-[var(--text-main)]">{{ n.traffic_mode }} / {{ n.reset_day }}日</span></div>
            <div class="truncate">到期：<span class="text-[var(--text-main)]">{{ n.expire_at ? n.expire_at.slice(0, 10) : '未设' }}</span></div>
          </div>

          <div class="flex items-center justify-end gap-2 pt-2 border-t border-[var(--border-card)]">
            <button type="button" class="px-2.5 py-1 rounded-lg bg-blue-500/10 text-blue-600 dark:text-blue-400 font-medium" @click="openEditNode(n)">编辑</button>
            <button type="button" class="px-2.5 py-1 rounded-lg bg-amber-500/10 text-amber-600 dark:text-amber-400 font-medium" @click="rotateSecret(n)">轮换密钥</button>
            <button type="button" class="px-2.5 py-1 rounded-lg bg-red-500/10 text-red-600 dark:text-red-400 font-medium" @click="deleteNode(n)">删除</button>
          </div>
        </div>
      </div>

      <!-- Desktop Table (md+) -->
      <div class="hidden md:block overflow-x-auto">
        <table class="w-full min-w-[740px] text-xs text-left">
          <thead>
            <tr class="border-b border-[var(--border-card)] text-[var(--text-sub)]">
              <th class="py-2.5 pr-3 whitespace-nowrap">排序</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">名称 / 地区</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">IP 地址</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">流量配额 / 计费</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">价格 / 到期</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">访客可见</th>
              <th class="py-2.5 text-right whitespace-nowrap">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in nodes" :key="n.id" class="border-b border-[var(--border-card)]/60">
              <td class="py-2.5 pr-3 tabular-nums whitespace-nowrap">{{ n.sort_order }}</td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                <div class="font-semibold text-[var(--text-main)]">{{ n.name }}</div>
                <div class="text-[11px] text-[var(--text-sub)]">{{ n.country_code || '-' }} · {{ n.os_id || '待上报' }}</div>
              </td>
              <td class="py-2.5 pr-3 font-mono text-[11px] whitespace-nowrap">{{ n.ipv4 || '—' }}</td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                {{ n.traffic_quota_bytes ? formatBytes(n.traffic_quota_bytes) : '不限' }}
                <span class="text-[var(--text-sub)]">({{ n.traffic_mode }} / {{ n.reset_day }}日)</span>
              </td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                {{ n.price_cents ? `${n.currency} ${(n.price_cents / 100).toFixed(2)}/${n.billing_cycle}` : '—' }}
                <div class="text-[11px] text-[var(--text-sub)]">{{ n.expire_at ? n.expire_at.slice(0, 10) : '未设到期' }}</div>
              </td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                <span
                  class="px-2 py-0.5 rounded-full text-[11px] font-medium"
                  :class="n.guest_visible ? 'bg-emerald-500/12 text-emerald-600 dark:text-emerald-400' : 'bg-slate-500/15 text-[var(--text-sub)]'"
                >
                  {{ n.guest_visible ? '可见' : '隐藏' }}
                </span>
              </td>
              <td class="py-2.5 text-right whitespace-nowrap space-x-2">
                <button type="button" class="px-2 py-1 rounded-lg hover:bg-blue-500/10 text-blue-600 dark:text-blue-400 font-medium" @click="openEditNode(n)">编辑</button>
                <button type="button" class="px-2 py-1 rounded-lg hover:bg-amber-500/10 text-amber-600 dark:text-amber-400 font-medium" @click="rotateSecret(n)">轮换密钥</button>
                <button type="button" class="px-2 py-1 rounded-lg hover:bg-red-500/10 text-red-600 dark:text-red-400 font-medium" @click="deleteNode(n)">删除</button>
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
            <span>允许访客免登录访问监控面板（总开关）</span>
          </label>
          <p class="text-xs text-[var(--text-sub)]">关闭后，未登录访客将直接跳转至登录页</p>
        </div>
        <button
          type="button"
          class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium whitespace-nowrap"
          @click="saveVisibility"
        >
          保存权限配置
        </button>
      </div>

      <!-- Overview fields -->
      <div class="space-y-2">
        <div class="text-xs font-semibold text-[var(--text-sub)]">全局概览卡片可见性</div>
        <div class="flex flex-wrap gap-2">
          <label
            v-for="f in visFields.filter(x => !x.node_scoped)"
            :key="f.key"
            class="flex items-center gap-2 px-3 py-2 rounded-xl bg-[var(--bg-subtle)] text-xs cursor-pointer"
          >
            <input v-model="visConfig.field_defaults[f.key]" type="checkbox" class="w-3.5 h-3.5 accent-blue-600" />
            <span>{{ f.label }}</span>
          </label>
        </div>
      </div>

      <!-- Node-Field Matrix -->
      <div class="space-y-2">
        <div class="text-xs text-[var(--text-sub)] leading-relaxed">
          节点字段权限矩阵（左右滑动查看全部字段）：点击单元格切换三态（<b>继承</b> = 沿用表头全局默认 · <b>显示</b> = 强制显示 · <b>隐藏</b> = 强制隐藏，服务端不返回该字段）
        </div>
        <div class="overflow-x-auto border border-[var(--border-card)] rounded-xl">
          <table class="w-full text-[11px]">
            <thead>
              <tr class="border-b border-[var(--border-card)] bg-[var(--bg-subtle)]">
                <th class="py-2.5 px-3 text-left sticky left-0 z-10 bg-[var(--bg-subtle)] min-w-[120px] whitespace-nowrap">节点 \ 字段</th>
                <th class="py-2.5 px-2 text-center whitespace-nowrap">整卡可见</th>
                <th v-for="f in visFields.filter(x => x.node_scoped)" :key="f.key" class="py-2 px-2 text-center whitespace-nowrap">
                  <div class="font-medium">{{ f.label }}</div>
                  <label class="inline-flex items-center gap-1 mt-1 text-[10px] text-[var(--text-sub)] cursor-pointer">
                    <input v-model="visConfig.field_defaults[f.key]" type="checkbox" class="accent-blue-600" />
                    <span>默认</span>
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
                    {{ getOverride(n.id, f.key) === 1 ? '显示' : getOverride(n.id, f.key) === 2 ? '隐藏' : '继承' }}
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
        <h2 class="text-sm font-bold text-[var(--text-main)]">三网线路拨测目标</h2>
        <p class="text-xs text-[var(--text-sub)] mt-0.5">支持内置与自定义，保存后自动实时推送至所有在线 Agent</p>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-6 gap-2.5">
        <select v-model="newTarget.isp" class="probe-input">
          <option value="CT">电信 (CT)</option>
          <option value="CU">联通 (CU)</option>
          <option value="CM">移动 (CM)</option>
        </select>
        <input v-model="newTarget.name" placeholder="名称 (如 广东电信)" class="probe-input" />
        <input v-model="newTarget.host" placeholder="Host / IP" class="probe-input" />
        <input v-model.number="newTarget.port" type="number" placeholder="端口 (443)" class="probe-input" />
        <select v-model="newTarget.method" class="probe-input">
          <option value="tcp">TCP Ping</option>
          <option value="icmp">ICMP</option>
        </select>
        <button
          type="button"
          class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-sm font-medium whitespace-nowrap transition-colors"
          @click="addPingTarget"
        >
          添加目标
        </button>
      </div>

      <div class="overflow-x-auto">
        <table class="w-full min-w-[520px] text-xs text-left">
          <thead>
            <tr class="border-b border-[var(--border-card)] text-[var(--text-sub)]">
              <th class="py-2.5 pr-3 whitespace-nowrap">运营商</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">名称</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">目标地址</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">协议</th>
              <th class="py-2.5 pr-3 whitespace-nowrap">启用</th>
              <th class="py-2.5 text-right whitespace-nowrap">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="t in pingTargets" :key="t.id" class="border-b border-[var(--border-card)]/60">
              <td class="py-2.5 pr-3 font-semibold whitespace-nowrap">{{ t.isp }}</td>
              <td class="py-2.5 pr-3 whitespace-nowrap">{{ t.name }}</td>
              <td class="py-2.5 pr-3 font-mono whitespace-nowrap">{{ t.host }}:{{ t.port }}</td>
              <td class="py-2.5 pr-3 uppercase whitespace-nowrap">{{ t.method }}</td>
              <td class="py-2.5 pr-3 whitespace-nowrap">
                <input type="checkbox" :checked="t.enabled" class="w-4 h-4 accent-blue-600" @change="togglePingTarget(t)" />
              </td>
              <td class="py-2.5 text-right whitespace-nowrap">
                <button
                  type="button"
                  class="px-2.5 py-1 rounded-lg bg-red-500/10 text-red-600 dark:text-red-400 font-medium hover:bg-red-500/20"
                  @click="removePingTarget(t.id)"
                >
                  删除
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <!-- TAB 4: Alerts & Notify -->
    <section v-if="tab === 'alerts'" class="space-y-4">
      <div class="probe-card rounded-2xl p-4 space-y-3">
        <h2 class="text-sm font-bold text-[var(--text-main)]">通知渠道（Telegram / Webhook）</h2>
        <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-2.5">
          <input v-model="newChannel.name" placeholder="渠道名称" class="probe-input" />
          <select v-model="newChannel.type" class="probe-input">
            <option value="telegram">Telegram Bot</option>
            <option value="webhook">Webhook</option>
          </select>
          <template v-if="newChannel.type === 'telegram'">
            <input v-model="newChannel.bot_token" placeholder="Bot Token" class="probe-input" />
            <input v-model="newChannel.chat_id" placeholder="Chat ID" class="probe-input" />
          </template>
          <template v-else>
            <input v-model="newChannel.url" placeholder="Webhook URL" class="probe-input" />
            <input v-model="newChannel.secret" placeholder="HMAC Secret (可选)" class="probe-input" />
          </template>
          <button
            type="button"
            class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-sm font-medium whitespace-nowrap"
            @click="addChannel"
          >
            添加渠道
          </button>
        </div>
        <div class="space-y-1.5 text-xs">
          <div
            v-for="c in channels"
            :key="c.id"
            class="flex items-center justify-between gap-2 py-2.5 border-b border-[var(--border-card)]/60"
          >
            <div class="min-w-0 truncate">
              <span class="font-semibold">{{ c.name }}</span>
              <span class="ml-2 px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] uppercase text-[10px]">{{ c.type }}</span>
            </div>
            <div class="flex items-center gap-2 shrink-0">
              <button type="button" class="px-2.5 py-1 rounded-lg bg-blue-500/10 text-blue-600 dark:text-blue-400 font-medium" @click="testChannel(c.id)">发送测试</button>
              <button type="button" class="px-2.5 py-1 rounded-lg bg-red-500/10 text-red-600 dark:text-red-400 font-medium" @click="deleteChannel(c.id)">删除</button>
            </div>
          </div>
        </div>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-3">
        <h2 class="text-sm font-bold text-[var(--text-main)]">告警规则（迟滞防抖与静默期）</h2>
        <div class="overflow-x-auto">
          <table class="w-full min-w-[600px] text-xs text-left">
            <thead>
              <tr class="border-b border-[var(--border-card)] text-[var(--text-sub)]">
                <th class="py-2 pr-3 whitespace-nowrap">规则</th>
                <th class="py-2 pr-3 whitespace-nowrap">阈值</th>
                <th class="py-2 pr-3 whitespace-nowrap">触发次数</th>
                <th class="py-2 pr-3 whitespace-nowrap">恢复次数</th>
                <th class="py-2 pr-3 whitespace-nowrap">静默(秒)</th>
                <th class="py-2 pr-3 whitespace-nowrap">启用</th>
                <th class="py-2 text-right whitespace-nowrap">操作</th>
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
                  <button type="button" class="px-2.5 py-1 rounded-lg bg-blue-500/10 text-blue-600 dark:text-blue-400 font-medium" @click="saveRule(r)">保存</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-2">
        <h2 class="text-sm font-bold text-[var(--text-main)]">最近告警事件</h2>
        <div
          v-for="ev in alertEvents"
          :key="ev.id"
          class="flex flex-col sm:flex-row sm:items-center justify-between gap-1 text-xs py-2 border-b border-[var(--border-card)]/60"
        >
          <div>
            <span class="font-semibold" :class="ev.resolved_at ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-500'">
              {{ ev.resolved_at ? '[已恢复]' : '[告警中]' }}
            </span>
            <span class="ml-1.5">{{ ev.message }}</span>
          </div>
          <span class="text-[var(--text-sub)] shrink-0">{{ new Date(ev.started_at).toLocaleString() }}</span>
        </div>
        <div v-if="!alertEvents.length" class="text-xs text-[var(--text-sub)] py-4 text-center">暂无告警事件</div>
      </div>
    </section>

    <!-- TAB 5: System & Security -->
    <section v-if="tab === 'system' && settings" class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <div class="probe-card rounded-2xl p-4 space-y-4">
        <h2 class="text-sm font-bold text-[var(--text-main)]">站点与采集设置</h2>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 text-xs">
          <label class="block space-y-1.5">
            <span class="block text-[var(--text-sub)] font-medium">站点标题</span>
            <input v-model="settings.site_title" class="probe-input" />
          </label>
          <label class="block space-y-1.5">
            <span class="block text-[var(--text-sub)] font-medium">默认资产币种</span>
            <select v-model="settings.default_currency" class="probe-input">
              <option>CNY</option><option>USD</option><option>EUR</option><option>HKD</option><option>JPY</option><option>GBP</option><option>SGD</option>
            </select>
          </label>
          <div class="space-y-1.5">
            <span class="block text-[var(--text-sub)] font-medium">延迟黄 / 红阈值 (ms)</span>
            <div class="grid grid-cols-2 gap-2">
              <input v-model.number="settings.ping_latency_yellow" type="number" class="probe-input" />
              <input v-model.number="settings.ping_latency_red" type="number" class="probe-input" />
            </div>
          </div>
          <div class="space-y-1.5">
            <span class="block text-[var(--text-sub)] font-medium">丢包黄 / 红阈值 (%)</span>
            <div class="grid grid-cols-2 gap-2">
              <input v-model.number="settings.ping_loss_yellow" type="number" class="probe-input" />
              <input v-model.number="settings.ping_loss_red" type="number" class="probe-input" />
            </div>
          </div>
        </div>
        <label class="block space-y-1.5 text-xs">
          <span class="block text-[var(--text-sub)] font-medium">排除虚拟网卡前缀（逗号分隔）</span>
          <input v-model="excludeText" class="probe-input font-mono" />
        </label>
        <button
          type="button"
          class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium transition-colors"
          @click="saveSettings"
        >
          保存系统设置
        </button>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-4">
        <h2 class="text-sm font-bold text-[var(--text-main)]">账号安全（密码 &amp; TOTP 二步验证）</h2>
        <div class="flex flex-col sm:flex-row gap-2.5">
          <input v-model="pwdForm.current_password" type="password" placeholder="当前密码" class="probe-input flex-1" />
          <input v-model="pwdForm.new_password" type="password" placeholder="新密码 (≥8位)" class="probe-input flex-1" />
          <button
            type="button"
            class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shrink-0 whitespace-nowrap transition-colors"
            @click="changePassword"
          >
            修改密码
          </button>
        </div>

        <div class="pt-3 border-t border-[var(--border-card)] space-y-3 text-xs">
          <div class="flex items-center justify-between gap-2">
            <span>TOTP 二步验证状态：<b>{{ user?.totp_enabled ? '已开启' : '未开启' }}</b></span>
            <button
              v-if="!user?.totp_enabled"
              type="button"
              class="px-3.5 py-1.5 rounded-xl bg-emerald-600 hover:bg-emerald-700 text-white font-medium whitespace-nowrap"
              @click="startTOTP"
            >
              配置 TOTP
            </button>
            <button
              v-else
              type="button"
              class="px-3.5 py-1.5 rounded-xl bg-red-500 hover:bg-red-600 text-white font-medium whitespace-nowrap"
              @click="disableTOTP"
            >
              关闭 TOTP
            </button>
          </div>
          <div v-if="totpSetup" class="p-3.5 rounded-xl bg-[var(--bg-subtle)] space-y-2.5">
            <div>密钥：<code class="font-mono font-bold break-all">{{ totpSetup.secret }}</code></div>
            <div class="break-all text-[11px] text-[var(--text-sub)]">{{ totpSetup.otpauth_url }}</div>
            <div class="flex flex-col sm:flex-row gap-2">
              <input v-model="totpSetup.code" inputmode="numeric" placeholder="输入认证器 6 位验证码" class="probe-input flex-1" />
              <button type="button" class="px-4 py-2 rounded-xl bg-blue-600 text-white font-medium shrink-0 whitespace-nowrap" @click="confirmTOTP">
                确认开启
              </button>
            </div>
          </div>
        </div>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-3">
        <h2 class="text-sm font-bold text-[var(--text-main)]">API Tokens</h2>
        <div class="flex flex-col sm:flex-row gap-2.5">
          <input v-model="newTokenName" placeholder="Token 名称" class="probe-input flex-1" />
          <select v-model="newTokenScope" class="probe-input sm:!w-36">
            <option value="read">只读 (read)</option>
            <option value="admin">管理员 (admin)</option>
          </select>
          <button
            type="button"
            class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-xs font-medium shrink-0 whitespace-nowrap"
            @click="createToken"
          >
            创建
          </button>
        </div>
        <div v-if="createdTokenPlain" class="p-3 rounded-xl bg-emerald-500/12 border border-emerald-500/30 text-emerald-700 dark:text-emerald-300 font-mono text-xs break-all">
          请立即复制（仅显示一次）：{{ createdTokenPlain }}
        </div>
        <div v-for="tk in apiTokens" :key="tk.id" class="flex items-center justify-between text-xs py-2 border-b border-[var(--border-card)]/60">
          <span>{{ tk.name }} <span class="text-[var(--text-sub)]">({{ tk.scope }})</span></span>
          <button type="button" class="px-2.5 py-1 rounded-lg bg-red-500/10 text-red-600 dark:text-red-400 font-medium" @click="deleteToken(tk.id)">吊销</button>
        </div>
      </div>

      <div class="probe-card rounded-2xl p-4 space-y-2 max-h-80 overflow-y-auto">
        <h2 class="text-sm font-bold text-[var(--text-main)]">安全审计日志</h2>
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
        <h3 class="text-sm font-bold text-[var(--text-main)]">{{ editingNodeId ? '编辑节点' : '新增节点' }}</h3>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">名称 *</span><input v-model="nodeForm.name" required class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">访客别名（隐藏原名时展示）</span><input v-model="nodeForm.guest_alias" class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">国家/地区代码 (CN/HK/US)</span><input v-model="nodeForm.country_code" class="probe-input uppercase" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">排序值</span><input v-model.number="nodeForm.sort_order" type="number" class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">续费价格</span><input v-model.number="nodeForm.price_yuan" type="number" step="0.01" class="probe-input" /></label>
          <div class="space-y-1">
            <span class="block text-[var(--text-sub)]">币种 / 周期</span>
            <div class="grid grid-cols-2 gap-2">
              <select v-model="nodeForm.currency" class="probe-input">
                <option>USD</option><option>CNY</option><option>EUR</option><option>HKD</option><option>JPY</option><option>GBP</option>
              </select>
              <select v-model="nodeForm.billing_cycle" class="probe-input">
                <option value="monthly">月付</option><option value="quarterly">季付</option><option value="semiannual">半年</option>
                <option value="yearly">年付</option><option value="biennial">两年</option><option value="triennial">三年</option><option value="onetime">一次性</option>
              </select>
            </div>
          </div>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">到期日期</span><input v-model="nodeForm.expire_at" type="date" class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">月流量配额 (GB, 0=无限)</span><input v-model.number="nodeForm.quota_gb" type="number" step="0.1" class="probe-input" /></label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">流量计费方式</span>
            <select v-model="nodeForm.traffic_mode" class="probe-input">
              <option value="sum">双向合计 (出+入)</option>
              <option value="out">仅计出站</option>
              <option value="max">取较大一侧</option>
            </select>
          </label>
          <label class="block space-y-1"><span class="text-[var(--text-sub)]">每月重置日 (1-31)</span><input v-model.number="nodeForm.reset_day" type="number" min="1" max="31" class="probe-input" /></label>
        </div>
        <div class="flex items-center gap-5 pt-1">
          <label class="flex items-center gap-2 cursor-pointer"><input v-model="nodeForm.guest_visible" type="checkbox" class="w-4 h-4 accent-blue-600" /> 访客可见</label>
          <label class="flex items-center gap-2 cursor-pointer"><input v-model="nodeForm.enabled" type="checkbox" class="w-4 h-4 accent-blue-600" /> 启用节点</label>
        </div>
        <div class="flex justify-end gap-2 pt-2">
          <button type="button" class="px-4 py-2 rounded-xl border border-[var(--border-card)] text-[var(--text-main)]" @click="showNodeModal = false">取消</button>
          <button type="submit" class="px-4 py-2 rounded-xl bg-blue-600 hover:bg-blue-700 text-white font-medium">保存</button>
        </div>
      </form>
    </div>

    <!-- One-click Agent Install Command Modal -->
    <div v-if="installCmdModal" class="fixed inset-0 bg-black/55 z-50 flex items-center justify-center p-4" @click.self="installCmdModal = ''">
      <div class="probe-card rounded-2xl w-full max-w-2xl p-5 space-y-3">
        <h3 class="text-sm font-bold text-[var(--text-main)]">Linux Agent 一键安装命令（密钥仅展示一次）</h3>
        <pre class="p-3.5 rounded-xl bg-slate-900 text-emerald-300 text-xs overflow-x-auto whitespace-pre-wrap break-all">{{ installCmdModal }}</pre>
        <div class="flex justify-end gap-2 text-xs">
          <button type="button" class="px-4 py-2 rounded-xl bg-blue-600 text-white font-medium" @click="copyText(installCmdModal)">复制命令</button>
          <button type="button" class="px-4 py-2 rounded-xl border border-[var(--border-card)]" @click="installCmdModal = ''">关闭</button>
        </div>
      </div>
    </div>
  </div>
</template>
