import type { DocNode } from '../api/types'

export interface TypesetOptions {
  punctuation: boolean
  trimIndent: boolean
  mergeLines: boolean
  collapsePunct: boolean
}

export const defaultTypesetOptions: TypesetOptions = {
  punctuation: true,
  trimIndent: true,
  mergeLines: true,
  collapsePunct: true,
}

function convertPunctuation(s: string): string {
  // Avoid touching digits/decimal points and URLs-ish Latin fragments.
  return s
    .replace(/([^0-9A-Za-z]|^),/g, '$1，')
    .replace(/,/g, '，')
    .replace(/([^0-9A-Za-z.])\.($|[^0-9A-Za-z])/g, '$1。$2')
    .replace(/\.(\s|$)/g, '。$1')
    .replace(/!/g, '！')
    .replace(/\?/g, '？')
    .replace(/:/g, '：')
    .replace(/;/g, '；')
    .replace(/\(/g, '（')
    .replace(/\)/g, '）')
}

function collapsePunct(s: string): string {
  return s
    .replace(/([，。！？；：、])\1+/g, '$1')
    .replace(/，。/g, '。')
    .replace(/。，/g, '。')
    .replace(/、，/g, '，')
}

function transformText(s: string, options: TypesetOptions, atBlockStart: boolean): string {
  let out = s
  if (options.trimIndent && atBlockStart) out = out.replace(/^[\s\u3000]+/, '')
  if (options.punctuation) out = convertPunctuation(out)
  if (options.collapsePunct) out = collapsePunct(out)
  return out
}

function walkInline(node: DocNode, options: TypesetOptions, state: { atStart: boolean }): void {
  if (!node) return
  if (node.type === 'text' && typeof node.text === 'string') {
    const next = transformText(node.text, options, state.atStart)
    node.text = next
    if (next.trim() !== '') state.atStart = false
    return
  }
  if (node.type === 'hard_break') {
    state.atStart = true
    return
  }
  if (Array.isArray(node.content)) {
    for (const child of node.content) walkInline(child, options, state)
  }
}

function transformBlock(node: DocNode, options: TypesetOptions): void {
  if (!node) return
  if (node.type === 'choice') {
    for (const opt of node.content || []) transformBlock(opt, options)
    return
  }
  if (Array.isArray(node.content)) {
    for (const child of node.content) {
      if (child.type === 'text' || child.type === 'hard_break') {
        walkInline(node, options, { atStart: true })
        return
      }
      transformBlock(child, options)
    }
  }
}

export function typesetDoc(content: DocNode, options: TypesetOptions): DocNode {
  const root: any = JSON.parse(JSON.stringify(content || { type: 'doc', content: [] }))
  if (!Array.isArray(root.content)) root.content = []
  for (const node of root.content as DocNode[]) transformBlock(node, options)
  if (options.mergeLines) {
    root.content = (root.content as DocNode[]).filter((n) => {
      if (n.type !== 'paragraph') return true
      const text = (n.content || []).map((c) => c.text || '').join('')
      return text.trim() !== ''
    })
  }
  return root as DocNode
}
