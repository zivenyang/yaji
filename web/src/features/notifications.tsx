import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowUpRight, Bell, BellRing, CheckCheck, CircleCheck, GitFork, MailOpen, MessageCircle, SlidersHorizontal, Sparkles, Share2 } from 'lucide-react'
import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { WorkCover } from '@/components/work-cover'
import { api } from '@/lib/api'
import { applyNotificationsRead } from '@/lib/api-mapping'
import { communityTypes, type MarkNotificationsReadInput, type Notification, type NotificationWork } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { displayDateTime, notificationTitleText, notificationTypeText } from '@/lib/labels'
import { useNotificationBadge, useInboxRefresh } from '@/lib/notification-badge'
import { useAction, useApiQuery } from '@/lib/use-api'
import { LoginRequired } from './auth-dialog'
import './notifications.css'

const MomentCard=lazy(()=>import('./creation-moment'))
const route = getRouteApi('/notifications')
const pageSize = 30

export function NotificationsPage() {
  const { status, user } = useAuth()
  const { t } = useI18n()
  const { unread } = route.useSearch()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <LoginRequired title={t('notifications.loginTitle')} detail={t('notifications.loginDetail')} />
  return <NotificationList key={`${user.id}:${!!unread}`} unreadOnly={!!unread} />
}

function NotificationList({ unreadOnly }: { unreadOnly: boolean }) {
  const { t } = useI18n()
  const { updateCount } = useNotificationBadge()
  const action = useAction()
  const pages = useRef(1)
  const [moment,setMoment]=useState<string|null>(null)
  async function readPage(signal:AbortSignal) {
    const page = await api.myNotifications({ unreadOnly, limit: pageSize }, signal)
    // Revalidate the expanded portion too. Previously visible works can become private.
    for (let i = 1; i < pages.current && page.nextCursor; i++) {
      const next = await api.myNotifications({ unreadOnly, limit: pageSize, cursor: page.nextCursor }, signal)
      page.items.push(...next.items)
      page.nextCursor = next.nextCursor
    }
    return page
  }
  const query=useApiQuery(['notifications',unreadOnly],readPage)
  const page = query.data
  const count = page?.unreadCount
  useEffect(() => { if (count !== undefined) updateCount(count) }, [count, updateCount])
  useInboxRefresh(!query.loading && !action.pending, query.reload)
  const busy = query.loading || action.pending

  async function loadMore() {
    if (!page?.nextCursor || busy) return
    const cursor = page.nextCursor
    const next = await action.run(() => api.myNotifications({ unreadOnly, limit: pageSize, cursor }))
    if (next) {
      pages.current++
      query.setData(current => ({ ...next, items: [...current.items, ...next.items] }))
    }
  }

  async function mark(input: MarkNotificationsReadInput) {
    if (action.pending) return
    const result = await action.run(() => api.markNotificationsRead(input))
    if (!result) return
    updateCount(result.unreadCount)
    query.setData(current => {
      const items = applyNotificationsRead(current.items, input, new Date().toISOString())
      return { ...current, unreadCount: result.unreadCount, items: unreadOnly ? items.filter(item => !item.readAt) : items }
    })
    if (unreadOnly || query.loading || result.updated === 0) query.reload()
  }

  return <div className="inbox-page">
    <Dialog open={!!moment} onOpenChange={open=>{if(!open)setMoment(null)}}>
      {moment && <Suspense fallback={<DialogContent><DialogTitle>{t('moment.share')}</DialogTitle><DialogDescription>{t('common.loading')}</DialogDescription></DialogContent>}><MomentCard id={moment} read={readPage}/></Suspense>}
    </Dialog>
    <header className="inbox-heading">
      <h1>{t('notifications.title')}</h1>
      <Preferences />
    </header>
    <div className="inbox-toolbar">
      <nav aria-label={t('notifications.title')}>
        <Link to="/notifications" search={{}} aria-current={!unreadOnly ? 'page' : undefined} className={!unreadOnly ? 'selected' : ''}>{t('notifications.filter.all')}</Link>
        <Link to="/notifications" search={{ unread: true }} aria-current={unreadOnly ? 'page' : undefined} className={unreadOnly ? 'selected' : ''}>{t('notifications.filter.unread')}{!!count && <span>{count}</span>}</Link>
      </nav>
      {!!count && <Button variant="ghost" size="sm" className="rounded-full text-muted-foreground" disabled={busy} onClick={() => void mark({ all: true })}>
        <CheckCheck aria-hidden="true" />{t('notifications.markAll')}
      </Button>}
    </div>
    <ActionStatus error={action.error} className="mt-3" />
    {query.error ? <ErrorBlock className="mt-4" error={query.error} title={t('notifications.failed')} onRetry={query.reload} /> : !page ? <LoadingBlock className="mt-4" label={t('notifications.loading')} /> : <>
      {page.items.length ? <ul>{page.items.map(item => <li key={item.id}>
        <NotificationRow item={item} onShare={()=>setMoment(item.id)} disabled={busy} onRead={() => { if (!item.readAt) void mark({ ids: [item.id] }) }} />
      </li>)}</ul> : <div className="grid justify-items-center gap-3 py-20 text-center">
        <CircleCheck className="size-8 text-muted-foreground" aria-hidden="true" />
        <h2 className="text-xl font-medium">{t(unreadOnly ? 'notifications.caughtUp' : 'notifications.emptyTitle')}</h2>
        {unreadOnly ? <Link className="text-sm hover:underline" to="/notifications" search={{}}>{t('notifications.filter.all')}</Link> : <>
          <p className="text-sm text-muted-foreground">{t('notifications.emptyDetail')}</p>
          <Button asChild variant="secondary" className="rounded-full"><Link to="/" search={{}}>{t('nav.discover')}</Link></Button>
        </>}
      </div>}
      {page.nextCursor && <Button className="mx-auto mt-6 flex rounded-full" variant="secondary" disabled={busy} onClick={() => void loadMore()}>{t('notifications.loadMore')}</Button>}
    </>}
  </div>
}

type RowProps = { item: Notification; onRead: () => void }

function WorkLink({ work, onRead, children, className }: { work: NotificationWork; onRead: () => void; children: ReactNode; className?: string }) {
  return <Link className={className} to="/works/$workId" params={{ workId: work.workId }} search={{ version: work.versionId }}
    state={state => ({ ...state, yajiInbox: true })} onClick={onRead}>{children}</Link>
}

function NotificationRow({ item, disabled, onRead, onShare }: RowProps & { disabled: boolean; onShare:()=>void }) {
  const { t, language } = useI18n()
  const unread = item.readAt === null
  const result = item.community?.result
  const source = item.community?.source
  const credited = item.type === 'first_reuse' || item.type === 'new_reuse'
  const featured = item.type === 'creator_featured' && source
  const Icon = item.type === 'topic_reply' ? MessageCircle : item.type === 'topic_resolved' || item.type === 'issue_fixed' ? CircleCheck
    : credited || featured ? Sparkles : source ? GitFork : result ? BellRing : Bell
  return <article className="inbox-item" data-unread={unread}>
    {result && <WorkLink className="inbox-cover" work={result} onRead={onRead}>
      <WorkCover className="size-full" work={{ ...result, id: result.workId }} />
      <span className="sr-only">{result.title}</span>
    </WorkLink>}
    <div className="inbox-meta">
      <div className="inbox-label">
        <Icon aria-hidden="true" />{notificationTypeText(t, item.type)}
        {unread && <span className="inbox-dot"><span className="sr-only">{t('notifications.unreadBadge')}</span></span>}
      </div>
      <time dateTime={item.createdAt ?? undefined}>{displayDateTime(t, language, item.createdAt)}</time>
    </div>
    <div className="inbox-body">
      {result ? <>
        <h2><WorkLink work={result} onRead={onRead}>{result.title}</WorkLink></h2>
        <div className="inbox-info">
          {featured ? <Link to="/users/$userId" params={{ userId: source.authorId }} search={{ section: 'inspired' }} onClick={onRead}>{t('exhibit.curatedBy', { name: source.author })}</Link>
            : <Link to="/users/$userId" params={{ userId: result.authorId }} onClick={onRead}>{result.author}</Link>}
          {source && <WorkLink work={source} onRead={onRead}>{t('notifications.source', { title: source.title })}</WorkLink>}
          {credited && source && <Link className="inbox-impact" to="/studio/impact" search={{ workId: source.workId }} onClick={onRead}>{t('impact.title')}<ArrowUpRight aria-hidden="true" /></Link>}
          {source && (item.type==='first_reuse'||featured) && <button type="button" onClick={onShare} className="inbox-moment"><Share2 aria-hidden="true"/>{t('moment.share')}</button>}
        </div>
        {featured && item.community?.note && <blockquote className="mt-2 text-sm">“{item.community.note}”</blockquote>}
      </> : <SystemNotice item={item} onRead={onRead} />}
    </div>
    {unread && <Button className="inbox-read" size="icon-sm" variant="ghost" aria-label={t('notifications.markRead')} title={t('notifications.markRead')} disabled={disabled} onClick={onRead}><MailOpen aria-hidden="true" /></Button>}
  </article>
}

function SystemNotice({ item, onRead }: RowProps) {
  const { t } = useI18n()
  const { workId, issueNumber, payload } = item
  const hasFix = item.type === 'topic_resolved' || item.type === 'issue_fixed' || (item.type === 'issue_closed' && payload.semver)
  const topic = item.type === 'topic_reply' || item.type === 'topic_resolved' ? payload.topicId : undefined
  const hash = item.type === 'topic_reply' && payload.replyId ? `reply-${payload.replyId}` : undefined
  const title = topic || item.type === 'issue_fixed' ? item.workTitle || notificationTitleText(t, item) : notificationTitleText(t, item)
  return <>
    <h2>{workId && topic ? <Link to="/works/$workId" params={{ workId }} search={{ topic }} hash={hash}
      state={state => ({ ...state, yajiInbox: true })} onClick={onRead}>{title}</Link> : title}</h2>
    <div className="inbox-info">
      {item.actorDisplayName && <span>{item.actorDisplayName}</span>}
      {!item.actorDisplayName && !topic && !hasFix && <span>{t('notifications.systemActor')}</span>}
      {payload.stateReason && !hasFix && <span>{t('notifications.stateReason', { reason: payload.stateReason })}</span>}
      {workId && topic && <Link to="/works/$workId" params={{ workId }} search={{ topic }} hash={hash} state={state => ({ ...state, yajiInbox: true })}
        onClick={onRead} className="inbox-impact">{t('notifications.viewTopic')}<ArrowUpRight aria-hidden="true" /></Link>}
      {workId && issueNumber !== null ? <Link to="/works/$workId/issues/$number" params={{ workId, number: String(issueNumber) }}
        state={state => ({ ...state, yajiSourceTopic: topic })} onClick={onRead}>
        {hasFix ? t('notifications.fixDetails', { number: issueNumber }) : t('notifications.viewIssue')}
      </Link> : item.issueId && <span>{t('notifications.issueId', { id: item.issueId })}</span>}
      {workId && !topic && !hasFix && <Link to="/works/$workId" params={{ workId }} search={{ version: payload.versionId }} state={state => ({ ...state, yajiInbox: true })} onClick={onRead}>{item.workTitle || t('notifications.viewWork')}</Link>}
      {workId && hasFix && payload.versionId && <Link to="/works/$workId" params={{ workId }} search={{ version: payload.versionId }}
        state={state => ({ ...state, yajiInbox: true })} onClick={onRead}>{t('notifications.viewFix', { version: payload.semver })}</Link>}
    </div>
  </>
}

function Preferences() {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger asChild><Button variant="secondary" size="sm" aria-label={t('notifications.preferences')} className="rounded-full px-3 sm:px-4"><SlidersHorizontal aria-hidden="true" />{t('notifications.settingsButton')}</Button></DialogTrigger>
    <DialogContent className="max-h-[90dvh] overflow-y-auto rounded-2xl">
      <DialogHeader>
        <DialogTitle>{t('notifications.preferences')}</DialogTitle>
        <DialogDescription>{t('notifications.preferenceDetail')}</DialogDescription>
      </DialogHeader>
      {open && <PreferenceForm close={() => setOpen(false)} />}
    </DialogContent>
  </Dialog>
}

function PreferenceForm({ close }: { close: () => void }) {
  const { t } = useI18n()
  const query = useApiQuery(['community-preferences'], signal => api.notificationPreferences(signal))
  const action = useAction()
  const muted = query.data
  if (query.error) return <ErrorBlock error={query.error} onRetry={query.reload} />
  if (!muted) return <LoadingBlock />
  return <form onSubmit={async event => {
    event.preventDefault()
    if (await action.run(() => api.setNotificationPreferences(muted))) close()
  }}>
    {communityTypes.map(kind => <label key={kind} className="inbox-pref">
      {t(`notifications.preference.${kind}`)}
      <input type="checkbox" role="switch" checked={!muted.includes(kind)} disabled={action.pending}
        onChange={event => query.setData(event.target.checked ? muted.filter(item => item !== kind) : [...muted, kind])} />
    </label>)}
    <ActionStatus error={action.error} />
    <DialogFooter className="mt-5">
      <Button variant="ghost" type="button" onClick={close}>{t('common.cancel')}</Button>
      <Button type="submit" disabled={action.pending}>{t('common.save')}</Button>
    </DialogFooter>
  </form>
}
