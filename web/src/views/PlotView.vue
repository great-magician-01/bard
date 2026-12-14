<script setup lang="ts">
import { computed, markRaw, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Handle, MarkerType, Position, VueFlow, useVueFlow } from '@vue-flow/core'
import '@vue-flow/core/dist/style.css'
import '@vue-flow/core/dist/theme-default.css'
import dagre from '@dagrejs/dagre'
import { api } from '../api/client'
import type { PlotNode, PlotView } from '../api/types'
import Icon from '../components/Icon.vue'
import ProjectNav from '../components/ProjectNav.vue'
import Modal from '../components/Modal.vue'
import { normalizeDocJson } from '../lib/blocks'
import { severityLabel, categoryLabel } from '../lib/format'
import { useUiStore } from '../stores/ui'
import { useWorkspaceStore } from '../stores/workspace'

const route = useRoute()
const router = useRouter()
const ws = useWorkspaceStore()
const ui = useUiStore()
const projectId = computed(() => String(route.params.id || ''))

const { fitView, zoomIn, zoomOut } = useVueFlow()
const vfNodes = ref<any[]>([])
const vfEdges = ref<any[]>([])
const selectedId = ref('')
const forceAuto = ref(false)
const localPositions = ref<Record<string, { x: number; y: number }>>({})
const newSceneOpen = ref(false)
const newSceneTitle = ref('')
const creatingScene = ref(false)

const plot = computed<PlotView | null>(() => ws.plot)
const selectedNode = computed<PlotNode | null>(() => plot.value?.nodes.find((n) => n.id === selectedId.value) || null)
const sceneNodes = computed(() => plot.value?.nodes || [])

function layoutWithDagre(nodes: PlotNode[], edges: { source: string; target: string }[]): Record<string, { x: number; y: number }> {
  const g = new dagre.graphlib.Graph()
  g.setDefaultEdgeLabel(() => ({}))
  g.setGraph({ rankdir: 'LR', nodesep: 46, ranksep: 96, marginx: 24, marginy: 24 })
  for (const n of nodes) g.setNode(n.id, { width: 190, height: 82 })
  for (const e of edges) {
    if (e.source !== e.target) g.setEdge(e.source, e.target)
  }
  dagre.layout(g)
  const out: Record<string, { x: number; y: number }> = {}
  for (const n of nodes) {
    const pos = g.node(n.id)
    if (pos) out[n.id] = { x: Math.round(pos.x - 95), y: Math.round(pos.y - 41) }
  }
  return out
}

function rebuildFlow() {
  const p = plot.value
  if (!p) {
    vfNodes.value = []
    vfEdges.value = []
    return
  }
  const auto = layoutWithDagre(p.nodes, p.edges)
  const nodes = p.nodes.map((n) => {
    let pos = localPositions.value[n.id]
    if (!pos) {
      if (!forceAuto.value && n.x !== undefined && n.y !== undefined) pos = { x: n.x, y: n.y }
      else pos = auto[n.id] || { x: 40, y: 40 }
    }
    return {
      id: n.id,
      type: 'scene',
      position: pos,
      data: markRaw({ ...n }),
      draggable: true,
    }
  })
  vfNodes.value = nodes
  vfEdges.value = p.edges.map((e) => ({
    id: e.id,
    source: e.source,
    target: e.target,
    label: e.label + (e.condition ? ' · ' + e.condition : ''),
    markerEnd: MarkerType.ArrowClosed,
    animated: false,
    style: { stroke: 'var(--muted)', strokeWidth: 1.4 },
    labelStyle: { fill: 'var(--ink2)', fontSize: '10.5px', fontFamily: 'var(--mono)' },
    labelBgStyle: { fill: 'var(--paper)' },
  }))
}

watch(
  () => ws.plot,
  () => {
    rebuildFlow()
    if (selectedId.value && plot.value && !plot.value.nodes.some((n) => n.id === selectedId.value)) selectedId.value = ''
  },
)

function selectNode(id: string) {
  selectedId.value = id
}

async function refresh() {
  await ws.refreshPlot()
  rebuildFlow()
}

function autoLayout() {
  localPositions.value = {}
  forceAuto.value = true
  rebuildFlow()
  nextTick(() => fitView({ padding: 0.2 }))
}
function fitAll() {
  fitView({ padding: 0.2 })
}

function onNodeDragStop(e: any) {
  const id = e?.node?.id
  const pos = e?.node?.position
  if (!id || !pos) return
  localPositions.value[id] = { x: Math.round(pos.x), y: Math.round(pos.y) }
  void api.patch('/documents/' + id + '/meta', { meta: { x: Math.round(pos.x), y: Math.round(pos.y) } }).catch(() => {})
}

async function onConnect(conn: any) {
  const source = conn?.source
  const target = conn?.target
  if (!source || !target) return
  if (source === target) {
    ui.toast('不能把分支连到同一个场景', 'info')
    return
  }
  try {
    const res = await api.get<{ document: any }>('/documents/' + source)
    const doc = res.document
    const content: any = normalizeDocJson(doc.content)
    content.content.push({
      type: 'choice',
      content: [
        { type: 'choice_option', attrs: { target_document_id: target, condition: '' }, content: [{ type: 'text', text: '新分支' }] },
      ],
    })
    await api.put('/documents/' + source, { base_rev: doc.current_rev, content })
    ui.toast('已为来源场景添加一个分支选项', 'success')
    await refresh()
  } catch (e: any) {
    ui.toast(e?.message || '新建分支失败，可能文档已被其他会话修改', 'error')
  }
}

async function submitNewScene() {
  const title = newSceneTitle.value.trim()
  if (!title) return
  creatingScene.value = true
  await ws.createDoc('scene', undefined, title)
  creatingScene.value = false
  newSceneTitle.value = ''
  newSceneOpen.value = false
  await refresh()
}

async function validate() {
  await ws.runValidatePlot()
  rebuildFlow()
  ui.toast('已重跑静态校验', 'success')
}

function openScene(nodeId: string) {
  router.push({ path: '/projects/' + projectId.value, query: { doc: nodeId } })
}
function locateFinding(docId: string) {
  router.push({ path: '/projects/' + projectId.value, query: { doc: docId } })
}

onMounted(async () => {
  await ws.initProject(projectId.value)
  if (ws.loadError) return
  if (ws.project && ws.project.kind !== 'game') {
    router.replace('/projects/' + projectId.value)
    return
  }
  await refresh()
  await nextTick()
  setTimeout(() => { try { fitView({ padding: 0.2 }) } catch { /* ignore */ } }, 200)
})
onBeforeUnmount(() => {
  ws.disconnect()
  ws.$reset()
})
</script>

<template>
  <div class="subpage">
    <ProjectNav :project-id="projectId" active="plot" />
    <main class="submain">
      <div class="subhead">
        <div class="row" style="gap: 10px">
          <h1>剧情图</h1>
          <span class="muted" style="font-size: 12px">节点是场景文档，边由出口块派生；拖拽连线会往来源场景添加一个出口选项</span>
        </div>
        <div class="plot-toolbar">
          <button class="btn sm" type="button" @click="autoLayout"><Icon name="refresh" :size="12" />自动布局</button>
          <button class="btn sm" type="button" @click="fitAll"><Icon name="zoom" :size="12" />适应窗口</button>
          <button class="btn sm" type="button" @click="validate"><Icon name="check" :size="12" />重跑校验</button>
          <button class="btn sm primary" type="button" @click="newSceneOpen = true"><Icon name="plus" :size="12" />新建场景</button>
        </div>
      </div>

      <div class="plot-wrap" style="height: calc(100vh - 158px)">
        <aside class="panel">
          <div class="panel-head"><span>场景 · {{ sceneNodes.length }}</span></div>
          <div class="panel-body">
            <div v-if="sceneNodes.length === 0" class="empty">还没有场景。点击“新建场景”开始。</div>
            <div
              v-for="n in sceneNodes"
              :key="n.id"
              class="ent-list-row"
              :class="{ on: selectedId === n.id }"
              @click="selectNode(n.id)"
            >
              <div class="en">
                <span class="ellipsis">{{ n.order }}. {{ n.title }}</span>
                <span v-if="n.is_start" class="tag green">起点</span>
                <span v-else-if="n.is_ending" class="tag purple">结局</span>
              </div>
              <div class="ea">
                <span v-if="n.unreachable" style="color: var(--muted)">不可达</span>
                <span v-else-if="n.dead_end" style="color: var(--sev-w)">死路</span>
                <span v-else>台词 {{ n.dialogue_count }}</span>
                <span v-if="n.finding_count > 0" style="color: var(--sev-e)">{{ n.finding_count }} 个问题</span>
              </div>
            </div>
          </div>
        </aside>

        <div class="plot-canvas">
          <VueFlow
            v-if="vfNodes.length"
            :nodes="vfNodes"
            :edges="vfEdges"
            :min-zoom="0.3"
            :max-zoom="1.6"
            :delete-key-code="null"
            fit-view-on-init
            @connect="onConnect"
            @node-drag-stop="onNodeDragStop"
            @node-click="(e: any) => selectNode(e.node.id)"
          >
            <template #node-scene="np">
              <div
                class="scene-node"
                :class="{ start: np.data.is_start, ending: np.data.is_ending, dead: np.data.dead_end && !np.data.is_ending, unreachable: np.data.unreachable, selected: selectedId === np.data.id }"
              >
                <Handle type="target" :position="Position.Left" />
                <div class="sn-title">
                  <span class="ellipsis">{{ np.data.order }}. {{ np.data.title }}</span>
                  <span v-if="np.data.is_start" class="tag green">起点</span>
                  <span v-else-if="np.data.is_ending" class="tag purple">结局</span>
                </div>
                <div class="sn-preview">{{ np.data.preview || '（空场景）' }}</div>
                <div class="sn-meta">
                  <span>台词 {{ np.data.dialogue_count }}</span>
                  <span>出口 {{ np.data.option_count }}</span>
                  <span v-if="np.data.finding_count" style="color: var(--sev-e)">问题 {{ np.data.finding_count }}</span>
                  <span v-if="np.data.unreachable" style="color: var(--muted)">不可达</span>
                  <span v-else-if="np.data.dead_end && !np.data.is_ending" style="color: var(--sev-w)">死路</span>
                </div>
                <Handle type="source" :position="Position.Right" />
              </div>
            </template>
          </VueFlow>
          <div v-else class="empty" style="padding: 70px 20px">还没有场景节点。新建场景后这里会出现剧情图。</div>

          <div class="plot-side">
            <div class="panel" style="background: var(--white)">
              <div class="panel-head" style="padding: 8px 10px">
                <span>{{ selectedNode ? '选中场景' : '剧情统计' }}</span>
                <button v-if="selectedNode" class="btn sm primary" type="button" @click="openScene(selectedNode.id)">打开场景</button>
              </div>
              <div class="panel-body" style="padding: 8px 10px">
                <template v-if="selectedNode">
                  <div style="font-weight: 600; font-size: 14px">{{ selectedNode.title }}</div>
                  <div class="row" style="gap: 5px; flex-wrap: wrap">
                    <span v-if="selectedNode.is_start" class="tag green">起点</span>
                    <span v-if="selectedNode.is_ending" class="tag purple">结局</span>
                    <span v-if="selectedNode.unreachable" class="tag">不可达</span>
                    <span v-if="selectedNode.dead_end && !selectedNode.is_ending" class="tag warn">死路</span>
                    <span class="tag">台词 {{ selectedNode.dialogue_count }}</span>
                    <span class="tag">出口 {{ selectedNode.option_count }}</span>
                  </div>
                  <div class="muted" style="font-size: 12px; line-height: 1.6">{{ selectedNode.preview || '（暂无预览）' }}</div>
                </template>
                <template v-else>
                  <div class="plot-stats">
                    <div class="st"><b>{{ plot?.stats.scenes ?? 0 }}</b><span>场景</span></div>
                    <div class="st"><b>{{ plot?.stats.branches ?? 0 }}</b><span>分支</span></div>
                    <div class="st"><b>{{ plot?.stats.endings ?? 0 }}</b><span>结局</span></div>
                    <div class="st"><b>{{ plot?.stats.unreachable ?? 0 }}</b><span>不可达</span></div>
                  </div>
                  <div class="muted" style="font-size: 11.5px">拖动节点可保存坐标；悬停节点会高亮它的出入边。起点默认是阅读顺序中的第一个场景，结局在场景元信息中标记。</div>
                </template>
              </div>
            </div>

            <div class="panel" style="background: var(--white)">
              <div class="panel-head" style="padding: 8px 10px">
                <span>结构校验 · {{ plot?.findings.length ?? 0 }}</span>
                <button class="btn sm" type="button" @click="validate">重跑</button>
              </div>
              <div class="panel-body" style="padding: 8px 10px; max-height: 240px">
                <div v-if="!plot || plot.findings.length === 0" class="empty">没有结构问题</div>
                <div v-for="f in plot?.findings || []" :key="f.id" class="card" style="padding: 7px 9px; border-radius: 8px; cursor: pointer" @click="locateFinding(f.document_id)">
                  <div class="row" style="gap: 5px; flex-wrap: wrap">
                    <span class="tag" :class="f.severity === 'error' ? 'red' : f.severity === 'warn' ? 'warn' : 'blue'">{{ severityLabel(f.severity) }}</span>
                    <span style="font-weight: 600; font-size: 12px">{{ f.title }}</span>
                  </div>
                  <div class="muted" style="font-size: 11.5px; margin-top: 3px">{{ f.document_title }} · {{ f.message }}</div>
                  <div class="muted" style="font-size: 10.5px; margin-top: 2px">{{ categoryLabel(f.category) }} · 点击定位到场景</div>
                </div>
              </div>
            </div>

            <div class="panel" style="background: var(--white)">
              <div class="panel-head" style="padding: 8px 10px"><span>变量 · {{ plot?.variables.length ?? 0 }}</span></div>
              <div class="panel-body" style="padding: 8px 10px">
                <div v-if="!plot || plot.variables.length === 0" class="empty">还没有变量实体</div>
                <div v-for="v in plot?.variables || []" :key="v.id" class="row between" style="font-size: 12px">
                  <span>{{ v.name }}</span>
                  <span class="mono muted">{{ v.type }} · {{ v.default === '' ? '—' : v.default }}</span>
                </div>
              </div>
            </div>
          </div>

          <div class="plot-legend">
            <span><i style="background: var(--accent)"></i>起点</span>
            <span><i style="background: var(--e-f)"></i>结局</span>
            <span><i style="background: var(--sev-w)"></i>死路</span>
            <span><i style="background: var(--muted)"></i>不可达</span>
          </div>

          <div style="position: absolute; left: 12px; top: 12px; z-index: 5" class="row">
            <button class="btn sm" type="button" title="放大" @click="zoomIn()">＋</button>
            <button class="btn sm" type="button" title="缩小" @click="zoomOut()">－</button>
            <button class="btn sm" type="button" title="适应窗口" @click="fitAll">适应</button>
          </div>
        </div>
      </div>
    </main>

    <Modal v-if="newSceneOpen" title="新建场景" @close="newSceneOpen = false">
      <div class="field">
        <label for="ns-title">场景标题</label>
        <input id="ns-title" v-model="newSceneTitle" class="inp" placeholder="例如 灯塔地下室" maxlength="120" @keyup.enter="submitNewScene" />
        <span class="hint">新场景会加入第一个剧情容器，并出现在剧情图中。</span>
      </div>
      <template #footer>
        <button class="btn" type="button" @click="newSceneOpen = false">取消</button>
        <button class="btn primary" type="button" :disabled="creatingScene || !newSceneTitle.trim()" @click="submitNewScene">{{ creatingScene ? '创建中…' : '创建场景' }}</button>
      </template>
    </Modal>
  </div>
</template>
