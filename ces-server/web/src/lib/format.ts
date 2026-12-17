import type { Driver, SyncStatus, ToolStatus, Track } from '@/api/types'

export const driverLabels: Record<Driver, string> = {
  release: 'GitHub Release',
  npm: 'npm',
  brew: 'Homebrew',
}

export const trackLabels: Record<Track, string> = {
  latest: '跟随最新',
  pinned: '固定版本',
}

export const toolStatusLabels: Record<ToolStatus, string> = {
  ok: '正常',
  drift: '漂移',
  blocked: '阻塞',
  error: '错误',
}

export const syncStatusLabels: Record<SyncStatus, string> = {
  ok: '成功',
  failed: '失败',
  partial: '部分失败',
  blocked: '阻塞',
  running: '进行中',
}

export function formatTime(value?: string | null): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const pad = (part: number) => String(part).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

export function formatTargets(targets: string[], allMachines: boolean): string {
  if (allMachines) return '全部机器'
  if (targets.length === 0) return '未指定'
  return targets.join('、')
}
