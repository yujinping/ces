import { ApiError, type AdminApi } from './client'
import type {
  AssetCandidate,
  CreateTokenInput,
  CreateTokenResponse,
  Machine,
  Overview,
  ToolDetail,
  ToolDraft,
  ToolPatch,
  TokenSummary,
} from './types'

const sha = (char: string) => char.repeat(64)

export function sampleDraft(overrides: Partial<ToolDraft> = {}): ToolDraft {
  return {
    url: 'https://github.com/openai/codex',
    driver: 'release',
    source: 'openai/codex',
    latest_version: '0.177.4',
    tag_template: 'rust-v$VERSION',
    asset_template: 'codex-$TRIPLE.tar.gz',
    checksum_source: 'GitHub release page sha256 digest',
    command: 'codex',
    track: 'latest',
    pinned_version: '',
    all_machines: true,
    targets: [],
    warnings: ['该仓库还有 package、app-server 等资产，已选择最匹配的独立二进制。'],
    asset_ambiguous: false,
    assets: [
      {
        id: 'darwin-arm64',
        platform: 'darwin/arm64',
        filename: 'codex-aarch64-apple-darwin.tar.gz',
        url: 'https://github.com/openai/codex/releases/download/rust-v0.177.4/codex-aarch64-apple-darwin.tar.gz',
        sha256: sha('a'),
        selected: true,
      },
    ],
    ...overrides,
  }
}

export function emptyOverview(): Overview {
  return {
    machine_count: 0,
    online_machine_count: 0,
    drifted_tools: [],
    recent_failures: [],
    recent_syncs: [],
  }
}

export interface MockState {
  authenticated: boolean
  csrfToken: string
  loginToken?: string
  overview: Overview
  tools: ToolDetail[]
  machines: Machine[]
  tokens: TokenSummary[]
  discover: (url: string) => Promise<ToolDraft>
  nextTokenSecret: string
  errors: Partial<Record<keyof AdminApi, Error>>
  unauthorizedOn: Set<keyof AdminApi>
}

export interface MockCall {
  method: keyof AdminApi
  args: unknown[]
}

export interface MockApi {
  api: AdminApi
  state: MockState
  calls: MockCall[]
}

function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

function nowIso(): string {
  return new Date().toISOString()
}

export function createMockApi(overrides: Partial<MockState> = {}): MockApi {
  const state: MockState = {
    authenticated: true,
    csrfToken: 'csrf-test-token',
    overview: emptyOverview(),
    tools: [],
    machines: [],
    tokens: [],
    discover: async () => sampleDraft(),
    nextTokenSecret: 'ces_tok_secret_once_123',
    errors: {},
    unauthorizedOn: new Set(),
    ...overrides,
  }

  const calls: MockCall[] = []

  function guard(method: keyof AdminApi): void {
    calls.push({ method, args: [] })
    const failure = state.errors[method]
    if (failure) throw failure
    if (state.unauthorizedOn.has(method) || !state.authenticated) {
      throw new ApiError(401, '未登录或会话已过期')
    }
  }

  function record<T>(args: unknown[], run: () => T): T {
    calls[calls.length - 1].args = args
    return run()
  }

  function findTool(id: string): ToolDetail {
    const tool = state.tools.find((item) => item.id === id)
    if (!tool) throw new ApiError(404, `工具 ${id} 不存在`)
    return tool
  }

  const api: AdminApi = {
    async login(token: string) {
      calls.push({ method: 'login', args: [token] })
      const failure = state.errors.login
      if (failure) throw failure
      if (state.loginToken !== undefined && token !== state.loginToken) {
        throw new ApiError(401, '管理员 token 无效')
      }
      state.authenticated = true
      return { csrf_token: state.csrfToken }
    },
    async getSession() {
      calls.push({ method: 'getSession', args: [] })
      const failure = state.errors.getSession
      if (failure) throw failure
      if (!state.authenticated) throw new ApiError(401, '未登录')
      return { authenticated: true, csrf_token: state.csrfToken }
    },
    async logout() {
      calls.push({ method: 'logout', args: [] })
      const failure = state.errors.logout
      if (failure) throw failure
      state.authenticated = false
    },
    async getOverview() {
      guard('getOverview')
      return record([], () => clone(state.overview))
    },
    async listTools() {
      guard('listTools')
      return record([], () => clone(state.tools))
    },
    async getTool(id: string) {
      guard('getTool')
      return record([id], () => clone(findTool(id)))
    },
    async createTool(draft: ToolDraft) {
      guard('createTool')
      return record([clone(draft)], () => {
        let id = draft.command.trim() || draft.source.split('/').pop() || 'tool'
        if (state.tools.some((item) => item.id === id)) {
          id = `${id}-${state.tools.length + 1}`
        }
        const timestamp = nowIso()
        const desired =
          draft.track === 'pinned' && draft.pinned_version
            ? draft.pinned_version
            : draft.latest_version
        const tool: ToolDetail = {
          id,
          name: id,
          driver: draft.driver,
          desired_version: desired,
          latest_version: draft.latest_version,
          track: draft.track,
          targets: draft.targets,
          all_machines: draft.all_machines,
          last_checked_at: timestamp,
          status: 'ok',
          enabled: true,
          source: {
            kind: draft.driver === 'release' ? 'github' : draft.driver,
            url: draft.url,
            repo: draft.driver === 'release' ? draft.source : undefined,
            package: draft.driver === 'npm' ? draft.source : undefined,
            formula: draft.driver === 'brew' ? draft.source : undefined,
          },
          install: {
            command: draft.command,
            tag_template: draft.tag_template,
            asset_template: draft.asset_template,
            checksum_source: draft.checksum_source,
          },
          versions: [
            {
              version: desired,
              discovered_at: timestamp,
              checksum_ok: true,
              desired: true,
            },
          ],
          assets: draft.assets
            .filter((asset) => asset.selected)
            .map((asset) => ({
              platform: asset.platform,
              url: asset.url,
              filename: asset.filename,
              sha256: asset.sha256,
            })),
          asset_candidates: draft.assets.map(
            (asset): AssetCandidate => ({
              platform: asset.platform,
              url: asset.url,
              filename: asset.filename,
              sha256: asset.sha256,
              selected: asset.selected,
              needs_choice: false,
            }),
          ),
        }
        state.tools.push(tool)
        return clone(tool)
      })
    },
    async updateTool(id: string, patch: ToolPatch) {
      guard('updateTool')
      return record([id, clone(patch)], () => {
        const tool = findTool(id)
        if (patch.desired_version !== undefined) {
          tool.desired_version = patch.desired_version
          tool.track = 'pinned'
          tool.versions = tool.versions.map((version) => ({
            ...version,
            desired: version.version === patch.desired_version,
          }))
        }
        if (patch.track !== undefined) tool.track = patch.track
        if (patch.targets !== undefined) tool.targets = [...patch.targets]
        if (patch.all_machines !== undefined) tool.all_machines = patch.all_machines
        if (patch.enabled !== undefined) tool.enabled = patch.enabled
        return clone(tool)
      })
    },
    async chooseAsset(id, input) {
      guard('chooseAsset')
      return record([id, clone(input)], () => {
        const tool = findTool(id)
        const chosen = tool.asset_candidates.find(
          (asset) => asset.platform === input.platform && asset.url === input.url,
        )
        if (!chosen) throw new ApiError(400, '资产候选不存在')
        tool.asset_candidates = tool.asset_candidates.map((asset) =>
          asset.platform === input.platform
            ? { ...asset, selected: asset.url === input.url, needs_choice: false }
            : asset,
        )
        const selected = {
          platform: chosen.platform,
          url: chosen.url,
          filename: chosen.filename,
          sha256: chosen.sha256,
          format: chosen.format,
          entry: chosen.entry,
        }
        const index = tool.assets.findIndex(
          (asset) => asset.platform === input.platform,
        )
        if (index >= 0) tool.assets[index] = selected
        else tool.assets.push(selected)
        return clone(tool)
      })
    },
    async deleteTool(id: string) {
      guard('deleteTool')
      record([id], () => {
        const index = state.tools.findIndex((item) => item.id === id)
        if (index >= 0) state.tools.splice(index, 1)
      })
    },
    async discover(url: string) {
      guard('discover')
      calls[calls.length - 1].args = [url]
      return clone(await state.discover(url))
    },
    async listMachines() {
      guard('listMachines')
      return record([], () => clone(state.machines))
    },
    async listTokens() {
      guard('listTokens')
      return record([], () => clone(state.tokens))
    },
    async createToken(input: CreateTokenInput): Promise<CreateTokenResponse> {
      guard('createToken')
      return record([clone(input)], () => {
        const id = `token-${state.tokens.length + 1}`
        const token: TokenSummary = {
          id,
          name: input.name,
          machine_name: input.name,
          group: input.group,
          created_at: nowIso(),
          status: 'active',
        }
        state.tokens = [token, ...state.tokens]
        return { token: clone(token), secret: state.nextTokenSecret }
      })
    },
    async revokeToken(id: string) {
      guard('revokeToken')
      record([id], () => {
        const token = state.tokens.find((item) => item.id === id)
        if (!token) throw new ApiError(404, 'token 不存在')
        token.status = 'revoked'
        token.revoked_at = nowIso()
      })
    },
  }

  return { api, state, calls }
}
