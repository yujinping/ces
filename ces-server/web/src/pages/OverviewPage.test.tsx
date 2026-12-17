import { act, screen, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { createMockApi, emptyOverview } from '@/api/mock'
import { sampleOverview } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

describe('概览页', () => {
  it('展示机器数、漂移工具、最近失败和最近同步', async () => {
    const mock = createMockApi({ overview: sampleOverview() })
    renderApp(mock.api, '/')

    expect(await screen.findByRole('heading', { name: '概览' })).toBeInTheDocument()
    expect(await screen.findByText('机器数')).toBeInTheDocument()
    expect(screen.getByText('机器数').parentElement).toHaveTextContent('4')
    expect(screen.getByText('在线').parentElement).toHaveTextContent('3')
    expect(screen.getByText('漂移工具').parentElement).toHaveTextContent('1')
    expect(screen.getByText('最近失败数').parentElement).toHaveTextContent('1')
    expect(screen.getByText('最近同步数').parentElement).toHaveTextContent('1')

    const driftedSection = screen
      .getByRole('heading', { name: '有漂移的工具' })
      .closest('section')!
    expect(driftedSection).toHaveTextContent('codex')
    expect(driftedSection).toHaveTextContent('期望版本 0.177.4，机器实际 0.177.0')

    const failureSection = screen
      .getByRole('heading', { name: '最近失败' })
      .closest('section')!
    expect(failureSection).toHaveTextContent('company-mbp')
    expect(failureSection).toHaveTextContent('sha256 mismatch')

    const syncSection = screen
      .getByRole('heading', { name: '最近同步记录' })
      .closest('section')!
    expect(syncSection).toHaveTextContent('company-mbp')
    expect(syncSection).toHaveTextContent('成功')
  })

  it('没有数据时显示空状态', async () => {
    const mock = createMockApi({ overview: emptyOverview() })
    renderApp(mock.api, '/')

    expect(await screen.findByText('暂无漂移工具')).toBeInTheDocument()
    expect(screen.getByText('暂无失败记录')).toBeInTheDocument()
    expect(screen.getByText('暂无同步记录')).toBeInTheDocument()
  })

  it('加载中显示加载状态，加载失败后可重试', async () => {
    const mock = createMockApi({ overview: sampleOverview() })
    mock.state.errors.getOverview = new ApiError(500, '概览加载失败')
    const { user } = renderApp(mock.api, '/')

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('概览加载失败')

    delete mock.state.errors.getOverview
    await user.click(screen.getByRole('button', { name: '重试' }))

    await waitFor(() => {
      expect(screen.getByText('机器数').parentElement).toHaveTextContent('4')
    })
  })

  it('请求未返回时显示加载提示', async () => {
    const mock = createMockApi({ overview: sampleOverview() })
    let release!: () => void
    const original = mock.api.getOverview.bind(mock.api)
    mock.api.getOverview = () =>
      new Promise((resolve) => {
        release = () => {
          void original().then(resolve)
        }
      })

    renderApp(mock.api, '/')
    expect(await screen.findByText('正在加载概览…')).toBeInTheDocument()

    await act(async () => {
      release()
    })
    expect(await screen.findByText('机器数')).toBeInTheDocument()
  })
})
