<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ApiError } from '../api/client'
import Icon from '../components/Icon.vue'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()

const mode = ref<'login' | 'register' | 'pending'>('login')
const busy = ref(false)
const error = ref('')
const pendingName = ref('')
const loginForm = reactive({ username: '', password: '' })
const regForm = reactive({ username: '', display_name: '', password: '' })

function switchMode(m: 'login' | 'register') {
  mode.value = m
  error.value = ''
}
async function submitLogin() {
  error.value = ''
  if (!loginForm.username.trim() || !loginForm.password) {
    error.value = '请输入用户名和密码'
    return
  }
  busy.value = true
  try {
    const user = await auth.login(loginForm.username.trim(), loginForm.password)
    if (user.must_change_password) {
      router.push('/account')
      return
    }
    const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : '/projects'
    router.push(redirect || '/projects')
  } catch (e: any) {
    error.value = e instanceof ApiError ? e.message : '登录失败，请稍后再试'
  } finally {
    busy.value = false
  }
}
async function submitRegister() {
  error.value = ''
  if (!regForm.username.trim() || !regForm.password) {
    error.value = '请填写用户名和密码'
    return
  }
  if (regForm.password.length < 10) {
    error.value = '密码至少 10 位'
    return
  }
  busy.value = true
  try {
    const user = await auth.register(regForm.username.trim(), regForm.display_name.trim(), regForm.password)
    pendingName.value = user.username
    mode.value = 'pending'
  } catch (e: any) {
    error.value = e instanceof ApiError ? e.message : '注册失败，请稍后再试'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="auth-wrap">
    <div class="auth-card">
      <div style="display: flex; justify-content: center">
        <span class="brand" style="font-size: 17px"><span class="brand-mark" style="width: 28px; height: 28px">b</span>bard</span>
      </div>

      <template v-if="mode === 'login'">
        <h1>继续写你的故事</h1>
        <div class="sub">登录后继续你的小说或游戏脚本</div>
        <div v-if="error" class="auth-error">{{ error }}</div>
        <form class="col" style="gap: 12px" @submit.prevent="submitLogin">
          <div class="field">
            <label for="login-user">用户名</label>
            <input id="login-user" v-model="loginForm.username" class="inp" autocomplete="username" placeholder="输入用户名" />
          </div>
          <div class="field">
            <label for="login-pass">密码</label>
            <input id="login-pass" v-model="loginForm.password" class="inp" type="password" autocomplete="current-password" placeholder="输入密码" />
          </div>
          <button class="btn primary" type="submit" :disabled="busy" style="height: 36px">{{ busy ? '登录中…' : '登录' }}</button>
        </form>
        <div class="sub">还没有账号？<a href="#" @click.prevent="switchMode('register')">注册</a></div>
        <div class="auth-tip">
          <div class="row" style="gap: 6px; margin-bottom: 4px"><Icon name="lock" :size="13" /> 首次启动？</div>
          管理员账号和随机密码打印在容器日志里：<code class="mono">docker logs bard</code>。不提供找回入口，忘记密码请联系管理员重置。
        </div>
      </template>

      <template v-else-if="mode === 'register'">
        <h1>注册账号</h1>
        <div class="sub">注册后需要管理员审核通过才能登录</div>
        <div v-if="error" class="auth-error">{{ error }}</div>
        <form class="col" style="gap: 12px" @submit.prevent="submitRegister">
          <div class="field">
            <label for="reg-user">用户名</label>
            <input id="reg-user" v-model="regForm.username" class="inp" autocomplete="username" placeholder="例如 linwan" />
            <span class="hint">3–32 位，字母、数字、下划线、连字符</span>
          </div>
          <div class="field">
            <label for="reg-name">显示名</label>
            <input id="reg-name" v-model="regForm.display_name" class="inp" placeholder="可选，例如 林晚" />
          </div>
          <div class="field">
            <label for="reg-pass">密码</label>
            <input id="reg-pass" v-model="regForm.password" class="inp" type="password" autocomplete="new-password" placeholder="至少 10 位" />
            <span class="hint">至少 10 位</span>
          </div>
          <button class="btn primary" type="submit" :disabled="busy" style="height: 36px">{{ busy ? '提交中…' : '提交注册' }}</button>
        </form>
        <div class="sub">已有账号？<a href="#" @click.prevent="switchMode('login')">登录</a></div>
      </template>

      <template v-else>
        <div style="display: flex; justify-content: center; color: var(--accent)"><Icon name="check" :size="34" /></div>
        <h1>注册已提交</h1>
        <div class="sub">账号 <b class="mono">{{ pendingName }}</b> 正在等待管理员审核</div>
        <div class="auth-tip">审核通过后即可登录。管理员可以禁用或重置任何账号的密码。请耐心等待，无需重复提交。</div>
        <button class="btn primary" type="button" @click="switchMode('login')">返回登录</button>
      </template>
    </div>
  </div>
</template>
