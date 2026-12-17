import { useCallback, useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useApi } from '@/api/context'
import type {
  AssetCandidate,
  Machine,
  ToolAsset,
  ToolDetail,
  ToolPatch,
  ToolStatus,
} from '@/api/types'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { ErrorState, LoadingState } from '@/components/States'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog } from '@/components/ui/dialog'
import { Select } from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  driverLabels,
  formatTargets,
  formatTime,
  toolStatusLabels,
  trackLabels,
} from '@/lib/format'
import { cn } from '@/lib/utils'

type ConfirmState =
  | { kind: 'pin' }
  | { kind: 'follow' }
  | { kind: 'rollback'; version: string }

function statusVariant(status: ToolStatus) {
  if (status === 'ok') return 'success' as const
  if (status === 'error') return 'destructive' as const
  return 'warning' as const
}

function confirmCopy(confirm: ConfirmState) {
  if (confirm.kind === 'pin') {
    return {
      title: '固定版本？',
      description: '固定后工具不会自动跟随上游新版本，仍可手动选择版本。',
      confirmLabel: '确认固定',
    }
  }
  if (confirm.kind === 'follow') {
    return {
      title: '跟随最新？',
      description: '恢复自动跟随上游最新稳定版本。',
      confirmLabel: '确认跟随',
    }
  }
  return {
    title: `回滚到 ${confirm.version}？`,
    description: `期望版本将改为 ${confirm.version}，并转为固定版本，客户端下一次同步自动降级。`,
    confirmLabel: '确认回滚',
  }
}

interface PlatformAssetGroup {
  platform: string
  current?: ToolAsset
  candidates: AssetCandidate[]
  needsChoice: boolean
}

function selectedAssetURLs(tool: ToolDetail): Record<string, string> {
  return Object.fromEntries(tool.assets.map((asset) => [asset.platform, asset.url]))
}

function platformAssetGroups(tool: ToolDetail): PlatformAssetGroup[] {
  const order: string[] = []
  const candidatesByPlatform = new Map<string, AssetCandidate[]>()
  const ensurePlatform = (platform: string) => {
    if (!candidatesByPlatform.has(platform)) {
      candidatesByPlatform.set(platform, [])
      order.push(platform)
    }
  }

  for (const asset of tool.assets) ensurePlatform(asset.platform)
  for (const candidate of tool.asset_candidates) {
    ensurePlatform(candidate.platform)
    const candidates = candidatesByPlatform.get(candidate.platform)!
    if (!candidates.some((item) => item.url === candidate.url)) candidates.push(candidate)
  }

  return order.map((platform) => {
    const current = tool.assets.find((asset) => asset.platform === platform)
    const candidates = [...candidatesByPlatform.get(platform)!]
    if (current && !candidates.some((candidate) => candidate.url === current.url)) {
      candidates.push({ ...current, selected: true })
    }
    return {
      platform,
      current,
      candidates,
      needsChoice: candidates.some((candidate) => candidate.needs_choice === true),
    }
  })
}

export function ToolDetailPage() {
  const { id } = useParams<{ id: string }>()
  const api = useApi()
  const [tool, setTool] = useState<ToolDetail | null>(null)
  const [machines, setMachines] = useState<Machine[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, setConfirm] = useState<ConfirmState | null>(null)
  const [confirmError, setConfirmError] = useState('')
  const [targetsOpen, setTargetsOpen] = useState(false)
  const [targetsAll, setTargetsAll] = useState(false)
  const [targetNames, setTargetNames] = useState<string[]>([])
  const [targetsError, setTargetsError] = useState('')
  const [assetDrafts, setAssetDrafts] = useState<Record<string, string>>({})
  const [assetBusy, setAssetBusy] = useState<string | null>(null)
  const [assetErrors, setAssetErrors] = useState<Record<string, string>>({})

  const load = useCallback(async () => {
    if (!id) {
      setError('缺少工具 ID')
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    try {
      const [toolData, machineList] = await Promise.all([
        api.getTool(id),
        api.listMachines().catch(() => []),
      ])
      setTool(toolData)
      setAssetDrafts(selectedAssetURLs(toolData))
      setAssetErrors({})
      setMachines(machineList)
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载工具失败')
    } finally {
      setLoading(false)
    }
  }, [api, id])

  useEffect(() => {
    void load()
  }, [load])

  function openConfirm(next: ConfirmState) {
    setConfirmError('')
    setConfirm(next)
  }

  async function applyPatch(patch: ToolPatch): Promise<boolean> {
    if (!id) return false
    setBusy(true)
    try {
      const updated = await api.updateTool(id, patch)
      setTool(updated)
      setAssetDrafts(selectedAssetURLs(updated))
      return true
    } catch (err) {
      throw err
    } finally {
      setBusy(false)
    }
  }

  async function handleConfirm() {
    if (!confirm) return
    setConfirmError('')
    try {
      if (confirm.kind === 'pin') {
        await applyPatch({ track: 'pinned' })
      } else if (confirm.kind === 'follow') {
        await applyPatch({ track: 'latest' })
      } else {
        await applyPatch({ desired_version: confirm.version, track: 'pinned' })
      }
      setConfirm(null)
    } catch (err) {
      setConfirmError(err instanceof Error ? err.message : '操作失败')
    }
  }

  function openTargets() {
    if (!tool) return
    setTargetsAll(tool.all_machines)
    setTargetNames(tool.all_machines ? [] : [...tool.targets])
    setTargetsError('')
    setTargetsOpen(true)
  }

  function toggleTarget(name: string) {
    setTargetNames((prev) =>
      prev.includes(name) ? prev.filter((item) => item !== name) : [...prev, name],
    )
  }

  async function handleApplyTargets() {
    setTargetsError('')
    const patch: ToolPatch = targetsAll
      ? { all_machines: true, targets: [] }
      : { all_machines: false, targets: targetNames }
    try {
      await applyPatch(patch)
      setTargetsOpen(false)
    } catch (err) {
      setTargetsError(err instanceof Error ? err.message : '修改目标失败')
    }
  }

  function updateAssetDraft(platform: string, url: string) {
    setAssetDrafts((prev) => ({ ...prev, [platform]: url }))
    setAssetErrors((prev) => (prev[platform] ? { ...prev, [platform]: '' } : prev))
  }

  function resetAssetDraft(platform: string) {
    if (!tool) return
    const current = tool.assets.find((asset) => asset.platform === platform)
    setAssetDrafts((prev) => ({ ...prev, [platform]: current?.url ?? '' }))
    setAssetErrors((prev) => (prev[platform] ? { ...prev, [platform]: '' } : prev))
  }

  async function handleChooseAsset(platform: string, url: string) {
    if (!id || !url || assetBusy) return
    const current = tool?.assets.find((asset) => asset.platform === platform)
    const needsChoice = tool?.asset_candidates.some(
      (asset) => asset.platform === platform && asset.needs_choice === true,
    )
    if (current?.url === url && !needsChoice) return
    setAssetBusy(platform)
    setAssetErrors((prev) => ({ ...prev, [platform]: '' }))
    try {
      const updated = await api.chooseAsset(id, { platform, url })
      setTool(updated)
      const current = updated.assets.find((asset) => asset.platform === platform)
      setAssetDrafts((prev) => ({ ...prev, [platform]: current?.url ?? url }))
    } catch (err) {
      setAssetErrors((prev) => ({
        ...prev,
        [platform]: err instanceof Error ? err.message : '保存资产选择失败',
      }))
    } finally {
      setAssetBusy(null)
    }
  }

  const confirmText = confirm ? confirmCopy(confirm) : null
  const assetGroups = tool ? platformAssetGroups(tool) : []

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <Link
            to="/tools"
            className="text-sm text-muted-foreground underline-offset-4 hover:underline"
          >
            返回工具列表
          </Link>
          <h1 className="mt-2 text-2xl font-semibold tracking-tight">
            {tool?.name ?? '工具详情'}
          </h1>
        </div>
        {tool && (
          <div className="flex items-center gap-2">
            {tool.track === 'latest' ? (
              <Button variant="outline" onClick={() => openConfirm({ kind: 'pin' })}>
                固定版本
              </Button>
            ) : (
              <Button variant="outline" onClick={() => openConfirm({ kind: 'follow' })}>
                跟随最新
              </Button>
            )}
          </div>
        )}
      </div>

      {loading ? (
        <LoadingState text="正在加载工具…" />
      ) : error ? (
        <ErrorState message={error} onRetry={load} />
      ) : tool ? (
        <div className="space-y-6">
          <section className="rounded-xl border bg-card p-6">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-base font-semibold">基本信息</h2>
              <div className="flex items-center gap-2">
                <Badge variant="secondary">{trackLabels[tool.track]}</Badge>
                <Badge variant={statusVariant(tool.status)}>
                  {toolStatusLabels[tool.status]}
                </Badge>
              </div>
            </div>
            <dl className="mt-4 grid gap-x-8 gap-y-3 sm:grid-cols-2">
              <InfoRow
                label="来源"
                value={
                  tool.source.repo ??
                  tool.source.package ??
                  tool.source.formula ??
                  tool.source.url
                }
              />
              <InfoRow label="安装方式" value={driverLabels[tool.driver]} />
              <InfoRow label="命令名" value={tool.install.command} />
              <InfoRow label="Tag 规则" value={tool.install.tag_template ?? '—'} />
              <InfoRow label="资产模板" value={tool.install.asset_template ?? '—'} />
              <InfoRow
                label="校验方式"
                value={tool.install.checksum_source ?? '—'}
              />
              <InfoRow label="期望版本" value={tool.desired_version} />
              <InfoRow label="上游最新版本" value={tool.latest_version ?? '—'} />
              <InfoRow label="最近检查" value={formatTime(tool.last_checked_at)} />
            </dl>
            {tool.status_reason && (
              <Alert variant="warning" role="status" className="mt-4">
                {tool.status_reason}
              </Alert>
            )}
          </section>

          <section className="rounded-xl border bg-card p-6">
            <h2 className="text-base font-semibold">版本历史</h2>
            {tool.versions.length === 0 ? (
              <p className="mt-3 text-sm text-muted-foreground">还没有版本记录</p>
            ) : (
              <div className="mt-3">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>版本</TableHead>
                      <TableHead>Tag</TableHead>
                      <TableHead>发现时间</TableHead>
                      <TableHead>校验</TableHead>
                      <TableHead>操作</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {tool.versions.map((version) => (
                      <TableRow key={version.version}>
                        <TableCell className="font-medium">
                          <span>{version.version}</span>
                          {version.desired && (
                            <Badge variant="success" className="ml-2">
                              当前期望
                            </Badge>
                          )}
                        </TableCell>
                        <TableCell>{version.tag ?? '—'}</TableCell>
                        <TableCell>{formatTime(version.discovered_at)}</TableCell>
                        <TableCell>
                          {version.checksum_ok === false ? (
                            <Badge variant="destructive">缺少校验</Badge>
                          ) : (
                            '已校验'
                          )}
                        </TableCell>
                        <TableCell>
                          {!version.desired && (
                            <Button
                              size="sm"
                              variant="outline"
                              aria-label={`回滚到 ${version.version}`}
                              onClick={() =>
                                openConfirm({
                                  kind: 'rollback',
                                  version: version.version,
                                })
                              }
                            >
                              回滚
                            </Button>
                          )}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
          </section>

          <section className="rounded-xl border bg-card p-6">
            <h2 className="text-base font-semibold">平台资产</h2>
            {assetGroups.length === 0 ? (
              <p className="mt-3 text-sm text-muted-foreground">还没有平台资产</p>
            ) : (
              <div className="mt-3">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>平台</TableHead>
                      <TableHead>当前资产</TableHead>
                      <TableHead>操作</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {assetGroups.map((group) => {
                      const currentURL = group.current?.url ?? ''
                      const draftURL = assetDrafts[group.platform] ?? currentURL
                      const showChoice = group.needsChoice && group.candidates.length > 1
                      const assetError = assetErrors[group.platform]
                      return (
                        <TableRow key={group.platform}>
                          <TableCell>{group.platform}</TableCell>
                          <TableCell>
                            {showChoice ? (
                              <>
                                <Select
                                  aria-label={`${group.platform} 资产`}
                                  value={draftURL}
                                  disabled={assetBusy === group.platform}
                                  onChange={(event) =>
                                    updateAssetDraft(group.platform, event.target.value)
                                  }
                                >
                                  {group.candidates.map((candidate) => (
                                    <option key={candidate.url} value={candidate.url}>
                                      {candidate.filename || candidate.url}
                                    </option>
                                  ))}
                                </Select>
                                <p className="mt-1 text-xs text-muted-foreground">
                                  自动选择存在歧义，请确认
                                </p>
                              </>
                            ) : (
                              <span>{group.current?.filename ?? group.current?.url ?? '—'}</span>
                            )}
                            {assetError && (
                              <Alert variant="destructive" className="mt-2 p-2 text-xs">
                                {assetError}
                              </Alert>
                            )}
                          </TableCell>
                          <TableCell>
                            {showChoice && (
                              <div className="flex gap-2">
                                <Button
                                  size="sm"
                                  disabled={!draftURL}
                                  loading={assetBusy === group.platform}
                                  onClick={() => void handleChooseAsset(group.platform, draftURL)}
                                >
                                  保存选择
                                </Button>
                                <Button
                                  size="sm"
                                  variant="outline"
                                  disabled={assetBusy === group.platform}
                                  onClick={() => resetAssetDraft(group.platform)}
                                >
                                  取消
                                </Button>
                              </div>
                            )}
                          </TableCell>
                        </TableRow>
                      )
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
          </section>

          <section className="rounded-xl border bg-card p-6">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-base font-semibold">目标机器</h2>
              <Button size="sm" variant="outline" onClick={openTargets}>
                修改目标
              </Button>
            </div>
            <p className="mt-3 text-sm">
              {formatTargets(tool.targets, tool.all_machines)}
            </p>
          </section>
        </div>
      ) : null}

      {confirm && confirmText && (
        <ConfirmDialog
          open
          title={confirmText.title}
          description={confirmText.description}
          confirmLabel={confirmText.confirmLabel}
          busy={busy}
          error={confirmError}
          onConfirm={handleConfirm}
          onCancel={() => {
            if (busy) return
            setConfirm(null)
            setConfirmError('')
          }}
        />
      )}

      <Dialog
        open={targetsOpen}
        title="修改目标机器"
        description="选择将应用该工具的机器；修改后客户端下一次同步生效。"
        onClose={() => {
          if (!busy) setTargetsOpen(false)
        }}
        footer={
          <>
            <Button
              variant="outline"
              onClick={() => setTargetsOpen(false)}
              disabled={busy}
            >
              取消
            </Button>
            <Button onClick={handleApplyTargets} loading={busy}>
              确认修改
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          {targetsError && <Alert variant="destructive">{targetsError}</Alert>}
          <label className="flex items-center gap-2 text-sm font-medium">
            <input
              type="checkbox"
              checked={targetsAll}
              onChange={(event) => {
                setTargetsAll(event.target.checked)
                if (event.target.checked) setTargetNames([])
              }}
            />
            全部机器
          </label>
          <div className="space-y-2 rounded-md border p-3">
            {machines.length === 0 ? (
              <p className="text-sm text-muted-foreground">还没有机器接入</p>
            ) : (
              machines.map((machine) => (
                <label
                  key={machine.id}
                  className={cn(
                    'flex items-center gap-2 text-sm',
                    targetsAll && 'opacity-60',
                  )}
                >
                  <input
                    type="checkbox"
                    checked={targetsAll || targetNames.includes(machine.name)}
                    disabled={targetsAll}
                    onChange={() => toggleTarget(machine.name)}
                  />
                  {machine.name}
                </label>
              ))
            )}
          </div>
        </div>
      </Dialog>
    </div>
  )
}

function InfoRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-start justify-between gap-4 border-b border-dashed pb-2 text-sm last:border-0">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="text-right font-medium">{value}</dd>
    </div>
  )
}
