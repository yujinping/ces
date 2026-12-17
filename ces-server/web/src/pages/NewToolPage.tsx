import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { useApi } from '@/api/context'
import type { ToolDraft } from '@/api/types'
import { PageHeader } from '@/components/PageHeader'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select } from '@/components/ui/select'
import { draftBlockers } from '@/lib/draft'
import { driverLabels } from '@/lib/format'

export function NewToolPage() {
  const api = useApi()
  const navigate = useNavigate()
  const [url, setUrl] = useState('')
  const [phase, setPhase] = useState<'idle' | 'discovering' | 'draft'>('idle')
  const [draft, setDraft] = useState<ToolDraft | null>(null)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')

  const blockers = draft ? draftBlockers(draft) : []

  async function handleDiscover(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = url.trim()
    if (!trimmed) {
      setError('请输入工具 URL')
      return
    }
    setPhase('discovering')
    setError('')
    setSaveError('')
    setDraft(null)
    try {
      const result = await api.discover(trimmed)
      setDraft({ ...result, url: result.url || trimmed })
      setPhase('draft')
    } catch (err) {
      setError(err instanceof Error ? err.message : '识别失败，请检查 URL')
      setPhase('idle')
    }
  }

  function updateDraft(patch: Partial<ToolDraft>) {
    setDraft((prev) => (prev ? { ...prev, ...patch } : prev))
  }

  async function handleSave() {
    if (!draft || blockers.length > 0 || saving) return
    setSaving(true)
    setSaveError('')
    try {
      const created = await api.createTool(draft)
      navigate(`/tools/${created.id}`)
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : '保存工具失败')
      setSaving(false)
    }
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="新增工具"
        description="粘贴上游 URL，识别后确认草稿再保存；保存前不会写入数据库。"
      />

      <Card>
        <CardHeader>
          <CardTitle>识别上游 URL</CardTitle>
        </CardHeader>
        <CardContent>
          <form className="flex flex-col gap-3 sm:flex-row sm:items-end" onSubmit={handleDiscover}>
            <div className="flex-1 space-y-2">
              <Label htmlFor="tool-url">工具 URL</Label>
              <Input
                id="tool-url"
                value={url}
                onChange={(event) => setUrl(event.target.value)}
                placeholder="https://github.com/openai/codex"
                disabled={phase === 'discovering'}
              />
            </div>
            <Button type="submit" loading={phase === 'discovering'}>
              识别
            </Button>
          </form>
          {phase === 'discovering' && (
            <p role="status" className="mt-3 text-sm text-muted-foreground">
              正在识别 URL…
            </p>
          )}
          {error && (
            <Alert variant="destructive" className="mt-3">
              {error}
            </Alert>
          )}
        </CardContent>
      </Card>

      {draft && (
        <Card>
          <CardHeader>
            <h2 className="text-lg font-semibold">识别结果（可编辑）</h2>
          </CardHeader>
          <CardContent className="space-y-5">
            {draft.warnings.length > 0 && (
              <Alert variant="warning" role="status">
                <ul className="list-inside list-disc space-y-1">
                  {draft.warnings.map((warning) => (
                    <li key={warning}>{warning}</li>
                  ))}
                </ul>
              </Alert>
            )}

            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-2">
                <Label htmlFor="draft-driver">安装方式</Label>
                <Select
                  id="draft-driver"
                  value={draft.driver}
                  onChange={(event) =>
                    updateDraft({ driver: event.target.value as ToolDraft['driver'] })
                  }
                >
                  <option value="release">{driverLabels.release}</option>
                  <option value="npm">{driverLabels.npm}</option>
                  <option value="brew">{driverLabels.brew}</option>
                </Select>
              </div>
              <div className="space-y-2">
                <Label htmlFor="draft-source">来源</Label>
                <Input
                  id="draft-source"
                  value={draft.source}
                  onChange={(event) => updateDraft({ source: event.target.value })}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="draft-command">命令名</Label>
                <Input
                  id="draft-command"
                  value={draft.command}
                  onChange={(event) => updateDraft({ command: event.target.value })}
                />
              </div>
              <div className="flex items-center justify-between rounded-md border px-3 py-2 text-sm">
                <span className="text-muted-foreground">最新版本</span>
                <span className="font-medium">{draft.latest_version}</span>
              </div>
              {draft.driver === 'release' && (
                <>
                  <div className="space-y-2">
                    <Label htmlFor="draft-tag-template">Tag 规则</Label>
                    <Input
                      id="draft-tag-template"
                      value={draft.tag_template}
                      onChange={(event) =>
                        updateDraft({ tag_template: event.target.value })
                      }
                    />
                  </div>
                  <div className="space-y-2">
                    <Label htmlFor="draft-asset-template">资产模板</Label>
                    <Input
                      id="draft-asset-template"
                      value={draft.asset_template}
                      onChange={(event) =>
                        updateDraft({ asset_template: event.target.value })
                      }
                    />
                  </div>
                </>
              )}
              <div className="space-y-2">
                <Label htmlFor="draft-checksum">校验方式</Label>
                <Input
                  id="draft-checksum"
                  value={draft.checksum_source}
                  onChange={(event) =>
                    updateDraft({ checksum_source: event.target.value })
                  }
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="draft-track">版本策略</Label>
                <Select
                  id="draft-track"
                  value={draft.track}
                  onChange={(event) =>
                    updateDraft({ track: event.target.value as ToolDraft['track'] })
                  }
                >
                  <option value="latest">跟随最新</option>
                  <option value="pinned">固定版本</option>
                </Select>
              </div>
              {draft.track === 'pinned' && (
                <div className="space-y-2">
                  <Label htmlFor="draft-pinned-version">固定版本</Label>
                  <Input
                    id="draft-pinned-version"
                    value={draft.pinned_version ?? ''}
                    onChange={(event) =>
                      updateDraft({ pinned_version: event.target.value })
                    }
                    placeholder="例如 0.177.4"
                  />
                </div>
              )}
            </div>

            <div className="space-y-3 rounded-md border p-4">
              <label className="flex items-center gap-2 text-sm font-medium">
                <input
                  type="checkbox"
                  checked={draft.all_machines}
                  onChange={(event) =>
                    updateDraft({
                      all_machines: event.target.checked,
                      targets: event.target.checked ? [] : draft.targets,
                    })
                  }
                />
                全部机器
              </label>
              {!draft.all_machines && (
                <div className="space-y-2">
                  <Label htmlFor="draft-targets">目标机器</Label>
                  <Input
                    id="draft-targets"
                    value={draft.targets.join(', ')}
                    onChange={(event) =>
                      updateDraft({
                        targets: event.target.value
                          .split(',')
                          .map((item) => item.trim())
                          .filter(Boolean),
                      })
                    }
                    placeholder="用逗号分隔机器名"
                  />
                </div>
              )}
            </div>

            {blockers.length > 0 && (
              <Alert variant="destructive">
                <p className="font-medium">无法保存</p>
                <ul className="mt-1 list-inside list-disc space-y-1">
                  {blockers.map((blocker) => (
                    <li key={blocker}>{blocker}</li>
                  ))}
                </ul>
              </Alert>
            )}

            {saveError && <Alert variant="destructive">{saveError}</Alert>}

            <div className="flex justify-end gap-2">
              <Button
                variant="outline"
                onClick={() => navigate('/tools')}
                disabled={saving}
              >
                取消
              </Button>
              <Button
                onClick={handleSave}
                disabled={blockers.length > 0}
                loading={saving}
              >
                保存
              </Button>
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  )
}
