import { describe, expect, it } from 'vitest'
import { countWords } from './words'
import { matchEntities } from './match'
import { docToText, docsEqual, normalizeDocJson } from './blocks'
import type { DocNode, Entity } from '../api/types'

function ent(id: string, name: string, aliases: string[], kind: string): Entity {
  return { id, name, aliases, kind, status: 'active', verified: true } as unknown as Entity
}

describe('countWords', () => {
  it('counts Han runes, contiguous alnum words and optional punctuation', () => {
    expect(countWords('你好，world 2026!', true)).toBe(6)
    expect(countWords('你好，world 2026!', false)).toBe(4)
    expect(countWords('AI 助手')).toBe(3)
    expect(countWords('')).toBe(0)
  })
})

describe('matchEntities', () => {
  it('prefers the longest match and counts aliases toward the same entity', () => {
    const entities = [
      ent('a', '林晚', ['晚晚'], 'character'),
      ent('b', '白鹭酒馆', ['酒馆', '老酒馆'], 'location'),
    ]
    const text = '林晚走进白鹭酒馆。晚晚在柜台后。酒馆里无人。'
    const res = matchEntities(text, entities)
    const byId = Object.fromEntries(res.map((m) => [m.entity.id, m.count]))
    expect(byId.a).toBe(2)
    expect(byId.b).toBe(2)
  })

  it('ignores single-character names and archived entities', () => {
    const entities = [
      ent('a', '甲', ['乙'], 'character'),
      { ...ent('b', '林晚', ['晚晚'], 'character'), status: 'archived' } as Entity,
    ]
    expect(matchEntities('甲乙林晚晚晚', entities)).toEqual([])
  })
})

describe('blocks helpers', () => {
  it('normalizes missing block ids and compares ignoring them', () => {
    const doc: DocNode = { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: '正文' }] }] }
    const norm = normalizeDocJson(doc)
    const first: any = norm.content?.[0]
    expect(typeof first.attrs.block_id).toBe('string')
    expect(first.attrs.block_id.length).toBeGreaterThan(0)
    expect(docsEqual(doc, norm)).toBe(true)
  })

  it('serializes dialogue speakers and choice options to text', () => {
    const doc: any = {
      type: 'doc',
      content: [
        { type: 'dialogue', attrs: { speaker: '林晚', block_id: 'b1' }, content: [{ type: 'text', text: '走吧。' }] },
        {
          type: 'choice',
          attrs: { block_id: 'b2' },
          content: [
            { type: 'choice_option', attrs: { block_id: 'b3' }, content: [{ type: 'text', text: '推门进去' }] },
            { type: 'choice_option', attrs: { block_id: 'b4' }, content: [{ type: 'text', text: '转身离开' }] },
          ],
        },
      ],
    }
    expect(docToText(doc)).toBe('林晚：走吧。\n推门进去\n转身离开')
  })
})
