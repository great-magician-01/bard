// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import type { DocNode } from '../api/types'

const { apiMock, draftMock } = vi.hoisted(() => ({
  apiMock: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    patch: vi.fn(),
    del: vi.fn(),
  },
  draftMock: {
    getDraft: vi.fn(),
    putDraft: vi.fn(),
    deleteDraft: vi.fn(),
  },
}))

vi.mock('../api/client', () => {
  class ApiError extends Error {
    status: number
    code: string
    data: unknown
    constructor(status: number, code: string, message: string, data?: unknown) {
      super(message)
      this.status = status
      this.code = code
      this.data = data
    }
  }
  return { api: apiMock, ApiError, streamSSE: vi.fn() }
})
vi.mock('../lib/drafts', () => draftMock)

import { ApiError } from '../api/client'
import { docToText } from '../lib/blocks'
import { useUiStore } from './ui'
import { useWorkspaceStore } from './workspace'

const serverContent: DocNode = {
  type: 'doc',
  content: [{ type: 'paragraph', attrs: { block_id: 'b1' }, content: [{ type: 'text', text: '服务端正文' }] }],
}
const draftContent: DocNode = {
  type: 'doc',
  content: [{ type: 'paragraph', attrs: { block_id: 'b1' }, content: [{ type: 'text', text: '本地草稿正文' }] }],
}

function documentPayload(rev = 3, content: DocNode = serverContent) {
  return {
    document: {
      id: 'd1',
      project_id: 'p1',
      parent_id: null,
      kind: 'chapter',
      title: '第一章',
      content,
      meta: {},
      current_rev: rev,
      word_count: 5,
      analysis_state: 'idle',
      analyzed_rev: 0,
      updated_at: '2026-01-01T00:00:00.000Z',
    },
  }
}

function saveResponse(rev = 4) {
  return { rev, word_count: 6, analysis_state: 'idle', updated_at: '2026-01-01T00:00:01.000Z' }
}

function projectPayload(id: string) {
  return {
    id,
    name: id,
    kind: 'novel',
    settings: {
      daily_goal: 2000,
      art_style_anchor: '',
      ai_monthly_token_limit: 0,
      count_punctuation: true,
      review_prose: false,
    },
    stats: {
      units: 0,
      word_count: 0,
      open_findings: 0,
      today_words: 0,
      daily_goal: 2000,
      endings: 0,
      rule_findings: 0,
    },
    created_at: '2026-01-01T00:00:00.000Z',
    updated_at: '2026-01-01T00:00:00.000Z',
  }
}

function defaultGet(path: string): Promise<any> {
  if (path === '/documents/d1') return Promise.resolve(documentPayload())
  if (path === '/documents/d1/findings') return Promise.resolve({ items: [] })
  if (path.startsWith('/projects/p1/tree')) return Promise.resolve({ items: [] })
  if (path.startsWith('/projects/p1/entities')) return Promise.resolve({ items: [] })
  if (path.startsWith('/projects/p1/foreshadowing')) return Promise.resolve({ items: [] })
  return Promise.resolve({ items: [] })
}

async function openDraft() {
  const ws = useWorkspaceStore()
  const entry = await ws.openDoc('d1')
  expect(entry).toBeTruthy()
  return { ws, entry: entry as NonNullable<typeof entry> }
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  draftMock.getDraft.mockResolvedValue(null)
  draftMock.putDraft.mockResolvedValue(undefined)
  draftMock.deleteDraft.mockResolvedValue(undefined)
  apiMock.get.mockImplementation(defaultGet)
  apiMock.post.mockResolvedValue({})
  apiMock.put.mockResolvedValue(saveResponse())
  useUiStore().autoSaveOn = false
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('local draft hydration', () => {
  it('keeps the document locked until an equal-base-rev draft is applied', async () => {
    let releaseDraft: ((value: any) => void) | null = null
    draftMock.getDraft.mockReturnValue(
      new Promise((resolve) => {
        releaseDraft = resolve
      }),
    )
    const ws = useWorkspaceStore()
    const opening = ws.openDoc('d1')
    await vi.waitFor(() => {
      expect(ws.opens.d1).toBeTruthy()
    })
    // Editors must not mount (and cannot overwrite) while draftPending is still true.
    expect(ws.opens.d1.draftPending).toBe(true)
    expect(docToText(ws.opens.d1.doc.content)).toBe('服务端正文')
    releaseDraft!({ docId: 'd1', baseRev: 3, content: draftContent, savedAt: 1000 })
    const entry = await opening
    expect(entry?.draftPending).toBe(false)
    expect(docToText(entry?.doc.content)).toBe('本地草稿正文')
    expect(entry?.dirty).toBe(true)
    expect(entry?.saveState).toBe('dirty')
    expect(ws.draftNotices.d1?.serverRev).toBe(3)
  })

  it('applies an older-base-rev draft and opens it as a conflict', async () => {
    draftMock.getDraft.mockResolvedValue({ docId: 'd1', baseRev: 2, content: draftContent, savedAt: 2000 })
    const ws = useWorkspaceStore()
    const entry = await ws.openDoc('d1')
    expect(entry?.draftPending).toBe(false)
    expect(entry?.baseRev).toBe(2)
    expect(entry?.saveState).toBe('conflict')
    expect(docToText(entry?.doc.content)).toBe('本地草稿正文')
    expect(ws.conflicts.d1?.serverRev).toBe(3)
    expect(ws.conflicts.d1?.serverText).toBe('服务端正文')
  })
})

describe('draft persistence on teardown', () => {
  it('flushes dirty buffers before disconnect clears timers', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    expect(draftMock.putDraft).not.toHaveBeenCalled()
    ws.disconnect()
    expect(draftMock.putDraft).toHaveBeenCalledTimes(1)
    expect(draftMock.putDraft.mock.calls[0][0]).toMatchObject({ docId: 'd1', baseRev: 3 })
    expect(ws.autosaveTimers).toEqual({})
    expect(ws.draftTimers).toEqual({})
  })

  it('flushes on beforeunload until the guard is uninstalled', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    const uninstall = ws.installDraftGuards()
    const event = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(event)
    expect(event.defaultPrevented).toBe(true)
    expect(draftMock.putDraft).toHaveBeenCalledTimes(1)
    uninstall()
    draftMock.putDraft.mockClear()
    window.dispatchEvent(new Event('beforeunload'))
    expect(draftMock.putDraft).not.toHaveBeenCalled()
  })
})

describe('save coordination', () => {
  it('shares an in-flight save instead of returning a false failure', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    let release: ((value: any) => void) | null = null
    apiMock.put.mockReturnValueOnce(
      new Promise((resolve) => {
        release = resolve
      }),
    )
    const first = ws.saveDoc('d1', { force: true })
    expect(ws.opens.d1.saving).toBe(true)
    const second = ws.saveDoc('d1', { force: true })
    expect(apiMock.put).toHaveBeenCalledTimes(1)
    release!(saveResponse(4))
    await expect(first).resolves.toBe(true)
    await expect(second).resolves.toBe(true)
    expect(ws.opens.d1.saving).toBe(false)
    expect(ws.opens.d1.baseRev).toBe(4)
  })

  it('keeps the tab open when new input lands while the close save is in flight', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '第一版')
    const seq = ws.opens.d1.editSeq
    let release: ((value: any) => void) | null = null
    apiMock.put.mockReturnValueOnce(
      new Promise((resolve) => {
        release = resolve
      }),
    )
    const closing = ws.closeTab('d1')
    await vi.waitFor(() => {
      expect(apiMock.put).toHaveBeenCalledTimes(1)
    })
    ws.updateContent('d1', draftContent, '第二版')
    expect(ws.opens.d1.editSeq).toBe(seq + 1)
    release!(saveResponse(4))
    await closing
    expect(ws.tabs).toContain('d1')
    expect(ws.opens.d1).toBeTruthy()
    expect(useUiStore().toasts.some((t) => t.text.includes('新的输入'))).toBe(true)
  })

  it('does not snapshot while the buffer is still dirty after a failed save', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    apiMock.put.mockRejectedValue(new ApiError(0, 'network_error', '网络不可用'))
    const ok = await ws.snapshot('d1', '初稿')
    expect(ok).toBe(false)
    expect(apiMock.post).not.toHaveBeenCalled()
    expect(useUiStore().toasts.some((t) => t.text.includes('未保存的新内容'))).toBe(true)
  })

  it('reports the offline failure instead of "new input" when closing', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    apiMock.put.mockRejectedValue(new ApiError(0, 'network_error', '网络不可用'))
    await ws.closeTab('d1')
    const texts = useUiStore().toasts.map((t) => t.text)
    expect(ws.tabs).toContain('d1')
    expect(texts.some((t) => t.includes('网络不可用，文档未保存'))).toBe(true)
    expect(texts.some((t) => t.includes('新的输入'))).toBe(false)
  })

  it('reports a real save error instead of "new input" when closing', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    apiMock.put.mockRejectedValue(new ApiError(500, 'internal', '服务异常'))
    await ws.closeTab('d1')
    const texts = useUiStore().toasts.map((t) => t.text)
    expect(ws.tabs).toContain('d1')
    expect(texts.some((t) => t.includes('保存失败，文档未保存'))).toBe(true)
    expect(texts.some((t) => t.includes('新的输入'))).toBe(false)
  })

  it('keeps conflict messaging separate when closing', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    ws.opens.d1.saveState = 'conflict'
    await ws.closeTab('d1')
    const texts = useUiStore().toasts.map((t) => t.text)
    expect(ws.tabs).toContain('d1')
    expect(texts.some((t) => t.includes('版本冲突'))).toBe(true)
    expect(texts.some((t) => t.includes('新的输入'))).toBe(false)
  })

  it('waits for the in-flight save before handing a clean doc to AI', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    let release: ((value: any) => void) | null = null
    apiMock.put.mockReturnValueOnce(
      new Promise((resolve) => {
        release = resolve
      }),
    )
    const ready = ws.ensureAiReady('d1')
    expect(ws.opens.d1.saving).toBe(true)
    release!(saveResponse(7))
    const entry = await ready
    expect(entry?.baseRev).toBe(7)
    expect(entry?.dirty).toBe(false)
  })

  it('refuses to hand AI context while the doc stays dirty', async () => {
    const { ws } = await openDraft()
    ws.updateContent('d1', draftContent, '本地草稿正文')
    apiMock.put.mockRejectedValue(new ApiError(0, 'network_error', '网络不可用'))
    await expect(ws.ensureAiReady('d1')).resolves.toBeNull()
  })
})

describe('event stream resync', () => {
  it('re-pulls lists on open, handles analysis.cancelled and dedupes failure toasts', async () => {
    class FakeEventSource {
      static instances: FakeEventSource[] = []
      url: string
      onopen: (() => void) | null = null
      onerror: (() => void) | null = null
      onmessage: ((e: MessageEvent) => void) | null = null
      close = vi.fn()
      constructor(url: string) {
        this.url = url
        FakeEventSource.instances.push(this)
      }
    }
    vi.stubGlobal('EventSource', FakeEventSource)
    const ws = useWorkspaceStore()
    ws.projectId = 'p1'
    ws.tabs = ['d1']
    ws.connectEvents()
    const es = FakeEventSource.instances[0]
    expect(es.url).toBe('/api/v1/projects/p1/events')
    es.onopen?.()
    await vi.waitFor(() => {
      expect(apiMock.get).toHaveBeenCalledWith('/projects/p1/tree')
      expect(apiMock.get).toHaveBeenCalledWith('/projects/p1/entities')
      expect(apiMock.get).toHaveBeenCalledWith('/projects/p1/foreshadowing')
      expect(apiMock.get).toHaveBeenCalledWith('/documents/d1/findings')
    })

    const ui = useUiStore()
    ws.handleEvent({ type: 'analysis.failed', job_id: 'job-1', document_id: 'd1', message: '模型错误' })
    expect(ui.toasts.filter((t) => t.type === 'error')).toHaveLength(1)
    ws.handleEvent({ type: 'analysis.failed', job_id: 'job-1', document_id: 'd1', message: '模型错误' })
    expect(ui.toasts.filter((t) => t.type === 'error')).toHaveLength(1)

    const before = apiMock.get.mock.calls.length
    ws.handleEvent({ type: 'analysis.cancelled', document_id: 'd1' })
    await vi.waitFor(() => {
      expect(apiMock.get.mock.calls.length).toBeGreaterThan(before)
    })
    expect(ui.toasts.filter((t) => t.type === 'error')).toHaveLength(1)
  })

  it('mirrors analysis state onto open documents after a tree refresh', async () => {
    const { ws } = await openDraft()
    ws.projectId = 'p1'
    ws.opens.d1.doc.analysis_state = 'queued'
    apiMock.get.mockImplementation(async (path: string) => {
      if (path === '/projects/p1/tree') {
        return { items: [{ id: 'd1', analysis_state: 'idle', analyzed_rev: 3 }] }
      }
      return { items: [] }
    })
    await ws.refreshTree()
    expect(ws.opens.d1.doc.analysis_state).toBe('idle')
    expect(ws.opens.d1.doc.analyzed_rev).toBe(3)
  })
})

describe('split panes', () => {
  it('swaps active and split documents instead of mounting the same doc twice', () => {
    const ws = useWorkspaceStore()
    ws.tabs = ['a', 'b']
    ws.activeId = 'a'
    ws.splitId = 'b'
    ws.splitOn = true
    ws.focusPane('b')
    expect(ws.activeId).toBe('b')
    expect(ws.splitId).toBe('a')
    expect(ws.activeId).not.toBe(ws.splitId)
    ws.focusPane('a')
    expect(ws.activeId).toBe('a')
    expect(ws.splitId).toBe('b')
    expect(ws.activeId).not.toBe(ws.splitId)
  })
})

describe('project switching', () => {
  it('ignores refresh responses that belong to the previous project', async () => {
    const ws = useWorkspaceStore()
    ws.projectId = 'p-old'
    let releaseTree: ((value: any) => void) | null = null
    apiMock.get.mockImplementation((path: string) => {
      if (path === '/projects/p-old/tree') {
        return new Promise((resolve) => {
          releaseTree = resolve
        })
      }
      return Promise.resolve({ items: [] })
    })
    const refresh = ws.refreshTree()
    await vi.waitFor(() => {
      expect(apiMock.get).toHaveBeenCalledWith('/projects/p-old/tree')
    })
    ws.projectId = 'p-new'
    ws.tree = [{ id: 'new-node' } as any]
    releaseTree!({ items: [{ id: 'old-node' }] })
    await refresh
    expect(ws.tree.map((n) => n.id)).toEqual(['new-node'])
  })

  it('does not let a superseded initProject write into the new project', async () => {
    let releaseOld: (() => void) | null = null
    const oldGate = new Promise<void>((resolve) => {
      releaseOld = resolve
    })
    apiMock.get.mockImplementation(async (path: string) => {
      if (path === '/meta') return { project_kinds: [] }
      if (path.startsWith('/projects/p-old')) {
        await oldGate
        if (path === '/projects/p-old') return { project: projectPayload('p-old') }
        return { items: [{ id: 'old-node' }] }
      }
      if (path === '/projects/p-new') return { project: projectPayload('p-new') }
      if (path === '/projects/p-new/tree') return { items: [{ id: 'new-node' }] }
      return { items: [] }
    })
    const ws = useWorkspaceStore()
    const oldInit = ws.initProject('p-old')
    await vi.waitFor(() => {
      expect(apiMock.get).toHaveBeenCalledWith('/projects/p-old/tree')
    })
    await ws.initProject('p-new')
    releaseOld!()
    await oldInit
    expect(ws.projectId).toBe('p-new')
    expect(ws.project?.id).toBe('p-new')
    expect(ws.tree.map((n) => n.id)).toEqual(['new-node'])
  })
})
