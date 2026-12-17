import { useCallback, useEffect, useState } from 'react'
import { useApi } from '@/api/context'
import type { Overview } from '@/api/types'
import { PageHeader } from '@/components/PageHeader'
import { EmptyState, ErrorState, LoadingState } from '@/components/States'
import { Badge } from '@/components/ui/badge'
import {
  Card,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { formatTime, syncStatusLabels } from '@/lib/format'

function syncVariant(status: string) {
  if (status === 'ok') return 'success' as const
  if (status === 'partial') return 'warning' as const
  if (status === 'running') return 'secondary' as const
  return 'destructive' as const
}

export function OverviewPage() {
  const api = useApi()
  const [overview, setOverview] = useState<Overview | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setOverview(await api.getOverview())
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载概览失败')
    } finally {
      setLoading(false)
    }
  }, [api])

  useEffect(() => {
    void load()
  }, [load])

  return (
    <div className="space-y-6">
      <PageHeader title="概览" description="机器、工具漂移与最近同步的总体状态。" />
      {loading ? (
        <LoadingState text="正在加载概览…" />
      ) : error ? (
        <ErrorState message={error} onRetry={load} />
      ) : overview ? (
        <div className="space-y-6">
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-5">
            <Card>
              <CardHeader className="pb-3">
                <CardDescription>机器数</CardDescription>
                <CardTitle className="text-2xl">{overview.machine_count}</CardTitle>
              </CardHeader>
            </Card>
            <Card>
              <CardHeader className="pb-3">
                <CardDescription>在线</CardDescription>
                <CardTitle className="text-2xl">
                  {overview.online_machine_count} 台在线
                </CardTitle>
              </CardHeader>
            </Card>
            <Card>
              <CardHeader className="pb-3">
                <CardDescription>漂移工具</CardDescription>
                <CardTitle className="text-2xl">
                  {overview.drifted_tools.length}
                </CardTitle>
              </CardHeader>
            </Card>
            <Card>
              <CardHeader className="pb-3">
                <CardDescription>最近失败数</CardDescription>
                <CardTitle className="text-2xl">
                  {overview.recent_failures.length}
                </CardTitle>
              </CardHeader>
            </Card>
            <Card>
              <CardHeader className="pb-3">
                <CardDescription>最近同步数</CardDescription>
                <CardTitle className="text-2xl">
                  {overview.recent_syncs.length}
                </CardTitle>
              </CardHeader>
            </Card>
          </div>

          <section className="rounded-xl border bg-card p-6">
            <h2 className="text-base font-semibold">有漂移的工具</h2>
            {overview.drifted_tools.length === 0 ? (
              <p className="mt-3 text-sm text-muted-foreground">暂无漂移工具</p>
            ) : (
              <ul className="mt-3 space-y-2">
                {overview.drifted_tools.map((tool) => (
                  <li
                    key={tool.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm"
                  >
                    <span className="font-medium">{tool.name}</span>
                    <span className="text-muted-foreground">{tool.reason}</span>
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section className="rounded-xl border bg-card p-6">
            <h2 className="text-base font-semibold">最近失败</h2>
            {overview.recent_failures.length === 0 ? (
              <p className="mt-3 text-sm text-muted-foreground">暂无失败记录</p>
            ) : (
              <ul className="mt-3 space-y-2">
                {overview.recent_failures.map((failure, index) => (
                  <li
                    key={`${failure.machine_name}-${index}`}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm"
                  >
                    <span className="font-medium">
                      {failure.machine_name}
                      {failure.tool_name ? ` · ${failure.tool_name}` : ''}
                    </span>
                    <span className="text-destructive">{failure.reason}</span>
                    <span className="text-xs text-muted-foreground">
                      {formatTime(failure.at)}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section className="rounded-xl border bg-card p-6">
            <h2 className="text-base font-semibold">最近同步记录</h2>
            {overview.recent_syncs.length === 0 ? (
              <p className="mt-3 text-sm text-muted-foreground">暂无同步记录</p>
            ) : (
              <ul className="mt-3 space-y-2">
                {overview.recent_syncs.map((run) => (
                  <li
                    key={run.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm"
                  >
                    <span className="font-medium">{run.machine_name}</span>
                    <Badge variant={syncVariant(run.status)}>
                      {syncStatusLabels[run.status]}
                    </Badge>
                    <span className="text-xs text-muted-foreground">
                      {formatTime(run.started_at)}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </div>
      ) : (
        <EmptyState title="暂无概览数据" />
      )}
    </div>
  )
}
