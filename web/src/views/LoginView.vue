<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { apiFetch } from '../api/client'

const router = useRouter()
const username = ref('admin')
const password = ref('')
const totpCode = ref('')
const needTOTP = ref(false)
const loading = ref(false)
const error = ref('')

async function submit() {
  loading.value = true
  error.value = ''
  try {
    const res = await apiFetch('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({
        username: username.value,
        password: password.value,
        totp_code: totpCode.value
      })
    })
    if (res.totp_required) {
      needTOTP.value = true
      return
    }
    router.replace('/admin')
  } catch (e: any) {
    error.value = e.message || '登录失败'
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="min-h-dvh flex items-center justify-center p-4">
    <form class="probe-card rounded-2xl w-full max-w-sm p-6 space-y-4" @submit.prevent="submit">
      <div class="text-center space-y-1">
        <h1 class="text-lg font-bold text-[var(--text-main)]">管理员登录</h1>
        <p class="text-xs text-[var(--text-sub)]">登录以管理节点、访客权限与告警配置</p>
      </div>

      <div v-if="error" class="text-xs text-red-600 dark:text-red-300 bg-red-500/10 border border-red-500/30 rounded-xl px-3 py-2">
        {{ error }}
      </div>

      <div class="space-y-1.5">
        <label class="block text-xs font-medium text-[var(--text-sub)]">用户名</label>
        <input v-model="username" required autocomplete="username" class="probe-input" />
      </div>

      <div class="space-y-1.5">
        <label class="block text-xs font-medium text-[var(--text-sub)]">密码</label>
        <input v-model="password" type="password" required autocomplete="current-password" class="probe-input" />
      </div>

      <div v-if="needTOTP" class="space-y-1.5">
        <label class="block text-xs font-medium text-[var(--text-sub)]">二步验证码 (TOTP)</label>
        <input v-model="totpCode" inputmode="numeric" maxlength="6" placeholder="6 位动态码" class="probe-input" />
      </div>

      <button
        type="submit"
        :disabled="loading"
        class="w-full py-2.5 rounded-xl bg-blue-600 hover:bg-blue-700 text-white text-sm font-medium transition-colors disabled:opacity-50"
      >
        {{ loading ? '登录中...' : '登录' }}
      </button>

      <div class="text-center pt-1">
        <RouterLink to="/" class="inline-flex items-center gap-1 text-xs text-[var(--text-sub)] hover:text-blue-500 transition-colors">
          ← 返回监控面板
        </RouterLink>
      </div>
    </form>
  </div>
</template>
