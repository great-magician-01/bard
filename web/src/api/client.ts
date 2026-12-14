const BASE = '/api/v1'

export class ApiError extends Error {
  status: number
  code: string
  data: any
  constructor(status: number, code: string, message: string, data?: any) {
    super(message)
    this.status = status
    this.code = code
    this.data = data
  }
}

async function parseResponse(res: Response): Promise<any> {
  if (res.status === 204) return undefined
  const text = await res.text()
  let data: any = undefined
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = undefined
    }
  }
  if (!res.ok) {
    const err = data && data.error ? data.error : {}
    throw new ApiError(res.status, err.code || 'error', err.message || '请求失败（' + res.status + '）', data)
  }
  return data
}

async function request<T>(method: string, path: string, body?: unknown, extraHeaders?: Record<string, string>): Promise<T> {
  const headers: Record<string, string> = { 'X-Requested-With': 'bard', ...(extraHeaders || {}) }
  let payload: BodyInit | undefined
  if (body instanceof FormData) {
    payload = body
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }
  let res: Response
  try {
    res = await fetch(BASE + path, { method, headers, body: payload, credentials: 'same-origin' })
  } catch {
    throw new ApiError(0, 'network_error', '网络不可用，请检查连接')
  }
  return parseResponse(res) as Promise<T>
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body?: unknown) => request<T>('POST', path, body),
  put: <T>(path: string, body?: unknown) => request<T>('PUT', path, body),
  patch: <T>(path: string, body?: unknown) => request<T>('PATCH', path, body),
  del: <T>(path: string) => request<T>('DELETE', path),
  upload: <T>(path: string, form: FormData) => request<T>('POST', path, form),
}

export async function streamSSE(
  path: string,
  body: unknown,
  onEvent: (ev: any) => void,
  signal?: AbortSignal,
): Promise<void> {
  let res: Response
  try {
    res = await fetch(BASE + path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'bard' },
      body: JSON.stringify(body),
      credentials: 'same-origin',
      signal,
    })
  } catch (e: any) {
    if (e && e.name === 'AbortError') throw e
    throw new ApiError(0, 'network_error', '网络不可用，请检查连接')
  }
  if (!res.ok || !res.body) {
    let data: any = undefined
    try {
      data = await res.json()
    } catch {
      data = undefined
    }
    const err = data && data.error ? data.error : {}
    throw new ApiError(res.status, err.code || 'error', err.message || '请求失败（' + res.status + '）', data)
  }
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    let idx = buffer.indexOf('\n\n')
    while (idx >= 0) {
      const chunk = buffer.slice(0, idx)
      buffer = buffer.slice(idx + 2)
      for (const line of chunk.split('\n')) {
        const trimmed = line.trim()
        if (trimmed.startsWith('data:')) {
          try {
            onEvent(JSON.parse(trimmed.slice(5).trim()))
          } catch {
            // ignore malformed event
          }
        }
      }
      idx = buffer.indexOf('\n\n')
    }
  }
}
