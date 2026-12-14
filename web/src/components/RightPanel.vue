<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import type { Entity, Finding, Foreshadowing, PlotFinding } from '../api/types'
import { docToText } from '../lib/blocks'
import { categoryLabel, findingStatusLabel, foreshadowStatusLabel, severityLabel } from '../lib/format'
import { matchEntities } from '../lib/match'
import { flattenTree, useWorkspaceStore } from '../stores/workspace'
import { useUiStore } from '../stores/ui'
import AiAssistant from './AiAssistant.vue'
import Icon from './Icon.vue'

const props = defineProps<{ docId: string }>()
const ws = useWorkspaceStore()
const ui = useUiStore()
const router = useRouter()

const showHandled = ref(false)
const showVarForm = ref(false)
const varForm = reactive({ name: '', type: 'int', default: '0', description: '' })
const savingVar = ref(false)

const tabs = computed(() => {
  if (ws.project?.kind === 'game') {
    return [
      { key: 'validate', label: '校验' },
      { key: 'appear', label: '出场' },
      { key: 'setting', label: '设定' },
      { key: 'variables', label: '变量' },
      { key: 'ai', label: 'AI' },
    ]
  }
  return [
    { key: 'appear', label: '出场' },
    { key: 'setting', label: '设定' },
    { key: 'foreshadow', label: '伏笔' },
    { key: 'review', label: '审稿' },
    { key: 'ai', label: 'AI' },
  ]
})

const entry = computed(() => ws.opens[props.docId] || null)
const docTitle = computed(() => entry.value?.doc.title || '')
const rev = computed(() => entry.value?.baseRev || 0)
const contentText = computed(() => (entry.value?.doc.content ? docToText(entry.value.doc.content) : ''))
const matchList = computed(() => matchEntities(contentText.value, ws.entities))
const mentionedEntities = computed(() => matchList.value.map((m) => m.entity))
const docFindings = computed<Finding[]>(() => ws.findings[props.docId] || [])
const openFindings = computed(() => docFindings.value.filter((f) => f.status === 'open'))
const handledFindings = computed(() => docFindings.value.filter((f) => f.status !== 'open'))
const relatedForeshadow = computed(() =>
  ws.foreshadowing.filter((f) => f.setup_document_id === props.docId || f.payoff_document_id === props.docId),
)
const openForeshadow = computed(() => ws.foreshadowing.filter((f) => f.status === 'open' || f.status === 'candidate'))
const variables = computed(() => ws.entities.filter((e) => e.kind === 'variable' && (e.status === 'active' || e.status === 'pending')))
const plotFindings = computed<PlotFinding[]>(() => ws.plot?.findings || [])
const plotOtherFindings = computed(() => plotFindings.value.filter((f) => !openFindings.value.some((df) => df.id === f.id)))

function kindLabel(kind: string): string {
  return ws.spec?.entity_kinds.find((k) => k.kind === kind)?.label || kind
}
function fsLabel(s: string): string {
  return foreshadowStatusLabel(s)
}
function attrPreview(e: Entity): { label: string; value: string }[] {
  const fields = ws.spec?.entity_kinds.find((k) => k.kind === e.kind)?.fields || []
  const out: { label: string; value: string }[] = []
  for (const f of fields) {
    const v = e.attributes ? e.attributes[f.key] : ''
    if (v === undefined || v === null || v === '') continue
    out.push({ label: f.label, value: typeof v === 'object' ? JSON.stringify(v) : String(v) })
    if (out.length >= 3) break
  }
  return out
}
function evidenceText(f: Finding): string {
  return (f.evidence || []).map((e) => e.note || e.type).filter((s) => !!s).join('；')
}
function tabBadge(key: string): number {
  if (key === 'validate' || key === 'review') return openFindings.value.length
  if (key === 'appear') return matchList.value.length
  if (key === 'variables') return variables.value.length
  if (key === 'foreshadow') return ws.foreshadowing.filter((f) => f.status === 'candidate' || f.status === 'open').length
  return 0
}

function setTab(key: string) {
  ws.rightTab = key
  if (key === 'review' || key === 'validate') void ws.refreshFindings(props.docId)
  if (key === 'validate' && ws.project?.kind === 'game') void ws.refreshPlot()
}
watch(
  () => props.docId,
  (id) => {
    if (id) void ws.refreshFindings(id)
  },
  { immediate: true },
)

function openEntity(e: Entity) {
  router.push('/projects/' + ws.projectId + '/entities?entity=' + e.id)
}
function settingDocFor(e: Entity) {
  const docs = flattenTree(ws.tree).filter((d) => ['character', 'world', 'outline', 'note'].includes(d.kind))
  return docs.find((d) => d.title.includes(e.name)) || null
}
function openSettingDoc(e: Entity) {
  const doc = settingDocFor(e)
  if (!doc) {
    ui.toast('还没有同名的设定文档，可先打开实体卡维护设定', 'info')
    return
  }
  void ws.openDoc(doc.id)
}

async function locateFinding(f: Finding) {
  if (!f.block_id) return
  if (f.document_id && f.document_id !== props.docId) {
    await ws.openDoc(f.document_id)
    await nextTick()
    window.setTimeout(() => window.dispatchEvent(new CustomEvent('bard:locate-block', { detail: f.block_id })), 220)
  } else {
    window.dispatchEvent(new CustomEvent('bard:locate-block', { detail: f.block_id }))
  }
}
async function locatePlotFinding(f: PlotFinding) {
  const target = ws.opens[f.document_id]
  if (f.document_id && f.document_id !== props.docId) {
    await ws.openDoc(f.document_id)
    await nextTick()
    window.setTimeout(() => window.dispatchEvent(new CustomEvent('bard:locate-block', { detail: f.block_id })), 220)
  } else if (target) {
    window.dispatchEvent(new CustomEvent('bard:locate-block', { detail: f.block_id }))
  } else {
    await ws.openDoc(f.document_id)
  }
}

async function setFinding(f: Finding, status: string) {
  try {
    const res = await api.patch<{ finding: Finding }>('/findings/' + f.id, { status })
    const list = ws.findings[props.docId] || []
    const idx = list.findIndex((x) => x.id === f.id)
    if (idx >= 0) list[idx] = res.finding
    void ws.refreshTree()
    if (ws.project?.kind === 'game') void ws.refreshPlot()
  } catch (e: any) {
    ui.toast(e?.message || '更新审稿状态失败', 'error')
  }
}

async function patchFs(f: Foreshadowing, patch: Record<string, any>) {
  await ws.patchForeshadowing(f.id, patch)
}

async function createVariable() {
  const name = varForm.name.trim()
  if (!name) {
    ui.toast('请输入变量名', 'info')
    return
  }
  savingVar.value = true
  try {
    let defVal: any = varForm.default
    if (varForm.type === 'int' || varForm.type === 'float') {
      const n = Number(varForm.default)
      defVal = Number.isFinite(n) ? n : 0
    } else if (varForm.type === 'bool') {
      defVal = varForm.default === 'true' || varForm.default === 'true' || varForm.default === '1'
    }
    await api.post('/projects/' + ws.projectId + '/entities', {
      kind: 'variable',
      name,
      attributes: { type: varForm.type, default: defVal, description: varForm.description.trim() },
    })
    await ws.refreshEntities()
    if (ws.project?.kind === 'game') void ws.refreshPlot()
    varForm.name = ''
    varForm.default = '0'
    varForm.description = ''
    showVarForm.value = false
    ui.toast('变量已创建', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '创建变量失败', 'error')
  } finally {
    savingVar.value = false
  }
}
</script>

<template>
  <aside class="rightpanel">
    <div class="rptabs">
      <button v-for="t in tabs" :key="t.key" class="rptab" type="button" :class="{ on: ws.rightTab === t.key }" @click="setTab(t.key)">
        {{ t.label }}
        <span v-if="tabBadge(t.key) > 0" class="badge">{{ tabBadge(t.key) }}</span>
      </button>
    </div>
    <div class="rp-body" :style="ws.rightTab === 'ai' ? 'overflow: hidden' : ''">
      <!-- 出场 -->
      <template v-if="ws.rightTab === 'appear'">
        <div class="rp-section">
          <span>本章出场 · {{ matchList.length }}</span>
          <button class="btn link" type="button" @click="ws.refreshEntities()">刷新</button>
        </div>
        <div v-if="matchList.length === 0" class="empty">本章还没有出现已登记实体。<br />在实体库登记角色、地点后会按名称与别名自动高亮并统计出场。</div>
        <div v-for="m in matchList" :key="m.entity.id" class="rp-card clickable" @click="openEntity(m.entity)">
          <div class="row between">
            <span class="name">{{ m.entity.name }}</span>
            <span class="cnt">{{ m.count }} 次 · {{ kindLabel(m.entity.kind) }}</span>
          </div>
          <div class="sum">{{ m.entity.summary || '暂无摘要' }}</div>
        </div>
        <template v-if="relatedForeshadow.length">
          <div class="rp-section">
            <span>相关伏笔 · {{ relatedForeshadow.length }}</span>
            <button class="btn link" type="button" @click="router.push('/projects/' + ws.projectId + '/foreshadowing')">看板</button>
          </div>
          <div v-for="f in relatedForeshadow" :key="f.id" class="rp-card">
            <div class="row between">
              <span class="name">{{ f.title }}</span>
              <span class="tag" :class="f.status === 'candidate' ? 'warn' : f.status === 'open' ? 'green' : f.status === 'resolved' ? 'blue' : ''">{{ fsLabel(f.status) }}</span>
            </div>
            <div class="muted" style="font-size: 11.5px">
              {{ f.status === 'resolved' || f.status === 'dropped' ? (f.payoff_title ? '回收于 ' + f.payoff_title : '作者处理') : '埋设于 ' + (f.setup_title || '—') + (f.expected_payoff ? ' · 预期 ' + f.expected_payoff : '') }}
            </div>
            <div v-if="f.payoff_detected" class="col" style="gap: 4px">
              <div class="quote" style="font-size: 12px">疑似回收：{{ f.payoff_quote || '（本章）' }}</div>
              <div class="row">
                <button class="btn sm primary" type="button" @click="patchFs(f, { status: 'resolved', payoff_detected: false })">确认回收</button>
                <button class="btn sm" type="button" @click="patchFs(f, { payoff_detected: false })">否认</button>
              </div>
            </div>
          </div>
        </template>
      </template>

      <!-- 设定 -->
      <template v-else-if="ws.rightTab === 'setting'">
        <div class="rp-section"><span>本章涉及的设定 · {{ mentionedEntities.length }}</span></div>
        <div v-if="mentionedEntities.length === 0" class="empty">本章高亮到的实体卡会列在这里，随时可查设定、打开关联的设定文档。</div>
        <div v-for="e in mentionedEntities" :key="e.id" class="rp-card">
          <div class="row between">
            <span class="name">{{ e.name }}</span>
            <span class="tag">{{ kindLabel(e.kind) }}</span>
          </div>
          <div class="sum">{{ e.summary || '暂无摘要' }}</div>
          <div v-for="kv in attrPreview(e)" :key="kv.label" class="muted" style="font-size: 11.5px"><b>{{ kv.label }}</b>：{{ kv.value }}</div>
          <div class="row">
            <button class="btn sm" type="button" @click="openEntity(e)">实体卡</button>
            <button v-if="settingDocFor(e)" class="btn sm primary" type="button" @click="openSettingDoc(e)">打开设定文档</button>
          </div>
        </div>
      </template>

      <!-- 伏笔 -->
      <template v-else-if="ws.rightTab === 'foreshadow'">
        <div class="rp-section">
          <span>本章埋设 / 回收 · {{ relatedForeshadow.length }}</span>
          <button class="btn link" type="button" @click="router.push('/projects/' + ws.projectId + '/foreshadowing')">伏笔看板</button>
        </div>
        <div v-if="relatedForeshadow.length === 0" class="empty">本章还没有关联的伏笔。保存后 AI 抽取会把新埋设加入候选，确认后进入未回收。</div>
        <div v-for="f in relatedForeshadow" :key="f.id" class="rp-card">
          <div class="row between">
            <span class="name">{{ f.title }}</span>
            <span class="tag" :class="f.status === 'candidate' ? 'warn' : f.status === 'open' ? 'green' : f.status === 'resolved' ? 'blue' : ''">{{ fsLabel(f.status) }}</span>
          </div>
          <div v-if="f.setup_quote" class="sum" style="font-family: var(--serif)">“{{ f.setup_quote }}”</div>
          <div class="muted" style="font-size: 11.5px">{{ f.setup_title || '未关联章节' }}{{ f.expected_payoff ? ' · 预期 ' + f.expected_payoff : '' }}</div>
          <div v-if="f.payoff_detected" class="col" style="gap: 4px">
            <div class="quote" style="font-size: 12px">AI 疑似回收：{{ f.payoff_quote || '（本章）' }}</div>
            <div class="row">
              <button class="btn sm primary" type="button" @click="patchFs(f, { status: 'resolved', payoff_detected: false })">确认回收</button>
              <button class="btn sm" type="button" @click="patchFs(f, { payoff_detected: false })">否认</button>
            </div>
          </div>
          <div v-else class="row">
            <template v-if="f.status === 'candidate'">
              <button class="btn sm primary" type="button" @click="patchFs(f, { status: 'open' })">确认</button>
              <button class="btn sm" type="button" @click="patchFs(f, { status: 'dropped' })">放弃</button>
            </template>
            <template v-else-if="f.status === 'open'">
              <button class="btn sm" type="button" @click="patchFs(f, { status: 'resolved', payoff_document_id: docId })">标记已回收</button>
              <button class="btn sm" type="button" @click="patchFs(f, { status: 'dropped' })">放弃</button>
            </template>
          </div>
        </div>
        <div class="rp-section"><span>未回收 · {{ openForeshadow.length }}</span></div>
        <div v-for="f in openForeshadow" :key="'all-' + f.id" class="rp-card">
          <div class="row between">
            <span class="name">{{ f.title }}</span>
            <span class="tag" :class="f.status === 'candidate' ? 'warn' : 'green'">{{ fsLabel(f.status) }}</span>
          </div>
          <div class="muted" style="font-size: 11.5px">{{ f.setup_title || '—' }}{{ f.expected_payoff ? ' · 预期 ' + f.expected_payoff : '' }}</div>
          <div v-if="f.description" class="sum">{{ f.description }}</div>
        </div>
      </template>

      <!-- 审稿 / 校验 -->
      <template v-else-if="ws.rightTab === 'review' || ws.rightTab === 'validate'">
        <template v-if="ws.rightTab === 'review'">
          <div class="rp-section">
            <span>审稿 · {{ docTitle }} · 基于 v{{ rev }}</span>
            <button class="btn sm" type="button" @click="ws.runReview(docId)"><Icon name="refresh" :size="12" />重跑</button>
          </div>
        </template>
        <template v-else>
          <div class="rp-section">
            <span>结构校验 · 实时</span>
            <button class="btn sm" type="button" @click="ws.runValidatePlot()"><Icon name="refresh" :size="12" />重跑</button>
          </div>
        </template>

        <div v-if="openFindings.length === 0" class="empty">
          {{ ws.rightTab === 'review' ? '本章暂无待处理的审稿意见。点“重跑”调用模型审阅，或保存后等待抽取完成。' : '本章没有待处理的结构问题。保存场景后会自动重跑静态校验。' }}
        </div>
        <div v-for="f in openFindings" :key="f.id" class="find-card" :class="f.severity">
          <div class="ft">
            <span class="tag" :class="f.severity === 'error' ? 'red' : f.severity === 'warn' ? 'warn' : 'blue'">{{ severityLabel(f.severity) }}</span>
            <span>{{ categoryLabel(f.category) }} · {{ f.title }}</span>
            <span v-if="f.source === 'rule'" class="tag">规则</span>
          </div>
          <div class="fm">{{ f.message }}</div>
          <div v-if="f.quote" class="quote">“{{ f.quote }}”</div>
          <div v-if="f.suggestion" class="sugg">建议：{{ f.suggestion }}</div>
          <div v-if="evidenceText(f)" class="evidence">证据：{{ evidenceText(f) }}</div>
          <div class="acts">
            <button class="btn sm" type="button" :disabled="!f.block_id" @click="locateFinding(f)">定位</button>
            <button class="btn sm" type="button" @click="setFinding(f, 'accepted')">接受</button>
            <button class="btn sm" type="button" @click="setFinding(f, 'dismissed')">忽略</button>
            <button class="btn sm" type="button" @click="setFinding(f, 'resolved')">已解决</button>
          </div>
        </div>

        <template v-if="ws.rightTab === 'validate' && plotOtherFindings.length">
          <div class="rp-section">
            <span>项目校验（其他文档）· {{ plotOtherFindings.length }}</span>
            <button class="btn link" type="button" @click="router.push('/projects/' + ws.projectId + '/plot')">剧情图</button>
          </div>
          <div v-for="pf in plotOtherFindings" :key="pf.id" class="find-card" :class="pf.severity">
            <div class="ft">
              <span class="tag" :class="pf.severity === 'error' ? 'red' : pf.severity === 'warn' ? 'warn' : 'blue'">{{ severityLabel(pf.severity) }}</span>
              <span>{{ pf.document_title }} · {{ pf.title }}</span>
            </div>
            <div class="fm">{{ pf.message }}</div>
            <div class="acts">
              <button class="btn sm" type="button" @click="locatePlotFinding(pf)">定位</button>
            </div>
          </div>
        </template>

        <template v-if="handledFindings.length">
          <div class="rp-section" style="cursor: pointer" @click="showHandled = !showHandled">
            <span>已处理 · {{ handledFindings.length }}</span>
            <Icon :name="showHandled ? 'chev-d' : 'chev-r'" :size="11" />
          </div>
          <template v-if="showHandled">
            <div v-for="f in handledFindings" :key="f.id" class="rp-card">
              <div class="row between">
                <span class="name" style="font-size: 12px">{{ f.title }}</span>
                <span class="tag">{{ findingStatusLabel(f.status) }}</span>
              </div>
              <div class="sum">{{ f.message }}</div>
              <div>
                <button class="btn sm" type="button" @click="setFinding(f, 'open')">重新打开</button>
              </div>
            </div>
          </template>
        </template>
      </template>

      <!-- 变量 -->
      <template v-else-if="ws.rightTab === 'variables'">
        <div class="rp-section">
          <span>变量 · {{ variables.length }}</span>
          <button class="btn sm" type="button" @click="showVarForm = !showVarForm"><Icon name="plus" :size="12" />新建变量</button>
        </div>
        <div v-if="showVarForm" class="rp-card">
          <input v-model="varForm.name" class="inp sm" placeholder="变量名，例如 柯尔信任" />
          <div class="row">
            <select v-model="varForm.type" class="inp sm" style="flex: 1">
              <option value="int">整数 int</option>
              <option value="float">小数 float</option>
              <option value="bool">布尔 bool</option>
              <option value="string">文本 string</option>
            </select>
            <input v-model="varForm.default" class="inp sm" style="flex: 1" placeholder="默认值" />
          </div>
          <input v-model="varForm.description" class="inp sm" placeholder="说明（可选）" />
          <div class="row">
            <button class="btn sm primary" type="button" :disabled="savingVar" @click="createVariable">创建</button>
            <button class="btn sm" type="button" @click="showVarForm = false">取消</button>
          </div>
        </div>
        <div v-if="variables.length === 0" class="empty">还没有变量实体。变量在出口块条件中用名字引用，在演出块里用 “set 变量 += 数值” 赋值。</div>
        <div v-for="v in variables" :key="v.id" class="rp-card clickable" @click="openEntity(v)">
          <div class="row between">
            <span class="name">{{ v.name }}</span>
            <span class="cnt">{{ String(v.attributes.type || 'int') }} · {{ String(v.attributes.default ?? 0) }}</span>
          </div>
          <div class="sum">{{ v.attributes.description || '暂无说明' }}</div>
        </div>
        <div class="muted" style="font-size: 11.5px; padding: 4px 2px">在演出块中按行写 <code class="mono">set 艾琳好感 += 1</code> 即可赋值；出口块条件写 <code class="mono">柯尔信任 &gt;= 2</code>。</div>
      </template>

      <!-- AI -->
      <template v-else-if="ws.rightTab === 'ai'">
        <AiAssistant :doc-id="docId" />
      </template>
    </div>
  </aside>
</template>
