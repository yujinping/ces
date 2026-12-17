import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Check, Copy } from 'lucide-react'
import { useApi } from '@/api/context'
import type { TokenSummary } from '@/api/types'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { PageHeader } from '@/components/PageHeader'
import { EmptyState, ErrorState, LoadingState } from '@/components/States'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatTime } from '@/lib/format'
import { copyText } from '@/lib/clipboard'

function tokenLabel(token: TokenSummary): string {
  return token.machine_name ?? token.name ?? '未绑定机器'
}

export function TokensPage() {
  const api = useApi()
  const [tokens, setTokens] = useState<TokenSummary[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [machineName, setMachineName] = useState('')
  const [group, setGroup] = useState('')
  const [creating, setCreating] = useState(false)
  const [createError, setCreateError] = useState('')
  const [secret, setSecret] = useState('')
  const [copyState, setCopyState] = useState<'idle' | 'copied' | 'failed'>('idle')
  const [revokeTarget, setRevokeTarget] = useState<TokenSummary | null>(null)
  const [revoking, setRevoking] = useState(false)
  const [revokeError, setRevokeError] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setTokens(await api.listTokens())
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载 token 失败')
    } finally {
      setLoading(false)
    }
  }, [api])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    if (copyState !== 'copied') return
    const timer = window.setTimeout(() => setCopyState('idle'), 2000)
    return () => window.clearTimeout(timer)
  }, [copyState])

  async function handleCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setCreating(true)
    setCreateError('')
    try {
      const result = await api.createToken({
        name: machineName.trim() || undefined,
        group: group.trim() || undefined,
      })
      setSecret(result.secret)
      setCopyState('idle')
      setTokens((prev) => [
        result.token,
        ...(prev ?? []).filter((item) => item.id !== result.token.id),
      ])
      setMachineName('')
      setGroup('')
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : '创建 token 失败')
    } finally {
      setCreating(false)
    }
  }

  async function handleRevoke() {
    if (!revokeTarget) return
    setRevoking(true)
    setRevokeError('')
    try {
      await api.revokeToken(revokeTarget.id)
      const revokedId = revokeTarget.id
      setTokens((prev) =>
        (prev ?? []).map((item) =>
          item.id === revokedId
            ? {
                ...item,
                status: 'revoked' as const,
                revoked_at: new Date().toISOString(),
              }
            : item,
        ),
      )
      setRevokeTarget(null)
    } catch (err) {
      setRevokeError(err instanceof Error ? err.message : '吊销 token 失败')
    } finally {
      setRevoking(false)
    }
  }

  async function handleCopy() {
    if (!secret) return
    const ok = await copyText(secret)
    setCopyState(ok ? 'copied' : 'failed')
  }

  function dismissSecret() {
    setSecret('')
    setCopyState('idle')
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="设备 Token"
        description="为机器创建设备 token；明文只在创建时显示一次。"
      />

      <Card>
        <CardHeader>
          <CardTitle>创建设备 token</CardTitle>
          <CardDescription>
            可选填写机器名和分组；客户端首次同步时完成机器绑定。
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <form className="grid gap-3 sm:grid-cols-[1fr_1fr_auto]" onSubmit={handleCreate}>
            <div className="space-y-2">
              <Label htmlFor="token-machine-name">机器名</Label>
              <Input
                id="token-machine-name"
                value={machineName}
                onChange={(event) => setMachineName(event.target.value)}
                placeholder="例如 company-mbp"
                disabled={creating}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="token-group">分组</Label>
              <Input
                id="token-group"
                value={group}
                onChange={(event) => setGroup(event.target.value)}
                placeholder="可选"
                disabled={creating}
              />
            </div>
            <div className="flex items-end">
              <Button type="submit" loading={creating}>
                创建 token
              </Button>
            </div>
          </form>
          {createError && <Alert variant="destructive">{createError}</Alert>}
          {secret && (
            <Alert variant="warning" role="status" className="space-y-2">
              <p className="font-medium">新 token（只显示一次）</p>
              <code className="block break-all rounded bg-background/70 px-2 py-1 text-sm">
                {secret}
              </code>
              <p className="text-xs">
                请立即保存；关闭后无法再次查看明文。
              </p>
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" onClick={handleCopy}>
                  {copyState === 'copied' ? (
                    <Check className="h-3.5 w-3.5" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  {copyState === 'copied' ? '已复制' : '复制 token'}
                </Button>
                <Button size="sm" variant="outline" onClick={dismissSecret}>
                  我已保存
                </Button>
              </div>
              {copyState === 'failed' && (
                <p className="text-xs text-destructive">复制失败，请手动选择复制</p>
              )}
            </Alert>
          )}
        </CardContent>
      </Card>

      {loading ? (
        <LoadingState text="正在加载 token…" />
      ) : error ? (
        <ErrorState message={error} onRetry={load} />
      ) : tokens && tokens.length === 0 ? (
        <EmptyState
          title="还没有设备 token"
          description="创建 token 并配置到机器上，然后执行 ces sync。"
        />
      ) : tokens ? (
        <div className="rounded-xl border bg-card">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>机器</TableHead>
                <TableHead>分组</TableHead>
                <TableHead>创建时间</TableHead>
                <TableHead>最近使用</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {tokens.map((token) => {
                const label = tokenLabel(token)
                const revoked = token.status === 'revoked'
                return (
                  <TableRow key={token.id}>
                    <TableCell className="font-medium">{label}</TableCell>
                    <TableCell>{token.group ?? '—'}</TableCell>
                    <TableCell>{formatTime(token.created_at)}</TableCell>
                    <TableCell>{formatTime(token.last_used_at)}</TableCell>
                    <TableCell>
                      {revoked ? (
                        <Badge variant="secondary">已吊销</Badge>
                      ) : (
                        <Badge variant="success">有效</Badge>
                      )}
                    </TableCell>
                    <TableCell>
                      {!revoked && (
                        <Button
                          size="sm"
                          variant="outline"
                          aria-label={`吊销 ${label}`}
                          onClick={() => {
                            setRevokeError('')
                            setRevokeTarget(token)
                          }}
                        >
                          吊销
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      ) : null}

      <ConfirmDialog
        open={revokeTarget !== null}
        title="吊销这个 token？"
        description="吊销后使用该 token 的机器将无法继续同步，且无法恢复。"
        confirmLabel="确认吊销"
        destructive
        busy={revoking}
        error={revokeError}
        onConfirm={handleRevoke}
        onCancel={() => {
          if (revoking) return
          setRevokeTarget(null)
          setRevokeError('')
        }}
      />
    </div>
  )
}
