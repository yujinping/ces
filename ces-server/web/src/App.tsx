import { Navigate, Outlet, Route, Routes, useLocation } from 'react-router-dom'
import type { AdminApi } from '@/api/client'
import { SessionProvider, useSession } from '@/api/context'
import { AppShell } from '@/components/AppShell'
import { LoadingState } from '@/components/States'
import { LoginPage } from '@/pages/LoginPage'
import { MachinesPage } from '@/pages/MachinesPage'
import { NewToolPage } from '@/pages/NewToolPage'
import { OverviewPage } from '@/pages/OverviewPage'
import { TokensPage } from '@/pages/TokensPage'
import { ToolDetailPage } from '@/pages/ToolDetailPage'
import { ToolsPage } from '@/pages/ToolsPage'

function RequireAuth() {
  const { status } = useSession()
  const location = useLocation()

  if (status === 'loading') {
    return (
      <div className="flex min-h-screen items-center justify-center px-4">
        <LoadingState text="正在加载会话…" />
      </div>
    )
  }
  if (status !== 'authenticated') {
    return <Navigate to="/login" replace state={{ from: location.pathname }} />
  }
  return <Outlet />
}

export function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route element={<RequireAuth />}>
        <Route element={<AppShell />}>
          <Route index element={<OverviewPage />} />
          <Route path="tools" element={<ToolsPage />} />
          <Route path="tools/new" element={<NewToolPage />} />
          <Route path="tools/:id" element={<ToolDetailPage />} />
          <Route path="machines" element={<MachinesPage />} />
          <Route path="tokens" element={<TokensPage />} />
        </Route>
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  )
}

export function App({ api }: { api: AdminApi }) {
  return (
    <SessionProvider api={api}>
      <AppRoutes />
    </SessionProvider>
  )
}
