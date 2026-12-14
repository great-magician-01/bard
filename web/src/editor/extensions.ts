import { Extension, InputRule, Node, mergeAttributes } from '@tiptap/core'
import StarterKit from '@tiptap/starter-kit'
import { Plugin, PluginKey, TextSelection } from '@tiptap/pm/state'
import { Decoration, DecorationSet } from '@tiptap/pm/view'
import type { Entity } from '../api/types'
import { buildEntityRegex } from '../lib/match'
import { newBlockId } from '../lib/blocks'

export interface SceneOption {
  id: string
  title: string
}

let sceneOptions: SceneOption[] = []
export function setSceneOptions(list: SceneOption[]): void {
  sceneOptions = list
}
export function getSceneOptions(): SceneOption[] {
  return sceneOptions
}

function patchAttrs(editor: any, getPos: () => number | undefined | boolean, patch: Record<string, any>): void {
  const pos = getPos()
  if (typeof pos !== 'number') return
  const node = editor.state.doc.nodeAt(pos)
  if (!node) return
  editor.view.dispatch(editor.state.tr.setNodeMarkup(pos, undefined, { ...node.attrs, ...patch }))
}

function simpleBlockView(typeName: string, className: string, tagText: string) {
  return () => {
    const dom = document.createElement('div')
    dom.className = 'blk ' + className
    dom.setAttribute('data-type', typeName)
    const tag = document.createElement('span')
    tag.className = 'blk-tag'
    tag.textContent = tagText
    const contentDOM = document.createElement('div')
    contentDOM.className = 'blk-content'
    dom.append(tag, contentDOM)
    return { dom, contentDOM, update(updated: any) { return updated.type.name === typeName } }
  }
}

export const BlockIds = Extension.create({
  name: 'blockIds',
  addGlobalAttributes() {
    return [
      {
        types: ['paragraph', 'heading', 'blockquote', 'bulletList', 'orderedList', 'listItem',
          'scene_heading', 'dialogue', 'narration', 'stage', 'choice', 'choice_option', 'note', 'divider'],
        attributes: {
          block_id: {
            default: () => newBlockId(),
            parseHTML: (el: HTMLElement) => el.getAttribute('data-block-id'),
            renderHTML: (attrs: any) => (attrs.block_id ? { 'data-block-id': attrs.block_id } : {}),
          },
        },
      },
    ]
  },
})

export const Dialogue = Node.create({
  name: 'dialogue',
  group: 'block',
  content: 'inline*',
  defining: true,
  priority: 60,
  addAttributes() {
    return {
      speaker: { default: '' },
      emotion: { default: '' },
    }
  },
  parseHTML() {
    return [{ tag: 'div[data-type="dialogue"]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-type': 'dialogue', class: 'blk blk-dialogue' }), 0]
  },
  addNodeView() {
    return ({ node, editor, getPos }: any) => {
      const dom = document.createElement('div')
      dom.className = 'blk blk-dialogue'
      dom.setAttribute('data-type', 'dialogue')
      const speaker = document.createElement('input')
      speaker.className = 'speaker-input'
      speaker.placeholder = '说话人'
      speaker.value = node.attrs.speaker || ''
      speaker.setAttribute('data-speaker-input', '1')
      const colon = document.createElement('span')
      colon.textContent = '：'
      colon.style.cssText = 'color: var(--muted); font-weight: 600; margin-top: 4px'
      const contentDOM = document.createElement('div')
      contentDOM.className = 'blk-content'
      const emo = document.createElement('input')
      emo.className = 'emo-input'
      emo.placeholder = '情绪/演出'
      emo.value = node.attrs.emotion || ''
      speaker.addEventListener('input', () => patchAttrs(editor, getPos, { speaker: speaker.value }))
      emo.addEventListener('input', () => patchAttrs(editor, getPos, { emotion: emo.value }))
      speaker.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') {
          e.preventDefault()
          const pos = getPos()
          if (typeof pos === 'number') {
            const cur = editor.state.doc.nodeAt(pos)
            if (cur) editor.commands.setTextSelection(pos + cur.nodeSize - 1)
          }
          editor.commands.focus()
        }
      })
      dom.append(speaker, colon, contentDOM, emo)
      return {
        dom,
        contentDOM,
        update(updated: any) {
          if (updated.type.name !== 'dialogue') return false
          if (document.activeElement !== speaker) speaker.value = updated.attrs.speaker || ''
          if (document.activeElement !== emo) emo.value = updated.attrs.emotion || ''
          return true
        },
      }
    }
  },
  addKeyboardShortcuts() {
    return {
      Enter: () => {
        const editor = this.editor
        const state = editor.state
        const { $from, empty } = state.selection
        if (!empty) return false
        for (let d = $from.depth; d > 0; d--) {
          const node = $from.node(d)
          if (node.type.name === 'dialogue') {
            const pos = $from.after(d)
            const tr = state.tr.insert(pos, node.type.create({ ...node.attrs, block_id: newBlockId(), emotion: '' }, null))
            tr.setSelection(TextSelection.create(tr.doc, pos + 1))
            editor.view.dispatch(tr)
            return true
          }
        }
        return false
      },
    }
  },
})

export const SceneHeading = Node.create({
  name: 'scene_heading',
  group: 'block',
  content: 'inline*',
  defining: true,
  addAttributes() {
    return {
      place: { default: '' },
      time: { default: '' },
      atmosphere: { default: '' },
    }
  },
  parseHTML() {
    return [{ tag: 'div[data-type="scene_heading"]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-type': 'scene_heading', class: 'blk blk-scene-heading' }), 0]
  },
  addNodeView() {
    return ({ node, editor, getPos }: any) => {
      const dom = document.createElement('div')
      dom.className = 'blk blk-scene-heading'
      dom.setAttribute('data-type', 'scene_heading')
      const tag = document.createElement('span')
      tag.className = 'blk-tag'
      tag.textContent = '场景'
      const main = document.createElement('div')
      main.style.cssText = 'flex: 1; min-width: 0'
      const contentDOM = document.createElement('div')
      contentDOM.className = 'blk-content'
      contentDOM.style.cssText = 'font-weight: 600; font-size: 15px'
      const fields = document.createElement('div')
      fields.className = 'scene-fields'
      const mkInput = (key: string, placeholder: string, width: string) => {
        const inp = document.createElement('input')
        inp.className = 'scene-input'
        inp.placeholder = placeholder
        inp.style.width = width
        inp.value = node.attrs[key] || ''
        inp.addEventListener('input', () => patchAttrs(editor, getPos, { [key]: inp.value }))
        return inp
      }
      const place = mkInput('place', '地点', '110px')
      const time = mkInput('time', '时间', '76px')
      const atmo = mkInput('atmosphere', '氛围', '96px')
      fields.append(place, time, atmo)
      main.append(contentDOM, fields)
      dom.append(tag, main)
      return {
        dom,
        contentDOM,
        update(updated: any) {
          if (updated.type.name !== 'scene_heading') return false
          if (document.activeElement !== place) place.value = updated.attrs.place || ''
          if (document.activeElement !== time) time.value = updated.attrs.time || ''
          if (document.activeElement !== atmo) atmo.value = updated.attrs.atmosphere || ''
          return true
        },
      }
    }
  },
})

export const Narration = Node.create({
  name: 'narration',
  group: 'block',
  content: 'inline*',
  parseHTML() {
    return [{ tag: 'div[data-type="narration"]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-type': 'narration' }), 0]
  },
  addNodeView() {
    return simpleBlockView('narration', 'blk-narration', '旁白')
  },
})

export const Stage = Node.create({
  name: 'stage',
  group: 'block',
  content: 'inline*',
  parseHTML() {
    return [{ tag: 'div[data-type="stage"]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-type': 'stage' }), 0]
  },
  addNodeView() {
    return simpleBlockView('stage', 'blk-stage', '演出')
  },
})

export const NoteBlock = Node.create({
  name: 'note',
  group: 'block',
  content: 'inline*',
  parseHTML() {
    return [{ tag: 'div[data-type="note"]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-type': 'note' }), 0]
  },
  addNodeView() {
    return simpleBlockView('note', 'blk-note', '注释')
  },
})

export const Divider = Node.create({
  name: 'divider',
  group: 'block',
  atom: true,
  selectable: true,
  parseHTML() {
    return [{ tag: 'div[data-type="divider"]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-type': 'divider', class: 'blk-divider' }), ['hr']]
  },
  addNodeView() {
    return ({ node }: any) => {
      const dom = document.createElement('div')
      dom.className = 'blk-divider'
      dom.setAttribute('data-type', 'divider')
      if (node.attrs.block_id) dom.setAttribute('data-block-id', node.attrs.block_id)
      const hr = document.createElement('hr')
      dom.appendChild(hr)
      return { dom, update(updated: any) { if (updated.attrs.block_id) dom.setAttribute('data-block-id', updated.attrs.block_id); return true } }
    }
  },
})

export const Choice = Node.create({
  name: 'choice',
  group: 'block',
  content: 'choice_option+',
  defining: true,
  isolating: true,
  parseHTML() {
    return [{ tag: 'div[data-type="choice"]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-type': 'choice', class: 'blk-choice' }), 0]
  },
  addNodeView() {
    return ({ editor, getPos }: any) => {
      const dom = document.createElement('div')
      dom.className = 'blk-choice'
      dom.setAttribute('data-type', 'choice')
      dom.style.display = 'block'
      const head = document.createElement('div')
      head.className = 'choice-head'
      const tag = document.createElement('span')
      tag.className = 'blk-tag'
      tag.textContent = '选项'
      const hint = document.createElement('span')
      hint.textContent = '分支出口'
      hint.style.cssText = 'font-weight: 400; color: var(--muted); font-size: 11px'
      const addBtn = document.createElement('button')
      addBtn.type = 'button'
      addBtn.className = 'btn sm ghost'
      addBtn.textContent = '＋选项'
      addBtn.style.marginLeft = 'auto'
      addBtn.addEventListener('mousedown', (e) => {
        e.preventDefault()
        const pos = getPos()
        if (typeof pos !== 'number') return
        const cur = editor.state.doc.nodeAt(pos)
        if (!cur) return
        const optType = editor.schema.nodes.choice_option
        if (!optType) return
        const textNode = editor.schema.text('新选项')
        const newOpt = optType.create({ block_id: newBlockId(), target_document_id: '', condition: '' }, textNode)
        const insertPos = pos + cur.nodeSize - 1
        const tr = editor.state.tr.insert(insertPos, newOpt)
        tr.setSelection(TextSelection.create(tr.doc, insertPos + newOpt.nodeSize - 1))
        editor.view.dispatch(tr)
      })
      head.append(tag, hint, addBtn)
      const contentDOM = document.createElement('div')
      contentDOM.className = 'choice-options'
      contentDOM.setAttribute('data-choice-options', '1')
      dom.append(head, contentDOM)
      return { dom, contentDOM, update(updated: any) { return updated.type.name === 'choice' } }
    }
  },
})

export const ChoiceOption = Node.create({
  name: 'choice_option',
  content: 'inline*',
  defining: true,
  selectable: false,
  addAttributes() {
    return {
      target_document_id: { default: '' },
      condition: { default: '' },
    }
  },
  parseHTML() {
    return [{ tag: 'div[data-type="choice_option"]' }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-type': 'choice_option', class: 'opt-row' }), 0]
  },
  addNodeView() {
    return ({ node, editor, getPos }: any) => {
      let current = node
      const dom = document.createElement('div')
      dom.className = 'opt-row'
      dom.setAttribute('data-type', 'choice_option')
      const idx = document.createElement('span')
      idx.className = 'opt-index'
      const contentDOM = document.createElement('div')
      contentDOM.className = 'opt-content'
      const select = document.createElement('select')
      select.className = 'opt-select'
      select.title = '目标场景'
      const cond = document.createElement('input')
      cond.className = 'opt-cond'
      cond.placeholder = '条件（可选）'
      cond.value = node.attrs.condition || ''
      const del = document.createElement('button')
      del.type = 'button'
      del.className = 'opt-del'
      del.title = '删除选项'
      del.textContent = '×'
      const fill = () => {
        const cur = current.attrs.target_document_id || ''
        select.innerHTML = ''
        const empty = document.createElement('option')
        empty.value = ''
        empty.textContent = '选择目标场景'
        select.appendChild(empty)
        for (const sc of getSceneOptions()) {
          const o = document.createElement('option')
          o.value = sc.id
          o.textContent = sc.title
          select.appendChild(o)
        }
        if (cur && !getSceneOptions().some((s) => s.id === cur)) {
          const missing = document.createElement('option')
          missing.value = cur
          missing.textContent = '（目标已失效）'
          select.appendChild(missing)
        }
        select.value = cur
      }
      const refresh = () => {
        fill()
        const pos = getPos()
        if (typeof pos !== 'number' || typeof pos !== 'boolean') return
        const $pos = editor.state.doc.resolve(pos)
        idx.textContent = String($pos.index() + 1)
        del.disabled = $pos.parent.childCount <= 1
      }
      fill()
      refresh()
      select.addEventListener('focus', fill)
      select.addEventListener('change', () => patchAttrs(editor, getPos, { target_document_id: select.value }))
      cond.addEventListener('input', () => patchAttrs(editor, getPos, { condition: cond.value }))
      del.addEventListener('mousedown', (e) => {
        e.preventDefault()
        if (del.disabled) return
        const pos = getPos()
        if (typeof pos !== 'number') return
        const cur = editor.state.doc.nodeAt(pos)
        if (!cur) return
        editor.view.dispatch(editor.state.tr.delete(pos, pos + cur.nodeSize))
      })
      dom.append(idx, contentDOM, select, cond, del)
      return {
        dom,
        contentDOM,
        update(updated: any) {
          if (updated.type.name !== 'choice_option') return false
          current = updated
          if (document.activeElement !== cond) cond.value = updated.attrs.condition || ''
          refresh()
          return true
        },
        ignoreMutation(m: any) {
          return m.type === 'selection'
        },
      }
    }
  },
  addKeyboardShortcuts() {
    return {
      Enter: () => {
        const editor = this.editor
        const state = editor.state
        const { $from, empty } = state.selection
        if (!empty) return false
        for (let d = $from.depth; d > 0; d--) {
          const node = $from.node(d)
          if (node.type.name === 'choice_option') {
            const pos = $from.after(d)
            const tr = state.tr.insert(pos, node.type.create({ ...node.attrs, block_id: newBlockId(), target_document_id: '', condition: '' }, null))
            tr.setSelection(TextSelection.create(tr.doc, pos + 1))
            editor.view.dispatch(tr)
            return true
          }
        }
        return false
      },
    }
  },
})

function replaceCurrentBlockWith(state: any, node: any): void {
  const { $from } = state.selection
  let depth = $from.depth
  if (depth < 1) return
  const blockStart = $from.before(1)
  const blockEnd = $from.after(1)
  state.tr.replaceWith(blockStart, blockEnd, node)
  try {
    state.tr.setSelection(TextSelection.create(state.tr.doc, blockStart + 1))
  } catch {
    // non-text block, leave selection as is
  }
}

export const ScriptInputRules = Extension.create({
  name: 'scriptInputRules',
  addInputRules() {
    const rules: InputRule[] = []
    rules.push(
      new InputRule({
        find: /^([^\s：:]{1,12})[：:]$/,
        handler: ({ state, range, match }) => {
          const type = state.schema.nodes.dialogue
          if (!type) return
          const $from = state.doc.resolve(range.from)
          if ($from.depth < 1) return
          const speaker = (match[1] || '').trim()
          if (!speaker) return
          const blockStart = $from.before($from.depth)
          const blockEnd = $from.after($from.depth)
          state.tr.replaceWith(blockStart, blockEnd, type.create({ speaker, block_id: newBlockId(), emotion: '' }))
        },
      }),
    )
    rules.push(
      new InputRule({
        find: /^---$/,
        handler: ({ state, range }) => {
          const type = state.schema.nodes.divider
          if (!type) return
          const $from = state.doc.resolve(range.from)
          if ($from.depth < 1) return
          replaceCurrentBlockWith(state, type.create({ block_id: newBlockId() }))
        },
      }),
    )
    rules.push(
      new InputRule({
        find: /^>\s$/,
        handler: ({ state }) => {
          const type = state.schema.nodes.stage
          if (!type) return
          replaceCurrentBlockWith(state, type.create({ block_id: newBlockId() }, null))
        },
      }),
    )
    rules.push(
      new InputRule({
        find: /^\/\/\s$/,
        handler: ({ state }) => {
          const type = state.schema.nodes.note
          if (!type) return
          replaceCurrentBlockWith(state, type.create({ block_id: newBlockId() }, null))
        },
      }),
    )
    return rules
  },
})

export interface HighlightOptions {
  getEntities: () => Entity[]
  isFocus: () => boolean
}

export const HighlightAndFocus = Extension.create<HighlightOptions>({
  name: 'highlightAndFocus',
  addOptions() {
    return {
      getEntities: () => [],
      isFocus: () => false,
    }
  },
  addProseMirrorPlugins() {
    const options = this.options
    return [
      new Plugin({
        key: new PluginKey('bard-highlight-focus'),
        props: {
          decorations(state) {
            const decos: Decoration[] = []
            const { regex, lookup } = buildEntityRegex(options.getEntities())
            if (regex) {
              state.doc.descendants((node, pos) => {
                if (node.isText && node.text) {
                  regex.lastIndex = 0
                  let m: RegExpExecArray | null
                  while ((m = regex.exec(node.text)) !== null) {
                    const ent = lookup.get(m[0])
                    if (!ent) continue
                    const from = pos + m.index
                    const to = from + m[0].length
                    decos.push(Decoration.inline(from, to, { class: 'ent-mark ent-' + ent.kind, 'data-entity-id': ent.id }))
                  }
                }
              })
            }
            const focus = options.isFocus()
            if (focus) {
              const { $from } = state.selection
              const topIndex = $from.depth >= 1 ? $from.index(0) : 0
              let i = 0
              state.doc.forEach((child, offset) => {
                decos.push(Decoration.node(offset, offset + child.nodeSize, { class: i === topIndex ? 'focus-current' : 'focus-dim' }))
                i++
              })
            }
            return DecorationSet.create(state.doc, decos)
          },
        },
      }),
    ]
  },
})

export interface BuildExtensionsOptions {
  scriptMode: boolean
  settingsMode: boolean
  getEntities: () => Entity[]
  isFocus: () => boolean
}

export function buildExtensions(opts: BuildExtensionsOptions): any[] {
  const exts: any[] = [
    StarterKit.configure({
      heading: opts.settingsMode ? { levels: [1, 2, 3] } : false,
      codeBlock: false,
      horizontalRule: false,
      link: false,
      underline: false,
    }),
    BlockIds,
    Dialogue,
    SceneHeading,
    Narration,
    Stage,
    NoteBlock,
    Divider,
    Choice,
    ChoiceOption,
    HighlightAndFocus.configure({ getEntities: opts.getEntities, isFocus: opts.isFocus }),
  ]
  if (opts.scriptMode) exts.push(ScriptInputRules)
  return exts
}
