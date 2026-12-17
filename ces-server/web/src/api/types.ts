export type Driver = 'release' | 'npm' | 'brew'
export type Track = 'latest' | 'pinned'
export type ToolStatus = 'ok' | 'drift' | 'blocked' | 'error'
export type SyncStatus = 'ok' | 'failed' | 'partial' | 'blocked' | 'running'

export interface SessionResponse {
  authenticated: boolean
  csrf_token?: string
}

export interface LoginResponse {
  csrf_token?: string
}

export interface DriftedTool {
  id: string
  name: string
  desired_version: string
  reason: string
}

export interface SyncFailure {
  machine_id?: string
  machine_name: string
  tool_name?: string
  reason: string
  at: string
}

export interface SyncRun {
  id: string
  machine_id?: string
  machine_name: string
  started_at: string
  finished_at?: string
  status: SyncStatus
  failure_reason?: string
}

export interface Overview {
  machine_count: number
  online_machine_count: number
  drifted_tools: DriftedTool[]
  recent_failures: SyncFailure[]
  recent_syncs: SyncRun[]
}

export interface ToolSummary {
  id: string
  name: string
  driver: Driver
  desired_version: string
  latest_version?: string
  track: Track
  targets: string[]
  all_machines: boolean
  last_checked_at?: string
  status: ToolStatus
  status_reason?: string
  enabled: boolean
}

export interface ToolSource {
  kind: string
  url: string
  repo?: string
  package?: string
  formula?: string
}

export interface ToolInstallInfo {
  command: string
  tag_template?: string
  asset_template?: string
  checksum_source?: string
}

export interface ToolAsset {
  platform: string
  url: string
  filename?: string
  sha256?: string
  format?: string
  entry?: string
}

export interface AssetCandidate extends ToolAsset {
  selected: boolean
  needs_choice?: boolean
}

export interface AssetChoice {
  platform: string
  url: string
}

export interface ToolVersion {
  version: string
  tag?: string
  discovered_at?: string
  checksum_ok?: boolean
  desired?: boolean
  assets?: ToolAsset[]
}

export interface ToolDetail extends ToolSummary {
  source: ToolSource
  install: ToolInstallInfo
  versions: ToolVersion[]
  assets: ToolAsset[]
  asset_candidates: AssetCandidate[]
}

export interface DraftAsset {
  id: string
  platform: string
  filename: string
  url: string
  sha256?: string
  kind?: string
  selected: boolean
}

export interface ToolDraft {
  url: string
  driver: Driver
  source: string
  latest_version: string
  tag_template: string
  asset_template: string
  checksum_source: string
  command: string
  track: Track
  pinned_version?: string
  all_machines: boolean
  targets: string[]
  warnings: string[]
  asset_ambiguous: boolean
  assets: DraftAsset[]
}

export interface ToolPatch {
  desired_version?: string
  track?: Track
  targets?: string[]
  all_machines?: boolean
  enabled?: boolean
}

export interface InventoryItem {
  kind: string
  id: string
  version?: string
  path?: string
  managed: boolean
}

export interface DriftItem {
  tool_id: string
  tool_name: string
  desired_version: string
  installed_version?: string
  reason: string
  blocked?: boolean
}

export interface Machine {
  id: string
  name: string
  hostname: string
  os: string
  arch: string
  client_version: string
  group?: string
  last_seen_at?: string
  last_sync?: SyncRun
  inventory: InventoryItem[]
  drift: DriftItem[]
}

export interface TokenSummary {
  id: string
  name?: string
  machine_id?: string
  machine_name?: string
  group?: string
  created_at: string
  last_used_at?: string | null
  revoked_at?: string | null
  status: 'active' | 'revoked'
}

export interface CreateTokenInput {
  name?: string
  group?: string
}

export interface CreateTokenResponse {
  token: TokenSummary
  secret: string
}
