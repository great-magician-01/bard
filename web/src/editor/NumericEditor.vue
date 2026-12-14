<script setup lang="ts">
import { onMounted, ref } from 'vue'
import type { DocNode } from '../api/types'
import { docToText } from '../lib/blocks'
import { useWorkspaceStore } from '../stores/workspace'

const props = defineProps<{ docId: string }>()
const ws = useWorkspaceStore()

interface NumCol {
  key: string
  label: string
  type: string
  unit: string
}
interface NumRow {
  cells: Record<string, string>
}
interface NumTable {
  blockId: string
  sheetKey: string
  title: string
  columns: NumCol[]
  rows: NumRow[]
}

const tables = ref<NumTable[]>([])
let commitTimer = 0

function cellText(cell: any): string {
  const walk = (v: any): string => {
    if (!v || typeof v !== 'object') return ''
    if (v.type === 'text') return v.text || ''
    if (Array.isArray(v.content)) return v.content.map(walk).join('')
    return ''
  }
  return walk(cell)
}

function parseTables(content: DocNode | undefined | null): NumTable[] {
  const out: NumTable[] = []
  const root: any = content
  if (!root || !Array.isArray(root.content)) return out
  for (const n of root.content as any[]) {
    if (n.type !== 'table') continue
    const attrs: any = n.attrs || {}
    const columns: NumCol[] = Array.isArray(attrs.columns)
      ? attrs.columns.map((c: any) => ({
          key: String(c.key || ''),
          label: String(c.label || c.key || ''),
          type: String(c.type || 'text'),
          unit: String(c.unit || ''),
        }))
      : []
    const rows: NumRow[] = []
    const rawRows: any[] = Array.isArray(n.content) ? n.content : []
    for (let ri = 1; ri < rawRows.length; ri++) {
      const cells: any[] = Array.isArray(rawRows[ri].content) ? rawRows[ri].content : []
      const row: NumRow = { cells: {} }
      columns.forEach((col, ci) => {
        row.cells[col.key] = ci < cells.length ? cellText(cells[ci]).trim() : ''
      })
      if (Object.values(row.cells).some((v) => v !== '')) rows.push(row)
    }
    out.push({
      blockId: String(attrs.block_id || ''),
      sheetKey: String(attrs.sheet_key || ''),
      title: String(attrs.title || attrs.sheet_key || '数值表'),
      columns,
      rows: rows.length ? rows : [emptyRow(columns)],
    })
  }
  return out
}

function emptyRow(columns: NumCol[]): NumRow {
  const row: NumRow = { cells: {} }
  for (const c of columns) row.cells[c.key] = ''
  return row
}

function para(text: string): any {
  return { type: 'paragraph', content: text ? [{ type: 'text', text }] : [] }
}

function tableNode(t: NumTable): any {
  const header = {
    type: 'table_row',
    content: t.columns.map((c) => ({ type: 'table_header', content: [para(c.label)] })),
  }
  const rows = t.rows.map((r) => ({
    type: 'table_row',
    content: t.columns.map((c) => ({ type: 'table_cell', content: [para(r.cells[c.key] || '')] })),
  }))
  return {
    type: 'table',
    attrs: {
      block_id: t.blockId,
      sheet_key: t.sheetKey,
      title: t.title,
      columns: t.columns.map((c) => ({ key: c.key, label: c.label, type: c.type, unit: c.unit })),
    },
    content: [header, ...rows],
  }
}

function commitNow() {
  const entry = ws.opens[props.docId]
  if (!entry) return
  const base: any = JSON.parse(JSON.stringify(entry.doc.content || { type: 'doc', content: [] }))
  if (!Array.isArray(base.content)) base.content = []
  let ti = 0
  base.content = base.content.map((n: any) => {
    if (n.type === 'table') {
      const t = tables.value[ti]
      ti++
      return t ? tableNode(t) : n
    }
    return n
  })
  ws.updateContent(props.docId, base, docToText(base))
}

function scheduleCommit() {
  if (commitTimer) window.clearTimeout(commitTimer)
  commitTimer = window.setTimeout(() => commitNow(), 500)
}

function addRow(t: NumTable) {
  t.rows.push(emptyRow(t.columns))
  commitNow()
}
function removeRow(t: NumTable, idx: number) {
  if (t.rows.length <= 1) {
    t.rows[0] = emptyRow(t.columns)
  } else {
    t.rows.splice(idx, 1)
  }
  commitNow()
}
function addColumn(t: NumTable, type: 'number' | 'formula' = 'number') {
  const prefix = type === 'formula' ? 'fx' : 'col'
  let n = t.columns.length + 1
  let key = prefix + n
  const existing = new Set(t.columns.map((c) => c.key))
  while (existing.has(key)) {
    n++
    key = prefix + n
  }
  t.columns.push({ key, label: (type === 'formula' ? '公式' : '新列') + n, type, unit: '' })
  for (const r of t.rows) r.cells[key] = ''
  commitNow()
}
function typeLabel(t: string): string {
  if (t === 'number') return '数字'
  if (t === 'formula') return '公式'
  if (t === 'enum') return '枚举'
  return '文本'
}

onMounted(() => {
  const entry = ws.opens[props.docId]
  tables.value = parseTables(entry?.doc.content)
})
</script>

<template>
  <div class="editor-scroll">
    <div class="paper">
      <div class="paper-inner" style="max-width: 900px">
        <div v-if="tables.length === 0" class="empty">这份数值设定还没有表格块，可在工作台编辑器中添加。</div>
        <div v-for="(t, ti) in tables" :key="t.blockId || ti" class="num-sheet" style="margin-bottom: 16px">
          <div class="row between">
            <div class="row" style="gap: 8px">
              <b style="font-family: var(--serif); font-size: 16px">{{ t.title }}</b>
              <span class="tag">{{ t.sheetKey || '表' + (ti + 1) }}</span>
              <span class="muted mono" style="font-size: 11px">{{ t.columns.length }} 列 · {{ t.rows.length }} 行</span>
            </div>
            <div class="row" style="gap: 6px">
              <button class="btn sm" type="button" @click="addColumn(t)">＋列</button>
              <button class="btn sm" type="button" @click="addColumn(t, 'formula')">＋公式列</button>
              <button class="btn sm" type="button" @click="addRow(t)"><Icon name="plus" :size="12" />加一行</button>
            </div>
          </div>
          <div class="num-table-wrap">
            <table class="num-table">
              <thead>
                <tr>
                  <th style="width: 36px">#</th>
                  <th v-for="c in t.columns" :key="c.key" :style="c.type === 'formula' ? 'min-width: 190px' : 'min-width: 96px'">
                    {{ c.label }}<span v-if="c.unit" class="muted">（{{ c.unit }}）</span>
                    <span class="ctype">{{ typeLabel(c.type) }} · {{ c.key }}</span>
                  </th>
                  <th style="width: 34px"></th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(r, ri) in t.rows" :key="ri">
                  <td class="mono muted" style="text-align: center">{{ ri + 1 }}</td>
                  <td v-for="c in t.columns" :key="c.key">
                    <input
                      v-model="r.cells[c.key]"
                      class="cell-inp"
                      :class="{ formula: c.type === 'formula' }"
                      :placeholder="c.type === 'formula' ? '= atk * 1.8 + lv * 3' : ''"
                      @input="scheduleCommit"
                      @change="commitNow"
                    />
                  </td>
                  <td><button class="row-del" type="button" title="删除这一行" @click="removeRow(t, ri)">×</button></td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="muted" style="font-size: 11.5px">公式以 <code class="mono">=</code> 开头，引用同表的列 key；保存后由后端校验未知列、类型、循环引用与离群值。</div>
        </div>
      </div>
    </div>
  </div>
</template>
