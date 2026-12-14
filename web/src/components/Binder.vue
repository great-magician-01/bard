<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import type { DocKindSpec, TreeNode } from '../api/types'
import { flattenTree, useWorkspaceStore } from '../stores/workspace'
import { analysisLabel, formatNumber } from '../lib/format'
import Icon from './Icon.vue'
import Modal from './Modal.vue'

const ws = useWorkspaceStore()
const collapsed = reactive<Record<string, boolean>>({})
const createMenu = ref(false)
const trashOpen = ref(false)
const renameTarget = ref<TreeNode | null>(null)
const renameTitle = ref('')
const deleteTarget = ref<TreeNode | null>(null)
const ctxMenu = ref<{ x: number; y: number; node: TreeNode } | null>(null)
const drag = reactive({ id: '', overId: '', pos: '' as '' | 'before' | 'after' | 'inside' })

const flat = computed(() => flattenTree(ws.tree))
const structureRoots = computed(() => ws.tree.filter((n) => n.kind === 'volume' || n.kind === 'plot'))
const settingsDocs = computed(() =>
  flat.value.filter((n) => !['volume', 'chapter', 'plot', 'scene'].includes(n.kind)),
)
const createKinds = computed<DocKindSpec[]>(() => {
  if (!ws.spec) return []
  const primary = ws.spec.kind === 'game' ? ['plot', 'scene'] : ['volume', 'chapter']
  const order = [...primary, 'outline', 'world', 'character', 'numeric', 'note']
  return order
    .map((k) => ws.spec?.doc_kinds.find((d) => d.kind === k))
    .filter((d): d is DocKindSpec => !!d)
})
const createGroups = computed(() => {
  const groups: { label: string; items: DocKindSpec[] }[] = [
    { label: '正文', items: createKinds.value.filter((d) => d.kind === 'chapter' || d.kind === 'scene') },
    { label: '结构', items: createKinds.value.filter((d) => d.kind === 'volume' || d.kind === 'plot') },
    { label: '设定', items: createKinds.value.filter((d) => !['chapter', 'scene', 'volume', 'plot'].includes(d.kind)) },
  ]
  return groups.filter((g) => g.items.length)
})

function iconFor(kind: string): string {
  const map: Record<string, string> = {
    volume: 'folder', chapter: 'file', outline: 'list', world: 'book', character: 'user',
    numeric: 'table', plot: 'branch', scene: 'branch', note: 'note',
  }
  return map[kind] || 'file'
}
function kindLabel(kind: string): string {
  return ws.spec?.doc_kinds.find((d) => d.kind === kind)?.label || kind
}
function isContainer(node: TreeNode): boolean {
  return node.kind === 'volume' || node.kind === 'plot'
}
function toggleCollapse(node: TreeNode) {
  collapsed[node.id] = !collapsed[node.id]
}

function selectNode(node: TreeNode) {
  if (isContainer(node)) {
    toggleCollapse(node)
    return
  }
  void ws.openDoc(node.id)
}

async function createDoc(kind: string, parentId?: string | null) {
  createMenu.value = false
  ctxMenu.value = null
  await ws.createDoc(kind, parentId ?? null)
}

function openContext(e: MouseEvent, node: TreeNode) {
  e.preventDefault()
  ctxMenu.value = { x: Math.min(e.clientX, window.innerWidth - 190), y: Math.min(e.clientY, window.innerHeight - 240), node }
}
function closeMenus() {
  createMenu.value = false
  ctxMenu.value = null
}
function startRename(node: TreeNode) {
  renameTitle.value = node.title
  renameTarget.value = node
  ctxMenu.value = null
}
async function submitRename() {
  const t = renameTarget.value
  if (!t) return
  const title = renameTitle.value.trim()
  if (title && title !== t.title) await ws.renameDoc(t.id, title)
  renameTarget.value = null
}
function askDelete(node: TreeNode) {
  ctxMenu.value = null
  deleteTarget.value = node
}
async function confirmDelete() {
  const node = deleteTarget.value
  deleteTarget.value = null
  if (node) await ws.deleteDoc(node.id)
}
function siblingsOf(node: TreeNode): TreeNode[] {
  if (node.parent_id) {
    const parent = ws.findNode(node.parent_id)
    return parent ? parent.children : []
  }
  return ws.tree
}
async function moveUp(node: TreeNode) {
  ctxMenu.value = null
  const sibs = siblingsOf(node)
  const idx = sibs.findIndex((n) => n.id === node.id)
  if (idx > 0) await ws.moveDoc(node.id, node.parent_id || null, sibs[idx - 1].id, null)
}
async function moveDown(node: TreeNode) {
  ctxMenu.value = null
  const sibs = siblingsOf(node)
  const idx = sibs.findIndex((n) => n.id === node.id)
  if (idx >= 0 && idx < sibs.length - 1) await ws.moveDoc(node.id, node.parent_id || null, null, sibs[idx + 1].id)
}
function childKindFor(node: TreeNode): string {
  if (node.kind === 'volume') return 'chapter'
  if (node.kind === 'plot') return 'scene'
  return ''
}
function childCountFor(node: TreeNode): number {
  return node.children ? node.children.length : 0
}

async function toggleTrash() {
  trashOpen.value = !trashOpen.value
  if (trashOpen.value) await ws.loadTrash()
}

function onDragStart(e: DragEvent, node: TreeNode) {
  if (isContainer(node)) {
    e.preventDefault()
    return
  }
  drag.id = node.id
  if (e.dataTransfer) {
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('text/plain', node.id)
  }
}
function onDragOver(e: DragEvent, node: TreeNode) {
  if (!drag.id || drag.id === node.id) return
  const dragged = ws.findNode(drag.id)
  if (!dragged) return
  const containerKind = dragged.kind === 'chapter' ? 'volume' : dragged.kind === 'scene' ? 'plot' : ''
  if (containerKind && node.kind === containerKind) {
    e.preventDefault()
    drag.overId = node.id
    drag.pos = 'inside'
    return
  }
  if (isContainer(node)) return
  if ((dragged.parent_id || null) !== (node.parent_id || null)) return
  e.preventDefault()
  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
  drag.overId = node.id
  drag.pos = e.clientY < rect.top + rect.height / 2 ? 'before' : 'after'
}
async function onDrop(e: DragEvent, node: TreeNode) {
  e.preventDefault()
  if (!drag.id || drag.overId !== node.id) {
    resetDrag()
    return
  }
  const draggedId = drag.id
  const pos = drag.pos
  resetDrag()
  if (!ws.findNode(draggedId)) return
  if (pos === 'inside') {
    await ws.moveDoc(draggedId, node.id, null, null)
    return
  }
  if (pos === 'before') await ws.moveDoc(draggedId, node.parent_id || null, node.id, null)
  else if (pos === 'after') await ws.moveDoc(draggedId, node.parent_id || null, null, node.id)
}
function resetDrag() {
  drag.id = ''
  drag.overId = ''
  drag.pos = ''
}

onMounted(() => document.addEventListener('click', closeMenus))
onBeforeUnmount(() => document.removeEventListener('click', closeMenus))
</script>

<template>
  <aside class="binder">
    <div class="binder-head">
      <span>装订器</span>
      <div style="position: relative">
        <button class="btn ghost icon" type="button" title="新建文档" @click.stop="createMenu = !createMenu"><Icon name="plus" :size="15" /></button>
        <div v-if="createMenu" class="menu-pop" style="top: 34px; right: 0; min-width: 200px; max-height: 70vh; overflow: auto" @click.stop>
          <template v-for="g in createGroups" :key="g.label">
            <div class="palette-section" style="padding: 6px 9px 2px">{{ g.label }}</div>
            <button v-for="d in g.items" :key="d.kind" class="menu-item" type="button" @click="createDoc(d.kind)">
              <Icon :name="iconFor(d.kind)" :size="13" />{{ d.label }}
            </button>
          </template>
        </div>
      </div>
    </div>

    <div class="binder-scroll">
      <div class="bg-label">
        <span>{{ ws.project?.kind === 'game' ? '剧情' : '目录' }}</span>
        <span class="mono">{{ flat.filter((n) => n.kind === 'chapter' || n.kind === 'scene').length }}</span>
      </div>
      <div v-if="structureRoots.length === 0" class="empty" style="padding: 8px 6px; text-align: left">还没有{{ ws.project?.kind === 'game' ? '剧情容器' : '卷' }}。</div>
      <template v-for="root in structureRoots" :key="root.id">
        <div
          class="btree-row"
          :class="{ 'drag-over': drag.overId === root.id && drag.pos === 'inside' }"
          :title="root.title"
          @click="selectNode(root)"
          @contextmenu="openContext($event, root)"
          @dragover="onDragOver($event, root)"
          @drop="onDrop($event, root)"
          @dragleave="drag.overId === root.id && resetDrag()"
        >
          <span class="caret" @click.stop="toggleCollapse(root)"><Icon :name="collapsed[root.id] ? 'chev-r' : 'chev-d'" :size="12" /></span>
          <Icon :name="iconFor(root.kind)" :size="13" />
          <span class="ttl">{{ root.title }}</span>
          <span class="meta">{{ childCountFor(root) }}</span>
          <button v-if="childKindFor(root)" class="add-child" type="button" :title="'新建' + kindLabel(childKindFor(root))" @click.stop="createDoc(childKindFor(root), root.id)"><Icon name="plus" :size="12" /></button>
        </div>
        <template v-if="!collapsed[root.id]">
          <div
            v-for="child in root.children"
            :key="child.id"
            class="btree-row child"
            draggable="true"
            :class="{
              on: ws.activeId === child.id,
              'drop-before': drag.overId === child.id && drag.pos === 'before',
              'drop-after': drag.overId === child.id && drag.pos === 'after',
            }"
            :title="child.title"
            @click="selectNode(child)"
            @dblclick="startRename(child)"
            @contextmenu="openContext($event, child)"
            @dragstart="onDragStart($event, child)"
            @dragover="onDragOver($event, child)"
            @drop="onDrop($event, child)"
            @dragend="resetDrag"
          >
            <span class="caret"></span>
            <Icon :name="iconFor(child.kind)" :size="13" />
            <span class="ttl">{{ child.title }}</span>
            <span v-if="analysisLabel(child.analysis_state)" class="meta" :style="child.analysis_state === 'failed' ? 'color: var(--sev-e)' : 'color: var(--accent-ink)'">{{ analysisLabel(child.analysis_state) }}</span>
            <span v-else class="meta">{{ formatNumber(child.word_count) }}</span>
          </div>
          <div v-if="!root.children.length" class="btree-row child" style="cursor: default; opacity: 0.7">
            <span class="caret"></span>
            <span class="muted" style="font-size: 12px">（空）</span>
          </div>
        </template>
      </template>

      <div class="bg-label">
        <span>设定</span>
        <span class="mono">{{ settingsDocs.length }}</span>
      </div>
      <div
        v-for="doc in settingsDocs"
        :key="doc.id"
        class="btree-row"
        draggable="true"
        :class="{
          on: ws.activeId === doc.id,
          'drop-before': drag.overId === doc.id && drag.pos === 'before',
          'drop-after': drag.overId === doc.id && drag.pos === 'after',
        }"
        :title="doc.title"
        @click="selectNode(doc)"
        @dblclick="startRename(doc)"
        @contextmenu="openContext($event, doc)"
        @dragstart="onDragStart($event, doc)"
        @dragover="onDragOver($event, doc)"
        @drop="onDrop($event, doc)"
        @dragend="resetDrag"
      >
        <span class="caret"></span>
        <Icon :name="iconFor(doc.kind)" :size="13" />
        <span class="ttl">{{ doc.title }}</span>
        <span class="meta">{{ kindLabel(doc.kind) }}</span>
      </div>
      <div v-if="settingsDocs.length === 0" class="empty" style="padding: 8px 6px; text-align: left">还没有设定文档。</div>

      <div class="bg-label" style="cursor: pointer" @click="toggleTrash">
        <span class="row" style="gap: 4px"><Icon :name="trashOpen ? 'chev-d' : 'chev-r'" :size="11" />回收站</span>
        <span class="mono" v-if="trashOpen">{{ ws.trash.length }}</span>
      </div>
      <template v-if="trashOpen">
        <div v-for="t in ws.trash" :key="t.id" class="btree-row" style="cursor: default">
          <span class="caret"></span>
          <Icon :name="iconFor(t.kind)" :size="13" />
          <span class="ttl muted" :title="t.title">{{ t.title }}</span>
          <button class="btn sm" type="button" @click.stop="ws.untrashDoc(t.id)">恢复</button>
        </div>
        <div v-if="ws.trash.length === 0" class="empty" style="padding: 6px; text-align: left">回收站是空的。</div>
      </template>
    </div>

    <div v-if="ctxMenu" class="menu-pop" :style="{ left: ctxMenu.x + 'px', top: ctxMenu.y + 'px', position: 'fixed' }" @click.stop>
      <button v-if="childKindFor(ctxMenu.node)" class="menu-item" type="button" @click="createDoc(childKindFor(ctxMenu.node), ctxMenu.node.id)"><Icon name="plus" />新建{{ kindLabel(childKindFor(ctxMenu.node)) }}</button>
      <button class="menu-item" type="button" @click="startRename(ctxMenu.node)"><Icon name="edit" />重命名</button>
      <button class="menu-item" type="button" @click="moveUp(ctxMenu.node)"><Icon name="chev-d" style="transform: rotate(180deg)" />上移</button>
      <button class="menu-item" type="button" @click="moveDown(ctxMenu.node)"><Icon name="chev-d" />下移</button>
      <button class="menu-item danger" type="button" @click="askDelete(ctxMenu.node)"><Icon name="trash" />移入回收站</button>
    </div>

    <Modal v-if="renameTarget" title="重命名" @close="renameTarget = null">
      <input v-model="renameTitle" class="inp" maxlength="200" autofocus @keyup.enter="submitRename" />
      <template #footer>
        <button class="btn" type="button" @click="renameTarget = null">取消</button>
        <button class="btn primary" type="button" @click="submitRename">保存</button>
      </template>
    </Modal>
    <Modal v-if="deleteTarget" title="移入回收站" @close="deleteTarget = null">
      <div>确定把「{{ deleteTarget.title }}」{{ isContainer(deleteTarget) ? '及其所有子文档' : '' }}移入回收站吗？可以在装订器底部的回收站中恢复。</div>
      <template #footer>
        <button class="btn" type="button" @click="deleteTarget = null">取消</button>
        <button class="btn danger" type="button" @click="confirmDelete">移入回收站</button>
      </template>
    </Modal>
  </aside>
</template>
