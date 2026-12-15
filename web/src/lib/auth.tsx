// Real session state for the SPA. The server cookie is the only credential we
// hold; the CSRF token is mirrored from `/api/auth/session` for clients that
// cannot read the cookie (and always re-read from `document.cookie` on writes).
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { api, toApiError, type ApiError } from './api'
import { clearFeedSnapshots } from './feed-snapshot'
import type { InstanceInfo, SessionResponse, User } from './api-types'

const emptyInstance: InstanceInfo = {
  id: '',
  mode: 'intranet',
  registrationEnabled: false,
  ldapEnabled: false,
  oidcEnabled: false,
  previewEnabled: true,
  publishReview: 'auto',
}

export type RegisterInput = { username: string; displayName: string; password: string }

type AuthContextValue = {
  status: 'loading' | 'ready'
  user: User | null
  instance: InstanceInfo
  csrfToken: string | null
  sessionError: ApiError | null
  sessionExpired: boolean
  clearExpired: () => void
  loginOpen: boolean
  openLogin: () => void
  closeLogin: () => void
  login: (username: string, password: string) => Promise<void>
  ldapLogin: (username: string, password: string) => Promise<void>
  register: (input: RegisterInput) => Promise<void>
  logout: () => Promise<void>
  refreshSession: () => Promise<void>
}

const AuthContext = createContext<AuthContextValue | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<'loading' | 'ready'>('loading')
  const [user, setUser] = useState<User | null>(null)
  const [instance, setInstance] = useState<InstanceInfo>(emptyInstance)
  const [csrfToken, setCsrfToken] = useState<string | null>(null)
  const [sessionError, setSessionError] = useState<ApiError | null>(null)
  const [sessionExpired, setSessionExpired] = useState(false)
  const [loginOpen, setLoginOpen] = useState(false)

  const applySession = useCallback((session: SessionResponse) => {
    setUser(session.user)
    setInstance(session.instance)
    setCsrfToken(session.csrfToken)
    api.setCsrfToken(session.csrfToken)
  }, [])

  const loadSession = useCallback(async (initial: boolean) => {
    if (initial) setStatus('loading')
    try {
      applySession(await api.session())
      setSessionError(null)
      setSessionExpired(false)
    } catch (cause) {
      setSessionError(toApiError(cause))
    } finally {
      setStatus('ready')
    }
  }, [applySession])

  const endSession = useCallback((expired: boolean) => {
    clearFeedSnapshots()
    api.setCsrfToken(null)
    setUser(null)
    setCsrfToken(null)
    setSessionExpired(expired)
  }, [])

  useEffect(() => {
    api.setUnauthorizedHandler(() => endSession(true))
    return () => api.setUnauthorizedHandler(null)
  }, [endSession])

  useEffect(() => {
    void loadSession(true)
  }, [loadSession])

  const login = useCallback(async (username: string, password: string) => {
    const result = await api.login(username, password)
    api.setCsrfToken(result.csrfToken)
    setUser(result.user)
    setCsrfToken(result.csrfToken)
    setSessionExpired(false)
    setSessionError(null)
    setLoginOpen(false)
  }, [])

  const ldapLogin = useCallback(async (username: string, password: string) => {
    const result = await api.ldapLogin(username, password)
    api.setCsrfToken(result.csrfToken)
    setUser(result.user)
    setCsrfToken(result.csrfToken)
    setSessionExpired(false)
    setSessionError(null)
    setLoginOpen(false)
  }, [])

  const register = useCallback(async (input: RegisterInput) => {
    const result = await api.register(input)
    api.setCsrfToken(result.csrfToken)
    setUser(result.user)
    setCsrfToken(result.csrfToken)
    setSessionExpired(false)
    setSessionError(null)
    setLoginOpen(false)
  }, [])

  const logout = useCallback(async () => {
    await api.logout()
    endSession(false)
    setSessionError(null)
    setLoginOpen(false)
  }, [endSession])

  const openLogin = useCallback(() => setLoginOpen(true), [])
  const closeLogin = useCallback(() => setLoginOpen(false), [])
  const clearExpired = useCallback(() => setSessionExpired(false), [])

  const value = useMemo<AuthContextValue>(() => ({
    status, user, instance, csrfToken, sessionError, sessionExpired,
    clearExpired, loginOpen, openLogin, closeLogin, login, ldapLogin, register, logout,
    refreshSession: () => loadSession(false),
  }), [status, user, instance, csrfToken, sessionError, sessionExpired, clearExpired, loginOpen, openLogin, closeLogin, login, ldapLogin, register, logout, loadSession])

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext)
  if (!value) throw new Error('AuthProvider is required')
  return value
}
