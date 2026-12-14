<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Editor } from '@tiptap/vue-3'
import { TextSelection } from '@tiptap/pm/state'
import Icon from '../components/Icon.vue'
import { api, streamSSE } from '../api/client'
import type { DocNode, Entity } from '../api/types'
import { docToText, newBlockId, normalizeDocJson, textToParagraphNodes } from '../lib/blocks'
import { defaultTypesetOptions, typesetDoc, type TypesetOptions } from '../lib/typeset'
import { formatClock } from '../lib/format'
import { useUiStore } from '../stores/ui'
import { useWorkspaceStore } from '../stores/workspace'
import { buildExtensions, setSceneOptions } from './extensions'

const props = defineProps<{ docId: string; secondary?: boolean }>()
const ws = useWorkspaceStore()
const ui = useUiStore()
const router = useRouter()

const entry = computed(() => ws.opens[props.docId] || null)
const docKind = computed(() => entry.value?.doc.kind || '')
const projectKind = computed(() => ws.project?.kind || 'novel')
const scriptMode = computed(() => projectKind.value === 'game' && docKind.value === 'scene')
const settingsMode = computed(() => ['outline', 'world', 'character', 'note'].includes(docKind.value))
const showTitleInput = computed(() => ['chapter', 'outline', 'world', 'character', 'note'].includes(docKind.value))
const draftNotice = computed(() => ws.draftNotices[props.docId] || null)

const mounted = ref(false)
const mountEl = ref<HTMLDivElement | null>(null)
const scrollEl = ref<HTMLDivElement | null>(null)
const editor = shallowRef<Editor | null>(null)

const fmt = reactive({ bold: false, italic: false })
const typesetOpen = ref(false)
const typesetOptions = reactive<TypesetOptions>({ ...defaultTypesetOptions })

const sel = reactive({ show: false, x: 0, y: 0, from: 0, to: 0, text: '', blockId: '' })
const freeOpen = ref(false)
const freeText = ref('')
const voicePick = ref(false)
const voiceId = ref('')

const assist = reactive({
  active: false,
  kind: '',
  label: '',
  loading: false,
  text: '',
  error: '',
  from: 0,
  to: 0,
  original: '',
  suggestionId: '',
  stale: false,
  model: '',
  controller: null as AbortController | null,
})

const ghost = reactive({
  enabled: false,
  loading: false,
  text: '',
  suggestionId: '',
  controller: null as AbortController | null,
})

const slash = reactive({ open: false, x: 0, y: 0, query: '', index: 0 })
const hover = ref<{ entity: Entity; x: number; y: number } | null>(null)
let hoverTimer = 0
let ghostTimer = 0
let composing = false

const assistLabels: Record<string, string> = {
  polish: '润色', expand: '扩写', shorten: '缩写', voice: '改口吻', dialogue: '转对话', free: '自由指令', rewrite: '改写', continue: '续写',
}

const voiceOptions = computed(() => ws.entities.filter((e) => e.kind === 'character'))
interface SlashItem {
  key: string
  label: string
  hint: string
  code: string
}

const slashItemsAll = computed<SlashItem[]>(() => {
  const items: SlashItem[] = []
  if (scriptMode.value) {
    items.push(
      { key: 'scene_heading', label: '场景', hint: '地点 · 时间 · 氛围', code: '/场景' },
      { key: 'dialogue', label: '台词', hint: '说话人 + 台词', code: '/台词' },
      { key: 'narration', label: '旁白', hint: '旁白文本', code: '/旁白' },
      { key: 'stage', label: '演出', hint: '镜头、音效、特效', code: '/演出' },
      { key: 'choice', label: '选项', hint: '分支出口与条件', code: '/选项' },
      { key: 'note', label: '注释', hint: '作者备注，不参与导出', code: '/注释' },
      { key: 'divider', label: '分隔', hint: '场景分隔', code: '---' },
    )
  } else if (settingsMode.value) {
    items.push(
      { key: 'note', label: '注释', hint: '作者备注', code: '/注释' },
      { key: 'divider', label: '分隔', hint: '分隔线', code: '---' },
    )
  }
  return items
})

const slashItems = computed(() => {
  const q = slash.query.trim().toLowerCase()
  if (!q) return slashItemsAll.value
  return slashItemsAll.value.filter((it) => it.label.toLowerCase().includes(q) || it.code.toLowerCase().includes(q) || it.key.includes(q))
})

function buildBlock(key: string): any {
  const opt = (text: string) => ({ type: 'choice_option', attrs: { target_document_id: '', condition: '' }, content: [{ type: 'text', text }] })
  switch (key) {
    case 'scene_heading':
      return { type: 'scene_heading', attrs: { place: '', time: '', atmosphere: '' }, content: [{ type: 'text', text: '新场景' }] }
    case 'dialogue':
      return { type: 'dialogue', attrs: { speaker: '', emotion: '' } }
    case 'narration':
      return { type: 'narration' }
    case 'stage':
      return { type: 'stage' }
    case 'note':
      return { type: 'note' }
    case 'divider':
      return { type: 'divider' }
    case 'choice':
      return { type: 'choice', content: [opt('选项一'), opt('选项二')] }
    case 'paragraph':
    default:
      return { type: 'paragraph' }
  }
}

function insertBlockAfter(key: string) {
  const ed = editor.value
  if (!ed) return
  const node = ed.schema.nodeFromJSON(buildBlock(key))
  const state = ed.state
  const $from = state.selection.$from
  const pos = $from.depth >= 1 ? $from.after(1) : state.selection.to
  const tr = state.tr.insert(pos, node)
  try {
    tr.setSelection(TextSelection.create(tr.doc, pos + 1))
  } catch {
    // ignore
  }
  ed.view.dispatch(tr)
  ed.commands.focus()
}

function applySlash(key: string) {
  const ed = editor.value
  if (!ed) return
  const node = ed.schema.nodeFromJSON(buildBlock(key))
  const state = ed.state
  const $from = state.selection.$from
  if ($from.depth < 1) return
  const blockStart = $from.before(1)
  const blockEnd = $from.after(1)
  const tr = state.tr.replaceWith(blockStart, blockEnd, node)
  try {
    tr.setSelection(TextSelection.create(tr.doc, blockStart + 1))
  } catch {
    // ignore
  }
  ed.view.dispatch(tr)
  ed.commands.focus()
  slash.open = false
}

function updateSlash(ed: Editor) {
  if (!scriptMode.value && !settingsMode.value) {
    slash.open = false
    return
  }
  const state = ed.state
  const { $from, empty } = state.selection
  if (!empty || $from.depth < 1) {
    slash.open = false
    return
  }
  const parent = $from.parent
  if (parent.type.name !== 'paragraph') {
    slash.open = false
    return
  }
  const text = parent.textContent || ''
  if (!/^\/[^\s]*$/.test(text)) {
    slash.open = false
    return
  }
  const pos = $from.pos
  const coords = ed.view.coordsAtPos(pos)
  slash.open = true
  slash.query = text.slice(1)
  slash.x = Math.min(coords.left, window.innerWidth - 230)
  slash.y = Math.min(coords.bottom + 4, window.innerHeight - 280)
  if (slash.index >= slashItems.value.length) slash.index = 0
}

function onTitleChange(e: Event) {
  const val = (e.target as HTMLInputElement).value.trim()
  if (val && entry.value) void ws.renameDoc(props.docId, val)
}

function dedupeBlockIds(ed: Editor): boolean {
  const seen = new Set<string>()
  const tr = ed.state.tr
  let changed = false
  ed.state.doc.descendants((node, pos) => {
    if (node.isText || node.type.name === 'doc') return
    if (!node.attrs || !('block_id' in node.attrs)) return
    const id = String(node.attrs.block_id || '')
    if (!id || seen.has(id)) {
      const fresh = newBlockId()
      tr.setNodeMarkup(pos, undefined, { ...node.attrs, block_id: fresh })
      seen.add(fresh)
      changed = true
    } else {
      seen.add(id)
    }
  })
  if (changed) ed.view.dispatch(tr)
  return changed
}

function handleEditorUpdate(ed: Editor) {
  if (dedupeBlockIds(ed)) return
  const entryNow = ws.opens[props.docId]
  if (!entryNow) return
  const json = normalizeDocJson(ed.getJSON() as DocNode)
  const text = docToText(json)
  ws.updateContent(props.docId, json, text)
  updateSlash(ed)
  if (assist.active) checkAssistStale(ed)
  if (ghost.text && !ghost.loading) {
    const id = ghost.suggestionId
    ghost.text = ''
    ghost.suggestionId = ''
    if (id) void api.patch('/suggestions/' + id, { status: 'rejected' }).catch(() => {})
  }
  scheduleGhostIdle()
}

function refreshFormat(ed: Editor) {
  fmt.bold = ed.isActive('bold')
  fmt.italic = ed.isActive('italic')
}

function typewriterScroll(ed: Editor) {
  if (!ui.typewriter || !scrollEl.value) return
  try {
    const coords = ed.view.coordsAtPos(ed.state.selection.head)
    const target = window.innerHeight * 0.45
    const delta = coords.top - target
    if (Math.abs(delta) > 6) scrollEl.value.scrollTop += delta
  } catch {
    // ignore
  }
}

function updateSelectionToolbar(ed: Editor) {
  const { from, to, empty } = ed.state.selection
  if (empty || !ed.isFocused || assist.active) {
    sel.show = false
    slotReset()
    return
  }
  const $from = ed.state.doc.resolve(from)
  const $to = ed.state.doc.resolve(to)
  if (!$from.sameParent($to)) {
    sel.show = false
    return
  }
  const text = ed.state.doc.textBetween(from, to, ' ')
  if (!text.trim()) {
    sel.show = false
    return
  }
  let blockId = ''
  for (let d = $from.depth; d > 0; d--) {
    const bid = $from.node(d).attrs?.block_id
    if (bid) {
      blockId = String(bid)
      break
    }
  }
  let coords: { left: number; top: number; bottom: number }
  try {
    coords = ed.view.coordsAtPos(from)
  } catch {
    sel.show = false
    return
  }
  sel.from = from
  sel.to = to
  sel.text = text
  sel.blockId = blockId
  sel.x = Math.max(8, Math.min(coords.left, window.innerWidth - 360))
  sel.y = coords.top > 70 ? coords.top - 44 : coords.bottom + 8
  sel.show = true
}

function slotReset() {
  freeOpen.value = false
  voicePick.value = false
  freeText.value = ''
}

function openFree() {
  freeOpen.value = true
  voicePick.value = false
}
function openVoice() {
  voicePick.value = true
  freeOpen.value = false
  if (!voiceId.value && voiceOptions.value.length) voiceId.value = voiceOptions.value[0].id
}
function submitFree() {
  const text = freeText.value.trim()
  if (!text) return
  void startAssist('free', text, '')
}
function submitVoice() {
  void startAssist('voice', '', voiceId.value)
}

function checkAssistStale(ed: Editor) {
  if (!assist.active) return
  try {
    const cur = ed.state.doc.textBetween(assist.from, assist.to, ' ')
    if (cur !== assist.original) assist.stale = true
  } catch {
    assist.stale = true
  }
}

async function startAssist(kind: string, instruction = '', voiceEntityId = '') {
  const entryNow = ws.opens[props.docId]
  const ed = editor.value
  if (!entryNow || !ed || assist.loading) return
  const text = sel.text
  if (!text.trim()) {
    ui.toast('请先选中要处理的文字', 'info')
    return
  }
  // Capture the selection first: saving may let the editor selection move.
  const target = { from: sel.from, to: sel.to, blockId: sel.blockId, text }
  sel.show = false
  slotReset()
  assist.loading = true
  const current = await ws.ensureAiReady(props.docId)
  if (!editor.value) {
    assist.loading = false
    return
  }
  if (!current) {
    assist.loading = false
    ui.toast('当前文档尚未保存成功，请先处理保存冲突或网络后再试', 'error')
    return
  }
  assist.active = true
  assist.kind = kind
  assist.label = assistLabels[kind] || kind
  assist.text = ''
  assist.error = ''
  assist.stale = false
  assist.suggestionId = ''
  assist.model = ''
  assist.from = target.from
  assist.to = target.to
  assist.original = target.text
  assist.controller = new AbortController()
  const controller = assist.controller
  try {
    await streamSSE(
      '/ai/assist',
      {
        document_id: props.docId,
        base_rev: current.baseRev,
        kind,
        block_id: target.blockId,
        selection: target.text,
        instruction,
        voice_entity_id: voiceEntityId,
      },
      (ev: any) => {
        if (ev.type === 'delta') assist.text += ev.text || ''
        else if (ev.type === 'done') {
          assist.loading = false
          assist.suggestionId = ev.suggestion_id || ''
          assist.model = ev.model || ''
          if (editor.value) checkAssistStale(editor.value)
        } else if (ev.type === 'error') {
          assist.loading = false
          assist.error = ev.message || '生成失败'
        }
      },
      controller.signal,
    )
  } catch (e: any) {
    if (e && e.name !== 'AbortError') {
      assist.loading = false
      assist.error = e?.message || '生成失败'
    }
  } finally {
    if (assist.loading) assist.loading = false
  }
}

function resetAssist() {
  if (assist.controller) {
    try {
      assist.controller.abort()
    } catch {
      // ignore
    }
  }
  assist.active = false
  assist.loading = false
  assist.text = ''
  assist.error = ''
  assist.suggestionId = ''
  assist.stale = false
  assist.controller = null
}

function acceptAssist() {
  const ed = editor.value
  if (!ed || assist.loading || assist.stale || !assist.text.trim()) return
  const generated = assist.text.trim()
  let ok = false
  try {
    const { from, to } = assist
    const $from = ed.state.doc.resolve(from)
    const $to = ed.state.doc.resolve(to)
    const sameParent = $from.sameParent($to) && $from.depth >= 1
    let replacedWhole = false
    if (sameParent) {
      const blockStart = $from.before($from.depth)
      const blockEnd = $from.after($from.depth)
      const blockInnerStart = $from.start($from.depth)
      const blockInnerEnd = $from.end($from.depth)
      const blockText = ed.state.doc.textBetween(blockInnerStart, blockInnerEnd, ' ')
      const covers = from >= blockInnerStart && to <= blockInnerEnd && blockText.trim() === assist.original.trim()
      if (covers && generated.includes('\n')) {
        const nodes = textToParagraphNodes(generated)
        if (nodes.length) {
          ed.chain().focus().insertContentAt({ from: blockStart, to: blockEnd }, nodes).run()
          replacedWhole = true
          ok = true
        }
      }
      if (!replacedWhole) {
        const single = generated.replace(/\s*\n+\s*/g, ' ')
        ed.chain().focus().insertContentAt({ from, to }, single).run()
        ok = true
      }
    }
  } catch {
    ok = false
  }
  if (!ok) {
    ui.toast('应用建议失败：文档内容已变化', 'error')
    return
  }
  if (assist.suggestionId) void api.patch('/suggestions/' + assist.suggestionId, { status: 'accepted' }).catch(() => {})
  resetAssist()
}

function rejectAssist() {
  const id = assist.suggestionId
  if (id) void api.patch('/suggestions/' + id, { status: 'rejected' }).catch(() => {})
  resetAssist()
}

function scheduleGhostIdle() {
  if (ghostTimer) window.clearTimeout(ghostTimer)
  if (!ghost.enabled || completingOrBusy()) return
  ghostTimer = window.setTimeout(() => {
    void startGhost()
  }, 2600)
}

function completingOrBusy(): boolean {
  if (assist.active || assist.loading || ghost.loading || ghost.text) return true
  if (scriptMode.value || docKind.value !== 'chapter') return true
  const entryNow = ws.opens[props.docId]
  if (!entryNow || entryNow.dirty || entryNow.saving || entryNow.saveState === 'conflict') return true
  return false
}

async function startGhost() {
  if (completingOrBusy() || !ghost.enabled) return
  const entryNow = ws.opens[props.docId]
  if (!entryNow) return
  ghost.loading = true
  ghost.text = ''
  ghost.suggestionId = ''
  ghost.controller = new AbortController()
  const controller = ghost.controller
  let failed = false
  try {
    await streamSSE(
      '/ai/assist',
      {
        document_id: props.docId,
        base_rev: entryNow.baseRev,
        kind: 'continue',
        block_id: '',
        selection: '',
        instruction: '紧接正文最后一段继续写 2–3 段，不要重复已有内容，不要输出解释。',
      },
      (ev: any) => {
        if (ev.type === 'delta') ghost.text += ev.text || ''
        else if (ev.type === 'done') {
          ghost.loading = false
          ghost.suggestionId = ev.suggestion_id || ''
        } else if (ev.type === 'error') {
          ghost.loading = false
          failed = true
          if (ev.code === 'conflict' || ev.code === 'ai_not_configured' || ev.code === 'quota_exceeded') {
            ghost.enabled = false
            ui.toast(ev.message || 'AI 续写暂不可用', 'error')
          }
        }
      },
      controller.signal,
    )
  } catch (e: any) {
    if (!e || e.name !== 'AbortError') failed = true
  } finally {
    ghost.loading = false
    ghost.controller = null
    if (failed && !ghost.text) {
      // silently retry next idle
    }
  }
}

function acceptGhost() {
  const ed = editor.value
  if (!ed || ghost.loading || !ghost.text.trim()) return
  const nodes = textToParagraphNodes(ghost.text)
  if (nodes.length) {
    const endPos = ed.state.doc.content.size
    ed.chain().focus().insertContentAt(endPos, nodes).run()
  }
  if (ghost.suggestionId) void api.patch('/suggestions/' + ghost.suggestionId, { status: 'accepted' }).catch(() => {})
  ghost.text = ''
  ghost.suggestionId = ''
  scheduleGhostIdle()
}

function rejectGhost() {
  if (ghost.controller) {
    try {
      ghost.controller.abort()
    } catch {
      // ignore
    }
    ghost.controller = null
  }
  if (ghost.suggestionId) void api.patch('/suggestions/' + ghost.suggestionId, { status: 'rejected' }).catch(() => {})
  ghost.loading = false
  ghost.text = ''
  ghost.suggestionId = ''
}

function toggleGhost() {
  ghost.enabled = !ghost.enabled
  if (ghost.enabled) {
    ui.toast('幽灵续写已开启：停顿约 3 秒后出现续写，Tab 接受，Esc 拒绝', 'info')
    scheduleGhostIdle()
  } else {
    rejectGhost()
  }
}

function applyTypeset() {
  const ed = editor.value
  if (!ed) return
  try {
    const json = typesetDoc(normalizeDocJson(ed.getJSON() as DocNode), { ...typesetOptions })
    const node = ed.schema.nodeFromJSON(json)
    const tr = ed.state.tr.replaceWith(0, ed.state.doc.content.size, node.content)
    ed.view.dispatch(tr)
    typesetOpen.value = false
    ui.toast('已应用排版工具', 'success')
  } catch {
    ui.toast('排版失败', 'error')
  }
}

function handleEditorKey(event: KeyboardEvent): boolean {
  if (slash.open && slashItems.value.length) {
    if (event.key === 'ArrowDown') {
      slash.index = (slash.index + 1) % slashItems.value.length
      return true
    }
    if (event.key === 'ArrowUp') {
      slash.index = (slash.index - 1 + slashItems.value.length) % slashItems.value.length
      return true
    }
    if (event.key === 'Enter') {
      const item = slashItems.value[slash.index] || slashItems.value[0]
      if (item) applySlash(item.key)
      return true
    }
    if (event.key === 'Escape') {
      slash.open = false
      return true
    }
  }
  if (ghost.text && !ghost.loading) {
    if (event.key === 'Tab') {
      event.preventDefault()
      acceptGhost()
      return true
    }
    if (event.key === 'Escape') {
      event.preventDefault()
      rejectGhost()
      return true
    }
  }
  return false
}

function onMouseOver(e: MouseEvent) {
  const target = e.target as HTMLElement | null
  const el = target?.closest ? (target.closest('.ent-mark') as HTMLElement | null) : null
  if (!el) return
  const id = el.getAttribute('data-entity-id') || ''
  const entity = ws.entities.find((x) => x.id === id)
  if (!entity) return
  if (hoverTimer) window.clearTimeout(hoverTimer)
  const rect = el.getBoundingClientRect()
  hover.value = {
    entity,
    x: Math.max(8, Math.min(rect.left, window.innerWidth - 290)),
    y: rect.bottom + 6 + window.scrollY,
  }
}

function onMouseOut(e: MouseEvent) {
  const target = e.target as HTMLElement | null
  const el = target?.closest ? (target.closest('.ent-mark') as HTMLElement | null) : null
  if (!el) return
  if (hoverTimer) window.clearTimeout(hoverTimer)
  hoverTimer = window.setTimeout(() => {
    hover.value = null
  }, 160)
}

function onEditorClick(e: MouseEvent) {
  const target = e.target as HTMLElement | null
  const el = target?.closest ? (target.closest('.ent-mark') as HTMLElement | null) : null
  if (!el) return
  const id = el.getAttribute('data-entity-id') || ''
  if (id) router.push('/projects/' + ws.projectId + '/entities?entity=' + id)
}

function onLocateEvent(e: Event) {
  const blockId = (e as CustomEvent).detail as string
  if (!blockId) return
  nextTick(() => {
    if (!mountEl.value) return
    const el = mountEl.value.querySelector('[data-block-id="' + blockId + '"]') as HTMLElement | null
    if (!el) return
    el.scrollIntoView({ behavior: 'smooth', block: 'center' })
    el.classList.add('flash-locate')
    window.setTimeout(() => el.classList.remove('flash-locate'), 1600)
  })
}

function onDocClick(e: MouseEvent) {
  if (slash.open) {
    const target = e.target as HTMLElement
    if (!target.closest('.slash-menu')) slash.open = false
  }
  if (typesetOpen.value) {
    const target = e.target as HTMLElement
    if (!target.closest('.tb-pop-wrap')) typesetOpen.value = false
  }
}

onMounted(() => {
  mounted.value = true
  const entryNow = entry.value
  if (!entryNow || !mountEl.value) return
  const opts: any = {
    element: mountEl.value,
    extensions: buildExtensions({
      scriptMode: scriptMode.value,
      settingsMode: settingsMode.value,
      getEntities: () => ws.entities,
      isFocus: () => ui.focusMode,
    }),
    content: entryNow.doc.content || { type: 'doc', content: [] },
    editorProps: {
      attributes: { class: 'prose-editor', spellcheck: 'false' },
      handleKeyDown: (_view: any, event: KeyboardEvent) => handleEditorKey(event),
    },
    onUpdate: ({ editor: ed }: any) => {
      if (composing) return
      handleEditorUpdate(ed)
      refreshFormat(ed)
    },
    onSelectionUpdate: ({ editor: ed }: any) => {
      refreshFormat(ed)
      updateSelectionToolbar(ed)
      typewriterScroll(ed)
    },
    onFocus: ({ editor: ed }: any) => {
      updateSelectionToolbar(ed)
    },
    onBlur: () => {
      sel.show = false
      slotReset()
    },
  }
  const ed = new Editor(opts)
  editor.value = ed
  const dom = ed.view.dom
  dom.addEventListener('compositionstart', () => {
    composing = true
  })
  dom.addEventListener('compositionend', () => {
    composing = false
    handleEditorUpdate(ed)
  })
  window.addEventListener('bard:locate-block', onLocateEvent)
  document.addEventListener('mousedown', onDocClick)
  scheduleGhostIdle()
})

onBeforeUnmount(() => {
  if (ghostTimer) window.clearTimeout(ghostTimer)
  if (hoverTimer) window.clearTimeout(hoverTimer)
  if (assist.controller) assist.controller.abort()
  if (ghost.controller) ghost.controller.abort()
  window.removeEventListener('bard:locate-block', onLocateEvent)
  document.removeEventListener('mousedown', onDocClick)
  if (editor.value) {
    editor.value.destroy()
    editor.value = null
  }
})

watch(
  () => ws.entities,
  () => {
    const ed = editor.value
    if (ed) ed.view.dispatch(ed.state.tr)
  },
)
watch(
  () => ui.focusMode,
  () => {
    const ed = editor.value
    if (ed) ed.view.dispatch(ed.state.tr)
  },
)
watch(
  () => ws.flatDocs,
  (docs) => {
    setSceneOptions(docs.filter((d) => d.kind === 'scene').map((d) => ({ id: d.id, title: d.title })))
  },
  { immediate: true },
)
watch(
  () => ghost.enabled,
  (on) => {
    if (!on) rejectGhost()
    else scheduleGhostIdle()
  },
)
</script>

<template>
  <div ref="scrollEl" class="editor-scroll">
    <div class="paper" :class="{ script: scriptMode, novel: !scriptMode }">
      <div class="paper-inner">
        <div class="ed-toolbar">
          <button class="tb-btn" type="button" :class="{ on: fmt.bold }" title="加粗" @mousedown.prevent="editor?.chain().focus().toggleBold().run()"><b>B</b></button>
          <button class="tb-btn" type="button" :class="{ on: fmt.italic }" title="斜体" @mousedown.prevent="editor?.chain().focus().toggleItalic().run()"><i>I</i></button>
          <span class="tb-sep"></span>
          <template v-if="scriptMode">
            <button class="tb-btn" type="button" title="插入场景头" @mousedown.prevent="insertBlockAfter('scene_heading')">场景</button>
            <button class="tb-btn" type="button" title="插入台词" @mousedown.prevent="insertBlockAfter('dialogue')">台词</button>
            <button class="tb-btn" type="button" title="插入旁白" @mousedown.prevent="insertBlockAfter('narration')">旁白</button>
            <button class="tb-btn" type="button" title="插入演出" @mousedown.prevent="insertBlockAfter('stage')">演出</button>
            <button class="tb-btn" type="button" title="插入选项" @mousedown.prevent="insertBlockAfter('choice')">选项</button>
            <button class="tb-btn" type="button" title="插入注释" @mousedown.prevent="insertBlockAfter('note')">注释</button>
            <button class="tb-btn" type="button" title="插入分隔" @mousedown.prevent="insertBlockAfter('divider')">分隔</button>
            <span class="tb-sep"></span>
          </template>
          <template v-else-if="settingsMode">
            <button class="tb-btn" type="button" @mousedown.prevent="insertBlockAfter('note')">注释</button>
            <button class="tb-btn" type="button" @mousedown.prevent="insertBlockAfter('divider')">分隔</button>
            <span class="tb-sep"></span>
          </template>
          <div class="tb-pop-wrap" style="position: relative">
            <button class="tb-btn" type="button" :class="{ on: typesetOpen }" title="一键排版工具" @mousedown.prevent="typesetOpen = !typesetOpen"><Icon name="wand" :size="13" />排版</button>
            <div v-if="typesetOpen" class="tb-pop" style="top: 32px; left: 0">
              <div style="font-weight: 600; font-size: 12px">一键排版（全部可选）</div>
              <label><input v-model="typesetOptions.punctuation" type="checkbox" />英文标点转中文标点</label>
              <label><input v-model="typesetOptions.trimIndent" type="checkbox" />去掉行首空格</label>
              <label><input v-model="typesetOptions.mergeLines" type="checkbox" />合并断行（移除空行）</label>
              <label><input v-model="typesetOptions.collapsePunct" type="checkbox" />合并重复标点</label>
              <button class="btn sm primary" type="button" @mousedown.prevent="applyTypeset">应用到本章</button>
            </div>
          </div>
          <button class="tb-btn" type="button" :class="{ on: ghost.enabled }" title="幽灵续写（停顿后出现，Tab 接受，Esc 拒绝）" @mousedown.prevent="toggleGhost"><Icon name="spark" :size="13" />幽灵续写</button>
          <button class="tb-btn" type="button" :class="{ on: ui.focusMode }" title="专注模式 (Ctrl+Backslash)" @mousedown.prevent="ui.focusMode = !ui.focusMode"><Icon name="focus" :size="13" />专注</button>
          <button class="tb-btn" type="button" :class="{ on: ui.typewriter }" title="打字机模式" @mousedown.prevent="ui.typewriter = !ui.typewriter">打字机</button>
          <div class="grow"></div>
          <span v-if="entry" class="mono muted" style="font-size: 10.5px">{{ entry.baseRev > 0 ? 'v' + entry.baseRev : '草稿' }}</span>
        </div>

        <div v-if="draftNotice" class="draft-banner">
          <span>已恢复本地草稿（保存于 {{ formatClock(draftNotice.savedAt) }}），正在自动保存。</span>
          <button class="btn sm" type="button" @click="delete ws.draftNotices[docId]">知道了</button>
        </div>

        <input v-if="showTitleInput" class="doc-title-input" :value="entry?.doc.title" placeholder="文档标题" @change="onTitleChange" />

        <div ref="mountEl" class="editor-mount" @mouseover="onMouseOver" @mouseout="onMouseOut" @click="onEditorClick"></div>

        <div v-if="ghost.enabled && (ghost.loading || ghost.text)" class="ghost-panel">
          <template v-if="ghost.loading && !ghost.text"><span class="caret-blink"></span> 正在生成幽灵续写…</template>
          <template v-else>{{ ghost.text }}</template>
          <span class="hint">Tab 接受 · Esc 拒绝 · 继续输入即消失</span>
        </div>

        <div v-if="assist.active" class="assist-panel">
          <div class="assist-head">
            <span class="row" style="gap: 5px"><Icon name="spark" :size="13" /> AI 建议 · {{ assist.label }} · {{ assist.loading ? '生成中…' : assist.stale ? '已失效' : '已完成' }}</span>
            <span v-if="assist.model" class="mono muted" style="font-size: 11px">{{ assist.model }}</span>
          </div>
          <div v-if="assist.error" class="auth-error">{{ assist.error }}</div>
          <div v-else class="assist-body">
            <span class="del">{{ assist.original }}</span>
            <span class="ins">{{ assist.text }}</span><span v-if="assist.loading" class="caret-blink"></span>
          </div>
          <div class="assist-bar">
            <button class="btn sm primary" type="button" :disabled="assist.loading || assist.stale || !assist.text" @click="acceptAssist">接受</button>
            <button class="btn sm" type="button" @click="rejectAssist">拒绝</button>
            <span v-if="assist.stale" class="tag warn">选区已改动，预览失效</span>
            <span v-else-if="assist.loading" class="muted" style="font-size: 11.5px">流式生成中，可随时拒绝</span>
            <span v-else class="muted" style="font-size: 11.5px">接受为一步撤销；AI 建议不自动保存</span>
          </div>
        </div>
      </div>
    </div>

    <!-- selection toolbar -->
    <div v-if="sel.show && !assist.active" class="sel-toolbar" :style="{ left: sel.x + 'px', top: sel.y + 'px' }" @mousedown.prevent>
      <template v-if="freeOpen">
        <input v-model="freeText" class="inp sm" style="width: 190px" placeholder="告诉 AI 怎么改，例如：更克制一点" @keyup.enter="submitFree" />
        <button class="btn sm primary" type="button" @mousedown.prevent="submitFree">发送</button>
        <button class="btn sm ghost" type="button" @mousedown.prevent="slotReset">取消</button>
      </template>
      <template v-else-if="voicePick">
        <select v-model="voiceId" class="inp sm" style="width: 120px">
          <option v-for="e in voiceOptions" :key="e.id" :value="e.id">{{ e.name }}</option>
        </select>
        <button class="btn sm primary" type="button" :disabled="!voiceId" @mousedown.prevent="submitVoice">开始</button>
        <button class="btn sm ghost" type="button" @mousedown.prevent="slotReset">取消</button>
      </template>
      <template v-else>
        <button type="button" @mousedown.prevent="startAssist('polish')">润色</button>
        <button type="button" @mousedown.prevent="startAssist('expand')">扩写</button>
        <button type="button" @mousedown.prevent="startAssist('shorten')">缩写</button>
        <button type="button" @mousedown.prevent="openVoice">改口吻</button>
        <button type="button" @mousedown.prevent="startAssist('dialogue')">转对话</button>
        <button type="button" @mousedown.prevent="openFree">自由输入</button>
      </template>
    </div>

    <!-- slash menu -->
    <div v-if="slash.open && slashItems.length" class="slash-menu" :style="{ left: slash.x + 'px', top: slash.y + 'px' }">
      <button
        v-for="(it, i) in slashItems"
        :key="it.key"
        type="button"
        class="slash-item"
        :class="{ on: i === slash.index }"
        @mousedown.prevent="applySlash(it.key)"
        @mouseenter="slash.index = i"
      >
        <span>{{ it.label }}</span>
        <span class="muted" style="font-size: 11px">{{ it.hint }}</span>
        <span class="code">{{ it.code }}</span>
      </button>
    </div>

    <!-- entity hover card -->
    <div v-if="hover" class="ent-hover" :style="{ left: hover.x + 'px', top: hover.y + 'px' }">
      <div class="row between">
        <span class="name">{{ hover.entity.name }}</span>
        <span class="tag" :class="hover.entity.kind === 'character' ? 'rose' : hover.entity.kind === 'location' ? 'blue' : hover.entity.kind === 'faction' ? 'purple' : 'gold'">{{ hover.entity.kind }}</span>
      </div>
      <div v-if="hover.entity.aliases.length" class="muted" style="font-size: 11.5px">别名：{{ hover.entity.aliases.join('、') }}</div>
      <div class="sum">{{ hover.entity.summary || '暂无摘要' }}</div>
      <div v-for="(v, k) in Object.fromEntries(Object.entries(hover.entity.attributes).filter(([, val]) => val !== '' && val !== null && val !== undefined).slice(0, 3))" :key="k" class="kv">
        <b>{{ k }}</b>：{{ v }}
      </div>
      <div class="hint">点击高亮跳转到实体卡</div>
    </div>
  </div>
</template>
