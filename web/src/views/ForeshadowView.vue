<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api/client'
import type { Foreshadowing, TreeNode } from '../api/types'
import Icon from '../components/Icon.vue'
import Modal from '../components/Modal.vue'
import ProjectNav from '../components/ProjectNav.vue'
import { foreshadowStatusLabel, formatDateTime } from '../lib/format'
import { flattenTree, useWorkspaceStore } from '../stores/workspace'
import { useUiStore } from '../stores/ui'

const route = useRoute()
const router = useRouter()
const ws = useWorkspaceStore()
const ui = useUiStore()
const projectId = computed(() => String(route.params.id || ''))

const newOpen = ref(false)
const creating = ref(false)
const form = reactive({ title: '', description: '', setup_document_id: '', setup_quote: '', expected_payoff: '' })
const resolveTarget = ref<Foreshadowing | null>(null)
const resolveDocId = ref('')
const deleteTarget = ref<Foreshadowing | null>(null)

const manuscriptDocs = computed<TreeNode[]>(() =>
  flattenTree(ws.tree).filter((d) => d.kind === 'chapter' || d.kind === 'scene'),
)
const columns = computed(() => {
  const statuses: Foreshadowing['status'][] = ['candidate', 'open', 'resolved', 'dropped']
  return statuses.map((st) => ({
    key: st,
    title: foreshadowStatusLabel(st),
    items: ws.foreshadowing.filter((f) => f.status === st),
  }))
})
const counts = computed(() => ws.countsByStatus)

function openNew() {
  form.title = ''
  form.description = ''
  form.setup_document_id = ''
  form.setup_quote = ''
  form.expected_payoff = ''
  newOpen.value = true
}
async function submitNew() {
  const title = form.title.trim()
  if (!title) {
    ui.toast('请填写伏笔标题', 'info')
    return
  }
  creating.value = true
  try {
    await api.post('/projects/' + projectId.value + '/foreshadowing', {
      title,
      description: form.description.trim(),
      setup_document_id: form.setup_document_id || null,
      setup_quote: form.setup_quote.trim(),
      expected_payoff: form.expected_payoff.trim(),
    })
    newOpen.value = false
    await ws.refreshForeshadowing()
    ui.toast('伏笔已创建', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '创建伏笔失败', 'error')
  } finally {
    creating.value = false
  }
}
async function patch(f: Foreshadowing, body: Record<string, any>) {
  await ws.patchForeshadowing(f.id, body)
}
function openResolve(f: Foreshadowing) {
  resolveTarget.value = f
  resolveDocId.value = ''
}
async function submitResolve() {
  const f = resolveTarget.value
  if (!f) return
  const body: Record<string, any> = { status: 'resolved', payoff_detected: false }
  if (resolveDocId.value) body.payoff_document_id = resolveDocId.value
  await ws.patchForeshadowing(f.id, body)
  resolveTarget.value = null
}
async function confirmDelete() {
  const f = deleteTarget.value
  deleteTarget.value = null
  if (!f) return
  try {
    await api.del('/foreshadowing/' + f.id)
    await ws.refreshForeshadowing()
    ui.toast('伏笔已删除', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '删除失败', 'error')
  }
}
function openDoc(id: string | null | undefined) {
  if (!id) return
  router.push({ path: '/projects/' + projectId.value, query: { doc: id } })
}

onMounted(async () => {
  await ws.initProject(projectId.value)
})
onBeforeUnmount(() => {
  ws.disconnect()
  ws.$reset()
})
</script>

<template>
  <div class="subpage">
    <ProjectNav :project-id="projectId" active="foreshadow" />
    <main class="submain">
      <div class="subhead">
        <div class="row" style="gap: 10px; flex-wrap: wrap">
          <h1>伏笔看板</h1>
          <span class="tag warn">候选 {{ counts.candidate || 0 }}</span>
          <span class="tag green">未回收 {{ counts.open || 0 }}</span>
          <span class="tag blue">已回收 {{ counts.resolved || 0 }}</span>
          <span class="tag">已放弃 {{ counts.dropped || 0 }}</span>
        </div>
        <div class="row">
          <span class="muted" style="font-size: 12px">AI 检出的伏笔只是候选，确认后才进入“未回收”；回收由你确认，不自动改状态</span>
          <button class="btn primary" type="button" @click="openNew"><Icon name="plus" :size="14" />新建伏笔</button>
        </div>
      </div>

      <div class="fs-board">
        <section v-for="col in columns" :key="col.key" class="fs-col">
          <div class="fs-col-head">
            <span>{{ col.title }}</span>
            <span class="mono muted">{{ col.items.length }}</span>
          </div>
          <div v-if="col.items.length === 0" class="empty" style="padding: 18px 4px">
            {{ col.key === 'candidate' ? 'AI 抽取会在这里放入新埋设候选' : col.key === 'open' ? '确认后的未回收伏笔会列在这里' : '暂无' }}
          </div>
          <article v-for="f in col.items" :key="f.id" class="fs-card">
            <div class="row between" style="align-items: flex-start">
              <b style="font-size: 13px; line-height: 1.45">{{ f.title }}</b>
              <button class="btn ghost icon" type="button" title="删除伏笔" @click="deleteTarget = f"><Icon name="trash" :size="12" /></button>
            </div>
            <div v-if="f.setup_quote" class="qt">“{{ f.setup_quote }}”</div>
            <div v-else-if="f.description" class="qt">{{ f.description }}</div>
            <div class="meta">
              <template v-if="f.status === 'resolved'">{{ f.setup_title || '—' }} 埋设 → {{ f.payoff_title || '—' }} 回收</template>
              <template v-else>{{ f.setup_title || (f.source === 'ai' ? 'AI 检出' : '未关联章节') }}{{ f.setup_title && f.source === 'ai' ? ' · AI 检出' : '' }}{{ f.expected_payoff ? ' · 预期 ' + f.expected_payoff : '' }}</template>
            </div>
            <div v-if="f.payoff_detected" class="col" style="gap: 5px">
              <div class="qt">疑似回收：{{ f.payoff_quote || '（本章）' }}</div>
              <div class="row">
                <button class="btn sm primary" type="button" @click="patch(f, { status: 'resolved', payoff_detected: false })">确认回收</button>
                <button class="btn sm" type="button" @click="patch(f, { payoff_detected: false })">否认</button>
              </div>
            </div>
            <div v-else class="row wrap" style="gap: 5px">
              <template v-if="f.status === 'candidate'">
                <button class="btn sm primary" type="button" @click="patch(f, { status: 'open' })">确认</button>
                <button class="btn sm" type="button" @click="patch(f, { status: 'dropped' })">放弃</button>
              </template>
              <template v-else-if="f.status === 'open'">
                <button class="btn sm primary" type="button" @click="openResolve(f)">标记回收</button>
                <button class="btn sm" type="button" @click="patch(f, { status: 'dropped' })">放弃</button>
              </template>
              <template v-else-if="f.status === 'dropped'">
                <button class="btn sm" type="button" @click="patch(f, { status: 'open' })">恢复为未回收</button>
              </template>
              <button v-if="f.setup_document_id" class="btn sm" type="button" @click="openDoc(f.setup_document_id)">打开埋设章节</button>
              <button v-if="f.status === 'resolved' && f.payoff_document_id" class="btn sm" type="button" @click="openDoc(f.payoff_document_id)">打开回收章节</button>
            </div>
            <div class="meta" style="opacity: 0.7">更新 {{ formatDateTime(f.updated_at) }}<template v-if="f.verified"> · 已确认</template></div>
          </article>
        </section>
      </div>
    </main>

    <Modal v-if="newOpen" title="新建伏笔" size="wide" @close="newOpen = false">
      <div class="profile-form">
        <div class="field" style="grid-column: span 2">
          <label for="fs-title">标题</label>
          <input id="fs-title" v-model="form.title" class="inp" maxlength="160" placeholder="例如 铜钥匙的来历" />
        </div>
        <div class="field">
          <label for="fs-doc">埋设章节（可选）</label>
          <select id="fs-doc" v-model="form.setup_document_id" class="inp">
            <option value="">不关联章节</option>
            <option v-for="d in manuscriptDocs" :key="d.id" :value="d.id">{{ d.title }}</option>
          </select>
        </div>
        <div class="field">
          <label for="fs-expected">预期回收</label>
          <input id="fs-expected" v-model="form.expected_payoff" class="inp" maxlength="300" placeholder="例如 第 15 章前回收" />
        </div>
        <div class="field" style="grid-column: span 2">
          <label for="fs-quote">原文摘录（可选）</label>
          <input id="fs-quote" v-model="form.setup_quote" class="inp" placeholder="埋设处的原文片段" />
        </div>
        <div class="field" style="grid-column: span 2">
          <label for="fs-desc">说明</label>
          <textarea id="fs-desc" v-model="form.description" class="inp" rows="3" placeholder="这条伏笔指的是什么、预期如何回收"></textarea>
        </div>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="newOpen = false">取消</button>
        <button class="btn primary" type="button" :disabled="creating" @click="submitNew">{{ creating ? '创建中…' : '创建伏笔' }}</button>
      </template>
    </Modal>

    <Modal v-if="resolveTarget" title="确认回收伏笔" @close="resolveTarget = null">
      <div>确认「{{ resolveTarget.title }}」已在某处回收？确认后会标记为“已回收”，AI 不会自动改动这个状态。</div>
      <div class="field">
        <label>回收章节（可选）</label>
        <select v-model="resolveDocId" class="inp">
          <option value="">不指定</option>
          <option v-for="d in manuscriptDocs" :key="d.id" :value="d.id">{{ d.title }}</option>
        </select>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="resolveTarget = null">取消</button>
        <button class="btn primary" type="button" @click="submitResolve">确认回收</button>
      </template>
    </Modal>

    <Modal v-if="deleteTarget" title="删除伏笔" @close="deleteTarget = null">
      <div>确定删除伏笔「{{ deleteTarget.title }}」吗？删除后无法恢复。</div>
      <template #footer>
        <button class="btn" type="button" @click="deleteTarget = null">取消</button>
        <button class="btn danger" type="button" @click="confirmDelete">删除</button>
      </template>
    </Modal>
  </div>
</template>
