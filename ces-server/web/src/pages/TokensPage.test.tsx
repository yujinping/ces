import { screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/api/client'
import { createMockApi } from '@/api/mock'
import { sampleToken } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

describe('Token 页', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    delete (document as unknown as Record<string, unknown>).execCommand
  })

  it('创建 token 后只显示一次明文，确认保存后不再显示', async () => {
    const mock = createMockApi({
      tokens: [sampleToken()],
      nextTokenSecret: 'ces_tok_secret_only_once_123',
    })
    const { user } = renderApp(mock.api, '/tokens')

    expect(await screen.findByRole('heading', { name: '设备 Token' })).toBeInTheDocument()
    await user.type(screen.getByLabelText('机器名'), 'new-mbp')
    await user.type(screen.getByLabelText('分组'), 'office')
    await user.click(screen.getByRole('button', { name: '创建 token' }))

    expect(await screen.findByText('ces_tok_secret_only_once_123')).toBeInTheDocument()
    expect(screen.getByText('新 token（只显示一次）')).toBeInTheDocument()
    expect(mock.calls.find((call) => call.method === 'createToken')?.args).toEqual([
      { name: 'new-mbp', group: 'office' },
    ])

    await user.click(screen.getByRole('button', { name: '我已保存' }))
    expect(
      screen.queryByText('ces_tok_secret_only_once_123'),
    ).not.toBeInTheDocument()
    expect(screen.getByText('new-mbp')).toBeInTheDocument()
  })

  it('吊销 token 需要确认，取消不发请求，确认后变为已吊销', async () => {
    const mock = createMockApi({ tokens: [sampleToken()] })
    const { user } = renderApp(mock.api, '/tokens')

    await screen.findByRole('heading', { name: '设备 Token' })
    await user.click(
      await screen.findByRole('button', { name: '吊销 company-mbp' }),
    )

    const dialog = await screen.findByRole('dialog', { name: '吊销这个 token？' })
    await user.click(within(dialog).getByRole('button', { name: '取消' }))
    expect(mock.calls.some((call) => call.method === 'revokeToken')).toBe(false)

    await user.click(screen.getByRole('button', { name: '吊销 company-mbp' }))
    const confirmDialog = await screen.findByRole('dialog', { name: '吊销这个 token？' })
    await user.click(within(confirmDialog).getByRole('button', { name: '确认吊销' }))

    await waitFor(() => {
      expect(mock.calls.find((call) => call.method === 'revokeToken')?.args).toEqual([
        'token-1',
      ])
    })
    expect(await screen.findByText('已吊销')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: '吊销 company-mbp' }),
    ).not.toBeInTheDocument()
  })

  it('没有 token 时显示空状态', async () => {
    const mock = createMockApi({ tokens: [] })
    renderApp(mock.api, '/tokens')

    expect(await screen.findByText('还没有设备 token')).toBeInTheDocument()
  })

  it('加载失败时显示错误并可重试', async () => {
    const mock = createMockApi({ tokens: [sampleToken()] })
    mock.state.errors.listTokens = new ApiError(500, 'token 加载失败')
    const { user } = renderApp(mock.api, '/tokens')

    expect(await screen.findByRole('alert')).toHaveTextContent('token 加载失败')
    delete mock.state.errors.listTokens
    await user.click(screen.getByRole('button', { name: '重试' }))
    await waitFor(() => {
      expect(screen.getByText('company-mbp')).toBeInTheDocument()
    })
  })

  it('创建 token 后可一键复制到剪贴板并显示已复制', async () => {
    const mock = createMockApi({
      tokens: [],
      nextTokenSecret: 'ces_dev_copy_once_123',
    })
    const { user } = renderApp(mock.api, '/tokens')

    await screen.findByRole('heading', { name: '设备 Token' })
    await user.click(screen.getByRole('button', { name: '创建 token' }))
    expect(await screen.findByText('ces_dev_copy_once_123')).toBeInTheDocument()

    const writeText = vi.spyOn(navigator.clipboard, 'writeText')
    await user.click(screen.getByRole('button', { name: '复制 token' }))

    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith('ces_dev_copy_once_123')
    })
    expect(await screen.findByRole('button', { name: '已复制' })).toBeInTheDocument()
  })

  it('剪贴板 API 拒绝时回退 execCommand 复制', async () => {
    const mock = createMockApi({
      tokens: [],
      nextTokenSecret: 'ces_dev_fallback_123',
    })
    const execCommand = vi.fn().mockReturnValue(true)
    Object.defineProperty(document, 'execCommand', {
      value: execCommand,
      configurable: true,
      writable: true,
    })
    const { user } = renderApp(mock.api, '/tokens')

    await screen.findByRole('heading', { name: '设备 Token' })
    await user.click(screen.getByRole('button', { name: '创建 token' }))
    await screen.findByText('ces_dev_fallback_123')

    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'))
    await user.click(screen.getByRole('button', { name: '复制 token' }))

    await waitFor(() => {
      expect(execCommand).toHaveBeenCalledWith('copy')
    })
    expect(await screen.findByRole('button', { name: '已复制' })).toBeInTheDocument()
  })

  it('剪贴板不可用时显示手动复制提示并恢复按钮', async () => {
    const mock = createMockApi({
      tokens: [],
      nextTokenSecret: 'ces_dev_copy_fail_123',
    })
    Object.defineProperty(document, 'execCommand', {
      value: vi.fn().mockReturnValue(false),
      configurable: true,
      writable: true,
    })
    const { user } = renderApp(mock.api, '/tokens')

    await screen.findByRole('heading', { name: '设备 Token' })
    await user.click(screen.getByRole('button', { name: '创建 token' }))
    await screen.findByText('ces_dev_copy_fail_123')

    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'))
    await user.click(screen.getByRole('button', { name: '复制 token' }))

    expect(await screen.findByText('复制失败，请手动选择复制')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '复制 token' })).toBeInTheDocument()
  })

  it('确认保存后重新创建 token 会重置复制状态', async () => {
    const mock = createMockApi({
      tokens: [],
      nextTokenSecret: 'ces_dev_reset_123',
    })
    const { user } = renderApp(mock.api, '/tokens')

    await screen.findByRole('heading', { name: '设备 Token' })
    await user.click(screen.getByRole('button', { name: '创建 token' }))
    await screen.findByText('ces_dev_reset_123')

    await user.click(screen.getByRole('button', { name: '复制 token' }))
    expect(await screen.findByRole('button', { name: '已复制' })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: '我已保存' }))
    await user.click(screen.getByRole('button', { name: '创建 token' }))
    expect(await screen.findByRole('button', { name: '复制 token' })).toBeInTheDocument()
  })
})
