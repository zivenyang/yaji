// P2 通知中心：只展示服务端通知白名单 payload，不展示举报人/私有来源。
import { Link } from '@tanstack/react-router'
import { Bell, CheckCheck, MailOpen } from 'lucide-react'
import { useEffect, useState } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { NoResults, PageHeading } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { api } from '@/lib/api'
import type { Notification } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { displayDateTime, notificationTitleText, notificationTypeText } from '@/lib/labels'
import { useNotificationBadge } from '@/lib/notification-badge'
import { useAction, useApiQuery } from '@/lib/use-api'

export function NotificationsPage() {
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <div className="grid gap-4">
    <PageHeading category={t('notifications.category')} title={t('notifications.title')} description={t('notifications.description')} />
    <LoginRequired title={t('notifications.loginTitle')} detail={t('notifications.loginDetail')} />
  </div>
  return <NotificationList userId={user.id} />
}

function NotificationList({ userId }: { userId: string }) {
  const { t } = useI18n()
  const [filter, setFilter] = useState<'all' | 'unread'>('all')
  const query = useApiQuery(
    ['notifications', userId, filter],
    () => api.myNotifications({ unreadOnly: filter === 'unread', limit: 50 }),
  )
  const action = useAction()
  const badge = useNotificationBadge()
  const [extra, setExtra] = useState<Notification[]>([])
  const [cursor, setCursor] = useState<string | null>(null)
  const [loadingMore, setLoadingMore] = useState(false)
  const [moreError, setMoreError] = useState(false)
  useEffect(() => {
    setExtra([])
    setCursor(query.data?.nextCursor ?? null)
    setMoreError(false)
  }, [query.data, filter])
  const items = [...(query.data?.items ?? []), ...extra]
  const unreadCount = query.data?.unreadCount ?? 0

  async function loadMore() {
    if (!cursor || loadingMore) return
    setLoadingMore(true)
    setMoreError(false)
    try {
      const page = await api.myNotifications({ unreadOnly: filter === 'unread', limit: 50, cursor })
      setExtra(current => [...current, ...page.items])
      setCursor(page.nextCursor)
    } catch {
      setMoreError(true)
    } finally {
      setLoadingMore(false)
    }
  }

  async function refreshAfterRead() {
    query.reload()
    await badge.refresh()
  }

  async function markOne(item: Notification) {
    const result = await action.run(() => api.markNotificationsRead({ ids: [item.id] }))
    if (result) {
      action.setMessage(t('notifications.markedRead', { count: result.updated }))
      await refreshAfterRead()
    }
  }

  async function markAll() {
    const result = await action.run(() => api.markNotificationsRead({ all: true }))
    if (result) {
      action.setMessage(t('notifications.markedRead', { count: result.updated }))
      await refreshAfterRead()
    }
  }

  return <div className="grid gap-5">
    <PageHeading
      category={t('notifications.category')}
      title={t('notifications.title')}
      description={t('notifications.description')}
      action={<div className="flex flex-wrap items-center gap-2">
        <Badge variant="secondary" aria-label={t('notifications.unreadAria', { count: unreadCount })}>{t('notifications.unread', { count: unreadCount })}</Badge>
        <Button type="button" size="sm" variant="outline" disabled={action.pending || unreadCount === 0} onClick={() => void markAll()}><CheckCheck data-icon="inline-start" aria-hidden="true" />{t('notifications.markAll')}</Button>
      </div>}
    />
    <Tabs value={filter} onValueChange={value => setFilter(value === 'unread' ? 'unread' : 'all')}>
      <TabsList aria-label={t('notifications.title')}>
        <TabsTrigger value="all">{t('notifications.filter.all')}</TabsTrigger>
        <TabsTrigger value="unread">{t('notifications.filter.unread')}</TabsTrigger>
      </TabsList>
      <TabsContent value={filter} className="grid gap-3">
        {query.loading ? <LoadingBlock label={t('notifications.loading')} />
          : query.error ? <ErrorBlock error={query.error} title={t('notifications.failed')} onRetry={query.reload} />
            : items.length ? items.map(item => <NotificationCard key={item.id} item={item} onMarkRead={() => void markOne(item)} pending={action.pending} />)
              : <NoResults title={t('notifications.emptyTitle')} detail={t('notifications.emptyDetail')} />}
        <ActionStatus message={action.message} error={action.error} />
        {cursor ? <div className="grid gap-2">
          <Button type="button" variant="outline" disabled={loadingMore} onClick={() => void loadMore()}>
            {loadingMore ? t('common.loading') : t('notifications.loadMore')}
          </Button>
          {moreError ? <p className="text-xs text-destructive">{t('notifications.loadMoreFailed')}</p> : null}
        </div> : null}
      </TabsContent>
    </Tabs>
  </div>
}

function NotificationCard({ item, onMarkRead, pending }: { item: Notification; onMarkRead: () => void; pending: boolean }) {
  const { t, language } = useI18n()
  const unread = item.readAt === null
  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader className="gap-1">
      <div className="flex flex-wrap items-center gap-2">
        <Bell aria-hidden="true" className={unread ? 'size-4 text-foreground' : 'size-4 text-muted-foreground'} />
        <Badge variant={unread ? 'secondary' : 'outline'}>{unread ? t('notifications.unreadBadge') : t('notifications.readBadge')}</Badge>
        <span className="text-xs text-muted-foreground">{notificationTypeText(t, item.type)}</span>
        <span className="ml-auto text-xs text-muted-foreground">{displayDateTime(t, language, item.createdAt)}</span>
      </div>
      <CardTitle className="text-base">{notificationTitleText(t, item)}</CardTitle>
      <CardDescription>
        {item.workTitle ? `${item.workTitle} · ` : ''}
        {item.actorDisplayName ? t('notifications.actor', { name: item.actorDisplayName }) : t('notifications.systemActor')}
        {item.payload.stateReason ? ` · ${t('notifications.stateReason', { reason: item.payload.stateReason })}` : ''}
      </CardDescription>
    </CardHeader>
    <CardContent className="flex flex-wrap items-center gap-2 pt-0">
      {item.workId && item.issueNumber !== null
        ? <Button asChild size="sm" variant="outline"><Link to="/works/$workId/issues/$number" params={{ workId: item.workId, number: String(item.issueNumber) }}>{t('notifications.viewIssue')}</Link></Button>
        : null}
      {item.workId ? <Button asChild size="sm" variant="ghost"><Link to="/works/$workId" params={{ workId: item.workId }} search={item.payload.versionId ? { version: item.payload.versionId } : {}}>{t('notifications.viewWork')}</Link></Button> : null}
      {!item.issueNumber && item.issueId ? <span className="text-xs text-muted-foreground">{t('notifications.issueId', { id: item.issueId })}</span> : null}
      {unread ? <Button type="button" size="sm" variant="ghost" className="ml-auto" disabled={pending} onClick={onMarkRead}><MailOpen data-icon="inline-start" aria-hidden="true" />{t('notifications.markRead')}</Button> : null}
    </CardContent>
  </Card>
}
