import { describe, expect, it, vi } from 'vitest'
import { ApiError, createHttpApi } from './client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('createHttpApi', () => {
  it('登录提交 token，并把返回的 csrf_token 用于后续写请求', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ csrf_token: 'csrf-abc' }))
      .mockResolvedValueOnce(
        jsonResponse({ token: { id: 't1' }, secret: 'secret-once' }),
      )
    const api = createHttpApi({ fetchImpl: fetchMock as unknown as typeof fetch })

    await api.login('admin-secret')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [loginUrl, loginInit] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(loginUrl).toBe('/api/admin/login')
    expect(loginInit.method).toBe('POST')
    expect(loginInit.credentials).toBe('same-origin')
    expect(JSON.parse(String(loginInit.body))).toEqual({ token: 'admin-secret' })

    await api.createToken({ name: 'company-mbp' })
    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit]
    expect(url).toBe('/api/admin/tokens')
    expect(init.method).toBe('POST')
    const headers = init.headers as Record<string, string>
    expect(headers['X-CSRF-Token']).toBe('csrf-abc')
    expect(headers['Content-Type']).toBe('application/json')
    expect(JSON.parse(String(init.body))).toEqual({ name: 'company-mbp' })
  })

  it('GET 请求不携带 CSRF 头，并解包列表响应', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ tools: [{ id: 'codex' }] }))
    const api = createHttpApi({ fetchImpl: fetchMock as unknown as typeof fetch })

    const tools = await api.listTools()
    expect(tools).toEqual([{ id: 'codex' }])
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    const headers = init.headers as Record<string, string>
    expect(headers['X-CSRF-Token']).toBeUndefined()
    expect(init.credentials).toBe('same-origin')
  })

  it('会话接口返回的 csrf_token 会用于 PATCH 请求', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ authenticated: true, csrf_token: 'csrf-session' }))
      .mockResolvedValueOnce(jsonResponse({ id: 'codex', track: 'pinned' }))
    const api = createHttpApi({ fetchImpl: fetchMock as unknown as typeof fetch })

    await api.getSession()
    await api.updateTool('codex', { track: 'pinned' })
    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit]
    expect(url).toBe('/api/admin/tools/codex')
    expect(init.method).toBe('PATCH')
    expect((init.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-session')
  })

  it('401 时抛出 ApiError 并通知 onUnauthorized', async () => {
    const onUnauthorized = vi.fn()
    const fetchMock = vi
      .fn()
      .mockImplementation(async () =>
        jsonResponse({ error: '管理员会话已过期' }, 401),
      )
    const api = createHttpApi({
      fetchImpl: fetchMock as unknown as typeof fetch,
      onUnauthorized,
    })

    await expect(api.getOverview()).rejects.toThrow(ApiError)
    await expect(api.getOverview()).rejects.toThrow('管理员会话已过期')
    expect(onUnauthorized).toHaveBeenCalledTimes(2)
  })

  it('204 响应返回 undefined', async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(new Response(null, { status: 204 }))
    const api = createHttpApi({ fetchImpl: fetchMock as unknown as typeof fetch })
    await expect(api.revokeToken('t1')).resolves.toBeUndefined()
  })

  it('按平台改选资产时提交 platform 和 url', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ id: 'codex', asset_candidates: [] }))
    const api = createHttpApi({
      fetchImpl: fetchMock as unknown as typeof fetch,
      csrfToken: () => 'csrf-assets',
    })

    await api.chooseAsset('codex', {
      platform: 'darwin/arm64',
      url: 'https://example.com/codex-helper.tar.gz',
    })

    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/admin/tools/codex/asset-choice')
    expect(init.method).toBe('POST')
    expect((init.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-assets')
    expect(JSON.parse(String(init.body))).toEqual({
      platform: 'darwin/arm64',
      url: 'https://example.com/codex-helper.tar.gz',
    })
  })
})
