import { useQueryClient } from '@tanstack/react-query'
import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { api, setCSRF, type User } from './api'

type Me = { user: User; csrf_token: string }
type SSO = { enabled: boolean; label: string }
type Status = { needs_setup: boolean; authenticated: boolean; sso: SSO }

type AuthState = {
  loading: boolean
  needsSetup: boolean
  sso: SSO
  user: User | null
  login: (email: string, password: string) => Promise<void>
  logout: () => Promise<void>
  refresh: () => Promise<void>
}

const AuthContext = createContext<AuthState | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const [loading, setLoading] = useState(true)
  const [needsSetup, setNeedsSetup] = useState(false)
  const [user, setUser] = useState<User | null>(null)
  const [sso, setSSO] = useState<SSO>({ enabled: false, label: '' })

  const refresh = useCallback(async () => {
    const st = await api.get<Status>('/auth/status')
    setNeedsSetup(st.needs_setup)
    setSSO(st.sso ?? { enabled: false, label: '' })
    if (st.authenticated) {
      const me = await api.get<Me>('/auth/me')
      setCSRF(me.csrf_token)
      setUser(me.user)
    } else {
      setCSRF('')
      setUser(null)
    }
  }, [])

  useEffect(() => {
    refresh().finally(() => setLoading(false))
    const onUnauthorized = () => {
      setCSRF('')
      setUser(null)
    }
    window.addEventListener('cloudminati:unauthorized', onUnauthorized)
    return () => window.removeEventListener('cloudminati:unauthorized', onUnauthorized)
  }, [refresh])

  const login = async (email: string, password: string) => {
    const me = await api.post<Me>('/auth/login', { email, password })
    // Nothing the previous user loaded may show for this one.
    queryClient.clear()
    setCSRF(me.csrf_token)
    setUser(me.user)
    setNeedsSetup(false)
  }

  const logout = async () => {
    try {
      await api.post('/auth/logout')
    } finally {
      setCSRF('')
      setUser(null)
      queryClient.clear()
    }
  }

  return (
    <AuthContext.Provider value={{ loading, needsSetup, sso, user, login, logout, refresh }}>{children}</AuthContext.Provider>
  )
}

export function useAuth() {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('useAuth outside AuthProvider')
  return ctx
}

export function useIsAdmin() {
  return useAuth().user?.role === 'admin'
}
