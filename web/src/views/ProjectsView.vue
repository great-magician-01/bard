<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import type { Project } from '../api/types'
import Icon from '../components/Icon.vue'
import Modal from '../components/Modal.vue'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { formatClock, formatNumber, formatRelative, shortText } from '../lib/format'

const router = useRouter()
const auth = useAuthStore()
const ui = useUiStore()
const items = ref<Project[]>([])
const loading = ref(true)
const filter = ref<'all' | 'novel' | 'game'>('all')
const showCreate = ref(false)
const creating = ref(false)
const createError = ref('')
const newName = ref('')
const newKind = ref<'novel' | 'game'>('novel')
const deleteTarget = ref<Project | null>(null)
const menuOpen = ref(false)

const filtered = computed(() => items.value.filter((p) => filter.value === 'all' || p.kind === filter.value))

async function load() {
  loading.value = true
  try {
    const res = await api.get<{ items: Project[] }>('/projects')
    items.value = res.items || []
  } catch (e: any) {
    ui.toast(e?.message || '加载项目失败', 'error')
  } finally {
    loading.value = false
  }
}
onMounted(() => {
  void load()
  document.addEventListener('click', closeMenu)
})
onBeforeUnmount(() => document.removeEventListener('click', closeMenu))
function closeMenu() {
  menuOpen.value = false
}

function openCreate() {
  newName.value = ''
  newKind.value = 'novel'
  createError.value = ''
  showCreate.value = true
}
async function submitCreate() {
  if (!newName.value.trim()) {
    createError.value = '请输入项目名称'
    return
  }
  creating.value = true
  createError.value = ''
  try {
    const res = await api.post<{ project: Project }>('/projects', { name: newName.value.trim(), kind: newKind.value })
    showCreate.value = false
    router.push('/projects/' + res.project.id)
  } catch (e: any) {
    createError.value = e?.message || '创建失败'
  } finally {
    creating.value = false
  }
}
async function confirmDelete() {
  if (!deleteTarget.value) return
  try {
    await api.del('/projects/' + deleteTarget.value.id)
    deleteTarget.value = null
    await load()
    ui.toast('项目已移入回收站', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '删除失败', 'error')
  }
}
async function logout() {
  await auth.logout()
  router.push('/login')
}
function goalPct(p: Project): number {
  const goal = p.stats.daily_goal || p.settings.daily_goal || 2000
  return Math.min(100, Math.round((p.stats.today_words / goal) * 100))
}
</script>

<template>
  <div class="page">
    <header class="topbar">
      <span class="brand"><span class="brand-mark">b</span>bard</span>
      <div class="grow"></div>
      <button class="btn ghost icon" type="button" title="切换主题" @click="ui.toggleTheme()"><Icon :name="ui.theme === 'night' ? 'spark' : 'moon'" /></button>
      <div style="position: relative">
        <button class="avatar" type="button" title="账号" @click.stop="menuOpen = !menuOpen">{{ (auth.user?.display_name || auth.user?.username || '?').slice(0, 1).toUpperCase() }}</button>
        <div v-if="menuOpen" class="menu-pop" @click.stop>
          <div style="padding: 6px 9px; font-size: 12px; color: var(--muted)">{{ auth.user?.display_name || auth.user?.username }}</div>
          <hr class="divider" style="margin: 4px 0" />
          <RouterLink class="menu-item" to="/account" @click="menuOpen = false"><Icon name="user" />账号与密码</RouterLink>
          <RouterLink v-if="auth.isAdmin" class="menu-item" to="/admin" @click="menuOpen = false"><Icon name="shield" />管理后台</RouterLink>
          <button class="menu-item danger" type="button" @click="logout"><Icon name="logout" />退出登录</button>
        </div>
      </div>
    </header>

    <main class="projects-main">
      <div class="projects-head">
        <div class="row" style="gap: 14px">
          <h1>我的项目</h1>
          <div class="filter-tabs">
            <button type="button" :class="{ on: filter === 'all' }" @click="filter = 'all'">全部</button>
            <button type="button" :class="{ on: filter === 'novel' }" @click="filter = 'novel'">小说</button>
            <button type="button" :class="{ on: filter === 'game' }" @click="filter = 'game'">游戏脚本</button>
          </div>
        </div>
        <button class="btn primary" type="button" @click="openCreate"><Icon name="plus" :size="14" />新建项目</button>
      </div>

      <div v-if="loading" class="empty">正在加载项目…</div>
      <div v-else-if="filtered.length === 0" class="card" style="text-align: center; padding: 40px 20px">
        <div style="font-family: var(--serif); font-size: 17px; margin-bottom: 6px">还没有项目</div>
        <div class="muted" style="margin-bottom: 14px">新建一个小说或游戏脚本项目，开始你的第一段故事。</div>
        <button class="btn primary" type="button" @click="openCreate"><Icon name="plus" :size="14" />新建项目</button>
      </div>
      <div v-else class="projects-grid">
        <div v-for="p in filtered" :key="p.id" class="pcard" @click="router.push('/projects/' + p.id)">
          <div class="pcard-title">
            <span class="ellipsis">{{ p.name }}</span>
            <span class="row" style="gap: 6px">
              <span class="tag" :class="p.kind === 'game' ? 'purple' : 'green'">{{ p.kind === 'game' ? '游戏脚本' : '小说' }}</span>
              <button class="btn ghost icon" type="button" title="删除项目" @click.stop="deleteTarget = p"><Icon name="trash" :size="13" /></button>
            </span>
          </div>
          <div v-if="p.kind === 'novel'" class="pcard-stats">
            <span><b>{{ p.stats.units }}</b>章</span>
            <span><b>{{ shortText(p.stats.word_count) }}</b>字</span>
            <span :style="p.stats.open_findings > 0 ? 'color: var(--sev-w)' : ''"><b>{{ p.stats.open_findings }}</b>条审稿待处理</span>
          </div>
          <div v-else class="pcard-stats">
            <span><b>{{ p.stats.units }}</b>个场景</span>
            <span><b>{{ p.stats.endings }}</b>个结局</span>
            <span :style="p.stats.rule_findings > 0 ? 'color: var(--sev-w)' : ''"><b>{{ p.stats.rule_findings }}</b>个校验问题</span>
          </div>
          <div class="col" style="gap: 5px">
            <div class="row between" style="font-size: 12px; color: var(--ink2)">
              <span v-if="p.stats.today_words > 0">今日 {{ formatNumber(p.stats.today_words) }} / {{ formatNumber(p.settings.daily_goal) }} 字</span>
              <span v-else class="muted">今日未写作</span>
              <span v-if="p.settings.daily_goal > 0 && p.stats.today_words >= p.settings.daily_goal" class="tag green">已达标</span>
            </div>
            <div class="goalbar"><i :style="{ width: goalPct(p) + '%' }"></i></div>
          </div>
          <div class="pcard-foot">
            <span>上次编辑 {{ formatRelative(p.updated_at) }}</span>
            <span class="mono" v-if="p.stats.today_words > 0">{{ formatClock(p.updated_at) }}</span>
          </div>
        </div>
      </div>
    </main>

    <Modal v-if="showCreate" title="新建项目" @close="showCreate = false">
      <div class="field">
        <label for="pname">项目名称</label>
        <input id="pname" v-model="newName" class="inp" placeholder="例如 雾港来信" maxlength="80" @keyup.enter="submitCreate" />
      </div>
      <div class="field">
        <label>项目类型</label>
        <div class="row" style="gap: 10px">
          <button type="button" class="card" style="flex: 1; text-align: left; cursor: pointer" :style="newKind === 'novel' ? 'border-color: var(--accent); box-shadow: 0 0 0 2px var(--accent-soft)' : ''" @click="newKind = 'novel'">
            <div class="row" style="font-weight: 600; margin-bottom: 4px"><Icon name="book" />小说</div>
            <div class="muted" style="font-size: 12px">卷、章、大纲、人物设定、世界观、备忘</div>
          </button>
          <button type="button" class="card" style="flex: 1; text-align: left; cursor: pointer" :style="newKind === 'game' ? 'border-color: var(--accent); box-shadow: 0 0 0 2px var(--accent-soft)' : ''" @click="newKind = 'game'">
            <div class="row" style="font-weight: 600; margin-bottom: 4px"><Icon name="branch" />游戏脚本</div>
            <div class="muted" style="font-size: 12px">剧情、场景、数值设定、角色设定、变量</div>
          </button>
        </div>
      </div>
      <div v-if="createError" class="auth-error">{{ createError }}</div>
      <template #footer>
        <button class="btn" type="button" @click="showCreate = false">取消</button>
        <button class="btn primary" type="button" :disabled="creating" @click="submitCreate">{{ creating ? '创建中…' : '创建项目' }}</button>
      </template>
    </Modal>

    <Modal v-if="deleteTarget" title="删除项目" @close="deleteTarget = null">
      <div>确定把项目「{{ deleteTarget.name }}」移入回收站吗？项目下的文档、实体和记录将不再出现在列表中。</div>
      <template #footer>
        <button class="btn" type="button" @click="deleteTarget = null">取消</button>
        <button class="btn danger" type="button" @click="confirmDelete">删除项目</button>
      </template>
    </Modal>
  </div>
</template>
