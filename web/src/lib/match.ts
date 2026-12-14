import type { Entity } from '../api/types'

export interface EntityMatch {
  entity: Entity
  count: number
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^$\{\}()|[\]\\]/g, '\\$&')
}

// Client-side dictionary matcher: length >= 2, longest match wins, mirrors the
// server Aho-Corasick rules closely enough for highlights and "本章出场".
export function buildEntityRegex(entities: Entity[]): { regex: RegExp | null; lookup: Map<string, Entity> } {
  const patterns: { text: string; entity: Entity }[] = []
  const lookup = new Map<string, Entity>()
  for (const e of entities) {
    if (e.status !== 'active' && e.status !== 'pending') continue
    for (const name of [e.name, ...(e.aliases || [])]) {
      const t = (name || '').trim()
      if ([...t].length < 2) continue
      patterns.push({ text: t, entity: e })
    }
  }
  if (patterns.length === 0) return { regex: null, lookup }
  patterns.sort((a, b) => [...b.text].length - [...a.text].length)
  const seen = new Set<string>()
  const unique: string[] = []
  for (const p of patterns) {
    if (seen.has(p.text)) continue
    seen.add(p.text)
    lookup.set(p.text, p.entity)
    unique.push(escapeRegExp(p.text))
  }
  return { regex: new RegExp(unique.join('|'), 'g'), lookup }
}

export function matchEntities(text: string, entities: Entity[]): EntityMatch[] {
  const { regex, lookup } = buildEntityRegex(entities)
  if (!regex || !text) return []
  const counts = new Map<string, EntityMatch>()
  regex.lastIndex = 0
  let m: RegExpExecArray | null
  while ((m = regex.exec(text)) !== null) {
    const entity = lookup.get(m[0])
    if (!entity) continue
    const cur = counts.get(entity.id)
    if (cur) cur.count++
    else counts.set(entity.id, { entity, count: 1 })
  }
  return [...counts.values()].sort((a, b) => b.count - a.count || a.entity.name.localeCompare(b.entity.name, 'zh'))
}
