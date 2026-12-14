import type { DocNode } from '../api/types'

export function newBlockId(): string {
  const bytes = new Uint8Array(6)
  if (typeof crypto !== 'undefined' && crypto.getRandomValues) {
    crypto.getRandomValues(bytes)
  } else {
    for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256)
  }
  return 'b_' + Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

export function emptyDoc(): DocNode {
  return { type: 'doc', content: [] }
}

function attrString(attrs: Record<string, any> | undefined, key: string): string {
  if (!attrs) return ''
  const v = attrs[key]
  return typeof v === 'string' ? v : ''
}

function nodeText(n: DocNode | undefined | null): string {
  if (!n) return ''
  if (n.type === 'text') return n.text || ''
  if (n.type === 'hard_break') return '\n'
  if (n.type === 'image') return attrString(n.attrs, 'alt')
  const children = n.content || []
  if (n.type === 'table_row') return children.map((c) => nodeText(c)).join('\t')
  if (n.type === 'table' || n.type === 'bullet_list' || n.type === 'ordered_list') {
    return children.map((c) => nodeText(c)).filter((t) => t !== '').join('\n')
  }
  return children.map((c) => nodeText(c)).join('')
}

// Mirrors internal/editor ParseContent text serialization for word counts,
// mention matching and AI context previews.
export function docToText(content: DocNode | undefined | null): string {
  const root: any = content
  if (!root || !Array.isArray(root.content)) return ''
  const lines: string[] = []
  for (const n of root.content as DocNode[]) {
    if (!n || !n.type) continue
    if (n.type === 'choice') {
      for (const opt of n.content || []) {
        const text = nodeText(opt).trim()
        if (text) lines.push(text)
      }
      continue
    }
    const text = nodeText(n).trim()
    let line = text
    if (n.type === 'dialogue') {
      const speaker = attrString(n.attrs, 'speaker').trim()
      if (speaker) line = speaker + '：' + text
    }
    if (line) lines.push(line)
  }
  return lines.join('\n')
}

export function linesToParagraphs(text: string): DocNode[] {
  const lines = text.replace(/\r\n/g, '\n').split('\n')
  const nodes: DocNode[] = []
  for (const raw of lines) {
    const line = raw.replace(/\s+$/, '')
    const node: DocNode = { type: 'paragraph', attrs: { block_id: newBlockId() }, content: [] }
    if (line) node.content = [{ type: 'text', text: line }]
    nodes.push(node)
  }
  return nodes
}

export function textToParagraphNodes(text: string): DocNode[] {
  const lines = text.replace(/\r\n/g, '\n').split('\n').map((l) => l.trim()).filter((l) => l !== '')
  const out: DocNode[] = []
  for (const line of lines) {
    out.push({ type: 'paragraph', attrs: { block_id: newBlockId() }, content: [{ type: 'text', text: line }] })
  }
  return out
}

export function normalizeDocJson(json: DocNode | undefined | null): DocNode {
  const root: any = json && typeof json === 'object' ? JSON.parse(JSON.stringify(json)) : { type: 'doc', content: [] }
  if (!root.type) root.type = 'doc'
  if (!Array.isArray(root.content)) root.content = []
  ensureIds(root)
  return root as DocNode
}

function ensureIds(n: any): void {
  if (!n || typeof n !== 'object') return
  if (Array.isArray(n)) {
    for (const c of n) ensureIds(c)
    return
  }
  const inline = n.type === 'text' || n.type === 'hard_break' || n.type === 'image'
  if (!inline && n.type !== 'doc') {
    if (!n.attrs || typeof n.attrs !== 'object') n.attrs = {}
    if (!n.attrs.block_id) n.attrs.block_id = newBlockId()
  }
  if (Array.isArray(n.content)) {
    for (const c of n.content) ensureIds(c)
  }
}

export function stripBlockIds(json: DocNode): DocNode {
  const root: any = JSON.parse(JSON.stringify(json || emptyDoc()))
  const walk = (n: any): void => {
    if (!n || typeof n !== 'object') return
    if (n.attrs && typeof n.attrs === 'object') {
      delete n.attrs.block_id
      if (Object.keys(n.attrs).length === 0) delete n.attrs
    }
    if (Array.isArray(n.content)) n.content.forEach(walk)
  }
  walk(root)
  return root
}

export function docsEqual(a: DocNode | undefined | null, b: DocNode | undefined | null): boolean {
  return JSON.stringify(stripBlockIds(normalizeDocJson(a))) === JSON.stringify(stripBlockIds(normalizeDocJson(b)))
}

export function blockLabel(kind: string): string {
  const map: Record<string, string> = {
    volume: '卷', chapter: '章', outline: '大纲', world: '世界观', character: '人物设定',
    numeric: '数值设定', plot: '剧情', scene: '场景', note: '备忘',
  }
  return map[kind] || kind
}

export function blocksOfKind(content: DocNode | undefined | null, type: string): DocNode[] {
  const root: any = content
  if (!root || !Array.isArray(root.content)) return []
  return (root.content as DocNode[]).filter((n) => n.type === type)
}
