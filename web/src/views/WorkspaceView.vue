<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Binder from '../components/Binder.vue'
import CommandPalette from '../components/CommandPalette.vue'
import ConflictModal from '../components/ConflictModal.vue'
import GlobalSearch from '../components/GlobalSearch.vue'
import HistoryModal from '../components/HistoryModal.vue'
import Icon from '../components/Icon.vue'
import Modal from '../components/Modal.vue'
import RightPanel from '../components/RightPanel.vue'
import EditorPane from '../editor/EditorPane.vue'
import NumericEditor from '../editor/NumericEditor.vue'
import { blockLabel } from '../lib/blocks'
import { analysisLabel, formatClock, formatNumber, shortText } from '../lib/format'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { flattenTree, useWorkspaceStore } from '../stores/workspace'

const route = useRoute()
const router = useRouter()
const ws = useWorkspaceStore()
const ui = useUiStore()
const auth = useAuthStore()

let bootedFor = ''
let uninstallDraftGuards: (() => void) | null = null
const menuOpen = ref(false)
const historyOpen = ref(false)
const snapshotOpen = ref(false)
const snapshotLabel = ref('')
const snapshotBusy = ref(false)
const metaForm = reactive({ summary: '', pov: '', location: '', target_words: '' as string | number })

const project = computed(() => ws.project)
const activeEntry = computed(() => ws.activeEntry)
const activeDoc = computed(() => activeEntry.value?.doc || null)
const activeWordCount = computed(() => activeDoc.value?.word_count || 0)
const activeKind = computed(() => activeDoc.value?.kind || '')
const showMetaBar = computed(() => activeKind.value === 'chapter' || activeKind.value === 'scene')
const todayWords = computed(() => project.value?.stats.today_words || 0)
const dailyGoal = computed(() => project.value?.settings.daily_goal || 2000)
const analyzedRev = computed(() => activeDoc.value?.analyzed_rev || 0)
const analysisState = computed(() => activeDoc.value?.analysis_state || 'idle')
const activeDocKindLabel = computed(() => blockLabel(activeKind.value))

const saveText = computed(() => {
  const e = activeEntry.value
  if (!e) return ''
  switch (e.saveState) {
    case 'saved': return '已保存 ' + formatClock(e.savedAt)
    case 'saving': return '保存中…'
    case 'dirty': return '未保存'
    case 'offline': return '离线（本地已存）'
    case 'conflict': return '版本冲突'
    case 'error': return '保存失败'
    default: return ''
  }
})
const conflictDocId = computed(() => {
  if (ws.activeId && ws.conflicts[ws.activeId]) return ws.activeId
  if (ws.splitId && ws.conflicts[ws.splitId]) return ws.splitId
  return Object.keys(ws.conflicts)[0] || ''
})
const breadcrumb = computed(() => {
  const doc = activeDoc.value
  if (!doc) return ''
  if (doc.parent_id) {
    const parent = ws.findNode(doc.parent_id)
    if (parent) return parent.title + ' / ' + doc.title
  }
  return doc.title
})

function titleOf(tabId: string): string {
  return ws.opens[tabId]?.doc.title || ws.findNode(tabId)?.title || '未打开'
}
function dirtyOf(tabId: string): boolean {
  return !!ws.opens[tabId]?.dirty
}
function isContainerKind(kind: string): boolean {
  return kind === 'volume' || kind === 'plot'
}

async function boot(force = false) {
  const pid = String(route.params.id || '')
  if (!pid) return
  if (bootedFor === pid && !force) return
  bootedFor = pid
  historyOpen.value = false
  snapshotOpen.value = false
  await ws.initProject(pid)
  if (ws.loadError) return
  const qdoc = typeof route.query.doc === 'string' ? route.query.doc : ''
  const flat = flattenTree(ws.tree)
  if (qdoc && flat.some((d) => d.id === qdoc)) {
    await ws.openDoc(qdoc)
    return
  }
  const first =
    flat.find((d) => d.kind === 'chapter' || d.kind === 'scene') ||
    flat.find((d) => !isContainerKind(d.kind) && d.kind !== 'numeric') ||
    flat.find((d) => d.kind === 'numeric') ||
    flat[0]
  if (first) await ws.openDoc(first.id)
}

function onKeydown(e: KeyboardEvent) {
  const mod = e.ctrlKey || e.metaKey
  const key = e.key.toLowerCase()
  const target = e.target as HTMLElement | null
  const typing = !!(target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable))
  if (mod && key === 'k') {
    e.preventDefault()
    ui.paletteOpen = true
    return
  }
  if (mod && e.shiftKey && key === 'f') {
    e.preventDefault()
    ui.searchOpen = true
    return
  }
  if (mod && e.shiftKey && key === 's') {
    e.preventDefault()
    if (ws.activeId) snapshotOpen.value = true
    return
  }
  if (mod && !e.shiftKey && key === 's') {
    e.preventDefault()
    if (ws.activeId) void ws.ensureSaved(ws.activeId)
    return
  }
  if (mod && (e.key === '\\' || e.code === 'Backslash')) {
    e.preventDefault()
    ui.focusMode = !ui.focusMode
    return
  }
  if (mod && !e.shiftKey && key === 'r') {
    if (typing) return
    e.preventDefault()
    if (ws.activeId) void ws.runReview(ws.activeId)
    return
  }
  if (key === 'escape' && !typing) {
    if (ui.paletteOpen) ui.paletteOpen = false
    if (ui.searchOpen) ui.searchOpen = false
  }
}
function onOpenSnapshot() {
  if (ws.activeId) snapshotOpen.value = true
}
function onOpenHistory() {
  if (ws.activeId) historyOpen.value = true
}

function closeMenu() {
  menuOpen.value = false
}

async function logout() {
  ws.disconnect()
  await auth.logout()
  router.push('/login')
}

watch(
  () => ws.activeId,
  (id) => {
    if (id && typeof route.query.doc === 'string' && route.query.doc === id) return
    if (id) router.replace({ path: route.path, query: { ...route.query, doc: id } }).catch(() => {})
  },
)
watch(
  () => [ws.activeId, activeDoc.value?.meta] as const,
  () => {
    const meta: any = activeDoc.value?.meta || {}
    metaForm.summary = meta.summary || ''
    metaForm.pov = meta.pov || ''
    metaForm.location = meta.location || ''
    metaForm.target_words = meta.target_words ?? ''
  },
  { immediate: true, deep: true },
)
watch(
  () => route.params.id,
  () => {
    void boot()
  },
)
watch(() => ui.searchOpen || ui.paletteOpen, () => {
  // overlay flags live in the UI store so ProjectNav links can open them after navigation
})

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  window.addEventListener('bard:open-snapshot', onOpenSnapshot)
  window.addEventListener('bard:open-history', onOpenHistory)
  document.addEventListener('click', closeMenu)
  uninstallDraftGuards = ws.installDraftGuards()
  await boot()
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  window.removeEventListener('bard:open-snapshot', onOpenSnapshot)
  window.removeEventListener('bard:open-history', onOpenHistory)
  document.removeEventListener('click', closeMenu)
  if (uninstallDraftGuards) {
    uninstallDraftGuards()
    uninstallDraftGuards = null
  }
  ws.disconnect()
  ws.$reset()
})

function saveMeta(key: string) {
  if (!ws.activeId) return
  const patch: Record<string, any> = {}
  if (key === 'target_words') {
    const n = Number(metaForm.target_words)
    patch.target_words = Number.isFinite(n) && n > 0 ? Math.round(n) : 0
  } else if (key === 'summary') {
    patch.summary = String(metaForm.summary || '').trim()
  } else if (key === 'pov') {
    patch.pov = String(metaForm.pov || '').trim()
  } else if (key === 'location') {
    patch.location = String(metaForm.location || '').trim()
  }
  void ws.updateMeta(ws.activeId, patch)
}

async function saveNow() {
  if (!ws.activeId) return
  await ws.ensureSaved(ws.activeId)
}
function toggleAutoSave() {
  ui.autoSaveOn = !ui.autoSaveOn
  if (ui.autoSaveOn && ws.activeId && activeEntry.value?.dirty) ws.scheduleAutosave(ws.activeId, 100)
}
async function quickCreate() {
  const kind = ws.project?.kind === 'game' ? 'scene' : 'chapter'
  await ws.createDoc(kind)
}
async function submitSnapshot() {
  const label = snapshotLabel.value.trim()
  if (!label) {
    ui.toast('请输入快照标签', 'info')
    return
  }
  if (!ws.activeId) return
  snapshotBusy.value = true
  const ok = await ws.snapshot(ws.activeId, label)
  snapshotBusy.value = false
  if (ok) {
    snapshotLabel.value = ''
    snapshotOpen.value = false
  }
}
function switchPane(docId: string) {
  // Swapping panes keeps both sides on different documents; setting activeId to splitId
  // would mount two editors for the same doc and let them overwrite each other.
  ws.focusPane(docId)
}
</script>

<template>
  <div class="ws">
    <header class="topbar">
      <RouterLink to="/projects" class="brand" title="返回项目列表"><span class="brand-mark">b</span>bard</RouterLink>
      <template v-if="project">
        <span class="muted">·</span>
        <span class="project-name" :title="project.name">{{ project.name }}</span>
        <span class="tag" :class="project.kind === 'game' ? 'purple' : 'green'">{{ project.kind === 'game' ? '游戏脚本' : '小说' }}</span>
        <nav class="row" style="gap: 2px; margin-left: 6px">
          <span class="navlink on">写作</span>
          <RouterLink class="navlink" :to="'/projects/' + project.id + '/entities'">实体</RouterLink>
          <RouterLink class="navlink" :to="'/projects/' + project.id + '/foreshadowing'">伏笔</RouterLink>
          <RouterLink class="navlink" :to="'/projects/' + project.id + '/assets'">美术</RouterLink>
          <RouterLink v-if="project.kind === 'game'" class="navlink" :to="'/projects/' + project.id + '/plot'">剧情图</RouterLink>
          <RouterLink class="navlink" :to="'/projects/' + project.id + '/settings'">设置</RouterLink>
        </nav>
        <span v-if="breadcrumb" class="muted ellipsis" style="font-size: 12px; max-width: 190px; margin-left: 4px" :title="breadcrumb">{{ breadcrumb }}</span>
      </template>
      <div class="grow"></div>
      <button class="search-fake" type="button" title="全局搜索 (Ctrl+Shift+F)" @click="ui.searchOpen = true">
        <Icon name="search" :size="14" />
        <span>搜索{{ project?.kind === 'game' ? '剧情、设定、变量' : '全书、设定、实体' }}</span>
        <span class="kbd" style="margin-left: auto">Ctrl+Shift+F</span>
      </button>
      <button class="btn ghost icon" type="button" title="命令面板 (Ctrl+K)" @click="ui.paletteOpen = true"><Icon name="list" /></button>
      <button class="btn ghost icon" type="button" title="版本历史与快照" @click="historyOpen = true"><Icon name="clock" /></button>
      <button class="btn ghost icon" type="button" title="切换主题" @click="ui.toggleTheme()"><Icon :name="ui.theme === 'night' ? 'spark' : 'moon'" /></button>
      <div style="position: relative">
        <button class="avatar" type="button" title="账号" @click.stop="menuOpen = !menuOpen">{{ (auth.user?.display_name || auth.user?.username || '?').slice(0, 1).toUpperCase() }}</button>
        <div v-if="menuOpen" class="menu-pop" @click.stop>
          <div style="padding: 6px 9px; font-size: 12px; color: var(--muted)">{{ auth.user?.display_name || auth.user?.username }}</div>
          <hr class="divider" style="margin: 4px 0" />
          <RouterLink class="menu-item" to="/account" @click="menuOpen = false"><Icon name="user" />账号与密码</RouterLink>
          <RouterLink v-if="auth.isAdmin" class="menu-item" to="/admin" @click="menuOpen = false"><Icon name="shield" />管理后台</RouterLink>
          <RouterLink class="menu-item" :to="'/projects/' + ws.projectId + '/settings'" @click="menuOpen = false"><Icon name="settings" />项目设置</RouterLink>
          <button class="menu-item danger" type="button" @click="logout"><Icon name="logout" />退出登录</button>
        </div>
      </div>
    </header>

    <div v-if="ws.loading" class="empty" style="padding: 60px">正在加载项目…</div>
    <div v-else-if="ws.loadError" class="empty" style="padding: 60px">
      <div style="margin-bottom: 10px">{{ ws.loadError }}</div>
      <RouterLink class="btn" to="/projects">返回项目列表</RouterLink>
    </div>
    <div v-else class="ws-body">
      <Binder v-if="!ui.focusMode" />

      <section class="center">
        <div class="tabs">
          <div v-for="tabId in ws.tabs" :key="tabId" class="tab" :class="{ on: ws.activeId === tabId }" @click="ws.setActive(tabId)">
            <span v-if="dirtyOf(tabId)" class="dot" title="有未保存修改"></span>
            <span class="ellipsis" style="max-width: 150px">{{ titleOf(tabId) }}</span>
            <button class="x" type="button" title="关闭标签页" @click.stop="ws.closeTab(tabId)"><Icon name="x" :size="11" /></button>
          </div>
          <button class="add" type="button" :title="project?.kind === 'game' ? '新建场景' : '新建章节'" @click="quickCreate"><Icon name="plus" :size="14" /></button>
          <div class="grow"></div>
          <button class="btn ghost sm" type="button" title="分屏对照" :class="{ primary: ws.splitOn }" @click="ws.splitOn ? (ws.splitOn = false) : ws.openSplit()">
            <Icon name="split" :size="13" />{{ ws.splitOn ? '退出分屏' : '分屏' }}
          </button>
        </div>

        <template v-if="!ws.activeId || !activeEntry">
          <div class="editor-scroll">
            <div class="empty" style="padding: 80px 20px">
              <div style="font-family: var(--serif); font-size: 17px; color: var(--ink); margin-bottom: 8px">开始写作</div>
              <div style="margin-bottom: 16px">{{ project?.kind === 'game' ? '从左侧装订器打开场景，或新建一个场景。' : '从左侧装订器打开章节，或新建一个章节。' }}</div>
              <button class="btn primary" type="button" @click="quickCreate"><Icon name="plus" :size="14" />{{ project?.kind === 'game' ? '新建场景' : '新建章节' }}</button>
            </div>
          </div>
        </template>

        <template v-else-if="ws.splitOn && ws.splitId">
          <div class="split-panes">
            <div class="split-pane active" @mousedown="switchPane(ws.activeId)">
              <div class="split-head"><span>{{ titleOf(ws.activeId) }}</span></div>
              <div v-if="activeEntry?.draftPending" class="editor-scroll"><div class="empty" style="padding: 60px 20px">正在恢复本地草稿…</div></div>
              <NumericEditor v-else-if="activeKind === 'numeric'" :key="'num-' + ws.activeId + '-' + ws.reloadSeq" :doc-id="ws.activeId" />
              <div v-else-if="isContainerKind(activeKind)" class="editor-scroll"><div class="empty" style="padding: 60px 20px">{{ blockLabel(activeKind) }}是容器节点，在装订器中管理它的子文档。</div></div>
              <EditorPane v-else :key="'ep-' + ws.activeId + '-' + ws.reloadSeq" :doc-id="ws.activeId" />
            </div>
            <div class="split-pane" @mousedown="switchPane(ws.splitId)">
              <div class="split-head">
                <span>{{ titleOf(ws.splitId) }}</span>
                <button class="btn ghost sm" type="button" @click="ws.splitOn = false">关闭分屏</button>
              </div>
              <template v-if="ws.opens[ws.splitId]?.loaded">
                <div v-if="ws.opens[ws.splitId]?.draftPending" class="editor-scroll"><div class="empty" style="padding: 60px 20px">正在恢复本地草稿…</div></div>
                <NumericEditor v-else-if="ws.opens[ws.splitId]?.doc.kind === 'numeric'" :key="'num-' + ws.splitId + '-' + ws.reloadSeq" :doc-id="ws.splitId" />
                <div v-else-if="isContainerKind(ws.opens[ws.splitId]?.doc.kind || '')" class="editor-scroll"><div class="empty" style="padding: 60px 20px">容器节点，在装订器中管理子文档。</div></div>
                <EditorPane v-else :key="'ep-' + ws.splitId + '-' + ws.reloadSeq" :doc-id="ws.splitId" />
              </template>
              <div v-else class="empty" style="padding: 40px">正在打开…</div>
            </div>
          </div>
        </template>

        <template v-else>
          <div v-if="showMetaBar" class="meta-bar">
            <button class="meta-toggle" type="button" @click="ws.metaExpanded = !ws.metaExpanded">
              <Icon :name="ws.metaExpanded ? 'chev-d' : 'chev-r'" :size="11" />
              <span class="ellipsis grow">
                <template v-if="!ws.metaExpanded">梗概：{{ metaForm.summary || '—' }} · POV {{ metaForm.pov || '—' }} · 地点 {{ metaForm.location || '—' }} · 目标字数 {{ metaForm.target_words || '—' }}</template>
                <template v-else>章节元信息</template>
              </span>
              <span class="mono muted" style="font-size: 10.5px">{{ activeDocKindLabel }}<template v-if="analysisLabel(analysisState)"> · {{ analysisLabel(analysisState) }}</template></span>
            </button>
            <div v-if="ws.metaExpanded" class="meta-grid">
              <label><span>梗概</span><input v-model="metaForm.summary" class="inp sm" placeholder="一句话概括本章" @change="saveMeta('summary')" /></label>
              <label><span>POV</span><input v-model="metaForm.pov" class="inp sm" placeholder="视角人物" @change="saveMeta('pov')" /></label>
              <label><span>地点</span><input v-model="metaForm.location" class="inp sm" placeholder="主要地点" @change="saveMeta('location')" /></label>
              <label><span>目标字数</span><input v-model="metaForm.target_words" class="inp sm" type="number" min="0" placeholder="例如 3000" @change="saveMeta('target_words')" /></label>
            </div>
          </div>

          <div v-if="activeEntry?.draftPending" class="editor-scroll">
            <div class="empty" style="padding: 70px 20px">正在恢复本地草稿…</div>
          </div>
          <NumericEditor v-else-if="activeKind === 'numeric'" :key="'num-main-' + ws.activeId + '-' + ws.reloadSeq" :doc-id="ws.activeId" />
          <div v-else-if="isContainerKind(activeKind)" class="editor-scroll">
            <div class="empty" style="padding: 70px 20px">
              <div style="font-family: var(--serif); font-size: 17px; color: var(--ink); margin-bottom: 8px">{{ activeDoc?.title }}</div>
              <div>{{ activeDocKindLabel }}是容器节点，不直接写正文。请在装订器中新建或打开它的子文档。</div>
            </div>
          </div>
          <EditorPane v-else :key="'ep-main-' + ws.activeId + '-' + ws.reloadSeq" :doc-id="ws.activeId" />
        </template>

        <footer class="statusbar">
          <span class="ellipsis">
            本章 {{ formatNumber(activeWordCount) }} 字 · 今日 +{{ formatNumber(todayWords) }} / {{ formatNumber(dailyGoal) }}
            · 分析到 v{{ analyzedRev }}<template v-if="analysisState === 'queued' || analysisState === 'running'"> · 分析中…</template><template v-else-if="analysisState === 'failed'"> · 分析失败</template>
            <template v-if="project"> · 全书 {{ shortText(project.stats.word_count) }} 字</template>
          </span>
          <span class="row" style="gap: 10px; flex: none">
            <button class="save-click" type="button" title="切换自动保存" @click="toggleAutoSave">自动保存{{ ui.autoSaveOn ? '开' : '关' }}</button>
            <span class="muted" style="font-size: 10.5px">Ctrl+S 保存 · Ctrl+Shift+S 快照</span>
            <button class="save-click save-state" :class="activeEntry?.saveState" type="button" title="点击立即保存" @click="saveNow">{{ saveText }}</button>
          </span>
        </footer>
      </section>

      <RightPanel v-if="!ui.focusMode && ws.activeId && activeEntry" :doc-id="ws.activeId" />
    </div>

    <CommandPalette v-if="ui.paletteOpen" @close="ui.paletteOpen = false" />
    <GlobalSearch v-if="ui.searchOpen" @close="ui.searchOpen = false" />
    <ConflictModal v-if="conflictDocId" :doc-id="conflictDocId" />
    <HistoryModal v-if="historyOpen && ws.activeId" :doc-id="ws.activeId" @close="historyOpen = false" />
    <Modal v-if="snapshotOpen" title="打快照" @close="snapshotOpen = false">
      <div class="field">
        <label for="snap-label">快照标签</label>
        <input id="snap-label" v-model="snapshotLabel" class="inp" maxlength="80" placeholder="例如：初稿完成 / 发给编辑前" autofocus @keyup.enter="submitSnapshot" />
        <span class="hint">快照会保留当前内容并生成一个新版本；自动版本只保留最近 200 个，快照全部保留。</span>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="snapshotOpen = false">取消</button>
        <button class="btn primary" type="button" :disabled="snapshotBusy" @click="submitSnapshot">{{ snapshotBusy ? '保存中…' : '打快照' }}</button>
      </template>
    </Modal>
  </div>
</template>
