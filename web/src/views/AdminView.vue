<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import type { ModelProfile, User } from '../api/types'
import Icon from '../components/Icon.vue'
import Modal from '../components/Modal.vue'
import { auditActionLabel, formatDateTime, formatNumber, userStatusLabel } from '../lib/format'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'

const router = useRouter()
const auth = useAuthStore()
const ui = useUiStore()

type Tab = 'users' | 'profiles' | 'usage' | 'audit'
const tab = ref<Tab>('users')

const users = ref<User[]>([])
const counts = reactive<Record<string, number>>({ pending: 0, active: 0, disabled: 0 })
const loadingUsers = ref(false)
const resetResult = ref<{ username: string; password: string } | null>(null)
const actionBusy = ref('')

const profiles = ref<ModelProfile[]>([])
const bindings = reactive<Record<string, string>>({})
const savingBindings = ref(false)
const profileModal = ref(false)
const editingProfile = ref<ModelProfile | null>(null)
const profileError = ref('')
const savingProfile = ref(false)
const deleteProfileTarget = ref<ModelProfile | null>(null)
const profileForm = reactive({
  name: '', base_url: '', api_key: '', model: '', stream: true, json_schema: false,
  max_context: 32000, max_output: 4096, concurrency: 2, enabled: true,
})

const usage = ref<any>(null)
const usageMonth = ref('')
const loadingUsage = ref(false)
const audits = ref<any[]>([])
const loadingAudits = ref(false)

const purposes: { key: string; label: string; desc: string }[] = [
  { key: 'extract', label: '抽取', desc: '实体、事实、伏笔抽取与摘要' },
  { key: 'summarize', label: '摘要', desc: '章摘要与分层汇总' },
  { key: 'review', label: '审稿', desc: '一致性、角色伏笔、文笔' },
  { key: 'assist', label: '续写与改写', desc: '行内辅助与幽灵续写' },
  { key: 'art_prompt', label: '美术提示词', desc: '批量生成美术提示词' },
]
const enabledProfiles = computed(() => profiles.value.filter((p) => p.enabled))

function capChips(p: ModelProfile): string[] {
  const out: string[] = []
  if (p.capabilities.stream) out.push('流式')
  if (p.capabilities.json_schema) out.push('JSON Schema')
  const ctx = p.capabilities.max_context || 0
  if (ctx >= 1000000) out.push('1M')
  else if (ctx >= 1000) out.push(Math.round(ctx / 1000) + 'k')
  if (p.capabilities.max_output) out.push('输出 ' + p.capabilities.max_output)
  return out
}

async function loadUsers() {
  loadingUsers.value = true
  try {
    const res = await api.get<{ items: User[]; counts?: Record<string, number> }>('/admin/users')
    users.value = res.items || []
    if (res.counts) Object.assign(counts, res.counts)
  } catch (e: any) {
    ui.toast(e?.message || '加载用户失败', 'error')
  } finally {
    loadingUsers.value = false
  }
}
async function userAction(id: string, action: 'approve' | 'disable' | 'enable', username: string) {
  actionBusy.value = id + action
  try {
    await api.post('/admin/users/' + id + '/' + action)
    ui.toast('已' + (action === 'approve' ? '通过' : action === 'disable' ? '禁用' : '启用') + '账号 ' + username, 'success')
    await loadUsers()
  } catch (e: any) {
    ui.toast(e?.message || '操作失败', 'error')
  } finally {
    actionBusy.value = ''
  }
}
async function resetPassword(u: User) {
  actionBusy.value = u.id + 'reset'
  try {
    const res = await api.post<{ password: string }>('/admin/users/' + u.id + '/reset-password')
    resetResult.value = { username: u.username, password: res.password }
    await loadUsers()
  } catch (e: any) {
    ui.toast(e?.message || '重置密码失败', 'error')
  } finally {
    actionBusy.value = ''
  }
}
async function copyPassword() {
  if (!resetResult.value) return
  try {
    await navigator.clipboard.writeText(resetResult.value.password)
    ui.toast('密码已复制', 'success')
  } catch {
    ui.toast('复制失败，请手动记录', 'error')
  }
}
function canDisable(u: User): boolean {
  return u.status === 'active' && u.role !== 'admin' && u.id !== auth.user?.id
}
function pendingLabel(u: User): string {
  return userStatusLabel(u.status)
}

async function loadProfiles() {
  try {
    const [pres, bres] = await Promise.all([
      api.get<{ items: ModelProfile[] }>('/admin/model-profiles'),
      api.get<{ items: { purpose: string; profile_id: string }[] }>('/admin/ai-bindings'),
    ])
    profiles.value = pres.items || []
    for (const k of Object.keys(bindings)) delete bindings[k]
    for (const b of bres.items || []) bindings[b.purpose] = b.profile_id
  } catch (e: any) {
    ui.toast(e?.message || '加载模型档案失败', 'error')
  }
}
function openCreateProfile() {
  editingProfile.value = null
  profileForm.name = ''
  profileForm.base_url = ''
  profileForm.api_key = ''
  profileForm.model = ''
  profileForm.stream = true
  profileForm.json_schema = false
  profileForm.max_context = 32000
  profileForm.max_output = 4096
  profileForm.concurrency = 2
  profileForm.enabled = true
  profileError.value = ''
  profileModal.value = true
}
function openEditProfile(p: ModelProfile) {
  editingProfile.value = p
  profileForm.name = p.name
  profileForm.base_url = p.base_url
  profileForm.api_key = ''
  profileForm.model = p.model
  profileForm.stream = !!p.capabilities.stream
  profileForm.json_schema = !!p.capabilities.json_schema
  profileForm.max_context = p.capabilities.max_context || 32000
  profileForm.max_output = p.capabilities.max_output || 4096
  profileForm.concurrency = p.capabilities.concurrency || 2
  profileForm.enabled = p.enabled
  profileError.value = ''
  profileModal.value = true
}
async function submitProfile() {
  if (!profileForm.name.trim() || !profileForm.base_url.trim() || !profileForm.model.trim()) {
    profileError.value = '请填写名称、接口地址与模型名'
    return
  }
  savingProfile.value = true
  profileError.value = ''
  const body: Record<string, any> = {
    name: profileForm.name.trim(),
    base_url: profileForm.base_url.trim(),
    model: profileForm.model.trim(),
    capabilities: {
      stream: profileForm.stream,
      json_schema: profileForm.json_schema,
      max_context: Number(profileForm.max_context) || 32000,
      max_output: Number(profileForm.max_output) || 4096,
      concurrency: Number(profileForm.concurrency) || 2,
    },
    enabled: profileForm.enabled,
  }
  if (profileForm.api_key.trim()) body.api_key = profileForm.api_key.trim()
  try {
    if (editingProfile.value) {
      await api.patch('/admin/model-profiles/' + editingProfile.value.id, body)
      ui.toast('模型档案已更新', 'success')
    } else {
      await api.post('/admin/model-profiles', body)
      ui.toast('模型档案已创建', 'success')
    }
    profileModal.value = false
    await loadProfiles()
  } catch (e: any) {
    profileError.value = e?.message || '保存失败'
  } finally {
    savingProfile.value = false
  }
}
async function toggleProfile(p: ModelProfile) {
  try {
    await api.patch('/admin/model-profiles/' + p.id, { enabled: !p.enabled })
    await loadProfiles()
  } catch (e: any) {
    ui.toast(e?.message || '更新失败', 'error')
  }
}
async function confirmDeleteProfile() {
  const p = deleteProfileTarget.value
  deleteProfileTarget.value = null
  if (!p) return
  try {
    await api.del('/admin/model-profiles/' + p.id)
    ui.toast('模型档案已删除', 'success')
    await loadProfiles()
  } catch (e: any) {
    ui.toast(e?.message || '删除失败', 'error')
  }
}
async function saveBindings() {
  const items: { purpose: string; profile_id: string }[] = []
  for (const p of purposes) {
    const pid = bindings[p.key]
    if (pid) items.push({ purpose: p.key, profile_id: pid })
  }
  savingBindings.value = true
  try {
    await api.put('/admin/ai-bindings', { items })
    ui.toast('用途绑定已保存', 'success')
    await loadProfiles()
  } catch (e: any) {
    ui.toast(e?.message || '保存绑定失败', 'error')
  } finally {
    savingBindings.value = false
  }
}

function currentMonth(): string {
  const d = new Date()
  return d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0')
}
async function loadUsage() {
  if (!usageMonth.value) usageMonth.value = currentMonth()
  loadingUsage.value = true
  try {
    usage.value = await api.get('/admin/usage?month=' + usageMonth.value)
  } catch (e: any) {
    ui.toast(e?.message || '加载用量失败', 'error')
  } finally {
    loadingUsage.value = false
  }
}
async function loadAudits() {
  loadingAudits.value = true
  try {
    const res = await api.get<{ items: any[] }>('/admin/audit-logs?limit=100')
    audits.value = res.items || []
  } catch (e: any) {
    ui.toast(e?.message || '加载审计日志失败', 'error')
  } finally {
    loadingAudits.value = false
  }
}

function switchTab(t: Tab) {
  tab.value = t
  if (t === 'users') void loadUsers()
  else if (t === 'profiles') void loadProfiles()
  else if (t === 'usage') { if (!usageMonth.value) usageMonth.value = currentMonth(); void loadUsage() }
  else if (t === 'audit') void loadAudits()
}

function detailText(d: any): string {
  if (!d) return '{}'
  const s = JSON.stringify(d)
  return s.length > 90 ? s.slice(0, 90) + '…' : s
}
function logout() {
  void auth.logout().then(() => router.push('/login'))
}

onMounted(() => {
  usageMonth.value = currentMonth()
  void loadUsers()
})
</script>

<template>
  <div class="page">
    <header class="topbar">
      <span class="brand"><span class="brand-mark">b</span>bard</span>
      <span class="muted">·</span>
      <span style="font-weight: 600">管理后台</span>
      <span class="tag">仅管理员可见</span>
      <div class="grow"></div>
      <RouterLink class="btn ghost" to="/projects">返回项目</RouterLink>
      <span class="muted mono" style="font-size: 12px">{{ auth.user?.username }}</span>
      <button class="btn ghost" type="button" @click="logout"><Icon name="logout" :size="13" />退出</button>
    </header>

    <main class="submain" style="max-width: 1320px; width: 100%; margin: 0 auto">
      <div class="admin-layout">
        <aside class="admin-side">
          <button type="button" :class="{ on: tab === 'users' }" @click="switchTab('users')">
            <span class="row" style="gap: 7px"><Icon name="users" :size="14" />用户</span>
            <span v-if="counts.pending" class="tag warn">{{ counts.pending }}</span>
          </button>
          <button type="button" :class="{ on: tab === 'profiles' }" @click="switchTab('profiles')">
            <span class="row" style="gap: 7px"><Icon name="key" :size="14" />模型档案</span>
          </button>
          <button type="button" :class="{ on: tab === 'usage' }" @click="switchTab('usage')">
            <span class="row" style="gap: 7px"><Icon name="table" :size="14" />用量</span>
          </button>
          <button type="button" :class="{ on: tab === 'audit' }" @click="switchTab('audit')">
            <span class="row" style="gap: 7px"><Icon name="shield" :size="14" />审计日志</span>
          </button>
          <div class="muted" style="font-size: 11.5px; line-height: 1.65; padding: 12px 8px 0">
            管理员只管理账号、模型档案、用量与审计，看不到任何人的项目内容。
          </div>
        </aside>

        <section class="panel">
          <!-- Users -->
          <template v-if="tab === 'users'">
            <div class="panel-head">
              <span>用户 · 待审核 {{ counts.pending || 0 }}</span>
              <button class="btn sm" type="button" @click="loadUsers"><Icon name="refresh" :size="12" />刷新</button>
            </div>
            <div class="panel-body">
              <div class="muted" style="font-size: 12px">注册需要审核才能登录。密码只有本人知道，管理员只能重置；重置后的随机密码只显示一次。</div>
              <div class="table-wrap">
                <table class="tbl">
                  <thead><tr><th>用户名</th><th>显示名</th><th>角色</th><th>状态</th><th>注册时间</th><th>最近登录</th><th>操作</th></tr></thead>
                  <tbody>
                    <tr v-if="loadingUsers && users.length === 0"><td colspan="7" class="empty">正在加载…</td></tr>
                    <tr v-for="u in users" :key="u.id">
                      <td class="mono">{{ u.username }}</td>
                      <td>{{ u.display_name || '—' }}</td>
                      <td><span class="tag" :class="u.role === 'admin' ? 'purple' : ''">{{ u.role === 'admin' ? '管理员' : '用户' }}</span></td>
                      <td><span class="tag" :class="u.status === 'active' ? 'green' : u.status === 'pending' ? 'warn' : 'red'">{{ pendingLabel(u) }}</span><span v-if="u.must_change_password" class="tag" style="margin-left: 4px">待改密</span></td>
                      <td class="mono muted">{{ formatDateTime(u.created_at) }}</td>
                      <td class="mono muted">{{ formatDateTime(u.last_login_at) || '—' }}</td>
                      <td>
                        <div class="row" style="gap: 5px; flex-wrap: wrap">
                          <template v-if="u.status === 'pending'">
                            <button class="btn sm primary" type="button" :disabled="actionBusy === u.id + 'approve'" @click="userAction(u.id, 'approve', u.username)">通过</button>
                            <button class="btn sm" type="button" :disabled="actionBusy === u.id + 'disable'" @click="userAction(u.id, 'disable', u.username)">拒绝</button>
                          </template>
                          <button v-if="canDisable(u)" class="btn sm" type="button" :disabled="actionBusy === u.id + 'disable'" @click="userAction(u.id, 'disable', u.username)">禁用</button>
                          <button v-if="u.status === 'disabled'" class="btn sm" type="button" :disabled="actionBusy === u.id + 'enable'" @click="userAction(u.id, 'enable', u.username)">启用</button>
                          <button class="btn sm" type="button" :disabled="actionBusy === u.id + 'reset'" @click="resetPassword(u)">重置密码</button>
                        </div>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          </template>

          <!-- Model profiles -->
          <template v-else-if="tab === 'profiles'">
            <div class="panel-head">
              <span>模型档案</span>
              <div class="row">
                <button class="btn sm" type="button" @click="loadProfiles"><Icon name="refresh" :size="12" />刷新</button>
                <button class="btn sm primary" type="button" @click="openCreateProfile"><Icon name="plus" :size="12" />新建档案</button>
              </div>
            </div>
            <div class="panel-body">
              <div class="muted" style="font-size: 12px">OpenAI 兼容接口。密钥用 APP_SECRET 做 AES-GCM 加密后入库，保存后不再显示，也不会回传给前端。</div>
              <div class="table-wrap">
                <table class="tbl">
                  <thead><tr><th>名称</th><th>接口地址</th><th>模型</th><th>能力</th><th>密钥</th><th>状态</th><th>操作</th></tr></thead>
                  <tbody>
                    <tr v-if="profiles.length === 0"><td colspan="7" class="empty">还没有模型档案。创建一个 OpenAI 兼容接口后，AI 功能才可用。</td></tr>
                    <tr v-for="p in profiles" :key="p.id">
                      <td><b>{{ p.name }}</b></td>
                      <td class="mono muted" style="max-width: 230px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap" :title="p.base_url">{{ p.base_url }}</td>
                      <td class="mono">{{ p.model }}</td>
                      <td><div class="row wrap" style="gap: 4px"><span v-for="c in capChips(p)" :key="c" class="tag">{{ c }}</span></div></td>
                      <td><span class="tag" :class="p.has_api_key ? 'green' : ''">{{ p.has_api_key ? '已加密保存' : '无密钥' }}</span></td>
                      <td><span class="tag" :class="p.enabled ? 'green' : 'red'">{{ p.enabled ? '启用' : '停用' }}</span></td>
                      <td>
                        <div class="row" style="gap: 5px; flex-wrap: wrap">
                          <button class="btn sm" type="button" @click="openEditProfile(p)">编辑</button>
                          <button class="btn sm" type="button" @click="toggleProfile(p)">{{ p.enabled ? '停用' : '启用' }}</button>
                          <button class="btn sm danger" type="button" @click="deleteProfileTarget = p">删除</button>
                        </div>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </div>

              <div class="card" style="margin-top: 6px">
                <div class="card-title">
                  <span>用途绑定</span>
                  <button class="btn sm primary" type="button" :disabled="savingBindings" @click="saveBindings">{{ savingBindings ? '保存中…' : '保存绑定' }}</button>
                </div>
                <div class="muted" style="font-size: 12px; margin-bottom: 6px">抽取与摘要用便宜档，审稿和续写用强档；没有绑定的用途使用默认档案（最早创建的启用档案）。</div>
                <div v-for="p in purposes" :key="p.key" class="bind-row">
                  <div class="pname">{{ p.label }}</div>
                  <select v-model="bindings[p.key]" class="inp" style="max-width: 280px">
                    <option value="">未绑定（用默认档案）</option>
                    <option v-for="prof in enabledProfiles" :key="prof.id" :value="prof.id">{{ prof.name }}（{{ prof.model }}）</option>
                  </select>
                  <span class="muted" style="font-size: 11.5px">{{ p.desc }}</span>
                </div>
              </div>
            </div>
          </template>

          <!-- Usage -->
          <template v-else-if="tab === 'usage'">
            <div class="panel-head">
              <span>用量</span>
              <div class="row">
                <input v-model="usageMonth" class="inp sm" type="month" style="width: 150px" />
                <button class="btn sm" type="button" @click="loadUsage"><Icon name="refresh" :size="12" />查询</button>
              </div>
            </div>
            <div class="panel-body">
              <div v-if="loadingUsage && !usage" class="empty">正在加载用量…</div>
              <template v-else-if="usage">
                <div class="usage-cards">
                  <div class="usage-card"><span>调用次数</span><b>{{ usage.totals.calls }}</b></div>
                  <div class="usage-card"><span>输入 tokens</span><b>{{ formatNumber(usage.totals.tokens_in) }}</b></div>
                  <div class="usage-card"><span>输出 tokens</span><b>{{ formatNumber(usage.totals.tokens_out) }}</b></div>
                  <div class="usage-card"><span>估算费用</span><b>{{ Number(usage.totals.cost || 0).toFixed(4) }}</b></div>
                </div>
                <div class="row" style="gap: 12px; align-items: flex-start">
                  <div style="flex: 1; min-width: 0">
                    <div class="rp-section">按项目</div>
                    <div class="table-wrap">
                      <table class="tbl">
                        <thead><tr><th>项目</th><th>调用</th><th>输入</th><th>输出</th></tr></thead>
                        <tbody>
                          <tr v-if="!usage.by_project || usage.by_project.length === 0"><td colspan="4" class="empty">{{ usage.month }} 暂无用量</td></tr>
                          <tr v-for="b in usage.by_project || []" :key="b.key">
                            <td>{{ b.key }}</td><td class="mono">{{ b.calls }}</td><td class="mono">{{ formatNumber(b.tokens_in) }}</td><td class="mono">{{ formatNumber(b.tokens_out) }}</td>
                          </tr>
                        </tbody>
                      </table>
                    </div>
                  </div>
                  <div style="flex: 1; min-width: 0">
                    <div class="rp-section">按用途</div>
                    <div class="table-wrap">
                      <table class="tbl">
                        <thead><tr><th>用途</th><th>调用</th><th>输入</th><th>输出</th></tr></thead>
                        <tbody>
                          <tr v-if="!usage.by_purpose || usage.by_purpose.length === 0"><td colspan="4" class="empty">暂无数据</td></tr>
                          <tr v-for="b in usage.by_purpose || []" :key="b.key">
                            <td>{{ b.key }}</td><td class="mono">{{ b.calls }}</td><td class="mono">{{ formatNumber(b.tokens_in) }}</td><td class="mono">{{ formatNumber(b.tokens_out) }}</td>
                          </tr>
                        </tbody>
                      </table>
                    </div>
                  </div>
                </div>
              </template>
              <div v-else class="empty">暂无用量数据</div>
            </div>
          </template>

          <!-- Audit -->
          <template v-else>
            <div class="panel-head">
              <span>审计日志</span>
              <button class="btn sm" type="button" @click="loadAudits"><Icon name="refresh" :size="12" />刷新</button>
            </div>
            <div class="panel-body">
              <div class="table-wrap">
                <table class="tbl">
                  <thead><tr><th>时间</th><th>操作者</th><th>动作</th><th>目标</th><th>详情</th><th>IP</th></tr></thead>
                  <tbody>
                    <tr v-if="loadingAudits && audits.length === 0"><td colspan="6" class="empty">正在加载…</td></tr>
                    <tr v-if="!loadingAudits && audits.length === 0"><td colspan="6" class="empty">暂无审计记录</td></tr>
                    <tr v-for="a in audits" :key="a.id">
                      <td class="mono muted">{{ formatDateTime(a.created_at) }}</td>
                      <td>{{ a.actor_name || '—' }}</td>
                      <td>{{ auditActionLabel(a.action) }} <span class="muted mono" style="font-size: 10.5px">{{ a.action }}</span></td>
                      <td class="mono muted">{{ a.target_type }} {{ a.target_id ? a.target_id.slice(0, 8) : '' }}</td>
                      <td class="mono muted" style="font-size: 11.5px" :title="JSON.stringify(a.detail)">{{ detailText(a.detail) }}</td>
                      <td class="mono muted">{{ a.ip || '—' }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          </template>
        </section>
      </div>
    </main>

    <Modal v-if="resetResult" title="密码已重置（只显示这一次）" @close="resetResult = null">
      <div>请把下面的临时密码交给账号 <b class="mono">{{ resetResult.username }}</b>。下次登录后会被要求立即修改密码，其他设备的会话已全部注销。</div>
      <div class="card" style="font-family: var(--mono); font-size: 20px; text-align: center; letter-spacing: 0.04em">{{ resetResult.password }}</div>
      <template #footer>
        <button class="btn" type="button" @click="copyPassword"><Icon name="copy" :size="13" />复制密码</button>
        <button class="btn primary" type="button" @click="resetResult = null">我已记录</button>
      </template>
    </Modal>

    <Modal v-if="profileModal" :title="editingProfile ? '编辑模型档案' : '新建模型档案'" size="wide" @close="profileModal = false">
      <div class="profile-form">
        <div class="field">
          <label for="pf-name">名称</label>
          <input id="pf-name" v-model="profileForm.name" class="inp" maxlength="64" placeholder="例如 便宜档 / 强档 / 本地" />
        </div>
        <div class="field">
          <label for="pf-model">模型名</label>
          <input id="pf-model" v-model="profileForm.model" class="inp" maxlength="128" placeholder="例如 model-a" />
        </div>
        <div class="field" style="grid-column: span 2">
          <label for="pf-url">接口地址（OpenAI 兼容，以 /v1 结尾）</label>
          <input id="pf-url" v-model="profileForm.base_url" class="inp" placeholder="https://api.example.com/v1" />
        </div>
        <div class="field" style="grid-column: span 2">
          <label for="pf-key">API Key</label>
          <input id="pf-key" v-model="profileForm.api_key" class="inp" type="password" autocomplete="new-password" :placeholder="editingProfile ? (editingProfile.has_api_key ? '已保存，留空保持不变' : '未设置，可填写新的密钥') : 'sk-…'" />
          <span class="hint">使用 APP_SECRET 加密入库，任何接口都不会回传明文。</span>
        </div>
        <div class="field">
          <label for="pf-ctx">上下文长度（tokens）</label>
          <input id="pf-ctx" v-model.number="profileForm.max_context" class="inp" type="number" min="1024" />
        </div>
        <div class="field">
          <label for="pf-out">输出上限（tokens）</label>
          <input id="pf-out" v-model.number="profileForm.max_output" class="inp" type="number" min="256" />
        </div>
        <div class="field">
          <label for="pf-conc">并发上限</label>
          <input id="pf-conc" v-model.number="profileForm.concurrency" class="inp" type="number" min="1" max="16" />
        </div>
        <div class="field">
          <label>能力</label>
          <div class="row" style="gap: 12px; flex-wrap: wrap; height: 32px">
            <label class="row" style="gap: 5px; font-size: 12.5px"><input v-model="profileForm.stream" type="checkbox" />流式</label>
            <label class="row" style="gap: 5px; font-size: 12.5px"><input v-model="profileForm.json_schema" type="checkbox" />JSON Schema</label>
            <label class="row" style="gap: 5px; font-size: 12.5px"><input v-model="profileForm.enabled" type="checkbox" />启用</label>
          </div>
        </div>
      </div>
      <div v-if="profileError" class="auth-error">{{ profileError }}</div>
      <template #footer>
        <button class="btn" type="button" @click="profileModal = false">取消</button>
        <button class="btn primary" type="button" :disabled="savingProfile" @click="submitProfile">{{ savingProfile ? '保存中…' : '保存档案' }}</button>
      </template>
    </Modal>

    <Modal v-if="deleteProfileTarget" title="删除模型档案" @close="deleteProfileTarget = null">
      <div>确定删除模型档案「{{ deleteProfileTarget.name }}」吗？指向它的用途绑定会一并删除，之后对应用途会回退到默认档案。</div>
      <template #footer>
        <button class="btn" type="button" @click="deleteProfileTarget = null">取消</button>
        <button class="btn danger" type="button" @click="confirmDeleteProfile">删除档案</button>
      </template>
    </Modal>
  </div>
</template>
