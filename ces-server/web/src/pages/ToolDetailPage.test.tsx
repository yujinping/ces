import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { createMockApi } from '@/api/mock'
import { sampleMachine, sampleToolDetail } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

function setup() {
  const mock = createMockApi()
  mock.state.tools = [sampleToolDetail()]
  mock.state.machines = [
    sampleMachine(),
    sampleMachine({
      id: 'machine-2',
      name: 'office-mini',
      hostname: 'office-mini.local',
    }),
  ]
  return mock
}

describe('工具详情页', () => {
  it('展示来源、版本历史、平台资产和目标机器', async () => {
    const mock = setup()
    renderApp(mock.api, '/tools/codex')

    expect(await screen.findByRole('heading', { name: 'codex' })).toBeInTheDocument()
    expect(screen.getByText('openai/codex')).toBeInTheDocument()
    expect(screen.getByText('darwin/arm64')).toBeInTheDocument()
    expect(
      screen.getByText('codex-aarch64-apple-darwin.tar.gz'),
    ).toBeInTheDocument()
    expect(screen.getByText('rust-v0.177.4')).toBeInTheDocument()
    expect(screen.getByText('rust-v0.177.0')).toBeInTheDocument()
    expect(screen.getByText('company-mbp')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '固定版本' })).toBeInTheDocument()
    expect(screen.queryByLabelText('darwin/arm64 资产')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '保存选择' })).not.toBeInTheDocument()

    const currentRow = screen.getByText('rust-v0.177.4').closest('tr')!
    expect(within(currentRow).getByText('当前期望')).toBeInTheDocument()
  })

  it('歧义平台按平台改选，可取消，保存只提交该平台', async () => {
    const mock = createMockApi()
    const mainURL = 'https://example.com/codex-aarch64-apple-darwin.tar.gz'
    const helperURL = 'https://example.com/codex-helper-aarch64-apple-darwin.tar.gz'
    const linuxURL = 'https://example.com/codex-x86_64-unknown-linux-musl.tar.gz'
    mock.state.tools = [
      sampleToolDetail({
        assets: [
          {
            platform: 'darwin/arm64',
            filename: 'codex-aarch64-apple-darwin.tar.gz',
            url: mainURL,
            sha256: 'a'.repeat(64),
            format: 'tar.gz',
          },
          {
            platform: 'linux/amd64',
            filename: 'codex-x86_64-unknown-linux-musl.tar.gz',
            url: linuxURL,
            sha256: 'd'.repeat(64),
            format: 'tar.gz',
          },
        ],
        asset_candidates: [
          {
            platform: 'darwin/arm64',
            filename: 'codex-aarch64-apple-darwin.tar.gz',
            url: mainURL,
            sha256: 'a'.repeat(64),
            format: 'tar.gz',
            selected: true,
            needs_choice: true,
          },
          {
            platform: 'darwin/arm64',
            filename: 'codex-helper-aarch64-apple-darwin.tar.gz',
            url: helperURL,
            sha256: 'b'.repeat(64),
            format: 'tar.gz',
            selected: false,
            needs_choice: true,
          },
          {
            platform: 'linux/amd64',
            filename: 'codex-x86_64-unknown-linux-musl.tar.gz',
            url: linuxURL,
            sha256: 'd'.repeat(64),
            format: 'tar.gz',
            selected: true,
          },
        ],
      }),
    ]
    const { user } = renderApp(mock.api, '/tools/codex')

    await screen.findByRole('heading', { name: 'codex' })
    const darwinRow = screen.getByText('darwin/arm64').closest('tr')!
    const linuxRow = screen.getByText('linux/amd64').closest('tr')!
    const select = within(darwinRow).getByLabelText('darwin/arm64 资产')
    expect(select).toHaveValue(mainURL)
    expect(
      within(darwinRow).getByText('自动选择存在歧义，请确认'),
    ).toBeInTheDocument()
    expect(within(darwinRow).getByRole('button', { name: '保存选择' })).toBeEnabled()
    expect(within(linuxRow).queryByRole('combobox')).not.toBeInTheDocument()
    expect(
      within(linuxRow).queryByText('自动选择存在歧义，请确认'),
    ).not.toBeInTheDocument()
    expect(within(linuxRow).queryByRole('button', { name: '保存选择' })).not.toBeInTheDocument()

    await user.selectOptions(select, helperURL)
    await user.click(within(darwinRow).getByRole('button', { name: '取消' }))
    expect(select).toHaveValue(mainURL)
    expect(mock.calls.some((call) => call.method === 'chooseAsset')).toBe(false)

    await user.selectOptions(select, helperURL)
    await user.click(within(darwinRow).getByRole('button', { name: '保存选择' }))

    await waitFor(() => {
      expect(mock.calls.find((call) => call.method === 'chooseAsset')?.args).toEqual([
        'codex',
        { platform: 'darwin/arm64', url: helperURL },
      ])
    })
    await waitFor(() => {
      expect(within(darwinRow).getByText('codex-helper-aarch64-apple-darwin.tar.gz')).toBeInTheDocument()
    })
    expect(within(darwinRow).queryByLabelText('darwin/arm64 资产')).not.toBeInTheDocument()
    expect(within(darwinRow).queryByText('自动选择存在歧义，请确认')).not.toBeInTheDocument()
    expect(
      mock.state.tools[0].asset_candidates
        .filter((asset) => asset.platform === 'darwin/arm64')
        .every((asset) => !asset.needs_choice),
    ).toBe(true)
    expect(
      within(linuxRow).getByText('codex-x86_64-unknown-linux-musl.tar.gz'),
    ).toBeInTheDocument()
  })

  it('非歧义平台即使有多个候选也不显示选择控件', async () => {
    const mock = setup()
    const current = mock.state.tools[0].assets[0]
    mock.state.tools[0].asset_candidates = [
      { ...current, selected: true, needs_choice: false },
      {
        platform: 'darwin/arm64',
        filename: 'codex-helper-aarch64-apple-darwin.tar.gz',
        url: 'https://example.com/codex-helper-aarch64-apple-darwin.tar.gz',
        sha256: 'b'.repeat(64),
        format: 'tar.gz',
        selected: false,
        needs_choice: false,
      },
    ]
    renderApp(mock.api, '/tools/codex')

    await screen.findByRole('heading', { name: 'codex' })
    const row = screen.getByText('darwin/arm64').closest('tr')!
    expect(within(row).getByText('codex-aarch64-apple-darwin.tar.gz')).toBeInTheDocument()
    expect(within(row).queryByRole('combobox')).not.toBeInTheDocument()
    expect(within(row).queryByText('自动选择存在歧义，请确认')).not.toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: '保存选择' })).not.toBeInTheDocument()
  })

  it('歧义平台可直接确认当前自动选择并清除提示', async () => {
    const mock = setup()
    const current = mock.state.tools[0].assets[0]
    mock.state.tools[0].asset_candidates = [
      { ...current, selected: true, needs_choice: true },
      {
        platform: 'darwin/arm64',
        filename: 'codex-helper-aarch64-apple-darwin.tar.gz',
        url: 'https://example.com/codex-helper-aarch64-apple-darwin.tar.gz',
        sha256: 'b'.repeat(64),
        format: 'tar.gz',
        selected: false,
        needs_choice: true,
      },
    ]
    const { user } = renderApp(mock.api, '/tools/codex')

    await screen.findByRole('heading', { name: 'codex' })
    const row = screen.getByText('darwin/arm64').closest('tr')!
    expect(within(row).getByLabelText('darwin/arm64 资产')).toHaveValue(current.url)
    await user.click(within(row).getByRole('button', { name: '保存选择' }))

    await waitFor(() => {
      expect(mock.calls.find((call) => call.method === 'chooseAsset')?.args).toEqual([
        'codex',
        { platform: 'darwin/arm64', url: current.url },
      ])
    })
    await waitFor(() => {
      expect(within(row).queryByLabelText('darwin/arm64 资产')).not.toBeInTheDocument()
    })
    expect(within(row).getByText('codex-aarch64-apple-darwin.tar.gz')).toBeInTheDocument()
  })

  it('保存资产改选失败时显示错误并保留当前选择', async () => {
    const mock = setup()
    const mainURL = mock.state.tools[0].assets[0].url
    const helperURL = 'https://example.com/codex-helper-aarch64-apple-darwin.tar.gz'
    mock.state.tools[0].asset_candidates = [
      {
        ...mock.state.tools[0].assets[0],
        selected: true,
        needs_choice: true,
      },
      {
        platform: 'darwin/arm64',
        filename: 'codex-helper-aarch64-apple-darwin.tar.gz',
        url: helperURL,
        sha256: 'b'.repeat(64),
        format: 'tar.gz',
        selected: false,
        needs_choice: true,
      },
    ]
    mock.state.errors.chooseAsset = new ApiError(500, '保存资产失败')
    const { user } = renderApp(mock.api, '/tools/codex')

    await screen.findByRole('heading', { name: 'codex' })
    const row = screen.getByLabelText('darwin/arm64 资产').closest('tr')!
    await user.selectOptions(within(row).getByLabelText('darwin/arm64 资产'), helperURL)
    await user.click(within(row).getByRole('button', { name: '保存选择' }))

    expect(await within(row).findByRole('alert')).toHaveTextContent('保存资产失败')
    expect(within(row).getByLabelText('darwin/arm64 资产')).toHaveValue(helperURL)
    expect(mainURL).not.toBe(helperURL)
  })

  it('没有平台资产时显示空状态', async () => {
    const mock = createMockApi()
    mock.state.tools = [
      sampleToolDetail({ assets: [], asset_candidates: [] }),
    ]
    renderApp(mock.api, '/tools/codex')

    expect(await screen.findByText('还没有平台资产')).toBeInTheDocument()
  })

  it('固定版本需要确认，取消不发请求，确认后发送 PATCH', async () => {
    const mock = setup()
    const { user } = renderApp(mock.api, '/tools/codex')

    await screen.findByRole('heading', { name: 'codex' })
    await user.click(screen.getByRole('button', { name: '固定版本' }))

    const dialog = await screen.findByRole('dialog', { name: '固定版本？' })
    await user.click(within(dialog).getByRole('button', { name: '取消' }))

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(mock.calls.some((call) => call.method === 'updateTool')).toBe(false)

    await user.click(screen.getByRole('button', { name: '固定版本' }))
    const confirmDialog = await screen.findByRole('dialog', { name: '固定版本？' })
    await user.click(within(confirmDialog).getByRole('button', { name: '确认固定' }))

    await waitFor(() => {
      expect(mock.calls.find((call) => call.method === 'updateTool')?.args).toEqual([
        'codex',
        { track: 'pinned' },
      ])
    })
    expect(await screen.findByRole('button', { name: '跟随最新' })).toBeInTheDocument()
    expect(mock.state.tools[0].track).toBe('pinned')
  })

  it('回滚到历史版本需要确认并自动固定版本', async () => {
    const mock = setup()
    const { user } = renderApp(mock.api, '/tools/codex')

    await screen.findByRole('heading', { name: 'codex' })
    await user.click(screen.getByRole('button', { name: '回滚到 0.177.0' }))

    const dialog = await screen.findByRole('dialog', { name: '回滚到 0.177.0？' })
    await user.click(within(dialog).getByRole('button', { name: '取消' }))
    expect(mock.calls.some((call) => call.method === 'updateTool')).toBe(false)

    await user.click(screen.getByRole('button', { name: '回滚到 0.177.0' }))
    const confirmDialog = await screen.findByRole('dialog', { name: '回滚到 0.177.0？' })
    await user.click(within(confirmDialog).getByRole('button', { name: '确认回滚' }))

    await waitFor(() => {
      expect(mock.calls.find((call) => call.method === 'updateTool')?.args).toEqual([
        'codex',
        { desired_version: '0.177.0', track: 'pinned' },
      ])
    })

    await waitFor(() => {
      const row = screen.getByText('rust-v0.177.0').closest('tr')!
      expect(within(row).getByText('当前期望')).toBeInTheDocument()
    })
    expect(mock.state.tools[0].desired_version).toBe('0.177.0')
    expect(screen.getByRole('button', { name: '跟随最新' })).toBeInTheDocument()
  })

  it('修改目标机器需要确认，取消不修改，确认后 PATCH targets', async () => {
    const mock = setup()
    const { user } = renderApp(mock.api, '/tools/codex')

    await screen.findByRole('heading', { name: 'codex' })
    await user.click(screen.getByRole('button', { name: '修改目标' }))

    let dialog = await screen.findByRole('dialog', { name: '修改目标机器' })
    expect(within(dialog).getByRole('checkbox', { name: 'company-mbp' })).toBeChecked()
    expect(within(dialog).getByRole('checkbox', { name: 'office-mini' })).not.toBeChecked()

    await user.click(within(dialog).getByRole('checkbox', { name: 'office-mini' }))
    await user.click(within(dialog).getByRole('button', { name: '确认修改' }))

    await waitFor(() => {
      expect(mock.calls.find((call) => call.method === 'updateTool')?.args).toEqual([
        'codex',
        { all_machines: false, targets: ['company-mbp', 'office-mini'] },
      ])
    })

    await user.click(screen.getByRole('button', { name: '修改目标' }))
    dialog = await screen.findByRole('dialog', { name: '修改目标机器' })
    const before = mock.calls.filter((call) => call.method === 'updateTool').length
    await user.click(within(dialog).getByRole('checkbox', { name: 'office-mini' }))
    await user.click(within(dialog).getByRole('button', { name: '取消' }))

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(
      mock.calls.filter((call) => call.method === 'updateTool').length,
    ).toBe(before)
  })

  it('可以选择全部机器作为目标', async () => {
    const mock = setup()
    const { user } = renderApp(mock.api, '/tools/codex')

    await screen.findByRole('heading', { name: 'codex' })
    await user.click(screen.getByRole('button', { name: '修改目标' }))
    const dialog = await screen.findByRole('dialog', { name: '修改目标机器' })
    await user.click(within(dialog).getByRole('checkbox', { name: '全部机器' }))
    await user.click(within(dialog).getByRole('button', { name: '确认修改' }))

    await waitFor(() => {
      expect(mock.calls.find((call) => call.method === 'updateTool')?.args).toEqual([
        'codex',
        { all_machines: true, targets: [] },
      ])
    })
  })

  it('加载失败时显示错误', async () => {
    const mock = setup()
    mock.state.errors.getTool = new ApiError(404, '工具不存在')
    renderApp(mock.api, '/tools/codex')

    expect(await screen.findByRole('alert')).toHaveTextContent('工具不存在')
    expect(screen.getByRole('link', { name: '返回工具列表' })).toHaveAttribute(
      'href',
      '/tools',
    )
  })
})
