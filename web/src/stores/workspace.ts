import { defineStore } from 'pinia'
import { api, ApiError } from '../api/client'
import type { Doc, DocNode, Entity, Finding, Foreshadowing, KindSpec, PlotView, Project, TreeNode } from '../api/types'
import { deleteDraft, getDraft, putDraft } from '../lib/drafts'
import type { LocalDraft } from '../lib/drafts'
import { countWords } from '../lib/words'
import { docToText, docsEqual, normalizeDocJson } from '../lib/blocks'
import { useUiStore } from './ui'

let specCache: KindSpec[] | null = null
async function loadSpecs(): Promise<KindSpec[]> {
  if (!specCache) {
    const res = await api.get<{ project_kinds: KindSpec[] }>('/meta')
    specCache = res.project_kinds
  }
  return specCache
}

export function flattenTree(nodes: TreeNode[]): TreeNode[] {
  const out: TreeNode[] = []
  const walk = (list: TreeNode[]) => {
    for (const n of list) {
      out.push(n)
      if (n.children && n.children.length) walk(n.children)
    }
  }
  walk(nodes || [])
  return out
}

export type SaveState = 'saved' | 'dirty' | 'saving' | 'offline' | 'conflict' | 'error'

export interface OpenDoc {
  doc: Doc
  baseRev: number
  dirty: boolean
  saving: boolean
  savedAt: string | null
  saveState: SaveState
  loaded: boolean
  editSeq: number
  draftRestored: boolean
  draftPending: boolean
}

export interface ConflictInfo {
  currentRev: number
  serverRev: number
  serverContent: DocNode
  serverText: string
  serverUpdatedAt: string
}

export interface DraftNotice {
  docId: string
  savedAt: number
  baseRev: number
  serverRev: number
  text: string
}

export interface MentionRow {
  entity: Entity
  count: number
}

export const useWorkspaceStore = defineStore('workspace', {
  state: () => ({
    projectId: '',
    project: null as Project | null,
    spec: null as KindSpec | null,
    tree: [] as TreeNode[],
    trash: [] as TreeNode[],
    trashLoaded: false,
    entities: [] as Entity[],
    opens: {} as Record<string, OpenDoc>,
    tabs: [] as string[],
    activeId: '',
    splitId: '',
    splitOn: false,
    rightTab: 'appear',
    binderCollapsed: false,
    metaExpanded: false,
    findings: {} as Record<string, Finding[]>,
    foreshadowing: [] as Foreshadowing[],
    plot: null as PlotView | null,
    conflicts: {} as Record<string, ConflictInfo>,
    draftNotices: {} as Record<string, DraftNotice>,
    eventSource: null as EventSource | null,
    resyncing: false,
    autosaveTimers: {} as Record<string, number>,
    draftTimers: {} as Record<string, number>,
    savesInFlight: {} as Record<string, Promise<boolean>>,
    failedNotices: {} as Record<string, number>,
    reloadSeq: 0,
    loaded: false,
    loading: false,
    loadError: '',
  }),
  getters: {
    flatDocs: (state): TreeNode[] => flattenTree(state.tree),
    activeEntry(state): OpenDoc | null {
      return state.activeId ? state.opens[state.activeId] || null : null
    },
    activeDoc(): Doc | null {
      const e = this.activeEntry
      return e ? e.doc : null
    },
    countsByStatus(state): Record<string, number> {
      const counts: Record<string, number> = { candidate: 0, open: 0, resolved: 0, dropped: 0 }
      for (const f of state.foreshadowing) counts[f.status] = (counts[f.status] || 0) + 1
      return counts
    },
  },
  actions: {
    async initProject(projectId: string) {
      this.disconnect()
      this.$reset()
      this.projectId = projectId
      this.loading = true
      this.loadError = ''
      try {
        const [specs, projRes, treeRes, entRes, fsRes] = await Promise.all([
          loadSpecs(),
          api.get<{ project: Project }>('/projects/' + projectId),
          api.get<{ items: TreeNode[] }>('/projects/' + projectId + '/tree'),
          api.get<{ items: Entity[] }>('/projects/' + projectId + '/entities'),
          api.get<{ items: Foreshadowing[] }>('/projects/' + projectId + '/foreshadowing'),
        ])
        if (this.projectId !== projectId) return
        this.project = projRes.project
        this.spec = specs.find((s) => s.kind === projRes.project.kind) || null
        this.tree = treeRes.items
        this.entities = entRes.items
        this.foreshadowing = fsRes.items
        this.rightTab = projRes.project.kind === 'game' ? 'validate' : 'appear'
        this.loaded = true
        this.connectEvents()
        if (projRes.project.kind === 'game') void this.refreshPlot()
      } catch (e: any) {
        if (this.projectId === projectId) this.loadError = e?.message || '加载项目失败'
      } finally {
        if (this.projectId === projectId) this.loading = false
      }
    },
    disconnect() {
      // Persist unsaved content before timers and the event stream are torn down.
      this.flushDirtyDrafts()
      this.disconnectEventsOnly()
      for (const k of Object.keys(this.autosaveTimers)) window.clearTimeout(this.autosaveTimers[k])
      for (const k of Object.keys(this.draftTimers)) window.clearTimeout(this.draftTimers[k])
      this.autosaveTimers = {}
      this.draftTimers = {}
    },
    flushDirtyDrafts(): number {
      let flushed = 0
      for (const [docId, entry] of Object.entries(this.opens)) {
        if (!entry || !entry.dirty || !entry.doc.content) continue
        const content = JSON.parse(JSON.stringify(entry.doc.content)) as DocNode
        void putDraft({ docId, baseRev: entry.baseRev, content, savedAt: Date.now() })
        flushed++
      }
      return flushed
    },
    // Flush drafts when the page is hidden or unloaded; the returned function unregisters.
    installDraftGuards(): () => void {
      if (typeof window === 'undefined') return () => {}
      const flush = () => {
        this.flushDirtyDrafts()
      }
      const onVisibility = () => {
        if (typeof document !== 'undefined' && document.visibilityState === 'hidden') flush()
      }
      const onBeforeUnload = (event: BeforeUnloadEvent) => {
        flush()
        if (Object.values(this.opens).some((entry) => entry.dirty || entry.saving)) {
          event.preventDefault()
          event.returnValue = ''
        }
      }
      window.addEventListener('beforeunload', onBeforeUnload)
      window.addEventListener('pagehide', flush)
      if (typeof document !== 'undefined') document.addEventListener('visibilitychange', onVisibility)
      return () => {
        window.removeEventListener('beforeunload', onBeforeUnload)
        window.removeEventListener('pagehide', flush)
        if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisibility)
      }
    },
    connectEvents() {
      this.disconnectEventsOnly()
      if (typeof EventSource === 'undefined' || !this.projectId) return
      const es = new EventSource('/api/v1/projects/' + this.projectId + '/events')
      es.onopen = () => {
        // EventSource replays nothing after a reconnect, so re-pull the lists once connected.
        void this.resyncAll()
      }
      es.onmessage = (e) => {
        let ev: any
        try {
          ev = JSON.parse(e.data)
        } catch {
          return
        }
        this.handleEvent(ev)
      }
      this.eventSource = es
    },
    disconnectEventsOnly() {
      if (this.eventSource) {
        this.eventSource.close()
        this.eventSource = null
      }
    },
    handleEvent(ev: any) {
      const ui = useUiStore()
      const type = ev?.type
      if (!type) return
      if (type === 'analysis.completed' || type === 'analysis.failed' || type === 'analysis.cancelled' || type === 'summary.completed') {
        void this.refreshTree()
        void this.refreshEntities()
        void this.refreshForeshadowing()
        if (this.project?.kind === 'game') void this.refreshPlot()
        if (ev.document_id && this.tabs.includes(ev.document_id)) void this.refreshFindings(ev.document_id)
        if (type === 'analysis.failed') this.notifyFailure(ev, 'AI 抽取失败：' + (ev.message || '请检查模型档案配置'))
      } else if (type === 'entities.changed') {
        void this.refreshEntities()
      } else if (type === 'foreshadowing.changed') {
        void this.refreshForeshadowing()
      } else if (type === 'review.completed') {
        if (ev.document_id) void this.refreshFindings(ev.document_id)
        void this.refreshTree()
      } else if (type === 'job.updated' && ev.status === 'failed') {
        if (ev.kind === 'review' || ev.kind === 'art_prompt') ui.toast('AI 任务失败（' + ev.kind + '），请检查模型档案或用量', 'error', 4500)
        if (ev.document_id && this.tabs.includes(ev.document_id)) void this.refreshFindings(ev.document_id)
      }
    },
    notifyFailure(ev: any, text: string) {
      const key = String(ev?.job_id || '') || String(ev?.document_id || '') + '@' + String(ev?.rev ?? '')
      const now = Date.now()
      for (const k of Object.keys(this.failedNotices)) {
        if (now - this.failedNotices[k] > 60000) delete this.failedNotices[k]
      }
      if (this.failedNotices[key] && now - this.failedNotices[key] < 30000) return
      this.failedNotices[key] = now
      useUiStore().toast(text, 'error', 5000)
    },
    // Full re-pull after an SSE (re)connect: lists and per-tab findings, never the open buffers.
    async resyncAll() {
      const projectId = this.projectId
      if (!projectId || this.resyncing) return
      this.resyncing = true
      try {
        await Promise.all([
          this.refreshTree(),
          this.refreshEntities(),
          this.refreshForeshadowing(),
          this.refreshPlot(),
        ])
        if (this.projectId !== projectId) return
        const ids = new Set<string>(this.tabs)
        if (this.splitId) ids.add(this.splitId)
        for (const id of ids) void this.refreshFindings(id)
      } finally {
        this.resyncing = false
      }
    },
    // Mirror server analysis state onto open buffers without touching their content.
    syncOpenAnalysisState() {
      for (const node of this.flatDocs) {
        const entry = this.opens[node.id]
        if (!entry) continue
        entry.doc.analysis_state = node.analysis_state
        entry.doc.analyzed_rev = node.analyzed_rev
      }
    },
    async refreshTree() {
      const projectId = this.projectId
      if (!projectId) return
      try {
        const res = await api.get<{ items: TreeNode[] }>('/projects/' + projectId + '/tree')
        if (this.projectId !== projectId) return
        this.tree = res.items
        this.syncOpenAnalysisState()
        if (this.trashLoaded) void this.loadTrash()
      } catch {
        // keep current tree
      }
    },
    async loadTrash() {
      const projectId = this.projectId
      if (!projectId) return
      try {
        const res = await api.get<{ items: TreeNode[] }>('/projects/' + projectId + '/tree?trash=1')
        if (this.projectId !== projectId) return
        this.trash = res.items
        this.trashLoaded = true
      } catch {
        // ignore
      }
    },
    async refreshEntities() {
      const projectId = this.projectId
      if (!projectId) return
      try {
        const res = await api.get<{ items: Entity[] }>('/projects/' + projectId + '/entities')
        if (this.projectId !== projectId) return
        this.entities = res.items
      } catch {
        // ignore
      }
    },
    async refreshForeshadowing() {
      const projectId = this.projectId
      if (!projectId) return
      try {
        const res = await api.get<{ items: Foreshadowing[] }>('/projects/' + projectId + '/foreshadowing')
        if (this.projectId !== projectId) return
        this.foreshadowing = res.items
      } catch {
        // ignore
      }
    },
    async refreshFindings(docId: string) {
      if (!docId) return
      const projectId = this.projectId
      try {
        const res = await api.get<{ items: Finding[] }>('/documents/' + docId + '/findings')
        if (this.projectId !== projectId) return
        this.findings[docId] = res.items
      } catch {
        // ignore
      }
    },
    async refreshPlot() {
      const projectId = this.projectId
      if (!projectId || this.project?.kind !== 'game') return
      try {
        const plot = await api.get<PlotView>('/projects/' + projectId + '/plot')
        if (this.projectId !== projectId) return
        this.plot = plot
      } catch {
        // ignore
      }
    },
    async runValidatePlot() {
      try {
        this.plot = await api.post<PlotView>('/projects/' + this.projectId + '/plot/validate')
        if (this.activeId) void this.refreshFindings(this.activeId)
        void this.refreshTree()
      } catch (e: any) {
        useUiStore().toast(e?.message || '校验失败', 'error')
      }
    },
    findNode(docId: string): TreeNode | null {
      return this.flatDocs.find((n) => n.id === docId) || null
    },
    updateTreeNode(docId: string, fn: (n: TreeNode) => void) {
      const walk = (nodes: TreeNode[]) => {
        for (const n of nodes) {
          if (n.id === docId) fn(n)
          if (n.children && n.children.length) walk(n.children)
        }
      }
      walk(this.tree)
    },
    countText(content: DocNode | undefined | null): number {
      const text = docToText(content)
      return countWords(text, this.project ? this.project.settings.count_punctuation : true)
    },
    // Applies a stored draft on top of a freshly loaded document. Both base-rev branches
    // keep the draft as the editable buffer; an older base rev opens as a conflict.
    applyLocalDraft(entry: OpenDoc, serverDoc: any, draft: LocalDraft | null) {
      if (!draft || !draft.content) return
      const docId = entry.doc.id
      if (docsEqual(draft.content, entry.doc.content)) {
        void deleteDraft(docId)
        return
      }
      const draftContent = normalizeDocJson(draft.content)
      entry.doc.content = draftContent
      entry.doc.word_count = this.countText(draftContent)
      entry.editSeq++
      entry.draftRestored = true
      this.draftNotices[docId] = {
        docId,
        savedAt: draft.savedAt,
        baseRev: draft.baseRev,
        serverRev: serverDoc.current_rev,
        text: docToText(draftContent),
      }
      entry.dirty = true
      if (draft.baseRev === serverDoc.current_rev) {
        entry.saveState = 'dirty'
        this.scheduleAutosave(docId)
        return
      }
      entry.baseRev = draft.baseRev
      entry.saveState = 'conflict'
      this.conflicts[docId] = {
        currentRev: serverDoc.current_rev,
        serverRev: serverDoc.current_rev,
        serverContent: normalizeDocJson(serverDoc.content),
        serverText: docToText(serverDoc.content),
        serverUpdatedAt: serverDoc.updated_at,
      }
    },
    async openDoc(docId: string, opts: { activate?: boolean; forceReload?: boolean } = {}): Promise<OpenDoc | null> {
      if (!this.tabs.includes(docId)) this.tabs.push(docId)
      if (opts.activate !== false) this.activeId = docId
      if (this.opens[docId] && !opts.forceReload) return this.opens[docId]
      try {
        const res = await api.get<{ document: any }>('/documents/' + docId)
        const d = res.document
        const doc: Doc = { ...d, content: normalizeDocJson(d.content), meta: d.meta || {} }
        const entry: OpenDoc = {
          doc,
          baseRev: d.current_rev,
          dirty: false,
          saving: false,
          savedAt: d.updated_at,
          saveState: 'saved',
          loaded: true,
          editSeq: 0,
          draftRestored: false,
          draftPending: true,
        }
        this.opens[docId] = entry
        const live = this.opens[docId]
        if (!this.findings[docId]) void this.refreshFindings(docId)
        const draft = await getDraft(docId)
        if (this.opens[docId] === live) {
          // Editors stay locked while draftPending is true, so the restored text can never
          // be replaced by a document the editor mounted before the draft arrived.
          try {
            if (live.editSeq === 0) this.applyLocalDraft(live, d, draft)
          } catch {
            // A corrupt local draft must never block opening the server document.
          } finally {
            live.draftPending = false
          }
        }
        return live
      } catch (e: any) {
        useUiStore().toast(e?.message || '打开文档失败', 'error')
        return null
      }
    },
    updateContent(docId: string, content: DocNode, text: string) {
      const entry = this.opens[docId]
      if (!entry) return
      entry.doc.content = content
      entry.doc.word_count = countWords(text, this.project ? this.project.settings.count_punctuation : true)
      entry.dirty = true
      entry.editSeq++
      entry.draftRestored = false
      if (entry.saveState !== 'conflict') entry.saveState = 'dirty'
      this.scheduleDraft(docId)
      this.scheduleAutosave(docId)
    },
    scheduleDraft(docId: string) {
      const prior = this.draftTimers[docId]
      if (prior) window.clearTimeout(prior)
      this.draftTimers[docId] = window.setTimeout(() => {
        const entry = this.opens[docId]
        if (!entry || !entry.doc.content) return
        const plain = JSON.parse(JSON.stringify(entry.doc.content))
        void putDraft({ docId, baseRev: entry.baseRev, content: plain, savedAt: Date.now() })
      }, 150)
    },
    scheduleAutosave(docId: string, delay = 800) {
      const ui = useUiStore()
      const prior = this.autosaveTimers[docId]
      if (prior) window.clearTimeout(prior)
      if (!ui.autoSaveOn) return
      this.autosaveTimers[docId] = window.setTimeout(() => {
        void this.saveDoc(docId)
      }, delay)
    },
    clearAutosave(docId: string) {
      const t = this.autosaveTimers[docId]
      if (t) window.clearTimeout(t)
      delete this.autosaveTimers[docId]
    },
    async saveDoc(
      docId: string,
      opts: { force?: boolean; contentOverride?: DocNode; baseRevOverride?: number } = {},
    ): Promise<boolean> {
      if (!this.opens[docId]) return false
      const pending = this.savesInFlight[docId]
      if (pending) {
        // A save is already running: share its result unless this call carries new content.
        if (opts.contentOverride || opts.baseRevOverride !== undefined) await pending.catch(() => false)
        else return pending
      }
      const entry = this.opens[docId]
      if (!entry || entry.saving) return false
      const run = this.performSave(docId, entry, opts)
      this.savesInFlight[docId] = run
      try {
        return await run
      } finally {
        if (this.savesInFlight[docId] === run) delete this.savesInFlight[docId]
      }
    },
    // Waits for (and retries once) in-flight saves until the buffer is clean again.
    async ensureSaved(docId: string, attempts = 2): Promise<boolean> {
      for (let i = 0; i < attempts; i++) {
        const entry = this.opens[docId]
        if (!entry) return false
        const pending = this.savesInFlight[docId]
        if (pending) await pending.catch(() => false)
        const current = this.opens[docId]
        if (!current) return false
        if (current.saveState === 'conflict') return false
        if (!current.dirty) return true
        await this.saveDoc(docId, { force: true })
        const after = this.opens[docId]
        if (!after) return false
        if (!after.dirty && !after.saving) return true
      }
      return false
    },
    // Shared AI preflight: wait for in-flight saves, then hand over only a clean entry
    // (fresh baseRev) so assist/free calls cannot race the autosave into a 409.
    async ensureAiReady(docId: string): Promise<OpenDoc | null> {
      const entry = this.opens[docId]
      if (!entry || entry.saveState === 'conflict') return null
      if (entry.dirty || entry.saving) {
        const ok = await this.ensureSaved(docId)
        if (!ok) return null
      }
      const current = this.opens[docId]
      if (!current || current.dirty || current.saving || current.saveState === 'conflict') return null
      return current
    },
    async performSave(
      docId: string,
      entry: OpenDoc,
      opts: { force?: boolean; contentOverride?: DocNode; baseRevOverride?: number },
    ): Promise<boolean> {
      if (opts.contentOverride) {
        entry.doc.content = opts.contentOverride
        entry.doc.word_count = this.countText(opts.contentOverride)
        entry.editSeq++
      }
      if (!entry.dirty && !opts.force && !opts.contentOverride) return false
      if (entry.saveState === 'conflict' && opts.baseRevOverride === undefined) return false
      this.clearAutosave(docId)
      const seq = entry.editSeq
      const sentContent = entry.doc.content || normalizeDocJson(null)
      const baseRev = opts.baseRevOverride ?? entry.baseRev
      entry.saving = true
      if (entry.saveState !== 'conflict' || opts.baseRevOverride !== undefined) entry.saveState = 'saving'
      try {
        const res = await api.put<any>('/documents/' + docId, { base_rev: baseRev, content: sentContent })
        if (!res.unchanged) {
          entry.doc.current_rev = res.rev
          entry.doc.word_count = res.word_count
          entry.doc.analysis_state = res.analysis_state || 'idle'
          entry.doc.updated_at = res.updated_at
          this.updateTreeNode(docId, (n) => {
            n.word_count = res.word_count
            n.current_rev = res.rev
            n.analysis_state = res.analysis_state || n.analysis_state
            n.updated_at = res.updated_at
          })
        }
        entry.baseRev = res.rev
        entry.savedAt = new Date().toISOString()
        if (entry.editSeq === seq) {
          entry.dirty = false
          entry.saveState = 'saved'
          void deleteDraft(docId)
        } else {
          entry.dirty = true
          entry.saveState = 'dirty'
          this.scheduleAutosave(docId)
        }
        if (this.conflicts[docId] && opts.baseRevOverride !== undefined) {
          delete this.conflicts[docId]
          delete this.draftNotices[docId]
          void deleteDraft(docId)
        }
        void this.refreshFindings(docId)
        return true
      } catch (e: any) {
        if (e instanceof ApiError && e.status === 409) {
          entry.saveState = 'conflict'
          try {
            const server = await api.get<{ document: any }>('/documents/' + docId)
            const sd = server.document
            const sContent = normalizeDocJson(sd.content)
            this.conflicts[docId] = {
              currentRev: sd.current_rev,
              serverRev: sd.current_rev,
              serverContent: sContent,
              serverText: docToText(sContent),
              serverUpdatedAt: sd.updated_at,
            }
            this.updateTreeNode(docId, (n) => {
              n.current_rev = sd.current_rev
              n.updated_at = sd.updated_at
            })
          } catch {
            // ignore
          }
        } else if (e instanceof ApiError && e.status === 0) {
          entry.saveState = 'offline'
          this.scheduleAutosave(docId, 3000)
        } else {
          entry.saveState = 'error'
          useUiStore().toast('保存失败：' + (e?.message || '未知错误'), 'error')
        }
        return false
      } finally {
        entry.saving = false
      }
    },
    async resolveConflict(docId: string, mode: 'mine' | 'theirs' | 'merged', mergedContent?: DocNode) {
      const entry = this.opens[docId]
      const conflict = this.conflicts[docId]
      if (!entry || !conflict) return
      if (mode === 'theirs') {
        try {
          const server = await api.get<{ document: any }>('/documents/' + docId)
          const sd = server.document
          const sContent = normalizeDocJson(sd.content)
          entry.doc.content = sContent
          entry.doc.current_rev = sd.current_rev
          entry.doc.word_count = sd.word_count
          entry.doc.updated_at = sd.updated_at
          entry.doc.analysis_state = sd.analysis_state
          entry.baseRev = sd.current_rev
          entry.savedAt = sd.updated_at
          entry.dirty = false
          entry.saveState = 'saved'
          entry.editSeq++
          delete this.conflicts[docId]
          delete this.draftNotices[docId]
          void deleteDraft(docId)
          this.updateTreeNode(docId, (n) => {
            n.word_count = sd.word_count
            n.current_rev = sd.current_rev
            n.updated_at = sd.updated_at
          })
          this.reloadSeq++
        } catch (e: any) {
          useUiStore().toast(e?.message || '获取服务端版本失败', 'error')
        }
        return
      }
      if (mode === 'mine') {
        await this.saveDoc(docId, { force: true, contentOverride: entry.doc.content, baseRevOverride: conflict.serverRev })
        return
      }
      if (mode === 'merged' && mergedContent) {
        const ok = await this.saveDoc(docId, { force: true, contentOverride: mergedContent, baseRevOverride: conflict.serverRev })
        if (ok) this.reloadSeq++
      }
    },
    clearDocTimers(docId: string) {
      this.clearAutosave(docId)
      const draftTimer = this.draftTimers[docId]
      if (draftTimer) window.clearTimeout(draftTimer)
      delete this.draftTimers[docId]
    },
    async closeTab(docId: string) {
      const entry = this.opens[docId]
      if (entry && (entry.dirty || entry.saving)) {
        const seq = entry.editSeq
        const ok = await this.ensureSaved(docId)
        const after = this.opens[docId]
        if (!after) return
        if (after.saveState === 'conflict') {
          useUiStore().toast('当前文档存在版本冲突，请先解决后再关闭', 'error')
          return
        }
        if (after.dirty || after.saving) {
          if (after.saveState === 'offline') {
            useUiStore().toast('网络不可用，文档未保存，无法关闭（本地草稿已保留）', 'error')
          } else if (after.saveState === 'error') {
            useUiStore().toast('保存失败，文档未保存，无法关闭', 'error')
          } else if (after.editSeq !== seq) {
            useUiStore().toast('保存期间有新的输入，标签页保持打开', 'info')
          } else {
            useUiStore().toast('当前文档尚未保存成功，无法关闭', 'error')
          }
          return
        }
        // Input that arrived while the save was in flight keeps the tab open on purpose.
        if (after.editSeq !== seq) {
          useUiStore().toast('保存期间有新的输入，标签页保持打开', 'info')
          return
        }
        if (!ok) {
          useUiStore().toast('当前文档尚未保存成功，无法关闭', 'error')
          return
        }
      }
      this.clearDocTimers(docId)
      const idx = this.tabs.indexOf(docId)
      if (idx >= 0) this.tabs.splice(idx, 1)
      delete this.opens[docId]
      delete this.findings[docId]
      delete this.conflicts[docId]
      delete this.draftNotices[docId]
      if (this.splitId === docId) {
        this.splitId = ''
        this.splitOn = false
      }
      if (this.activeId === docId) {
        const next = this.tabs[Math.max(0, idx - 1)]
        this.activeId = next || ''
        if (this.activeId) void this.openDoc(this.activeId)
      }
    },
    // Clicking the inactive split pane focuses it by swapping the two panes, so the same
    // document is never mounted twice (two editors would overwrite each other's buffer).
    focusPane(docId: string) {
      if (!docId || docId === this.activeId) return
      if (this.splitOn && this.splitId && docId === this.splitId) {
        const previous = this.activeId
        this.activeId = docId
        this.splitId = previous && previous !== docId ? previous : ''
        if (!this.findings[docId]) void this.refreshFindings(docId)
        return
      }
      this.setActive(docId)
    },
    setActive(docId: string) {
      this.activeId = docId
      if (!this.findings[docId]) void this.refreshFindings(docId)
    },
    async createDoc(kind: string, parentId?: string | null, title?: string): Promise<Doc | null> {
      if (!this.project) return null
      let pid = parentId || null
      if (!pid && kind === 'chapter') {
        const vol = this.tree.find((n) => n.kind === 'volume')
        if (vol) pid = vol.id
        else {
          const created = await api.post<{ document: any }>('/documents', { project_id: this.projectId, kind: 'volume', title: '第一卷' })
          pid = created.document.id
        }
      }
      if (!pid && kind === 'scene') {
        const plotDoc = this.tree.find((n) => n.kind === 'plot')
        if (plotDoc) pid = plotDoc.id
        else {
          const created = await api.post<{ document: any }>('/documents', { project_id: this.projectId, kind: 'plot', title: '主线' })
          pid = created.document.id
        }
      }
      let t = title
      if (!t) {
        if (kind === 'chapter') {
          const count = this.flatDocs.filter((n) => n.kind === 'chapter').length
          t = '第 ' + (count + 1) + ' 章'
        } else if (kind === 'scene') {
          const count = this.flatDocs.filter((n) => n.kind === 'scene').length
          t = '新场景 ' + (count + 1)
        } else {
          const dk = this.spec?.doc_kinds.find((d) => d.kind === kind)
          t = dk ? dk.label : '未命名'
        }
      }
      try {
        const res = await api.post<{ document: any }>('/documents', {
          project_id: this.projectId,
          parent_id: pid,
          kind,
          title: t,
        })
        await this.refreshTree()
        const docId = res.document.id
        await this.openDoc(docId)
        if (this.project.kind === 'game') void this.refreshPlot()
        return res.document
      } catch (e: any) {
        useUiStore().toast(e?.message || '新建文档失败', 'error')
        return null
      }
    },
    async renameDoc(docId: string, title: string) {
      try {
        const res = await api.patch<{ document: any }>('/documents/' + docId + '/meta', { title })
        this.updateTreeNode(docId, (n) => {
          n.title = res.document.title
          n.meta = res.document.meta
        })
        const entry = this.opens[docId]
        if (entry) {
          entry.doc.title = res.document.title
          entry.doc.meta = res.document.meta
        }
      } catch (e: any) {
        useUiStore().toast(e?.message || '重命名失败', 'error')
      }
    },
    async updateMeta(docId: string, patch: Record<string, any>) {
      try {
        const res = await api.patch<{ document: any }>('/documents/' + docId + '/meta', { meta: patch })
        const entry = this.opens[docId]
        if (entry) entry.doc.meta = res.document.meta || {}
        this.updateTreeNode(docId, (n) => {
          n.meta = res.document.meta || {}
        })
        if (this.project?.kind === 'game') {
          void this.refreshPlot()
          void this.refreshFindings(docId)
        }
        return true
      } catch (e: any) {
        useUiStore().toast(e?.message || '保存元信息失败', 'error')
        return false
      }
    },
    async moveDoc(docId: string, parentId: string | null, beforeId?: string | null, afterId?: string | null) {
      try {
        const res = await api.post<{ document: any }>('/documents/' + docId + '/move', {
          parent_id: parentId,
          before_id: beforeId || null,
          after_id: afterId || null,
        })
        const entry = this.opens[docId]
        if (entry) {
          entry.doc.parent_id = res.document.parent_id
          entry.doc.sort_key = res.document.sort_key
          entry.doc.path = res.document.path
        }
        await this.refreshTree()
        if (this.project?.kind === 'game') void this.refreshPlot()
      } catch (e: any) {
        useUiStore().toast(e?.message || '移动失败', 'error')
      }
    },
    async deleteDoc(docId: string) {
      try {
        await api.del('/documents/' + docId)
        this.clearDocTimers(docId)
        const idx = this.tabs.indexOf(docId)
        if (idx >= 0) this.tabs.splice(idx, 1)
        delete this.opens[docId]
        delete this.findings[docId]
        delete this.conflicts[docId]
        void deleteDraft(docId)
        if (this.splitId === docId) {
          this.splitId = ''
          this.splitOn = false
        }
        if (this.activeId === docId) {
          this.activeId = this.tabs.length ? this.tabs[Math.max(0, idx - 1)] : ''
          if (this.activeId) void this.openDoc(this.activeId)
        }
        await this.refreshTree()
        if (this.trashLoaded) void this.loadTrash()
        if (this.project?.kind === 'game') void this.refreshPlot()
      } catch (e: any) {
        useUiStore().toast(e?.message || '删除失败', 'error')
      }
    },
    async untrashDoc(docId: string) {
      try {
        await api.post('/documents/' + docId + '/untrash')
        await this.refreshTree()
        await this.loadTrash()
      } catch (e: any) {
        useUiStore().toast(e?.message || '恢复失败', 'error')
      }
    },
    async snapshot(docId: string, label: string): Promise<boolean> {
      const entry = this.opens[docId]
      if (!entry) return false
      if (entry.dirty || entry.saving) {
        const ok = await this.ensureSaved(docId)
        const after = this.opens[docId]
        if (!after || !ok || after.dirty || after.saving) {
          useUiStore().toast('当前文档仍有未保存的新内容，请先保存后再打快照', 'error')
          return false
        }
      }
      try {
        const current = this.opens[docId] || entry
        const res = await api.post<any>('/documents/' + docId + '/snapshots', { label })
        current.baseRev = res.rev
        current.doc.current_rev = res.rev
        current.savedAt = res.updated_at
        this.updateTreeNode(docId, (n) => {
          n.current_rev = res.rev
        })
        useUiStore().toast('已打快照：' + label, 'success')
        return true
      } catch (e: any) {
        useUiStore().toast(e?.message || '快照失败', 'error')
        return false
      }
    },
    async analyzeDoc(docId: string) {
      try {
        await api.post('/documents/' + docId + '/analyze')
        const entry = this.opens[docId]
        if (entry) entry.doc.analysis_state = 'queued'
        this.updateTreeNode(docId, (n) => {
          n.analysis_state = 'queued'
        })
        useUiStore().toast('已加入分析队列', 'success')
      } catch (e: any) {
        useUiStore().toast(e?.message || '加入队列失败', 'error')
      }
    },
    async runReview(docId: string, groups?: string[]) {
      try {
        await api.post('/ai/review', { document_id: docId, groups: groups || [] })
        useUiStore().toast('审稿任务已加入队列', 'success')
      } catch (e: any) {
        useUiStore().toast(e?.message || '发起审稿失败', 'error')
      }
    },
    async patchForeshadowing(id: string, patch: Record<string, any>) {
      try {
        const res = await api.patch<{ foreshadowing: Foreshadowing }>('/foreshadowing/' + id, patch)
        const idx = this.foreshadowing.findIndex((f) => f.id === id)
        if (idx >= 0) this.foreshadowing[idx] = res.foreshadowing
        return res.foreshadowing
      } catch (e: any) {
        useUiStore().toast(e?.message || '更新伏笔失败', 'error')
        return null
      }
    },
    openSplit(docId?: string) {
      let target = docId || ''
      if (!target) {
        const candidates = this.tabs.filter((t) => t !== this.activeId)
        target = candidates[0] || ''
      }
      if (!target) {
        const other = this.flatDocs.find((d) => d.kind === 'chapter' || d.kind === 'scene' || d.kind === 'character' || d.kind === 'world')
        if (other) {
          target = other.id
          void this.openDoc(target, { activate: false })
        }
      }
      if (!target) {
        useUiStore().toast('没有可并排打开的文档', 'info')
        return
      }
      if (target === this.activeId) {
        useUiStore().toast('请先打开另一个文档后再分屏', 'info')
        return
      }
      this.splitId = target
      this.splitOn = true
    },
  },
})
