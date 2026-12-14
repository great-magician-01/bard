<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { useWorkspaceStore } from '../stores/workspace'
import { formatDateTime, userStatusLabel } from '../lib/format'

const auth = useAuthStore()
const ui = useUiStore()
const ws = useWorkspaceStore()
const router = useRouter()
const form = reactive({ current: '', next: '', confirm: '' })
const busy = ref(false)
const error = ref('')

async function submit() {
  error.value = ''
  if (!form.current || !form.next) {
    error.value = '请填写当前密码和新密码'
    return
  }
  if (form.next.length < 10) {
    error.value = '新密码至少 10 位'
    return
  }
  if (form.next !== form.confirm) {
    error.value = '两次输入的新密码不一致'
    return
  }
  busy.value = true
  try {
    const wasMust = !!auth.user?.must_change_password
    await auth.changePassword(form.current, form.next)
    form.current = ''
    form.next = ''
    form.confirm = ''
    ui.toast('密码已修改', 'success')
    if (wasMust) router.push('/projects')
  } catch (e: any) {
    error.value = e?.message || '修改密码失败'
  } finally {
    busy.value = false
  }
}
async function logout() {
  ws.disconnect()
  await auth.logout()
  router.push('/login')
}
function back() {
  router.push('/projects')
}
</script>

<template>
  <div class="page">
    <header class="topbar">
      <RouterLink to="/projects" class="brand"><span class="brand-mark">b</span>bard</RouterLink>
      <span class="muted">·</span>
      <span style="font-weight: 600">账号与密码</span>
      <div class="grow"></div>
      <button class="btn ghost" type="button" @click="back">返回项目</button>
      <button class="btn ghost" type="button" @click="logout"><Icon name="logout" v-if="false" />退出登录</button>
    </header>
    <main class="projects-main" style="max-width: 760px">
      <div v-if="auth.user?.must_change_password" class="auth-error">
        首次登录或密码被重置后需要先修改密码，才能继续使用工作台。
      </div>
      <div class="card">
        <div class="card-title">账号信息</div>
        <div class="kv-grid" style="grid-template-columns: repeat(3, minmax(0, 1fr))">
          <div class="kv-item"><span class="k">用户名</span><span class="v mono">{{ auth.user?.username }}</span></div>
          <div class="kv-item"><span class="k">显示名</span><span class="v">{{ auth.user?.display_name || '（未设置）' }}</span></div>
          <div class="kv-item"><span class="k">角色 / 状态</span><span class="v">{{ auth.user?.role === 'admin' ? '管理员' : '普通用户' }} · {{ userStatusLabel(auth.user?.status || '') }}</span></div>
          <div class="kv-item"><span class="k">注册时间</span><span class="v">{{ formatDateTime(auth.user?.created_at) }}</span></div>
          <div class="kv-item"><span class="k">最近登录</span><span class="v">{{ formatDateTime(auth.user?.last_login_at) || '—' }}</span></div>
          <div class="kv-item"><span class="k">强制改密</span><span class="v">{{ auth.user?.must_change_password ? '是' : '否' }}</span></div>
        </div>
      </div>
      <div class="card">
        <div class="card-title">修改密码</div>
        <div v-if="error" class="auth-error" style="margin-bottom: 10px">{{ error }}</div>
        <form class="col" style="gap: 12px; max-width: 420px" @submit.prevent="submit">
          <div class="field">
            <label for="cp-cur">当前密码</label>
            <input id="cp-cur" v-model="form.current" class="inp" type="password" autocomplete="current-password" />
          </div>
          <div class="field">
            <label for="cp-new">新密码</label>
            <input id="cp-new" v-model="form.next" class="inp" type="password" autocomplete="new-password" placeholder="至少 10 位" />
          </div>
          <div class="field">
            <label for="cp-cfm">确认新密码</label>
            <input id="cp-cfm" v-model="form.confirm" class="inp" type="password" autocomplete="new-password" />
          </div>
          <div>
            <button class="btn primary" type="submit" :disabled="busy">{{ busy ? '提交中…' : '修改密码' }}</button>
          </div>
        </form>
      </div>
    </main>
  </div>
</template>
