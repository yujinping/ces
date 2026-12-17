import { screen, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { createMockApi } from '@/api/mock'
import { sampleToolDetail } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

describe('工具列表页', () => {
  it('展示工具的期望版本、上游最新版本、策略、目标和状态', async () => {
    const mock = createMockApi()
    mock.state.tools = [
      sampleToolDetail({
        latest_version: '0.177.5',
        status: 'drift',
        status_reason: '有机器版本落后',
      }),
      sampleToolDetail({
        id: 'jq',
        name: 'jq',
        driver: 'brew',
        desired_version: '1.7.1',
        latest_version: '1.7.1',
        track: 'pinned',
        targets: [],
        all_machines: true,
        status: 'ok',
      }),
    ]
    renderApp(mock.api, '/tools')

    expect(await screen.findByRole('heading', { name: '工具' })).toBeInTheDocument()
    expect(await screen.findByRole('link', { name: 'codex' })).toHaveAttribute(
      'href',
      '/tools/codex',
    )
    expect(screen.getByText('跟随最新')).toBeInTheDocument()
    expect(screen.getByText('固定版本')).toBeInTheDocument()
    expect(screen.getByText('company-mbp')).toBeInTheDocument()
    expect(screen.getByText('全部机器')).toBeInTheDocument()
    expect(screen.getByText('漂移')).toBeInTheDocument()
    expect(screen.getByText('0.177.5')).toBeInTheDocument()
  })

  it('没有工具时显示空状态并可进入新增工具', async () => {
    const mock = createMockApi()
    const { user } = renderApp(mock.api, '/tools')

    expect(await screen.findByText('还没有登记工具')).toBeInTheDocument()
    await user.click(screen.getAllByRole('link', { name: '新增工具' })[0])
    expect(await screen.findByRole('heading', { name: '新增工具' })).toBeInTheDocument()
  })

  it('加载失败时显示错误并可重试', async () => {
    const mock = createMockApi()
    mock.state.tools = [sampleToolDetail()]
    mock.state.errors.listTools = new ApiError(500, '工具列表加载失败')
    const { user } = renderApp(mock.api, '/tools')

    expect(await screen.findByRole('alert')).toHaveTextContent('工具列表加载失败')
    delete mock.state.errors.listTools
    await user.click(screen.getByRole('button', { name: '重试' }))
    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'codex' })).toBeInTheDocument()
    })
  })
})
