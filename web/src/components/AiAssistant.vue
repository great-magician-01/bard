<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { streamSSE } from '../api/client'
import { docToText } from '../lib/blocks'
import { matchEntities } from '../lib/match'
import { useWorkspaceStore } from '../stores/workspace'
import Icon from './Icon.vue'

const props = defineProps<{ docId: string }>()
const ws = useWorkspaceStore()

interface ChatMsg {
  role: 'user' | 'ai' | 'err'
  text: string
}

const messages = reactive<ChatMsg[]>([])
const input = ref('')
const loading = ref(false)
let controller: AbortController | null = null

const mentionCount = computed(() => {
  const entry = ws.opens[props.docId]
  const text = entry?.doc.content ? docToText(entry.doc.content) : ''
  return text ? matchEntities(text, ws.entities).length : 0
})
const openForeshadowCount = computed(() => ws.foreshadowing.filter((f) => f.status === 'open').length)
const suggestions = ['这段对话自然吗？帮我看看节奏', '根据本章内容，给下一段提三个方向', '把最后一段改得更有画面感']

async function send(text?: string) {
  const instruction = (text !== undefined ? text : input.value).trim()
  if (!instruction || loading.value) return
  const entry = ws.opens[props.docId]
  if (!entry) return
  if (text === undefined) input.value = ''
  messages.push({ role: 'user', text: instruction })
  messages.push({ role: 'ai', text: '' })
  const msg = messages[messages.length - 1]
  loading.value = true
  try {
    if (entry.dirty) {
      const ok = await ws.saveDoc(props.docId, { force: true })
      if (!ok && entry.dirty) {
        msg.role = 'err'
        msg.text = '当前文档尚未保存成功，请先处理保存冲突或网络后再试。'
        loading.value = false
        return
      }
    }
    controller = new AbortController()
    await streamSSE(
      '/ai/assist',
      {
        document_id: props.docId,
        base_rev: entry.baseRev,
        kind: 'free',
        block_id: '',
        selection: '',
        instruction,
      },
      (ev: any) => {
        if (ev.type === 'delta') msg.text += ev.text || ''
        else if (ev.type === 'done') {
          loading.value = false
          if (!msg.text) msg.text = '（模型没有返回文本）'
        } else if (ev.type === 'error') {
          msg.role = 'err'
          msg.text = ev.message || '生成失败'
          loading.value = false
        }
      },
      controller.signal,
    )
  } catch (e: any) {
    if (e && e.name === 'AbortError') {
      if (!msg.text) msg.text = '（已停止）'
    } else {
      msg.role = 'err'
      msg.text = e?.message || '生成失败'
    }
  } finally {
    loading.value = false
    controller = null
  }
}

function stop() {
  if (controller) {
    try {
      controller.abort()
    } catch {
      // ignore
    }
  }
  loading.value = false
}

onBeforeUnmount(() => {
  if (controller) controller.abort()
})
</script>

<template>
  <div class="ai-chat">
    <div class="chat-ctx">
      <span class="chip">本章出场 {{ mentionCount }}</span>
      <span class="chip">未回收伏笔 {{ openForeshadowCount }}</span>
      <span class="chip">上下文自动装配</span>
    </div>
    <div class="chat-msgs">
      <div v-if="messages.length === 0" class="rp-card" style="gap: 8px">
        <div class="name">问问写作助手</div>
        <div class="sum">助手会自动带上本章出场实体、相关伏笔与近期前文。回答只作建议，不会自动改稿；会话不落库。</div>
        <button v-for="s in suggestions" :key="s" class="btn sm" type="button" style="justify-content: flex-start; height: auto; padding: 6px 8px; white-space: normal; text-align: left" @click="send(s)">{{ s }}</button>
      </div>
      <div v-for="(m, i) in messages" :key="i" class="msg" :class="m.role === 'user' ? 'user' : m.role === 'err' ? 'err' : 'ai'">
        {{ m.text }}<span v-if="loading && i === messages.length - 1 && m.role === 'ai'" class="caret-blink"></span>
      </div>
    </div>
    <div class="chat-input">
      <textarea v-model="input" class="inp" rows="2" placeholder="问点什么，或直接说怎么改（Enter 发送，Shift+Enter 换行）" @keydown.enter.exact.prevent="send()" />
      <button v-if="loading" class="btn danger" type="button" title="停止生成" @click="stop">停止</button>
      <button v-else class="btn primary icon" type="button" title="发送" :disabled="!input.trim()" @click="send()"><Icon name="send" /></button>
    </div>
  </div>
</template>
