<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api } from '../api/client'
import type { Revision } from '../api/types'
import Modal from './Modal.vue'
import { docToText } from '../lib/blocks'
import { formatDateTime, formatNumber } from '../lib/format'
import { useUiStore } from '../stores/ui'
import { useWorkspaceStore } from '../stores/workspace'
import Icon from './Icon.vue'

const props = defineProps<{ docId: string }>()
const emit = defineEmits<{ (e: 'close'): void }>()
const ws = useWorkspaceStore()
const ui = useUiStore()

const items = ref<Revision[]>([])
const loading = ref(false)
const preview = ref<Revision | null>(null)
const previewLoading = ref(false)
const snapshotLabel = ref('')
const confirmRestoreId = ref('')
const busy = ref(false)

const entry = computed(() => ws.opens[props.docId] || null)
const docTitle = computed(() => entry.value?.doc.title || '')

function sourceLabel(r: Revision): string {
  if (r.label) return '快照「' + r.label + '」'
  if (r.source === 'ai') return 'AI 写入'
  if (r.source === 'restore') return '恢复自历史'
  return '自动保存'
}
function previewText(): string {
  return preview.value?.content ? docToText(preview.value.content) : preview.value?.content_text || ''
}

async function load() {
  loading.value = true
  try {
    const res = await api.get<{ items: Revision[] }>('/documents/' + props.docId + '/revisions?limit=100')
    items.value = res.items || []
  } catch (e: any) {
    ui.toast(e?.message || '加载版本失败', 'error')
  } finally {
    loading.value = false
  }
}
async function openPreview(r: Revision) {
  previewLoading.value = true
  try {
    const res = await api.get<{ revision: Revision }>('/revisions/' + r.id)
    preview.value = res.revision
  } catch (e: any) {
    ui.toast(e?.message || '加载版本内容失败', 'error')
  } finally {
    previewLoading.value = false
  }
}
async function createSnapshot() {
  const label = snapshotLabel.value.trim()
  if (!label) {
    ui.toast('请输入快照标签', 'info')
    return
  }
  busy.value = true
  const ok = await ws.snapshot(props.docId, label)
  busy.value = false
  if (ok) {
    snapshotLabel.value = ''
    await load()
  }
}
async function restore(r: Revision) {
  if (confirmRestoreId.value !== r.id) {
    confirmRestoreId.value = r.id
    return
  }
  confirmRestoreId.value = ''
  busy.value = true
  try {
    if (entry.value?.dirty || entry.value?.saving) {
      const saved = await ws.ensureSaved(props.docId)
      const current = ws.opens[props.docId]
      if (!saved || !current || current.dirty || current.saving) {
        ui.toast('当前有未保存内容或冲突，请先处理后再恢复版本', 'error')
        busy.value = false
        return
      }
    }
    await api.post('/documents/' + props.docId + '/restore', {
      revision_id: r.id,
      base_rev: ws.opens[props.docId]?.baseRev,
    })
    await ws.openDoc(props.docId, { forceReload: true, activate: true })
    ws.reloadSeq++
    void ws.refreshFindings(props.docId)
    void ws.refreshTree()
    ui.toast('已恢复到 v' + r.rev + '（生成新版本）', 'success')
    emit('close')
  } catch (e: any) {
    if (e?.status === 409) {
      ui.toast('恢复时文档又被其他会话修改，请重试', 'error')
    } else {
      ui.toast(e?.message || '恢复失败', 'error')
    }
  } finally {
    busy.value = false
  }
}

onMounted(() => { void load() })
</script>

<template>
  <Modal :title="'版本历史与快照 · ' + docTitle" size="xl" @close="emit('close')">
    <div class="row" style="gap: 8px">
      <input v-model="snapshotLabel" class="inp" style="max-width: 260px" maxlength="80" placeholder="快照标签，例如：初稿完成" @keyup.enter="createSnapshot" />
      <button class="btn primary" type="button" :disabled="busy" @click="createSnapshot"><Icon name="clock" :size="13" />打快照</button>
      <span class="muted" style="font-size: 11.5px">保留最近 200 个自动版本与全部快照；恢复会生成一个新版本，不是回滚。</span>
    </div>
    <div style="display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 12px">
      <div class="history-list" style="max-height: 380px; overflow: auto">
        <div v-if="loading" class="empty">正在加载版本…</div>
        <div v-else-if="items.length === 0" class="empty">还没有版本记录。保存或打快照后会出现在这里。</div>
        <div v-for="r in items" :key="r.id" class="history-row">
          <span class="tag" :class="r.label ? 'green' : ''">v{{ r.rev }}</span>
          <div class="grow" style="min-width: 0">
            <div class="row" style="gap: 6px">
              <span style="font-weight: 600; font-size: 12.5px">{{ sourceLabel(r) }}</span>
              <span v-if="r.rev === entry?.baseRev" class="tag blue">当前</span>
            </div>
            <div class="muted mono" style="font-size: 10.5px">{{ formatDateTime(r.created_at) }} · {{ formatNumber(r.word_count) }} 字</div>
          </div>
          <button class="btn sm" type="button" @click="openPreview(r)">查看</button>
          <button class="btn sm" :class="confirmRestoreId === r.id ? 'danger' : ''" type="button" :disabled="busy" @click="restore(r)">
            {{ confirmRestoreId === r.id ? '确认恢复？' : '恢复' }}
          </button>
        </div>
      </div>
      <div class="col">
        <div class="row between">
          <span style="font-weight: 600; font-size: 12.5px">{{ preview ? 'v' + preview.rev + ' 预览' : '版本预览' }}</span>
          <span v-if="preview" class="muted mono" style="font-size: 10.5px">{{ formatNumber(preview.word_count) }} 字</span>
        </div>
        <div class="history-preview">
          <template v-if="previewLoading">正在加载…</template>
          <template v-else-if="preview">{{ previewText() || '（空文档）' }}</template>
          <template v-else><span class="muted">点击左侧任意版本的“查看”可预览内容，再决定是否恢复。</span></template>
        </div>
      </div>
    </div>
    <template #footer>
      <button class="btn" type="button" @click="emit('close')">关闭</button>
    </template>
  </Modal>
</template>
