import type { ToolDraft } from '@/api/types'

const SHA256_PATTERN = /^[0-9a-fA-F]{64}$/

export function draftBlockers(draft: ToolDraft): string[] {
  const blockers: string[] = []
  if (!draft.source.trim()) blockers.push('请填写来源')
  if (!draft.command.trim()) blockers.push('请填写命令名')
  if (!draft.latest_version.trim()) blockers.push('缺少最新版本')
  if (draft.track === 'pinned' && !(draft.pinned_version ?? '').trim()) {
    blockers.push('请填写固定版本')
  }
  if (draft.driver === 'release') {
    if (draft.assets.length === 0) {
      blockers.push('没有可用的平台资产')
    } else {
      const selected = draft.assets.filter((asset) => asset.selected)
      if (selected.length === 0) {
        blockers.push('没有可用的平台资产')
      } else if (
        selected.some(
          (asset) => !asset.sha256 || !SHA256_PATTERN.test(asset.sha256.trim()),
        )
      ) {
        blockers.push('缺少 sha256 校验值，不能保存')
      }
    }
  } else if (
    draft.checksum_source.trim() === '' ||
    draft.checksum_source.trim().toLowerCase() === 'none'
  ) {
    blockers.push('缺少 sha256 校验值，不能保存')
  }
  return blockers
}
