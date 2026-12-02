// 导航未读徽标共享状态。通知列表标记已读后调用 refresh()，
// 让头部/侧栏徽标立即回到服务端事实（失败时保留上次值，不伪造成 0）。
import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { api } from './api'
import { useAuth } from './auth'

type NotificationBadgeValue = {
  unreadCount: number
  refresh: () => Promise<void>
}

const NotificationBadgeContext = createContext<NotificationBadgeValue | null>(null)

export function NotificationBadgeProvider({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  const [unreadCount, setUnreadCount] = useState(0)
  const refresh = useCallback(async () => {
    if (!user) {
      setUnreadCount(0)
      return
    }
    try {
      const data = await api.myNotifications({ unreadOnly: true, limit: 1 })
      setUnreadCount(data.unreadCount)
    } catch {
      // 徽标是辅助信息：接口失败时保留上次值，不伪造成「已读/0」。
    }
  }, [user])
  useEffect(() => { void refresh() }, [refresh])
  return <NotificationBadgeContext.Provider value={{ unreadCount, refresh }}>{children}</NotificationBadgeContext.Provider>
}

export function useNotificationBadge(): NotificationBadgeValue {
  const value = useContext(NotificationBadgeContext)
  if (!value) throw new Error('NotificationBadgeProvider is required')
  return value
}
