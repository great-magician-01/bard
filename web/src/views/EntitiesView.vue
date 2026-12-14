<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api/client'
import type { Entity, EntityDetail } from '../api/types'
import Icon from '../components/Icon.vue'
import Modal from '../components/Modal.vue'
import ProjectNav from '../components/ProjectNav.vue'
import { flattenTree, useWorkspaceStore } from '../stores/workspace'
import { useUiStore } from '../stores/ui'
import { formatDateTime } from '../lib/format'

const route = useRoute()
const router = useRouter()
const ws = useWorkspaceStore()
const ui = useUiStore()
const projectId = computed(() => String(route.params.id || ''))

const selectedId = ref('')
const detail = ref<EntityDetail | null>(null)
const detailLoading = ref(false)
const kindFilter = ref('')
const search = ref('')

const editOpen = ref(false)
const editMode = ref<'create' | 'edit'>('create')
const form = reactive({ kind: 'character', name: '', aliases: '', summary: '', attrs: {} as Record<string, string> })
const saving = ref(false)
const formError = ref('')

const mergeOpen = ref(false)
const mergeTargetId = ref('')
const archiveTarget = ref<Entity | null>(null)

const kinds = computed(() => ws.spec?.entity_kinds || [])
const kindCounts = computed(() => {
  const map: Record<string, number> = {}
  for (const e of ws.entities) map[e.kind] = (map[e.kind] || 0) + 1
  map['__all__'] = ws.entities.length
  return map
})
const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  return ws.entities.filter((e) => {
    if (kindFilter.value && e.kind !== kindFilter.value) return false
    if (!q) return true
    return e.name.toLowerCase().includes(q) || (e.aliases || []).some((a) => a.toLowerCase().includes(q)) || e.summary.toLowerCase().includes(q)
  })
})
const formFields = computed(() => kinds.value.find((k) => k.kind === form.kind)?.fields || [])
const mergeCandidates = computed(() => ws.entities.filter((e) => e.id !== selectedId.value))

function kindLabel(kind: string): string {
  return kinds.value.find((k) => k.kind === kind)?.label || kind
}
function attrEntries(e: Entity): { label: string; value: string }[] {
  const fields = kinds.value.find((k) => k.kind === e.kind)?.fields || []
  const out: { label: string; value: string }[] = []
  const seen = new Set<string>()
  for (const f of fields) {
    const v = e.attributes ? e.attributes[f.key] : ''
    if (v === undefined || v === null || v === '') continue
    seen.add(f.key)
    out.push({ label: f.label, value: typeof v === 'object' ? JSON.stringify(v) : String(v) })
  }
  for (const [k, v] of Object.entries(e.attributes || {})) {
    if (seen.has(k) || v === undefined || v === null || v === '') continue
    out.push({ label: k, value: typeof v === 'object' ? JSON.stringify(v) : String(v) })
  }
  return out
}

async function loadList() {
  await ws.refreshEntities()
}

async function selectEntity(id: string) {
  if (!id) {
    selectedId.value = ''
    detail.value = null
    return
  }
  selectedId.value = id
  detailLoading.value = true
  try {
    const res = await api.get<{ entity: EntityDetail }>('/entities/' + id)
    if (selectedId.value === id) detail.value = res.entity
  } catch (e: any) {
    ui.toast(e?.message || '加载实体失败', 'error')
    detail.value = null
  } finally {
    detailLoading.value = false
  }
}

function openCreate() {
  editMode.value = 'create'
  form.kind = kindFilter.value || kinds.value[0]?.kind || 'character'
  form.name = ''
  form.aliases = ''
  form.summary = ''
  form.attrs = {}
  for (const f of formFields.value) form.attrs[f.key] = ''
  formError.value = ''
  editOpen.value = true
}
function openEdit() {
  const e = detail.value
  if (!e) return
  editMode.value = 'edit'
  form.kind = e.kind
  form.name = e.name
  form.aliases = (e.aliases || []).join('，')
  form.summary = e.summary
  form.attrs = {}
  for (const [k, v] of Object.entries(e.attributes || {})) {
    form.attrs[k] = v === null || v === undefined ? '' : typeof v === 'object' ? JSON.stringify(v) : String(v)
  }
  formError.value = ''
  editOpen.value = true
}
function parseAliases(raw: string): string[] {
  return raw.split(/[，,、\n]/).map((s) => s.trim()).filter((s) => s !== '')
}
async function submitForm() {
  const name = form.name.trim()
  if (!name) {
    formError.value = '请填写实体名称'
    return
  }
  const attributes: Record<string, any> = {}
  for (const f of formFields.value) {
    const v = (form.attrs[f.key] || '').trim()
    if (v !== '') attributes[f.key] = v
  }
  // keep extra attributes that are not in the field list
  if (editMode.value === 'edit' && detail.value) {
    const known = new Set(formFields.value.map((f) => f.key))
    for (const [k, v] of Object.entries(detail.value.attributes || {})) {
      if (!known.has(k)) attributes[k] = v
    }
  }
  saving.value = true
  formError.value = ''
  try {
    if (editMode.value === 'create') {
      const res = await api.post<{ entity: Entity }>('/projects/' + projectId.value + '/entities', {
        kind: form.kind,
        name,
        aliases: parseAliases(form.aliases),
        summary: form.summary.trim(),
        attributes,
      })
      editOpen.value = false
      await loadList()
      await selectEntity(res.entity.id)
      ui.toast('实体已创建', 'success')
    } else if (detail.value) {
      await api.patch('/entities/' + detail.value.id, {
        name,
        aliases: parseAliases(form.aliases),
        summary: form.summary.trim(),
        attributes,
      })
      editOpen.value = false
      await loadList()
      await selectEntity(detail.value.id)
      ui.toast('实体卡已保存', 'success')
    }
  } catch (e: any) {
    formError.value = e?.message || '保存失败'
  } finally {
    saving.value = false
  }
}

async function verifyEntity() {
  if (!detail.value) return
  try {
    await api.post('/entities/' + detail.value.id + '/verify')
    await loadList()
    await selectEntity(detail.value.id)
    ui.toast('已确认实体', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '确认失败', 'error')
  }
}
function openMerge() {
  mergeTargetId.value = mergeCandidates.value[0]?.id || ''
  mergeOpen.value = true
}
async function submitMerge() {
  if (!detail.value || !mergeTargetId.value) return
  try {
    const res = await api.post<{ entity: Entity }>('/entities/' + detail.value.id + '/merge', { target_id: mergeTargetId.value })
    mergeOpen.value = false
    await loadList()
    await selectEntity(res.entity.id)
    ui.toast('已合并到目标实体', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '合并失败', 'error')
  }
}
async function confirmArchive() {
  const target = archiveTarget.value
  archiveTarget.value = null
  if (!target) return
  try {
    await api.del('/entities/' + target.id)
    await loadList()
    if (selectedId.value === target.id) {
      selectedId.value = ''
      detail.value = null
    }
    ui.toast('实体已归档，不再参与高亮与列表', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '归档失败', 'error')
  }
}
function settingDocFor(e: Entity) {
  const docs = flattenTree(ws.tree).filter((d) => ['character', 'world', 'outline', 'note'].includes(d.kind))
  return docs.find((d) => d.title.includes(e.name)) || null
}
function openSettingDoc(e: Entity) {
  const doc = settingDocFor(e)
  if (!doc) {
    ui.toast('还没有同名的设定文档；可在工作台新建“人物设定/世界观”，标题包含实体名即可关联', 'info')
    return
  }
  router.push({ path: '/projects/' + projectId.value, query: { doc: doc.id } })
}
function sourceLabel(e: Entity): string {
  if (e.verified) return '已确认'
  return 'AI 待确认'
}

watch(
  () => route.query.entity,
  (id) => {
    if (typeof id === 'string' && id && id !== selectedId.value) void selectEntity(id)
  },
)

onMounted(async () => {
  await ws.initProject(projectId.value)
  if (ws.loadError) return
  const qid = typeof route.query.entity === 'string' ? route.query.entity : ''
  if (qid && ws.entities.some((e) => e.id === qid)) await selectEntity(qid)
  else if (filtered.value.length > 0) await selectEntity(filtered.value[0].id)
})
onBeforeUnmount(() => {
  ws.disconnect()
  ws.$reset()
})
</script>

<template>
  <div class="subpage">
    <ProjectNav :project-id="projectId" active="entities" />
    <main class="submain">
      <div class="subhead">
        <div class="row" style="gap: 10px">
          <h1>实体库</h1>
          <span class="muted" style="font-size: 12px">实体卡是结构化设定的唯一权威：人写的、已确认的不被 AI 覆盖</span>
        </div>
        <button class="btn primary" type="button" @click="openCreate"><Icon name="plus" :size="14" />新建实体</button>
      </div>

      <div class="ent-layout">
        <aside class="panel">
          <div class="panel-head"><span>类型</span><span class="mono muted">{{ ws.entities.length }} 个</span></div>
          <div class="panel-body kind-filter">
            <button type="button" :class="{ on: kindFilter === '' }" @click="kindFilter = ''"><span>全部</span><span class="n">{{ kindCounts['__all__'] || 0 }}</span></button>
            <button v-for="k in kinds" :key="k.kind" type="button" :class="{ on: kindFilter === k.kind }" @click="kindFilter = k.kind">
              <span>{{ k.label }}</span><span class="n">{{ kindCounts[k.kind] || 0 }}</span>
            </button>
          </div>
        </aside>

        <section class="panel">
          <div class="panel-head" style="padding: 8px 10px">
            <input v-model="search" class="inp sm" placeholder="搜索名称、别名、摘要" />
          </div>
          <div class="panel-body" style="gap: 3px">
            <div v-if="filtered.length === 0" class="empty">{{ ws.entities.length === 0 ? '还没有实体。新建角色、地点、势力、物品等设定卡。' : '没有匹配的实体。' }}</div>
            <div v-for="e in filtered" :key="e.id" class="ent-list-row" :class="{ on: selectedId === e.id }" @click="selectEntity(e.id)">
              <div class="en">
                <span class="ellipsis">{{ e.name }}</span>
                <span v-if="!e.verified" class="tag warn">待确认</span>
              </div>
              <div class="ea">
                <span class="ellipsis">{{ e.aliases && e.aliases.length ? e.aliases.join('、') : kindLabel(e.kind) }}</span>
                <span>{{ e.mention_docs }} 章</span>
              </div>
            </div>
          </div>
        </section>

        <section class="panel">
          <div v-if="detailLoading && !detail" class="empty" style="padding: 60px">正在加载实体卡…</div>
          <div v-else-if="!detail" class="empty" style="padding: 60px">
            <div style="font-family: var(--serif); font-size: 16px; color: var(--ink); margin-bottom: 6px">选择或新建一个实体</div>
            中间是设定卡，右侧是事实时间线、关系与出场章节。
          </div>
          <template v-else>
            <div class="panel-head" style="padding: 12px 14px">
              <div class="grow">
                <div class="ent-hero">
                  <div>
                    <div class="row" style="gap: 8px">
                      <h2>{{ detail.name }}</h2>
                      <span class="tag">{{ kindLabel(detail.kind) }}</span>
                      <span class="tag" :class="detail.verified ? 'green' : 'warn'">{{ sourceLabel(detail) }}</span>
                      <span v-if="detail.mentions.length" class="tag blue">{{ detail.mentions.length }} 章出场</span>
                    </div>
                    <div v-if="detail.aliases && detail.aliases.length" class="muted" style="font-size: 12px; margin-top: 4px">别名：{{ detail.aliases.join('、') }}</div>
                  </div>
                </div>
              </div>
              <div class="row" style="gap: 5px; flex-wrap: wrap; justify-content: flex-end">
                <button v-if="!detail.verified" class="btn sm primary" type="button" @click="verifyEntity"><Icon name="check" :size="12" />确认</button>
                <button class="btn sm" type="button" @click="openEdit"><Icon name="edit" :size="12" />编辑</button>
                <button class="btn sm" type="button" @click="openMerge">合并</button>
                <button v-if="settingDocFor(detail)" class="btn sm" type="button" @click="openSettingDoc(detail)">打开设定文档</button>
                <button class="btn sm" type="button" @click="archiveTarget = detail">归档</button>
              </div>
            </div>
            <div class="panel-body" style="padding: 14px; gap: 14px">
              <div class="col" style="gap: 6px">
                <div class="rp-section" style="padding: 0">设定卡</div>
                <div style="font-size: 13px; line-height: 1.7">{{ detail.summary || '暂无摘要。点击“编辑”补充身份、外貌、性格、动机等设定。' }}</div>
                <div v-if="attrEntries(detail).length" class="kv-grid">
                  <div v-for="kv in attrEntries(detail)" :key="kv.label" class="kv-item">
                    <span class="k">{{ kv.label }}</span><span class="v">{{ kv.value }}</span>
                  </div>
                </div>
              </div>

              <div class="col" style="gap: 8px">
                <div class="rp-section" style="padding: 0"><span>事实时间线 · {{ detail.facts.length }}</span><span class="muted" style="font-weight: 400">AI 抽取的观测，按阅读顺序</span></div>
                <div v-if="detail.facts.length === 0" class="empty" style="text-align: left; padding: 6px 0">还没有事实记录。保存章节并完成 AI 抽取后会出现在这里。</div>
                <div v-else class="timeline">
                  <div v-for="f in detail.facts" :key="f.id" class="tl-item">
                    <div class="row" style="gap: 6px; flex-wrap: wrap">
                      <span class="meta">{{ f.document_title }}</span>
                      <span class="tag" :class="f.verified ? 'green' : 'warn'">{{ f.verified ? '已确认' : 'AI 抽取 · 待确认' }}</span>
                      <span class="tag">{{ f.fact_type }}</span>
                    </div>
                    <div class="content">{{ f.content }}</div>
                    <div v-if="f.quote" class="quote">“{{ f.quote }}”</div>
                  </div>
                </div>
              </div>

              <div v-if="detail.relations.length" class="col" style="gap: 8px">
                <div class="rp-section" style="padding: 0"><span>关系 · {{ detail.relations.length }}</span></div>
                <div v-for="rel in detail.relations" :key="rel.id" class="rp-card">
                  <div class="row between">
                    <span style="font-size: 12.5px"><b>{{ rel.from_name }}</b> → <b>{{ rel.to_name }}</b></span>
                    <span class="tag" :class="rel.verified ? 'green' : 'warn'">{{ rel.kind }} · {{ rel.verified ? '已确认' : 'AI 检出' }}</span>
                  </div>
                  <div v-if="rel.description" class="sum">{{ rel.description }}</div>
                </div>
              </div>

              <div class="col" style="gap: 8px">
                <div class="rp-section" style="padding: 0"><span>出场 · {{ detail.mentions.length }} 篇文档</span></div>
                <div v-if="detail.mentions.length === 0" class="empty" style="text-align: left; padding: 4px 0">还没有在章节或场景中出场。</div>
                <div v-else class="row wrap" style="gap: 6px">
                  <button v-for="m in detail.mentions" :key="m.document_id" class="btn sm" type="button" @click="router.push({ path: '/projects/' + projectId, query: { doc: m.document_id } })">
                    {{ m.title }} <span class="mono muted">{{ m.count }} 次</span>
                  </button>
                </div>
              </div>

              <div class="muted mono" style="font-size: 10.5px">创建 {{ formatDateTime(detail.created_at) }} · 更新 {{ formatDateTime(detail.updated_at) }}</div>
            </div>
          </template>
        </section>
      </div>
    </main>

    <Modal v-if="editOpen" :title="editMode === 'create' ? '新建实体' : '编辑实体卡'" size="wide" @close="editOpen = false">
      <div class="profile-form">
        <div class="field">
          <label>类型</label>
          <select v-model="form.kind" class="inp" :disabled="editMode === 'edit'" @change="form.attrs = {}">
            <option v-for="k in kinds" :key="k.kind" :value="k.kind">{{ k.label }}</option>
          </select>
        </div>
        <div class="field">
          <label for="ent-name">名称</label>
          <input id="ent-name" v-model="form.name" class="inp" maxlength="80" placeholder="例如 林晚" />
        </div>
        <div class="field" style="grid-column: span 2">
          <label for="ent-aliases">别名（用逗号或顿号分隔）</label>
          <input id="ent-aliases" v-model="form.aliases" class="inp" placeholder="例如 晚晚，林记者" />
        </div>
        <div class="field" style="grid-column: span 2">
          <label for="ent-summary">摘要</label>
          <textarea id="ent-summary" v-model="form.summary" class="inp" rows="3" placeholder="一两句话概括这个实体"></textarea>
        </div>
        <div v-for="f in formFields" :key="f.key" class="field">
          <label :for="'attr-' + f.key">{{ f.label }}</label>
          <input :id="'attr-' + f.key" v-model="form.attrs[f.key]" class="inp" />
        </div>
      </div>
      <div v-if="formError" class="auth-error">{{ formError }}</div>
      <template #footer>
        <button class="btn" type="button" @click="editOpen = false">取消</button>
        <button class="btn primary" type="button" :disabled="saving" @click="submitForm">{{ saving ? '保存中…' : '保存' }}</button>
      </template>
    </Modal>

    <Modal v-if="mergeOpen" title="合并实体" @close="mergeOpen = false">
      <div>把「{{ detail?.name }}」合并到另一个实体：提及、事实会转移，原名和别名会加入目标实体的别名，之后无法自动还原。</div>
      <div class="field">
        <label>目标实体</label>
        <select v-model="mergeTargetId" class="inp">
          <option v-for="e in mergeCandidates" :key="e.id" :value="e.id">{{ e.name }}（{{ kindLabel(e.kind) }}）</option>
        </select>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="mergeOpen = false">取消</button>
        <button class="btn primary" type="button" :disabled="!mergeTargetId" @click="submitMerge">确认合并</button>
      </template>
    </Modal>

    <Modal v-if="archiveTarget" title="归档实体" @close="archiveTarget = null">
      <div>确定归档「{{ archiveTarget.name }}」吗？归档后不再参与正文高亮、自动补全和实体列表，但历史记录仍保留。</div>
      <template #footer>
        <button class="btn" type="button" @click="archiveTarget = null">取消</button>
        <button class="btn danger" type="button" @click="confirmArchive">归档</button>
      </template>
    </Modal>
  </div>
</template>
