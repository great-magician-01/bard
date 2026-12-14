<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import type { Project } from '../api/types'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import Icon from './Icon.vue'

const props = defineProps<{ projectId: string; active: string }>()
const router = useRouter()
const auth = useAuthStore()
const ui = useUiStore()
const project = ref<Project | null>(null)
const menuOpen = ref(false)

async function load() {
  try {
    const res = await api.get<{ project: Project }>('/projects/' + props.projectId)
    project.value = res.project
  } catch {
    router.replace('/projects')
  }
}
watch(() => props.projectId, load)
onMounted(() => {
  void load()
  document.addEventListener('click', closeMenu)
})
onBeforeUnmount(() => document.removeEventListener('click', closeMenu))
function closeMenu() {
  menuOpen.value = false
}

function openSearch() {
  ui.searchOpen = true
  if (props.active !== 'workspace') router.push('/projects/' + props.projectId)
}
function openPalette() {
  ui.paletteOpen = true
  if (props.active !== 'workspace') router.push('/projects/' + props.projectId)
}
async function logout() {
  await auth.logout()
  router.push('/login')
}
</script>

<template>
  <header class="topbar">
    <RouterLink to="/projects" class="brand"><span class="brand-mark">b</span>bard</RouterLink>
    <template v-if="project">
      <span class="muted">·</span>
      <span class="project-name">{{ project.name }}</span>
      <span class="tag" :class="project.kind === 'game' ? 'purple' : 'green'">{{ project.kind === 'game' ? '游戏脚本' : '小说' }}</span>
      <nav class="row" style="gap: 2px; margin-left: 8px">
        <RouterLink class="navlink" :class="{ on: active === 'workspace' }" :to="'/projects/' + projectId">写作</RouterLink>
        <RouterLink v-if="project.kind === 'game'" class="navlink" :class="{ on: active === 'plot' }" :to="'/projects/' + projectId + '/plot'">剧情图</RouterLink>
        <RouterLink v-if="project.kind === 'game'" class="navlink" :class="{ on: active === 'numeric' }" :to="'/projects/' + projectId + '/numeric'">数值</RouterLink>
        <RouterLink class="navlink" :class="{ on: active === 'entities' }" :to="'/projects/' + projectId + '/entities'">实体</RouterLink>
        <RouterLink class="navlink" :class="{ on: active === 'foreshadow' }" :to="'/projects/' + projectId + '/foreshadowing'">伏笔</RouterLink>
        <RouterLink class="navlink" :class="{ on: active === 'assets' }" :to="'/projects/' + projectId + '/assets'">美术</RouterLink>
        <RouterLink class="navlink" :class="{ on: active === 'settings' }" :to="'/projects/' + projectId + '/settings'">设置</RouterLink>
      </nav>
    </template>
    <div class="grow"></div>
    <button class="search-fake" type="button" title="全局搜索" @click="openSearch">
      <Icon name="search" :size="14" />
      <span>搜索正文、设定、实体</span>
      <span class="kbd" style="margin-left: auto">Ctrl+Shift+F</span>
    </button>
    <button class="btn ghost icon" type="button" title="命令面板 (Ctrl+K)" @click="openPalette"><Icon name="list" /></button>
    <button class="btn ghost icon" type="button" title="切换主题" @click="ui.toggleTheme()"><Icon :name="ui.theme === 'night' ? 'spark' : 'moon'" /></button>
    <div style="position: relative">
      <button class="avatar" type="button" title="账号" @click.stop="menuOpen = !menuOpen">{{ (auth.user?.display_name || auth.user?.username || '?').slice(0, 1).toUpperCase() }}</button>
      <div v-if="menuOpen" class="menu-pop" @click.stop>
        <div style="padding: 6px 9px; font-size: 12px; color: var(--muted)">
          {{ auth.user?.display_name || auth.user?.username }}<br />
          <span class="mono">{{ auth.user?.username }}</span>
        </div>
        <hr class="divider" style="margin: 4px 0" />
        <RouterLink class="menu-item" to="/account" @click="menuOpen = false"><Icon name="user" />账号与密码</RouterLink>
        <RouterLink v-if="auth.isAdmin" class="menu-item" to="/admin" @click="menuOpen = false"><Icon name="shield" />管理后台</RouterLink>
        <button class="menu-item" type="button" @click="ui.toggleTheme()"><Icon name="moon" />切换主题（{{ ui.theme === 'paper' ? '纸白' : ui.theme === 'night' ? '夜间' : '护眼' }}）</button>
        <button class="menu-item danger" type="button" @click="logout"><Icon name="logout" />退出登录</button>
      </div>
    </div>
  </header>
</template>
