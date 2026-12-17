import { screen, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { createMockApi } from '@/api/mock'
import { sampleMachine } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

describe('机器页', () => {
  it('展示机器信息、inventory、漂移和同步失败原因', async () => {
    const mock = createMockApi({ machines: [sampleMachine()] })
    renderApp(mock.api, '/machines')

    expect(await screen.findByRole('heading', { name: '机器' })).toBeInTheDocument()
    expect(
      await screen.findByRole('heading', { name: 'company-mbp' }),
    ).toBeInTheDocument()
    expect(screen.getByText(/company-mbp\.local/)).toBeInTheDocument()
    expect(screen.getByText(/darwin\/amd64/)).toBeInTheDocument()
    expect(screen.getByText(/0\.8\.0/)).toBeInTheDocument()

    const inventory = screen
      .getByRole('heading', { name: '已安装 inventory' })
      .closest('div')!
    expect(inventory).toHaveTextContent('/usr/local/bin/codex')
    expect(inventory).toHaveTextContent('0.177.0')
    expect(inventory).toHaveTextContent('托管')
    expect(inventory).toHaveTextContent('/opt/homebrew/bin/jq')
    expect(inventory).toHaveTextContent('非托管')

    const drift = screen
      .getByRole('heading', { name: '漂移' })
      .closest('div')!
    expect(drift).toHaveTextContent('期望 0.177.4，实际 0.177.0')
    expect(drift).toHaveTextContent('安装版本落后于期望版本')
    expect(screen.getByText(/codex 校验失败：sha256 mismatch/)).toBeInTheDocument()
  })

  it('没有机器时显示空状态', async () => {
    const mock = createMockApi({ machines: [] })
    renderApp(mock.api, '/machines')

    expect(await screen.findByText('还没有机器接入')).toBeInTheDocument()
  })

  it('加载失败时可重试', async () => {
    const mock = createMockApi({ machines: [sampleMachine()] })
    mock.state.errors.listMachines = new ApiError(500, '机器列表加载失败')
    const { user } = renderApp(mock.api, '/machines')

    expect(await screen.findByRole('alert')).toHaveTextContent('机器列表加载失败')
    delete mock.state.errors.listMachines
    await user.click(screen.getByRole('button', { name: '重试' }))
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'company-mbp' })).toBeInTheDocument()
    })
  })
})
