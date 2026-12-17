import { act, screen, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { createMockApi, sampleDraft } from '@/api/mock'
import { renderApp } from '@/test/render-app'

describe('新增工具页', () => {
  it('粘贴 URL 后识别 loading，展示可编辑草稿，取消不保存', async () => {
    const mock = createMockApi()
    let resolveDiscover!: (draft: ReturnType<typeof sampleDraft>) => void
    mock.state.discover = () =>
      new Promise((resolve) => {
        resolveDiscover = resolve
      })
    const { user } = renderApp(mock.api, '/tools/new')

    expect(await screen.findByRole('heading', { name: '新增工具' })).toBeInTheDocument()
    await user.type(
      screen.getByLabelText('工具 URL'),
      'https://github.com/openai/codex',
    )
    await user.click(screen.getByRole('button', { name: '识别' }))

    expect(screen.getByText('正在识别 URL…')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '识别' })).toBeDisabled()

    await act(async () => {
      resolveDiscover(sampleDraft())
    })

    expect(
      await screen.findByRole('heading', { name: '识别结果（可编辑）' }),
    ).toBeInTheDocument()
    expect(screen.getByLabelText('来源')).toHaveValue('openai/codex')
    expect(screen.getByLabelText('Tag 规则')).toHaveValue('rust-v$VERSION')
    expect(screen.getByLabelText('资产模板')).toHaveValue('codex-$TRIPLE.tar.gz')
    expect(screen.getByLabelText('命令名')).toHaveValue('codex')
    expect(screen.getByText('0.177.4')).toBeInTheDocument()
    expect(
      screen.getByText('该仓库还有 package、app-server 等资产，已选择最匹配的独立二进制。'),
    ).toBeInTheDocument()
    expect(screen.queryByText('候选资产（请选择）')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '平台资产' })).not.toBeInTheDocument()
    expect(screen.queryByRole('radio')).not.toBeInTheDocument()

    await user.clear(screen.getByLabelText('命令名'))
    await user.type(screen.getByLabelText('命令名'), 'codex-cli')
    expect(screen.getByLabelText('命令名')).toHaveValue('codex-cli')

    await user.click(screen.getByRole('button', { name: '取消' }))

    expect(await screen.findByRole('heading', { name: '工具' })).toBeInTheDocument()
    expect(mock.calls.some((call) => call.method === 'createTool')).toBe(false)
  })

  it('修改草稿字段后确认保存', async () => {
    const mock = createMockApi()
    mock.state.discover = async () => sampleDraft()
    const { user } = renderApp(mock.api, '/tools/new')

    await screen.findByRole('heading', { name: '新增工具' })
    await user.type(
      screen.getByLabelText('工具 URL'),
      'https://github.com/openai/codex',
    )
    await user.click(screen.getByRole('button', { name: '识别' }))
    await screen.findByRole('heading', { name: '识别结果（可编辑）' })

    await user.clear(screen.getByLabelText('命令名'))
    await user.type(screen.getByLabelText('命令名'), 'codex-cli')
    await user.selectOptions(screen.getByLabelText('版本策略'), 'pinned')
    await user.type(screen.getByLabelText('固定版本'), '0.177.4')

    await user.click(screen.getByRole('button', { name: '保存' }))

    await waitFor(() => {
      const call = mock.calls.find((item) => item.method === 'createTool')
      expect(call).toBeDefined()
      const saved = call!.args[0] as ReturnType<typeof sampleDraft>
      expect(saved.command).toBe('codex-cli')
      expect(saved.track).toBe('pinned')
      expect(saved.pinned_version).toBe('0.177.4')
      expect(saved.source).toBe('openai/codex')
      expect(saved.assets[0].selected).toBe(true)
    })
    expect(await screen.findByRole('heading', { name: 'codex-cli' })).toBeInTheDocument()
  })

  it('URL 为空时不发起识别请求', async () => {
    const mock = createMockApi()
    const { user } = renderApp(mock.api, '/tools/new')

    await screen.findByRole('heading', { name: '新增工具' })
    await user.click(screen.getByRole('button', { name: '识别' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('请输入工具 URL')
    expect(mock.calls.some((call) => call.method === 'discover')).toBe(false)
  })

  it('识别失败时展示错误，不显示草稿', async () => {
    const mock = createMockApi()
    mock.state.discover = async () => {
      throw new ApiError(502, '无法访问上游仓库')
    }
    const { user } = renderApp(mock.api, '/tools/new')

    await screen.findByRole('heading', { name: '新增工具' })
    await user.type(screen.getByLabelText('工具 URL'), 'https://github.com/openai/codex')
    await user.click(screen.getByRole('button', { name: '识别' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('无法访问上游仓库')
    expect(
      screen.queryByRole('heading', { name: '识别结果（可编辑）' }),
    ).not.toBeInTheDocument()
  })

  it('缺少 sha256 时显示警告并阻止保存', async () => {
    const mock = createMockApi()
    mock.state.discover = async () =>
      sampleDraft({
        assets: [
          {
            id: 'darwin-arm64',
            platform: 'darwin/arm64',
            filename: 'codex-aarch64-apple-darwin.tar.gz',
            url: 'https://example.com/codex.tar.gz',
            sha256: '',
            selected: true,
          },
        ],
      })
    const { user } = renderApp(mock.api, '/tools/new')

    await screen.findByRole('heading', { name: '新增工具' })
    await user.type(screen.getByLabelText('工具 URL'), 'https://github.com/openai/codex')
    await user.click(screen.getByRole('button', { name: '识别' }))

    expect(await screen.findByText(/缺少 sha256 校验值，不能保存/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存' })).toBeDisabled()
  })

  it('自动选择有平局警告时仍不展示候选列表并可直接保存', async () => {
    const mock = createMockApi()
    const ambiguous = sampleDraft({
      asset_ambiguous: true,
      warnings: ['darwin/arm64 存在同等匹配的资产，已按文件名稳定排序自动选择'],
      assets: [
        {
          id: 'darwin-arm64',
          platform: 'darwin/arm64',
          filename: 'codex-aarch64-apple-darwin.tar.gz',
          url: 'https://example.com/codex-aarch64-apple-darwin.tar.gz',
          sha256: 'b'.repeat(64),
          selected: true,
        },
        {
          id: 'darwin-arm64-2',
          platform: 'darwin/arm64',
          filename: 'codex-helper-aarch64-apple-darwin.tar.gz',
          url: 'https://example.com/codex-helper-aarch64-apple-darwin.tar.gz',
          sha256: 'c'.repeat(64),
          selected: false,
        },
        {
          id: 'linux-amd64',
          platform: 'linux/amd64',
          filename: 'codex-x86_64-unknown-linux-musl.tar.gz',
          url: 'https://example.com/codex-x86_64-unknown-linux-musl.tar.gz',
          sha256: 'd'.repeat(64),
          selected: true,
        },
      ],
    })
    mock.state.discover = async () => ambiguous
    const { user } = renderApp(mock.api, '/tools/new')

    await screen.findByRole('heading', { name: '新增工具' })
    await user.type(screen.getByLabelText('工具 URL'), 'https://github.com/openai/codex')
    await user.click(screen.getByRole('button', { name: '识别' }))

    expect(
      await screen.findByText('darwin/arm64 存在同等匹配的资产，已按文件名稳定排序自动选择'),
    ).toBeInTheDocument()
    expect(screen.queryByText('候选资产（请选择）')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: '平台资产' })).not.toBeInTheDocument()
    expect(screen.queryByRole('radio')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存' })).toBeEnabled()

    await user.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => {
      const call = mock.calls.find((item) => item.method === 'createTool')
      expect(call).toBeDefined()
      const saved = call!.args[0] as ReturnType<typeof sampleDraft>
      const selected = saved.assets.filter((asset) => asset.selected)
      expect(selected.map((asset) => asset.platform)).toEqual([
        'darwin/arm64',
        'linux/amd64',
      ])
      expect(selected[0].id).toBe('darwin-arm64')
    })
  })

  it('保存失败时显示错误并保留草稿', async () => {
    const mock = createMockApi()
    mock.state.discover = async () => sampleDraft()
    mock.state.errors.createTool = new ApiError(500, '保存工具失败')
    const { user } = renderApp(mock.api, '/tools/new')

    await screen.findByRole('heading', { name: '新增工具' })
    await user.type(screen.getByLabelText('工具 URL'), 'https://github.com/openai/codex')
    await user.click(screen.getByRole('button', { name: '识别' }))
    await screen.findByRole('heading', { name: '识别结果（可编辑）' })
    await user.click(screen.getByRole('button', { name: '保存' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('保存工具失败')
    expect(screen.getByRole('heading', { name: '识别结果（可编辑）' })).toBeInTheDocument()
  })
})
