import { useCallback, useEffect, useState } from 'react'
import { useApi } from '@/api/context'
import type { Machine, SyncStatus } from '@/api/types'
import { PageHeader } from '@/components/PageHeader'
import { EmptyState, ErrorState, LoadingState } from '@/components/States'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatTime, syncStatusLabels } from '@/lib/format'

function syncVariant(status: SyncStatus) {
  if (status === 'ok') return 'success' as const
  if (status === 'partial') return 'warning' as const
  if (status === 'running') return 'secondary' as const
  return 'destructive' as const
}

export function MachinesPage() {
  const api = useApi()
  const [machines, setMachines] = useState<Machine[] | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setMachines(await api.listMachines())
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载机器列表失败')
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
        title="机器"
        description="已接入机器的平台、客户端版本、inventory、漂移与同步结果。"
      />
      {loading ? (
        <LoadingState text="正在加载机器…" />
      ) : error ? (
        <ErrorState message={error} onRetry={load} />
      ) : machines && machines.length === 0 ? (
        <EmptyState
          title="还没有机器接入"
          description="在机器上配置服务端地址和设备 token 后执行 ces sync。"
        />
      ) : machines ? (
        <div className="space-y-4">
          {machines.map((machine) => (
            <Card key={machine.id}>
              <CardHeader>
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div>
                    <h2 className="text-lg font-semibold">{machine.name}</h2>
                    <p className="mt-1 text-sm text-muted-foreground">
                      {machine.hostname} · {machine.os}/{machine.arch} · 客户端{' '}
                      {machine.client_version}
                      {machine.group ? ` · 分组 ${machine.group}` : ''}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    {machine.last_sync && (
                      <Badge variant={syncVariant(machine.last_sync.status)}>
                        同步{syncStatusLabels[machine.last_sync.status]}
                      </Badge>
                    )}
                    <span className="text-xs text-muted-foreground">
                      最近在线 {formatTime(machine.last_seen_at)}
                    </span>
                  </div>
                </div>
              </CardHeader>
              <CardContent className="space-y-6">
                {machine.last_sync?.failure_reason && (
                  <Alert variant="destructive">
                    最近同步失败：{machine.last_sync.failure_reason}
                  </Alert>
                )}

                <div>
                  <h3 className="mb-2 text-sm font-semibold">漂移</h3>
                  {machine.drift.length === 0 ? (
                    <p className="text-sm text-muted-foreground">无漂移</p>
                  ) : (
                    <ul className="space-y-2">
                      {machine.drift.map((item) => (
                        <li
                          key={item.tool_id}
                          className="flex flex-wrap items-center gap-3 rounded-md border px-3 py-2 text-sm"
                        >
                          <span className="font-medium">{item.tool_name}</span>
                          <span>
                            期望 {item.desired_version}，实际{' '}
                            {item.installed_version ?? '未安装'}
                          </span>
                          <span className="text-muted-foreground">
                            {item.blocked ? '阻塞：' : ''}
                            {item.reason}
                          </span>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>

                <div>
                  <h3 className="mb-2 text-sm font-semibold">已安装 inventory</h3>
                  {machine.inventory.length === 0 ? (
                    <p className="text-sm text-muted-foreground">暂无 inventory 上报</p>
                  ) : (
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>工具</TableHead>
                          <TableHead>版本</TableHead>
                          <TableHead>路径</TableHead>
                          <TableHead>管理</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {machine.inventory.map((item) => (
                          <TableRow key={`${item.kind}-${item.id}`}>
                            <TableCell className="font-medium">{item.id}</TableCell>
                            <TableCell>{item.version ?? '—'}</TableCell>
                            <TableCell className="font-mono text-xs">
                              {item.path ?? '—'}
                            </TableCell>
                            <TableCell>
                              {item.managed ? (
                                <Badge variant="success">托管</Badge>
                              ) : (
                                <Badge variant="outline">非托管</Badge>
                              )}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                </div>
              </CardContent>
            </Card>
          ))}
        </div>
      ) : null}
    </div>
  )
}
