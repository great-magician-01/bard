<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api/client'
import type { AssetPrompt, Entity } from '../api/types'
import Icon from '../components/Icon.vue'
import ProjectNav from '../components/ProjectNav.vue'
import { assetStatusLabel, formatDateTime } from '../lib/format'
import { useWorkspaceStore } from '../stores/workspace'
import { useUiStore } from '../stores/ui'

const route = useRoute()
const ws = useWorkspaceStore()
const ui = useUiStore()
const projectId = computed(() => String(route.params.id || ''))

const prompts = ref<AssetPrompt[]>([])
const loading = ref(false)
const selectedIds = ref<string[]>([])
const entitySearch = ref('')
const assetType = ref('portrait')
const filterType = ref('')
const filterStatus = ref('')
const generating = ref(false)
const jobInfo = ref('')
const anchorEditing = ref(false)
const anchorDraft = ref('')
let pollTimer = 0

const assetTypes = computed(() => ws.spec?.asset_types || [])
const kindLabelMap = computed(() => {
  const m: Record<string, string> = {}
  for (const k of ws.spec?.entity_kinds || []) m[k.kind] = k.label
  return m
})
const entities = computed<Entity[]>(() => {
  const q = entitySearch.value.trim().toLowerCase()
  return ws.entities.filter((e) => {
    if (e.status !== 'active' && e.status !== 'pending') return false
    if (!q) return true
    return e.name.toLowerCase().includes(q) || (e.aliases || []).some((a) => a.toLowerCase().includes(q))
  })
})
const filteredPrompts = computed(() =>
  prompts.value.filter((p) => {
    if (filterType.value && p.asset_type !== filterType.value) return false
    if (filterStatus.value && p.status !== filterStatus.value) return false
    return true
  }),
)
const anchor = computed(() => ws.project?.settings.art_style_anchor || '')
const typeLabel = computed(() => {
  const m: Record<string, string> = {}
  for (const t of assetTypes.value) m[t.type] = t.label
  return m
})

function isSelected(id: string): boolean {
  return selectedIds.value.includes(id)
}
function toggleEntity(id: string) {
  if (isSelected(id)) selectedIds.value = selectedIds.value.filter((x) => x !== id)
  else selectedIds.value = [...selectedIds.value, id]
}
function clearSelected() {
  selectedIds.value = []
}
function paramEntries(p: AssetPrompt): { k: string; v: string }[] {
  const out: { k: string; v: string }[] = []
  for (const [k, v] of Object.entries(p.params || {})) {
    if (v === null || v === undefined || v === '') continue
    out.push({ k, v: String(v) })
  }
  return out
}

async function loadPrompts() {
  loading.value = true
  try {
    const res = await api.get<{ items: AssetPrompt[] }>('/projects/' + projectId.value + '/asset-prompts')
    prompts.value = res.items || []
  } catch (e: any) {
    ui.toast(e?.message || '加载提示词失败', 'error')
  } finally {
    loading.value = false
  }
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    ui.toast(label + '已复制', 'success')
  } catch {
    ui.toast('复制失败，请手动选择文本复制', 'error')
  }
}

async function generate() {
  if (selectedIds.value.length === 0) {
    ui.toast('请先在左侧勾选至少一个实体', 'info')
    return
  }
  if (!assetType.value) return
  generating.value = true
  jobInfo.value = '正在提交生成任务…'
  try {
    const res = await api.post<{ job_id: string }>('/ai/art-prompts', {
      project_id: projectId.value,
      entity_ids: selectedIds.value,
      asset_type: assetType.value,
    })
    jobInfo.value = '任务排队中…'
    pollJob(res.job_id)
  } catch (e: any) {
    generating.value = false
    jobInfo.value = ''
    ui.toast(e?.message || '提交生成任务失败', 'error')
  }
}

function finishJob(message: string, type: 'success' | 'error' | 'info') {
  if (pollTimer) window.clearInterval(pollTimer)
  pollTimer = 0
  generating.value = false
  jobInfo.value = ''
  ui.toast(message, type, 4200)
  void loadPrompts()
}

function pollJob(id: string) {
  if (pollTimer) window.clearInterval(pollTimer)
  pollTimer = window.setInterval(async () => {
    try {
      const res = await api.get<{ job: any }>('/jobs/' + id)
      const job = res.job
      if (job.status === 'queued') jobInfo.value = '任务排队中…'
      else if (job.status === 'running') jobInfo.value = '正在生成提示词…'
      if (job.status === 'succeeded') {
        finishJob('美术提示词已生成，共 ' + String(job.result?.prompts ?? 0) + ' 条', 'success')
      } else if (job.status === 'failed' || job.status === 'canceled') {
        finishJob('生成失败：' + (job.error || job.status), 'error')
      }
    } catch (e: any) {
      finishJob(e?.message || '查询任务失败', 'error')
    }
  }, 1500)
}

function startEditAnchor() {
  anchorDraft.value = anchor.value
  anchorEditing.value = true
}
async function saveAnchor() {
  try {
    const res = await api.patch<{ project: any }>('/projects/' + projectId.value, { settings: { art_style_anchor: anchorDraft.value.trim() } })
    if (ws.project) ws.project.settings = res.project.settings
    anchorEditing.value = false
    ui.toast('画风锚点已保存', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '保存画风锚点失败', 'error')
  }
}

async function onUpload(p: AssetPrompt, e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files && input.files[0]
  if (!file) return
  try {
    const form = new FormData()
    form.append('file', file)
    const up = await api.upload<{ url: string }>('/projects/' + projectId.value + '/uploads', form)
    await api.patch('/asset-prompts/' + p.id, { status: 'generated', result_path: up.url })
    ui.toast('成品图已回传，提示词标记为已生成', 'success')
    await loadPrompts()
  } catch (err: any) {
    ui.toast(err?.message || '上传成品图失败', 'error')
  } finally {
    input.value = ''
  }
}
async function toggleArchive(p: AssetPrompt) {
  try {
    await api.patch('/asset-prompts/' + p.id, { status: p.status === 'archived' ? 'ready' : 'archived' })
    await loadPrompts()
  } catch (e: any) {
    ui.toast(e?.message || '更新状态失败', 'error')
  }
}
async function removePrompt(p: AssetPrompt) {
  try {
    await api.del('/asset-prompts/' + p.id)
    await loadPrompts()
    ui.toast('提示词已删除', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '删除失败', 'error')
  }
}

onMounted(async () => {
  await ws.initProject(projectId.value)
  if (ws.loadError) return
  anchorDraft.value = ws.project?.settings.art_style_anchor || ''
  if (assetTypes.value.length && !assetTypes.value.some((t) => t.type === assetType.value)) assetType.value = assetTypes.value[0].type
  await loadPrompts()
})
onBeforeUnmount(() => {
  if (pollTimer) window.clearInterval(pollTimer)
  ws.disconnect()
  ws.$reset()
})
</script>

<template>
  <div class="subpage">
    <ProjectNav :project-id="projectId" active="assets" />
    <main class="submain">
      <div class="subhead">
        <div class="row" style="gap: 10px; flex-wrap: wrap">
          <h1>美术提示词</h1>
          <span class="muted" style="font-size: 12px">画风锚点拼在每条提示词前面；只产出提示词，不在应用内生成图片</span>
        </div>
        <div class="row">
          <button class="btn primary" type="button" :disabled="generating || selectedIds.length === 0" @click="generate">
            <Icon name="spark" :size="13" />{{ generating ? (jobInfo || '生成中…') : '为选中的 ' + selectedIds.length + ' 个实体生成' }}
          </button>
        </div>
      </div>

      <div class="assets-layout" style="height: calc(100vh - 160px)">
        <aside class="panel">
          <div class="panel-head">
            <span>实体 · 已选 {{ selectedIds.length }}</span>
            <button class="btn link" type="button" @click="clearSelected">清空</button>
          </div>
          <div style="padding: 8px 10px 4px"><input v-model="entitySearch" class="inp sm" placeholder="搜索实体、别名" /></div>
          <div class="panel-body" style="gap: 2px">
            <div v-if="entities.length === 0" class="empty">还没有实体。在实体库登记角色、地点、道具后再生成提示词。</div>
            <label v-for="e in entities" :key="e.id" class="row" style="padding: 6px 7px; border-radius: 8px; cursor: pointer; gap: 8px" :style="isSelected(e.id) ? 'background: var(--accent-soft)' : ''">
              <input type="checkbox" :checked="isSelected(e.id)" @change="toggleEntity(e.id)" />
              <span class="grow ellipsis" style="font-size: 12.5px">{{ e.name }}</span>
              <span class="tag">{{ kindLabelMap[e.kind] || e.kind }}</span>
            </label>
          </div>
          <div class="panel-head" style="border-top: 1px solid var(--line2)">
            <span>生成资产类型</span>
          </div>
          <div style="padding: 8px 10px 12px" class="chips">
            <button v-for="t in assetTypes" :key="t.type" type="button" class="chip-select" :class="{ on: assetType === t.type }" @click="assetType = t.type">{{ t.label }}</button>
          </div>
        </aside>

        <div class="col" style="min-width: 0; min-height: 0; overflow: auto; gap: 12px; padding-right: 2px">
          <div class="card" style="padding: 12px 14px">
            <div class="row between">
              <div class="row" style="gap: 8px"><Icon name="image" :size="14" /><b style="font-size: 13px">画风锚点</b></div>
              <button v-if="!anchorEditing" class="btn sm" type="button" @click="startEditAnchor"><Icon name="edit" :size="12" />编辑</button>
            </div>
            <template v-if="!anchorEditing">
              <div v-if="anchor" style="margin-top: 6px; font-size: 13px; line-height: 1.65">{{ anchor }}</div>
              <div v-else class="muted" style="margin-top: 6px; font-size: 12.5px">尚未设置画风锚点。写一句整体画风描述，生成每条提示词时会拼在最前面。</div>
            </template>
            <template v-else>
              <textarea v-model="anchorDraft" class="inp" rows="2" style="margin-top: 8px" maxlength="1000" placeholder="例如：半写实厚涂，暖色侧光，低饱和，电影感构图，角色统一 7.5 头身"></textarea>
              <div class="row" style="margin-top: 8px">
                <button class="btn sm primary" type="button" @click="saveAnchor">保存</button>
                <button class="btn sm" type="button" @click="anchorEditing = false">取消</button>
              </div>
            </template>
          </div>

          <div class="row wrap between">
            <div class="chips">
              <button type="button" class="chip-select" :class="{ on: filterType === '' }" @click="filterType = ''">全部类型</button>
              <button v-for="t in assetTypes" :key="t.type" type="button" class="chip-select" :class="{ on: filterType === t.type }" @click="filterType = t.type">{{ t.label }}</button>
            </div>
            <select v-model="filterStatus" class="inp sm" style="width: 130px">
              <option value="">全部状态</option>
              <option value="draft">草稿</option>
              <option value="ready">就绪</option>
              <option value="generated">已生成</option>
              <option value="archived">归档</option>
            </select>
          </div>

          <div v-if="loading" class="empty">正在加载提示词…</div>
          <div v-else-if="filteredPrompts.length === 0" class="card" style="text-align: center; padding: 34px 20px">
            <div style="font-family: var(--serif); font-size: 16px; margin-bottom: 6px">还没有提示词</div>
            <div class="muted" style="margin-bottom: 12px">在左侧勾选实体，选择资产类型，点击右上角“为选中的实体生成”。需要管理员先在后台配置模型档案。</div>
          </div>
          <div v-else class="prompt-grid">
            <article v-for="p in filteredPrompts" :key="p.id" class="prompt-card">
              <div class="pt">
                <span class="ellipsis">{{ p.title }}</span>
                <span class="row" style="gap: 4px; flex: none">
                  <span class="tag">{{ typeLabel[p.asset_type] || p.asset_type }}</span>
                  <span class="tag" :class="p.status === 'ready' ? 'green' : p.status === 'generated' ? 'blue' : p.status === 'draft' ? 'warn' : ''">{{ assetStatusLabel(p.status) }}</span>
                </span>
              </div>
              <img v-if="p.result_path" class="prompt-thumb" :src="p.result_path" :alt="p.title" />
              <div class="zh">{{ p.prompt_zh }}</div>
              <div class="en">{{ p.prompt_en }}</div>
              <div v-if="p.negative_prompt" class="neg">负面词：{{ p.negative_prompt }}</div>
              <div class="chips">
                <span v-for="kv in paramEntries(p)" :key="kv.k" class="tag">{{ kv.v }}</span>
                <span class="tag" v-if="p.entity_name">{{ p.entity_name }}</span>
              </div>
              <div class="row wrap" style="gap: 5px; margin-top: 2px">
                <button class="btn sm" type="button" @click="copyText(p.prompt_zh, '中文提示词')"><Icon name="copy" :size="12" />复制</button>
                <button class="btn sm" type="button" @click="copyText(p.prompt_en, '英文提示词')"><Icon name="copy" :size="12" />EN</button>
                <label class="btn sm" style="position: relative; overflow: hidden">
                  上传成品图
                  <input type="file" accept="image/*" style="position: absolute; inset: 0; opacity: 0; cursor: pointer" @change="onUpload(p, $event)" />
                </label>
                <button class="btn sm" type="button" @click="toggleArchive(p)">{{ p.status === 'archived' ? '恢复' : '归档' }}</button>
                <button class="btn sm danger" type="button" @click="removePrompt(p)"><Icon name="trash" :size="12" /></button>
              </div>
              <div class="muted mono" style="font-size: 10.5px">更新 {{ formatDateTime(p.updated_at) }}</div>
            </article>
          </div>
        </div>
      </div>
    </main>
  </div>
</template>
