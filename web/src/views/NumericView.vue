<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api/client'
import type { Finding } from '../api/types'
import Icon from '../components/Icon.vue'
import ProjectNav from '../components/ProjectNav.vue'
import NumericEditor from '../editor/NumericEditor.vue'
import { categoryLabel, formatNumber, severityLabel } from '../lib/format'
import { flattenTree, useWorkspaceStore } from '../stores/workspace'
import { useUiStore } from '../stores/ui'

const route = useRoute()
const ws = useWorkspaceStore()
const ui = useUiStore()
const projectId = computed(() => String(route.params.id || ''))

const selectedId = ref('')
const showVarForm = ref(false)
const varForm = reactive({ name: '', type: 'int', default: '0', description: '' })
const savingVar = ref(false)
let uninstallDraftGuards: (() => void) | null = null

const numericDocs = computed(() => flattenTree(ws.tree).filter((d) => d.kind === 'numeric'))
const activeEntry = computed(() => (selectedId.value ? ws.opens[selectedId.value] || null : null))
const findings = computed<Finding[]>(() => (selectedId.value ? ws.findings[selectedId.value] || [] : []))
const openFindings = computed(() => findings.value.filter((f) => f.status === 'open'))
const variables = computed(() => ws.entities.filter((e) => e.kind === 'variable' && (e.status === 'active' || e.status === 'pending')))

async function selectDoc(id: string) {
  if (!id) return
  selectedId.value = id
  await ws.openDoc(id)
  await ws.refreshFindings(id)
}
async function createNumeric() {
  const doc = await ws.createDoc('numeric', null, '新建数值设定')
  if (doc) await selectDoc(doc.id)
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
      defVal = varForm.default === 'true' || varForm.default === '1'
    }
    await api.post('/projects/' + projectId.value + '/entities', {
      kind: 'variable',
      name,
      attributes: { type: varForm.type, default: defVal, description: varForm.description.trim() },
    })
    await ws.refreshEntities()
    void ws.refreshPlot()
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

watch(
  () => ws.tree,
  () => {
    if (!selectedId.value && numericDocs.value.length) void selectDoc(numericDocs.value[0].id)
  },
)

onMounted(async () => {
  uninstallDraftGuards = ws.installDraftGuards()
  await ws.initProject(projectId.value)
  if (ws.loadError) return
  const qdoc = typeof route.query.doc === 'string' ? route.query.doc : ''
  if (qdoc && numericDocs.value.some((d) => d.id === qdoc)) {
    await selectDoc(qdoc)
  } else if (numericDocs.value.length) {
    await selectDoc(numericDocs.value[0].id)
  }
})
onBeforeUnmount(() => {
  if (uninstallDraftGuards) {
    uninstallDraftGuards()
    uninstallDraftGuards = null
  }
  ws.disconnect()
  ws.$reset()
})
</script>

<template>
  <div class="subpage">
    <ProjectNav :project-id="projectId" active="numeric" />
    <main class="submain">
      <div class="subhead">
        <div class="row" style="gap: 10px; flex-wrap: wrap">
          <h1>数值设定 · 表格与公式</h1>
          <span class="muted" style="font-size: 12px">表格是带类型的，公式引用同表列；保存后由后端解析校验，不靠模型猜</span>
        </div>
        <div class="row">
          <RouterLink class="btn sm" :to="'/projects/' + projectId + '/entities'">变量实体管理</RouterLink>
          <button class="btn sm primary" type="button" @click="createNumeric"><Icon name="plus" :size="12" />新建数值设定</button>
        </div>
      </div>

      <div class="two-col" style="height: calc(100vh - 164px)">
        <aside class="panel" style="width: 210px; flex: 0 0 210px">
          <div class="panel-head"><span>数值文档</span><span class="mono muted">{{ numericDocs.length }}</span></div>
          <div class="panel-body" style="gap: 3px">
            <div v-if="numericDocs.length === 0" class="empty">还没有数值设定文档</div>
            <div v-for="d in numericDocs" :key="d.id" class="ent-list-row" :class="{ on: selectedId === d.id }" @click="selectDoc(d.id)">
              <div class="en"><span class="ellipsis">{{ d.title }}</span></div>
              <div class="ea"><span>{{ formatNumber(d.word_count) }} 字</span><span>v{{ d.current_rev }}</span></div>
            </div>
          </div>
        </aside>

        <section class="panel" style="flex: 1; min-width: 0">
          <template v-if="selectedId && activeEntry">
            <div v-if="activeEntry.draftPending" class="empty" style="padding: 60px">正在恢复本地草稿…</div>
            <NumericEditor v-else :key="'numv-' + selectedId + '-' + ws.reloadSeq" :doc-id="selectedId" />
          </template>
          <div v-else class="empty" style="padding: 60px">选择左侧的数值设定，或新建一份数值设定开始编辑表格。</div>
        </section>

        <aside class="panel" style="width: 300px; flex: 0 0 300px">
          <div class="panel-head"><span>数值校验 · {{ openFindings.length }}</span></div>
          <div class="panel-body" style="max-height: 52%; flex: none">
            <div v-if="openFindings.length === 0" class="empty">没有发现公式、类型或离群值问题。修改单元格后保存会自动重算。</div>
            <div v-for="f in openFindings" :key="f.id" class="find-card" :class="f.severity">
              <div class="ft">
                <span class="tag" :class="f.severity === 'error' ? 'red' : f.severity === 'warn' ? 'warn' : 'blue'">{{ severityLabel(f.severity) }}</span>
                <span>{{ categoryLabel(f.category) }} · {{ f.title }}</span>
              </div>
              <div class="fm">{{ f.message }}</div>
              <div v-if="f.quote" class="quote">“{{ f.quote }}”</div>
            </div>
            <div class="muted" style="font-size: 11.5px">配色：严重（未知列、类型不匹配、循环引用）、警告、提示（离群值）。</div>
          </div>
          <div class="panel-head" style="border-top: 1px solid var(--line2)">
            <span>变量 · {{ variables.length }}</span>
            <button class="btn sm" type="button" @click="showVarForm = !showVarForm"><Icon name="plus" :size="12" />新建变量</button>
          </div>
          <div class="panel-body">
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
            <div v-if="variables.length === 0" class="empty">还没有变量实体。变量登记以实体为准，数值表里可以描述但不会创建变量。</div>
            <div v-for="v in variables" :key="v.id" class="rp-card">
              <div class="row between">
                <span class="name">{{ v.name }}</span>
                <span class="cnt">{{ String(v.attributes.type || 'int') }} · {{ String(v.attributes.default ?? 0) }}</span>
              </div>
              <div class="sum">{{ v.attributes.description || '暂无说明' }}</div>
            </div>
          </div>
        </aside>
      </div>
    </main>
  </div>
</template>
