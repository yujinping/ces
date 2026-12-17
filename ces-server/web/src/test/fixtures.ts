import type {
  Machine,
  Overview,
  TokenSummary,
  ToolDetail,
} from '@/api/types'

const sha = (char: string) => char.repeat(64)

export function sampleToolDetail(overrides: Partial<ToolDetail> = {}): ToolDetail {
  const asset = {
    platform: 'darwin/arm64',
    filename: 'codex-aarch64-apple-darwin.tar.gz',
    url: 'https://github.com/openai/codex/releases/download/rust-v0.177.4/codex-aarch64-apple-darwin.tar.gz',
    sha256: sha('a'),
    format: 'tar.gz',
  }
  return {
    id: 'codex',
    name: 'codex',
    driver: 'release',
    desired_version: '0.177.4',
    latest_version: '0.177.4',
    track: 'latest',
    targets: ['company-mbp'],
    all_machines: false,
    last_checked_at: '2026-12-17T08:00:00Z',
    status: 'ok',
    enabled: true,
    source: {
      kind: 'github',
      url: 'https://github.com/openai/codex',
      repo: 'openai/codex',
    },
    install: {
      command: 'codex',
      tag_template: 'rust-v$VERSION',
      asset_template: 'codex-$TRIPLE.tar.gz',
      checksum_source: 'GitHub release page sha256 digest',
    },
    versions: [
      {
        version: '0.177.4',
        tag: 'rust-v0.177.4',
        discovered_at: '2026-12-16T08:00:00Z',
        checksum_ok: true,
        desired: true,
      },
      {
        version: '0.177.0',
        tag: 'rust-v0.177.0',
        discovered_at: '2026-12-01T08:00:00Z',
        checksum_ok: true,
        desired: false,
      },
    ],
    assets: [asset],
    asset_candidates: [{ ...asset, selected: true, needs_choice: false }],
    ...overrides,
  }
}

export function sampleOverview(overrides: Partial<Overview> = {}): Overview {
  return {
    machine_count: 4,
    online_machine_count: 3,
    drifted_tools: [
      {
        id: 'codex',
        name: 'codex',
        desired_version: '0.177.4',
        reason: '期望版本 0.177.4，机器实际 0.177.0',
      },
    ],
    recent_failures: [
      {
        machine_name: 'company-mbp',
        tool_name: 'codex',
        reason: 'sha256 mismatch',
        at: '2026-12-17T09:00:00Z',
      },
    ],
    recent_syncs: [
      {
        id: 'run-1',
        machine_name: 'company-mbp',
        started_at: '2026-12-17T08:00:00Z',
        status: 'ok',
      },
    ],
    ...overrides,
  }
}

export function sampleMachine(overrides: Partial<Machine> = {}): Machine {
  return {
    id: 'machine-1',
    name: 'company-mbp',
    hostname: 'company-mbp.local',
    os: 'darwin',
    arch: 'amd64',
    client_version: '0.8.0',
    group: 'office',
    last_seen_at: '2026-12-17T09:30:00Z',
    last_sync: {
      id: 'run-1',
      machine_id: 'machine-1',
      machine_name: 'company-mbp',
      started_at: '2026-12-17T09:00:00Z',
      status: 'failed',
      failure_reason: 'codex 校验失败：sha256 mismatch',
    },
    inventory: [
      {
        kind: 'tool',
        id: 'codex',
        version: '0.177.0',
        path: '/usr/local/bin/codex',
        managed: true,
      },
      {
        kind: 'tool',
        id: 'jq',
        version: '1.7.1',
        path: '/opt/homebrew/bin/jq',
        managed: false,
      },
    ],
    drift: [
      {
        tool_id: 'codex',
        tool_name: 'codex',
        desired_version: '0.177.4',
        installed_version: '0.177.0',
        reason: '安装版本落后于期望版本',
      },
    ],
    ...overrides,
  }
}

export function sampleToken(overrides: Partial<TokenSummary> = {}): TokenSummary {
  return {
    id: 'token-1',
    name: 'company-mbp',
    machine_name: 'company-mbp',
    group: 'office',
    created_at: '2026-12-17T08:00:00Z',
    last_used_at: '2026-12-17T09:30:00Z',
    status: 'active',
    ...overrides,
  }
}
