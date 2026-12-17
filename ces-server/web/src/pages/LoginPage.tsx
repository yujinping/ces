import { useState, type FormEvent } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router-dom'
import { useSession } from '@/api/context'
import { Alert } from '@/components/ui/alert'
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
import { LoadingState } from '@/components/States'

export function LoginPage() {
  const { api, status, expired, markAuthenticated } = useSession()
  const navigate = useNavigate()
  const location = useLocation()
  const [token, setToken] = useState('')
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)

  if (status === 'loading') {
    return (
      <div className="flex min-h-screen items-center justify-center px-4">
        <LoadingState text="正在加载会话…" />
      </div>
    )
  }

  if (status === 'authenticated') {
    return <Navigate to="/" replace />
  }

  const from = (location.state as { from?: string } | null)?.from ?? '/'

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = token.trim()
    if (!trimmed) {
      setError('请输入管理员 token')
      return
    }
    setSubmitting(true)
    setError('')
    try {
      await api.login(trimmed)
      markAuthenticated()
      navigate(from, { replace: true })
    } catch (err) {
      setError(err instanceof Error ? err.message : '登录失败，请重试')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-muted/30 px-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>
            <h1 className="text-xl font-semibold">登录 ces 控制台</h1>
          </CardTitle>
          <CardDescription>使用 ces-server init 生成的管理员 token 登录。</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {expired && !error && (
            <Alert variant="warning">会话已过期，请重新登录。</Alert>
          )}
          {error && <Alert variant="destructive">{error}</Alert>}
          <form className="space-y-4" onSubmit={handleSubmit} noValidate>
            <div className="space-y-2">
              <Label htmlFor="admin-token">管理员 token</Label>
              <Input
                id="admin-token"
                type="password"
                autoComplete="current-password"
                value={token}
                onChange={(event) => setToken(event.target.value)}
                placeholder="粘贴管理员 token"
                disabled={submitting}
              />
            </div>
            <Button type="submit" className="w-full" loading={submitting}>
              登录
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  )
}
