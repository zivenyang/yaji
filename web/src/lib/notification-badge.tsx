import { useRouterState } from '@tanstack/react-router'
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { api } from './api'
import { useAuth } from './auth'

type Badge = { unreadCount: number; updateCount: (count: number) => void }
const NotificationBadgeContext = createContext<Badge | null>(null)

// Use one foreground poller. The inbox supplies its own count when open.
export function useInboxRefresh(enabled: boolean, refresh: () => void) {
  useEffect(() => {
    if (!enabled) return
    let last = 0
    function check() {
      if (document.hidden || Date.now() - last < 1000) return
      last = Date.now()
      refresh()
    }
    const timer = window.setInterval(check, 60000)
    document.addEventListener('visibilitychange', check)
    window.addEventListener('focus', check)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', check)
      window.removeEventListener('focus', check)
    }
  }, [enabled, refresh])
}

export function NotificationBadgeProvider({ children }: { children: ReactNode }) {
  const userId = useAuth().user?.id
  const pathname = useRouterState({ select: state => state.location.pathname })
  const enabled = !!userId && pathname !== '/notifications'
  const [badge, setBadge] = useState<{ userId?: string; count: number }>({ count: 0 })
  const request = useRef<AbortController | null>(null)
  const updateCount = useCallback((count: number) => {
    request.current?.abort()
    setBadge({ userId, count })
  }, [userId])
  const refresh = useCallback(async () => {
    if (!enabled || document.hidden) return
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    try {
      const page = await api.myNotifications({ unreadOnly: true, limit: 1 }, controller.signal)
      if (!controller.signal.aborted) setBadge({ userId, count: page.unreadCount })
    } catch {
      // A transient error does not mean the inbox is empty.
    }
  }, [enabled, userId])
  useInboxRefresh(enabled, refresh)
  useEffect(() => {
    void refresh()
    return () => request.current?.abort()
  }, [pathname, refresh])
  return <NotificationBadgeContext.Provider value={{ unreadCount: userId === badge.userId ? badge.count : 0, updateCount }}>{children}</NotificationBadgeContext.Provider>
}

export function useNotificationBadge(): Badge {
  const value = useContext(NotificationBadgeContext)
  if (!value) throw new Error('NotificationBadgeProvider is required')
  return value
}
