<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { flattenTree, useWorkspaceStore } from '../stores/workspace'
import { useUiStore } from '../stores/ui'
import { useAuthStore } from '../stores/auth'
import Icon from './Icon.vue'

const emit = defineEmits<{ (e: 'close'): void }>()
const ws = useWorkspaceStore()
const ui = useUiStore()
const auth = useAuthStore()
const router = useRouter()

interface Item {
  key: string
  group: string
  label: string
  sub: string
  icon: string
  run: () => void
}

const query = ref('')
const index = ref(0)
const inputEl = ref<HTMLInputElement | null>(null)

function finish(fn: () => void) {
  return () => {
    emit('close')
    fn()
  }
}

const allItems = computed<Item[]>(() => {
  const docs = flattenTree(ws.tree)
  const docItems: Item[] = docs.map((d) => ({
    key: 'doc-' + d.id,
    group: '文档',
    label: d.title,
    sub: d.kind,
    icon: d.kind === 'volume' || d.kind === 'plot' ? 'folder' : d.kind === 'scene' ? 'branch' : d.kind === 'note' ? 'note' : 'file',
    run: finish(() => { if (d.kind === 'volume' || d.kind === 'plot') return; void ws.openDoc(d.id) }),
  }))
  const entityItems: Item[] = ws.entities.map((e) => ({
    key: 'ent-' + e.id,
    group: '实体',
    label: e.name,
    sub: e.kind + ' · 出场 ' + e.mention_docs + ' 章',
    icon: 'user',
    run: finish(() => router.push('/projects/' + ws.projectId + '/entities?entity=' + e.id)),
  }))
  const script = ws.project?.kind === 'game'
  const cmdItems: Item[] = [
    { key: 'c-focus', group: '命令', label: '专注模式', sub: 'Ctrl+Backslash', icon: 'focus', run: finish(() => { ui.focusMode = !ui.focusMode }) },
    { key: 'c-snap', group: '命令', label: '打快照', sub: 'Ctrl+Shift+S', icon: 'clock', run: finish(() => window.dispatchEvent(new CustomEvent('bard:open-snapshot'))) },
    { key: 'c-history', group: '命令', label: '版本历史', sub: '对比与恢复', icon: 'refresh', run: finish(() => window.dispatchEvent(new CustomEvent('bard:open-history'))) },
    { key: 'c-review', group: '命令', label: '发起审稿', sub: 'Ctrl+R', icon: 'shield', run: finish(() => { if (ws.activeId) void ws.runReview(ws.activeId) }) },
    { key: 'c-split', group: '命令', label: '分屏对照', sub: '左右并排两个文档', icon: 'split', run: finish(() => ws.openSplit()) },
    { key: 'c-theme', group: '命令', label: '切换主题', sub: '纸白 / 夜间 / 护眼', icon: 'moon', run: finish(() => ui.toggleTheme()) },
    { key: 'c-new', group: '命令', label: script ? '新建场景' : '新建章节', sub: '', icon: 'plus', run: finish(() => { void ws.createDoc(script ? 'scene' : 'chapter') }) },
    { key: 'c-entities', group: '命令', label: '打开实体库', sub: '', icon: 'users', run: finish(() => router.push('/projects/' + ws.projectId + '/entities')) },
    { key: 'c-assets', group: '命令', label: '美术提示词', sub: '', icon: 'image', run: finish(() => router.push('/projects/' + ws.projectId + '/assets')) },
  ]
  if (script) cmdItems.push({ key: 'c-plot', group: '命令', label: '打开剧情图', sub: '节点与分支校验', icon: 'branch', run: finish(() => router.push('/projects/' + ws.projectId + '/plot')) })
  if (script) cmdItems.push({ key: 'c-numeric', group: '命令', label: '数值设定', sub: '表格与公式', icon: 'table', run: finish(() => router.push('/projects/' + ws.projectId + '/numeric')) })
  cmdItems.push({ key: 'c-settings', group: '命令', label: '项目设置', sub: '', icon: 'settings', run: finish(() => router.push('/projects/' + ws.projectId + '/settings')) })
  if (auth.isAdmin) cmdItems.push({ key: 'c-admin', group: '命令', label: '管理后台', sub: '', icon: 'shield', run: finish(() => router.push('/admin')) })
  return [...docItems, ...entityItems, ...cmdItems]
})

const visible = computed<Item[]>(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) {
    const docs = allItems.value.filter((i) => i.group === '文档').slice(0, 7)
    const ents = allItems.value.filter((i) => i.group === '实体').slice(0, 4)
    const cmds = allItems.value.filter((i) => i.group === '命令')
    return [...docs, ...ents, ...cmds]
  }
  return allItems.value
    .filter((i) => i.label.toLowerCase().includes(q) || i.sub.toLowerCase().includes(q))
    .slice(0, 30)
})

watch(query, () => {
  index.value = 0
})
watch(visible, (list) => {
  if (index.value >= list.length) index.value = Math.max(0, list.length - 1)
})

function runItem(it: Item | undefined) {
  if (it) it.run()
}
function onKey(e: KeyboardEvent) {
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    if (visible.value.length) index.value = (index.value + 1) % visible.value.length
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    if (visible.value.length) index.value = (index.value - 1 + visible.value.length) % visible.value.length
  } else if (e.key === 'Enter') {
    e.preventDefault()
    runItem(visible.value[index.value])
  } else if (e.key === 'Escape') {
    e.preventDefault()
    emit('close')
  }
}

onMounted(() => {
  nextTick(() => inputEl.value?.focus())
})
</script>

<template>
  <div class="overlay-top" @mousedown.self="emit('close')">
    <div class="palette">
      <div class="palette-input">
        <Icon name="search" :size="15" />
        <input ref="inputEl" v-model="query" placeholder="跳转、搜索或执行命令" @keydown="onKey" />
        <span class="kbd">Esc</span>
      </div>
      <div class="palette-list">
        <div v-if="visible.length === 0" class="empty">没有匹配的文档、实体或命令</div>
        <template v-for="(it, i) in visible" :key="it.key">
          <div v-if="i === 0 || visible[i - 1].group !== it.group" class="palette-section">{{ it.group }}</div>
          <div class="palette-item" :class="{ on: i === index }" @mouseenter="index = i" @mousedown.prevent="runItem(it)">
            <Icon :name="it.icon" :size="14" />
            <span class="ellipsis">{{ it.label }}</span>
            <span v-if="it.sub" class="sub">{{ it.sub }}</span>
          </div>
        </template>
      </div>
      <div class="palette-foot">
        <span>↑↓ 选择</span><span>Enter 打开</span><span>Esc 关闭</span>
      </div>
    </div>
  </div>
</template>
