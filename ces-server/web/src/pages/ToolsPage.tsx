import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useApi } from '@/api/context'
import type { ToolStatus, ToolSummary } from '@/api/types'
import { PageHeader } from '@/components/PageHeader'
import { EmptyState, ErrorState, LoadingState } from '@/components/States'
import { Badge } from '@/components/ui/badge'
import { buttonVariants } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  formatTargets,
  formatTime,
  toolStatusLabels,
  trackLabels,
} from '@/lib/format'

function statusVariant(status: ToolStatus) {
  if (status === 'ok') return 'success' as const
  if (status === 'error') return 'destructive' as const
  return 'warning' as const
}

export function ToolsPage() {
  const api = useApi()
  const [tools, setTools] = useState<ToolSummary[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setTools(await api.listTools())
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载工具列表失败')
    } finally {
      setLoading(false)
    }
  }, [api])

  useEffect(() => {
    void load()
  }, [load])

  return (
    <div className="space-y-6">
      <PageHeader
        title="工具"
        description="登记的工具、期望版本与上游跟踪状态。"
        actions={
          <Link to="/tools/new" className={buttonVariants()}>
            新增工具
          </Link>
        }
      />
      {loading ? (
        <LoadingState text="正在加载工具…" />
      ) : error ? (
        <ErrorState message={error} onRetry={load} />
      ) : tools && tools.length === 0 ? (
        <EmptyState
          title="还没有登记工具"
          description="粘贴上游 URL，识别后保存即可开始版本跟踪。"
          action={
            <Link to="/tools/new" className={buttonVariants()}>
              新增工具
            </Link>
          }
        />
      ) : tools ? (
        <div className="rounded-xl border bg-card">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名称</TableHead>
                <TableHead>期望版本</TableHead>
                <TableHead>上游最新版本</TableHead>
                <TableHead>策略</TableHead>
                <TableHead>目标</TableHead>
                <TableHead>最近检查</TableHead>
                <TableHead>状态</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {tools.map((tool) => (
                <TableRow key={tool.id}>
                  <TableCell>
                    <Link
                      to={`/tools/${tool.id}`}
                      className="font-medium underline-offset-4 hover:underline"
                    >
                      {tool.name}
                    </Link>
                  </TableCell>
                  <TableCell>{tool.desired_version}</TableCell>
                  <TableCell>{tool.latest_version ?? '—'}</TableCell>
                  <TableCell>{trackLabels[tool.track]}</TableCell>
                  <TableCell>
                    {formatTargets(tool.targets, tool.all_machines)}
                  </TableCell>
                  <TableCell>{formatTime(tool.last_checked_at)}</TableCell>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge variant={statusVariant(tool.status)}>
                        {toolStatusLabels[tool.status]}
                      </Badge>
                      {tool.status_reason && (
                        <span className="text-xs text-muted-foreground">
                          {tool.status_reason}
                        </span>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : null}
    </div>
  )
}
