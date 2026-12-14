<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Modal from './Modal.vue'
import { docToText, textToParagraphNodes } from '../lib/blocks'
import { useUiStore } from '../stores/ui'
import { useWorkspaceStore } from '../stores/workspace'

const props = defineProps<{ docId: string }>()
const ws = useWorkspaceStore()
const ui = useUiStore()

const mergedText = ref('')
const busy = ref(false)

const entry = computed(() => ws.opens[props.docId] || null)
const conflict = computed(() => ws.conflicts[props.docId] || null)
const mineText = computed(() => (entry.value?.doc.content ? docToText(entry.value.doc.content) : ''))

function buildDefaultMerge(mine: string, theirs: string): string {
  const mineLines = mine.split('\n').filter((l) => l.trim() !== '')
  const theirLines = theirs.split('\n').filter((l) => l.trim() !== '')
  const out = [...mineLines]
  for (const line of theirLines) {
    if (!out.includes(line)) out.push(line)
  }
  return out.join('\n')
}

watch(
  () => [props.docId, conflict.value?.serverRev, mineText.value],
  () => {
    if (!conflict.value) return
    mergedText.value = buildDefaultMerge(mineText.value, conflict.value.serverText)
  },
  { immediate: true },
)

async function useMine() {
  busy.value = true
  await ws.resolveConflict(props.docId, 'mine')
  busy.value = false
  if (ws.conflicts[props.docId]) ui.toast('保存仍然冲突，可能又有新的修改，请再次合并', 'error')
}
async function useTheirs() {
  busy.value = true
  await ws.resolveConflict(props.docId, 'theirs')
  busy.value = false
}
async function useMerged() {
  const nodes = textToParagraphNodes(mergedText.value)
  if (!nodes.length) {
    ui.toast('合并结果为空', 'info')
    return
  }
  busy.value = true
  await ws.resolveConflict(props.docId, 'merged', { type: 'doc', content: nodes })
  busy.value = false
  if (ws.conflicts[props.docId]) ui.toast('合并保存仍然冲突，请重试', 'error')
}
</script>

<template>
  <Modal v-if="conflict" title="保存冲突：文档已被其他会话修改" size="xl" @close="() => {}">
    <div class="muted" style="font-size: 12.5px">
      你的本地版本基于 <b class="mono">v{{ entry?.baseRev }}</b>，服务端当前是 <b class="mono">v{{ conflict.serverRev }}</b>。文档没有被覆盖：请选择保留你的版本、采用对方版本，或编辑合并结果后保存。
    </div>
    <div class="conflict-grid">
      <div class="conflict-col">
        <h4>我的版本（基于 v{{ entry?.baseRev }}）</h4>
        <div class="conflict-text">{{ mineText || '（空）' }}</div>
      </div>
      <div class="conflict-col">
        <h4>对方版本（服务端 v{{ conflict.serverRev }}）</h4>
        <div class="conflict-text">{{ conflict.serverText || '（空）' }}</div>
      </div>
      <div class="conflict-col">
        <h4>合并结果（可编辑）</h4>
        <textarea v-model="mergedText" class="conflict-text" spellcheck="false"></textarea>
      </div>
    </div>
    <div class="muted" style="font-size: 11.5px">合并结果会把每一行生成一个正文段落（适合章节正文）；脚本场景等结构化文档建议先选择一方，再在编辑器中调整。</div>
    <template #footer>
      <button class="btn" type="button" :disabled="busy" @click="useMine">采用我的版本</button>
      <button class="btn" type="button" :disabled="busy" @click="useTheirs">采用对方版本</button>
      <button class="btn primary" type="button" :disabled="busy" @click="useMerged">应用合并结果</button>
    </template>
  </Modal>
</template>
