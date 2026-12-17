import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { isUnauthorized, type AdminApi } from './client'

export type SessionStatus = 'loading' | 'authenticated' | 'unauthenticated'

interface SessionContextValue {
  status: SessionStatus
  expired: boolean
  api: AdminApi
  markAuthenticated: () => void
  logout: () => Promise<void>
}

const SessionContext = createContext<SessionContextValue | null>(null)

function guardApi(api: AdminApi, onUnauthorized: () => void): AdminApi {
  const guarded: Record<string, unknown> = {}
  for (const key of Object.keys(api) as (keyof AdminApi)[]) {
    const fn = api[key] as (...args: unknown[]) => Promise<unknown>
    guarded[key] = (...args: unknown[]) =>
      fn(...args).catch((error: unknown) => {
        if (isUnauthorized(error)) onUnauthorized()
        throw error
      })
  }
  return guarded as unknown as AdminApi
}

export function SessionProvider({
  api,
  children,
}: {
  api: AdminApi
  children: ReactNode
}) {
  const [status, setStatus] = useState<SessionStatus>('loading')
  const [expired, setExpired] = useState(false)
  const statusRef = useRef<SessionStatus>('loading')

  const updateStatus = useCallback((next: SessionStatus) => {
    statusRef.current = next
    setStatus(next)
  }, [])

  const expire = useCallback(() => {
    if (statusRef.current === 'authenticated') {
      updateStatus('unauthenticated')
      setExpired(true)
    }
  }, [updateStatus])

  const guardedApi = useMemo(() => guardApi(api, expire), [api, expire])

  useEffect(() => {
    let cancelled = false
    api
      .getSession()
      .then(() => {
        if (cancelled) return
        updateStatus('authenticated')
        setExpired(false)
      })
      .catch(() => {
        if (cancelled) return
        updateStatus('unauthenticated')
      })
    return () => {
      cancelled = true
    }
  }, [api, updateStatus])

  const markAuthenticated = useCallback(() => {
    updateStatus('authenticated')
    setExpired(false)
  }, [updateStatus])

  const logout = useCallback(async () => {
    try {
      await api.logout()
    } catch {
      // 即使服务端登出失败，也清除本地会话状态
    }
    updateStatus('unauthenticated')
    setExpired(false)
  }, [api, updateStatus])

  const value = useMemo<SessionContextValue>(
    () => ({ status, expired, api: guardedApi, markAuthenticated, logout }),
    [status, expired, guardedApi, markAuthenticated, logout],
  )

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}

export function useSession(): SessionContextValue {
  const value = useContext(SessionContext)
  if (!value) throw new Error('useSession 必须在 SessionProvider 内使用')
  return value
}

export function useApi(): AdminApi {
  return useSession().api
}
