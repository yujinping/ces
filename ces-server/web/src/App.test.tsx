import { act, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { createMockApi } from '@/api/mock'
import { renderApp } from '@/test/render-app'

describe('登录与会话', () => {
  it('未登录时自动跳到登录页', async () => {
    const mock = createMockApi({ authenticated: false })
    renderApp(mock.api, '/')

    expect(
      await screen.findByRole('heading', { name: '登录 ces 控制台' }),
    ).toBeInTheDocument()
  })

  it('登录成功进入概览', async () => {
    const mock = createMockApi({ authenticated: false })
    const { user } = renderApp(mock.api, '/login')

    await user.type(await screen.findByLabelText('管理员 token'), 'admin-secret')
    await user.click(screen.getByRole('button', { name: '登录' }))

    expect(await screen.findByRole('heading', { name: '概览' })).toBeInTheDocument()
    expect(mock.calls.find((call) => call.method === 'login')?.args).toEqual([
      'admin-secret',
    ])
    expect(mock.state.authenticated).toBe(true)
  })

  it('登录失败显示错误并留在登录页', async () => {
    const mock = createMockApi({ authenticated: false, loginToken: 'correct-token' })
    const { user } = renderApp(mock.api, '/login')

    await user.type(await screen.findByLabelText('管理员 token'), 'wrong-token')
    await user.click(screen.getByRole('button', { name: '登录' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('管理员 token 无效')
    expect(
      screen.getByRole('heading', { name: '登录 ces 控制台' }),
    ).toBeInTheDocument()
    expect(mock.state.authenticated).toBe(false)
  })

  it('空 token 不提交登录请求', async () => {
    const mock = createMockApi({ authenticated: false })
    const { user } = renderApp(mock.api, '/login')

    await user.click(await screen.findByRole('button', { name: '登录' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('请输入管理员 token')
    expect(mock.calls.some((call) => call.method === 'login')).toBe(false)
  })

  it('已登录后接口返回 401 时跳到登录页并提示会话过期', async () => {
    const mock = createMockApi()
    mock.state.errors.getOverview = new ApiError(401, '未登录')

    renderApp(mock.api, '/')

    expect(
      await screen.findByRole('heading', { name: '登录 ces 控制台' }),
    ).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent('会话已过期')
    expect(mock.state.authenticated).toBe(true)
  })

  it('退出登录后回到登录页', async () => {
    const mock = createMockApi()
    const { user } = renderApp(mock.api, '/')

    await screen.findByRole('heading', { name: '概览' })
    await user.click(screen.getByRole('button', { name: '退出登录' }))

    expect(
      await screen.findByRole('heading', { name: '登录 ces 控制台' }),
    ).toBeInTheDocument()
    expect(mock.state.authenticated).toBe(false)
  })

  it('检查会话期间显示加载状态', async () => {
    const mock = createMockApi()
    let releaseSession!: () => void
    const original = mock.api.getSession.bind(mock.api)
    mock.api.getSession = () =>
      new Promise((resolve) => {
        releaseSession = () => {
          void original().then(resolve)
        }
      })

    renderApp(mock.api, '/')
    expect(screen.getByText('正在加载会话…')).toBeInTheDocument()

    await act(async () => {
      releaseSession()
    })
    expect(await screen.findByRole('heading', { name: '概览' })).toBeInTheDocument()
  })
})
