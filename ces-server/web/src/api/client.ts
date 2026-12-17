import type {
  AssetChoice,
  CreateTokenInput,
  CreateTokenResponse,
  LoginResponse,
  Machine,
  Overview,
  SessionResponse,
  TokenSummary,
  ToolDetail,
  ToolDraft,
  ToolPatch,
  ToolSummary,
} from './types'

export class ApiError extends Error {
  status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

export function isUnauthorized(error: unknown): boolean {
  return (
    typeof error === 'object' &&
    error !== null &&
    'status' in error &&
    (error as { status?: unknown }).status === 401
  )
}

export interface AdminApi {
  login(token: string): Promise<LoginResponse>
  getSession(): Promise<SessionResponse>
  logout(): Promise<void>
  getOverview(): Promise<Overview>
  listTools(): Promise<ToolSummary[]>
  getTool(id: string): Promise<ToolDetail>
  createTool(draft: ToolDraft): Promise<ToolDetail>
  updateTool(id: string, patch: ToolPatch): Promise<ToolDetail>
  chooseAsset(id: string, input: AssetChoice): Promise<ToolDetail>
  deleteTool(id: string): Promise<void>
  discover(url: string): Promise<ToolDraft>
  listMachines(): Promise<Machine[]>
  listTokens(): Promise<TokenSummary[]>
  createToken(input: CreateTokenInput): Promise<CreateTokenResponse>
  revokeToken(id: string): Promise<void>
}

export interface HttpApiOptions {
  baseUrl?: string
  fetchImpl?: typeof fetch
  csrfToken?: () => string | null
  onUnauthorized?: () => void
}

function readCookie(name: string): string | null {
  if (typeof document === 'undefined') return null
  const prefix = `${name}=`
  for (const part of document.cookie.split(';')) {
    const trimmed = part.trim()
    if (trimmed.startsWith(prefix)) {
      return decodeURIComponent(trimmed.slice(prefix.length))
    }
  }
  return null
}

function extractErrorMessage(payload: unknown): string | null {
  if (typeof payload === 'string' && payload.trim() !== '') return payload
  if (typeof payload === 'object' && payload !== null) {
    const record = payload as Record<string, unknown>
    for (const key of ['error', 'message', 'detail']) {
      const value = record[key]
      if (typeof value === 'string' && value.trim() !== '') return value
    }
  }
  return null
}

function unwrapList<T>(payload: unknown, key: string): T[] {
  if (Array.isArray(payload)) return payload as T[]
  if (typeof payload === 'object' && payload !== null && key in payload) {
    const value = (payload as Record<string, unknown>)[key]
    if (Array.isArray(value)) return value as T[]
  }
  return []
}

export function createHttpApi(options: HttpApiOptions = {}): AdminApi {
  const baseUrl = options.baseUrl ?? ''
  const fetchImpl = options.fetchImpl ?? ((input, init) => fetch(input, init))
  let csrfToken: string | null = options.csrfToken?.() ?? null

  function captureCsrf(payload: unknown): void {
    if (typeof payload !== 'object' || payload === null) return
    const record = payload as Record<string, unknown>
    if (typeof record.csrf_token === 'string' && record.csrf_token !== '') {
      csrfToken = record.csrf_token
    }
  }

  async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = { Accept: 'application/json' }
    if (body !== undefined) headers['Content-Type'] = 'application/json'
    if (method !== 'GET') {
      const token =
        csrfToken ?? readCookie('ces_csrf') ?? readCookie('csrf_token') ?? null
      if (token) headers['X-CSRF-Token'] = token
    }

    const response = await fetchImpl(`${baseUrl}${path}`, {
      method,
      headers,
      credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body),
    })

    if (response.status === 204) return undefined as T

    const text = await response.text()
    let payload: unknown = null
    if (text !== '') {
      try {
        payload = JSON.parse(text)
      } catch {
        payload = text
      }
    }

    if (!response.ok) {
      if (response.status === 401) {
        csrfToken = null
        options.onUnauthorized?.()
      }
      throw new ApiError(
        response.status,
        extractErrorMessage(payload) ?? `请求失败（${response.status}）`,
      )
    }

    captureCsrf(payload)
    return payload as T
  }

  return {
    login(token) {
      return request<LoginResponse>('POST', '/api/admin/login', { token })
    },
    getSession() {
      return request<SessionResponse>('GET', '/api/admin/session')
    },
    async logout() {
      await request<void>('POST', '/api/admin/logout')
      csrfToken = null
    },
    getOverview() {
      return request<Overview>('GET', '/api/admin/overview')
    },
    async listTools() {
      const payload = await request<unknown>('GET', '/api/admin/tools')
      return unwrapList<ToolSummary>(payload, 'tools')
    },
    getTool(id) {
      return request<ToolDetail>('GET', `/api/admin/tools/${encodeURIComponent(id)}`)
    },
    createTool(draft) {
      return request<ToolDetail>('POST', '/api/admin/tools', draft)
    },
    updateTool(id, patch) {
      return request<ToolDetail>(
        'PATCH',
        `/api/admin/tools/${encodeURIComponent(id)}`,
        patch,
      )
    },
    chooseAsset(id, input) {
      return request<ToolDetail>(
        'POST',
        `/api/admin/tools/${encodeURIComponent(id)}/asset-choice`,
        input,
      )
    },
    deleteTool(id) {
      return request<void>('DELETE', `/api/admin/tools/${encodeURIComponent(id)}`)
    },
    discover(url) {
      return request<ToolDraft>('POST', '/api/admin/discover', { url })
    },
    async listMachines() {
      const payload = await request<unknown>('GET', '/api/admin/machines')
      return unwrapList<Machine>(payload, 'machines')
    },
    async listTokens() {
      const payload = await request<unknown>('GET', '/api/admin/tokens')
      return unwrapList<TokenSummary>(payload, 'tokens')
    },
    createToken(input) {
      return request<CreateTokenResponse>('POST', '/api/admin/tokens', input)
    },
    revokeToken(id) {
      return request<void>('DELETE', `/api/admin/tokens/${encodeURIComponent(id)}`)
    },
  }
}
