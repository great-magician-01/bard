<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import { useWorkspaceStore } from '../stores/workspace'
import { blockLabel } from '../lib/blocks'
import Icon from './Icon.vue'

const emit = defineEmits<{ (e: 'close'): void }>()
const ws = useWorkspaceStore()
const router = useRouter()

interface HitDoc {
  id: string
  title: string
  kind: string
  path: string
  snippet: string
}
interface HitEntity {
  id: string
  name: string
  kind: string
  summary: string
}

const query = ref('')
const loading = ref(false)
const searched = ref(false)
const docs = ref<HitDoc[]>([])
const entities = ref<HitEntity[]>([])
const scope = ref<'all' | 'doc' | 'setting' | 'entity'>('all')
const inputEl = ref<HTMLInputElement | null>(null)
let timer = 0

const settingKinds = ['outline', 'world', 'character', 'numeric', 'note']
const bodyDocs = computed(() => docs.value.filter((d) => !settingKinds.includes(d.kind)))
const settingDocs = computed(() => docs.value.filter((d) => settingKinds.includes(d.kind)))
const total = computed(() => docs.value.length + entities.value.length)

function escapeHtml(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
}
function highlight(text: string, q: string): string {
  const safe = escapeHtml(text)
  const needle = q.trim()
  if (!needle) return safe
  const escaped = escapeHtml(needle).replace(/[.*+?^$\{\}()|[\]\\]/g, '\\$&')
  try {
    return safe.replace(new RegExp('(' + escaped + ')', 'gi'), '<mark>$1</mark>')
  } catch {
    return safe
  }
}

async function runSearch() {
  const q = query.value.trim()
  if (!q) {
    docs.value = []
    entities.value = []
    searched.value = false
    return
  }
  loading.value = true
  try {
    const res = await api.get<{ documents: HitDoc[]; entities: HitEntity[] }>('/projects/' + ws.projectId + '/search?q=' + encodeURIComponent(q))
    docs.value = res.documents || []
    entities.value = res.entities || []
    searched.value = true
  } catch {
    docs.value = []
    entities.value = []
  } finally {
    loading.value = false
  }
}

watch(query, () => {
  if (timer) window.clearTimeout(timer)
  timer = window.setTimeout(() => { void runSearch() }, 260)
})

function openDoc(d: HitDoc) {
  emit('close')
  void ws.openDoc(d.id)
}
function openEntity(e: HitEntity) {
  emit('close')
  router.push('/projects/' + ws.projectId + '/entities?entity=' + e.id)
}
function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.preventDefault()
    emit('close')
  } else if (e.key === 'Enter') {
    e.preventDefault()
    if (timer) window.clearTimeout(timer)
    void runSearch()
  }
}

onMounted(() => {
  nextTick(() => inputEl.value?.focus())
})
onBeforeUnmount(() => {
  if (timer) window.clearTimeout(timer)
})
</script>

<template>
  <div class="overlay-top" @mousedown.self="emit('close')">
    <div class="palette" style="width: min(700px, 100%)">
      <div class="palette-input">
        <Icon name="search" :size="15" />
        <input ref="inputEl" v-model="query" placeholder="搜索全书、设定、实体…" @keydown="onKey" />
        <span v-if="loading" class="muted" style="font-size: 12px">搜索中…</span>
        <span v-else-if="searched" class="muted mono" style="font-size: 12px">{{ total }} 处结果</span>
      </div>
      <div class="search-body">
        <div v-if="!query.trim()" class="empty" style="padding: 28px 10px">跨正文、设定、实体搜索；支持标题与正文片段，结果里高亮命中。Enter 立即搜索，Esc 关闭。</div>
        <template v-else-if="searched">
          <div class="filter-tabs" style="margin: 4px 2px 8px">
            <button type="button" :class="{ on: scope === 'all' }" @click="scope = 'all'">全部 {{ total }}</button>
            <button type="button" :class="{ on: scope === 'doc' }" @click="scope = 'doc'">正文 {{ bodyDocs.length }}</button>
            <button type="button" :class="{ on: scope === 'setting' }" @click="scope = 'setting'">设定 {{ settingDocs.length }}</button>
            <button type="button" :class="{ on: scope === 'entity' }" @click="scope = 'entity'">实体 {{ entities.length }}</button>
          </div>
          <div v-if="(scope === 'all' || scope === 'doc') && bodyDocs.length">
            <div class="palette-section">正文</div>
            <div v-for="d in bodyDocs" :key="d.id" class="search-hit" @click="openDoc(d)">
              <div class="st"><span>{{ d.title }}</span><span class="tag">{{ blockLabel(d.kind) }}</span></div>
              <div class="sp" v-html="highlight(d.snippet, query)"></div>
            </div>
          </div>
          <div v-if="(scope === 'all' || scope === 'setting') && settingDocs.length">
            <div class="palette-section">设定</div>
            <div v-for="d in settingDocs" :key="d.id" class="search-hit" @click="openDoc(d)">
              <div class="st"><span>{{ d.title }}</span><span class="tag">{{ blockLabel(d.kind) }}</span></div>
              <div class="sp" v-html="highlight(d.snippet, query)"></div>
            </div>
          </div>
          <div v-if="(scope === 'all' || scope === 'entity') && entities.length">
            <div class="palette-section">实体</div>
            <div v-for="e in entities" :key="e.id" class="search-hit" @click="openEntity(e)">
              <div class="st"><span>{{ e.name }}</span><span class="tag">{{ e.kind }}</span></div>
              <div class="sp" v-html="highlight(e.summary, query)"></div>
            </div>
          </div>
          <div v-if="total === 0" class="empty" style="padding: 26px 10px">没有找到与「{{ query.trim() }}」相关的正文、设定或实体。</div>
        </template>
      </div>
      <div class="palette-foot"><span>Esc 关闭</span><span>Enter 立即搜索</span><span>点击结果跳转</span></div>
    </div>
  </div>
</template>
