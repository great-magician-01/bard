<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api/client'
import type { Project } from '../api/types'
import Icon from '../components/Icon.vue'
import Modal from '../components/Modal.vue'
import ProjectNav from '../components/ProjectNav.vue'
import { formatNumber } from '../lib/format'
import { useWorkspaceStore } from '../stores/workspace'
import { useUiStore } from '../stores/ui'

const route = useRoute()
const router = useRouter()
const ws = useWorkspaceStore()
const ui = useUiStore()
const projectId = computed(() => String(route.params.id || ''))

const form = reactive({
  name: '',
  daily_goal: 2000,
  count_punctuation: true,
  review_prose: false,
  ai_monthly_token_limit: 0,
  art_style_anchor: '',
})
const usage = ref<any>(null)
const saving = ref(false)
const deleteOpen = ref(false)

const usagePct = computed(() => {
  if (!usage.value || !usage.value.limit) return 0
  return Math.min(100, Math.round((usage.value.used / usage.value.limit) * 100))
})

function syncForm(p: Project) {
  form.name = p.name
  form.daily_goal = p.settings.daily_goal
  form.count_punctuation = p.settings.count_punctuation
  form.review_prose = p.settings.review_prose
  form.ai_monthly_token_limit = p.settings.ai_monthly_token_limit
  form.art_style_anchor = p.settings.art_style_anchor || ''
}
async function loadUsage() {
  try {
    usage.value = await api.get('/projects/' + projectId.value + '/usage')
  } catch {
    usage.value = null
  }
}
async function save() {
  if (!form.name.trim()) {
    ui.toast('项目名称不能为空', 'info')
    return
  }
  saving.value = true
  try {
    const res = await api.patch<{ project: Project }>('/projects/' + projectId.value, {
      name: form.name.trim(),
      settings: {
        daily_goal: Number(form.daily_goal) || 2000,
        count_punctuation: form.count_punctuation,
        review_prose: form.review_prose,
        ai_monthly_token_limit: Number(form.ai_monthly_token_limit) || 0,
        art_style_anchor: form.art_style_anchor.trim(),
      },
    })
    ws.project = res.project
    syncForm(res.project)
    ui.toast('设置已保存', 'success')
  } catch (e: any) {
    ui.toast(e?.message || '保存设置失败', 'error')
  } finally {
    saving.value = false
  }
}
async function confirmDelete() {
  deleteOpen.value = false
  try {
    await api.del('/projects/' + projectId.value)
    ws.disconnect()
    ui.toast('项目已删除', 'success')
    router.push('/projects')
  } catch (e: any) {
    ui.toast(e?.message || '删除项目失败', 'error')
  }
}

onMounted(async () => {
  await ws.initProject(projectId.value)
  if (ws.loadError) {
    ui.toast(ws.loadError, 'error')
    router.replace('/projects')
    return
  }
  if (ws.project) syncForm(ws.project)
  await loadUsage()
})
onBeforeUnmount(() => {
  ws.disconnect()
  ws.$reset()
})
</script>

<template>
  <div class="subpage">
    <ProjectNav :project-id="projectId" active="settings" />
    <main class="submain">
      <div class="subhead">
        <h1>项目设置</h1>
        <button class="btn primary" type="button" :disabled="saving" @click="save">{{ saving ? '保存中…' : '保存设置' }}</button>
      </div>
      <div class="settings-grid">
        <div class="col" style="gap: 14px">
          <div class="card">
            <div class="card-title">基本信息</div>
            <div class="form-row">
              <label for="set-name">项目名称</label>
              <input id="set-name" v-model="form.name" class="inp" maxlength="80" />
            </div>
            <div class="form-row">
              <label>项目类型</label>
              <div><span class="tag" :class="ws.project?.kind === 'game' ? 'purple' : 'green'">{{ ws.project?.kind === 'game' ? '游戏脚本' : '小说' }}</span> <span class="muted" style="font-size: 12px">创建后不可更改</span></div>
            </div>
          </div>

          <div class="card">
            <div class="card-title">写作与目标</div>
            <div class="form-row">
              <label for="set-goal">每日目标字数</label>
              <div class="row">
                <input id="set-goal" v-model.number="form.daily_goal" class="inp" type="number" min="100" max="100000" style="max-width: 160px" />
                <span class="muted" style="font-size: 12px">字 / 天</span>
              </div>
            </div>
            <div class="form-row">
              <label>字数统计</label>
              <label class="row" style="gap: 6px; font-size: 12.5px"><input v-model="form.count_punctuation" type="checkbox" />汉字逐字计 1，连续字母数字计 1 词，标点也计 1</label>
            </div>
            <div class="form-row">
              <label>AI 审稿</label>
              <label class="row" style="gap: 6px; font-size: 12.5px"><input v-model="form.review_prose" type="checkbox" />默认启用“文笔节奏”检查（主观项，默认关闭）</label>
            </div>
          </div>

          <div class="card">
            <div class="card-title">AI 与美术</div>
            <div class="form-row">
              <label for="set-limit">月度 token 上限</label>
              <div class="row">
                <input id="set-limit" v-model.number="form.ai_monthly_token_limit" class="inp" type="number" min="0" style="max-width: 160px" />
                <span class="muted" style="font-size: 12px">0 表示不限制；超限后 AI 功能停用</span>
              </div>
            </div>
            <div class="form-row" style="align-items: flex-start">
              <label for="set-anchor">画风锚点</label>
              <div class="col" style="gap: 4px">
                <textarea id="set-anchor" v-model="form.art_style_anchor" class="inp" rows="3" maxlength="1000" placeholder="例如：半写实厚涂，暖色侧光，低饱和，电影感构图，角色统一 7.5 头身"></textarea>
                <span class="hint">会拼在每条美术提示词前面，保证整套美术风格一致。</span>
              </div>
            </div>
          </div>
        </div>

        <div class="col" style="gap: 14px">
          <div class="card">
            <div class="card-title">
              <span>本月 AI 用量</span>
              <button class="btn sm" type="button" @click="loadUsage"><Icon name="refresh" :size="12" />刷新</button>
            </div>
            <template v-if="usage">
              <div class="row" style="gap: 14px; flex-wrap: wrap">
                <div><div class="muted" style="font-size: 11px">月份</div><b class="mono">{{ usage.month }}</b></div>
                <div><div class="muted" style="font-size: 11px">调用次数</div><b class="mono">{{ usage.totals.calls }}</b></div>
                <div><div class="muted" style="font-size: 11px">输入 tokens</div><b class="mono">{{ formatNumber(usage.totals.tokens_in) }}</b></div>
                <div><div class="muted" style="font-size: 11px">输出 tokens</div><b class="mono">{{ formatNumber(usage.totals.tokens_out) }}</b></div>
              </div>
              <template v-if="usage.limit > 0">
                <div class="row between" style="font-size: 12px; margin-top: 8px">
                  <span>用量 {{ formatNumber(usage.used) }} / {{ formatNumber(usage.limit) }} tokens</span>
                  <span class="mono">{{ usagePct }}%</span>
                </div>
                <div class="goalbar"><i :style="{ width: usagePct + '%' }"></i></div>
              </template>
              <div v-else class="muted" style="font-size: 12px; margin-top: 8px">未设置月度上限。</div>
              <div v-if="usage.by_purpose && usage.by_purpose.length" class="col" style="gap: 4px; margin-top: 10px">
                <div v-for="b in usage.by_purpose" :key="b.key" class="row between" style="font-size: 12px">
                  <span>{{ b.key }}</span><span class="mono muted">{{ b.calls }} 次 · {{ formatNumber(b.tokens_in + b.tokens_out) }} tokens</span>
                </div>
              </div>
            </template>
            <div v-else class="empty">暂无用量数据</div>
          </div>

          <div class="card" style="border-color: color-mix(in srgb, var(--sev-e) 35%, var(--line))">
            <div class="card-title">危险操作</div>
            <div class="muted" style="font-size: 12px; line-height: 1.65; margin-bottom: 10px">删除项目会把它移入回收站并从项目列表隐藏，项目下的文档、实体、审稿记录不再可访问。</div>
            <button class="btn danger" type="button" @click="deleteOpen = true"><Icon name="trash" :size="13" />删除项目</button>
          </div>
        </div>
      </div>
    </main>

    <Modal v-if="deleteOpen" title="删除项目" @close="deleteOpen = false">
      <div>确定删除项目「{{ form.name }}」吗？此操作会把项目及其所有文档移入回收站。</div>
      <template #footer>
        <button class="btn" type="button" @click="deleteOpen = false">取消</button>
        <button class="btn danger" type="button" @click="confirmDelete">删除项目</button>
      </template>
    </Modal>
  </div>
</template>
