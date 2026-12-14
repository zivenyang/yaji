import { GalleryLink } from './gallery'
import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, CalendarDays, Loader2, UserRoundCheck, UserRoundPlus } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { api, toApiError, type ApiError } from '@/lib/api'
import type { UserProfile, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { formatDate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { discoveryFeedItems, type FeedItem } from '@/lib/saved-feed'
import { useAction, useApiQuery } from '@/lib/use-api'
import { FeedCard } from './community'

const userRoute = getRouteApi('/users/$userId')
const workGrid = 'grid grid-cols-1 items-stretch gap-3 [&>li]:min-w-0 min-[20rem]:grid-cols-2 sm:gap-3.5 lg:gap-4 md:grid-cols-3 min-[80rem]:grid-cols-4 min-[90rem]:grid-cols-5 min-[105rem]:grid-cols-6'
const pageSize = 24

export function UserSpaceRoute() {
  const { userId } = userRoute.useParams()
  return <UserSpacePage key={userId} userId={userId} />
}

function UserSpacePage({ userId }: { userId: string }) {
  const { user, openLogin } = useAuth()
  const { t, language } = useI18n()
  const profile = useApiQuery(['user-profile', userId, user?.id ?? 'guest'], () => api.getUserProfile(userId))
  const works = useUserWorks(userId, user?.id ?? 'guest')
  const follow = useAction()

  async function toggleFollow() {
    if (!user) { openLogin(); return }
    const current = profile.data
    if (!current || current.isSelf) return
    const result = await follow.run(
      () => current.followedByMe ? api.unfollowUser(current.id) : api.followUser(current.id),
      result => result.followed ? t('user.followSuccess') : t('user.unfollowSuccess'),
    )
    if (result) {
      profile.setData(value => value ? { ...value, followedByMe: result.followed, followers: result.followers } : value)
    }
  }

  if (profile.loading && !profile.data) return <PageFrame><LoadingBlock label={t('user.loading')} /></PageFrame>
  if (profile.error && !profile.data) {
    if (profile.error.status === 404) return <PageFrame><NoResults title={t('user.notFound.title')} detail={t('user.notFound.detail')} /></PageFrame>
    return <PageFrame><ErrorBlock error={profile.error} title={t('user.works.loadFailed')} onRetry={profile.reload} /></PageFrame>
  }
  if (!profile.data) return <PageFrame><LoadingBlock label={t('user.loading')} /></PageFrame>

  const person = profile.data
  const joined = formatDate(person.createdAt, language, { dateStyle: 'medium' })

  return <PageFrame>
    <Card className="overflow-hidden">
      <CardContent className="grid gap-5 p-5 sm:grid-cols-[auto_minmax(0,1fr)_auto] sm:items-start sm:gap-6 sm:p-6">
        <Avatar className="size-20 ring-1 ring-border shadow-sm sm:size-24">
          <AvatarFallback className="bg-secondary text-2xl font-semibold text-secondary-foreground">{person.displayName.slice(0, 1)}</AvatarFallback>
        </Avatar>
        <div className="min-w-0">
          <h1 className="wrap-break-word text-2xl font-semibold tracking-tight sm:text-3xl">{person.displayName}</h1>
          <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted-foreground">
            <span>@{person.username}</span>
            <Badge variant="outline">{t(person.role === 'admin' ? 'account.role.admin' : 'account.role.member')}</Badge>
          </div>
          {joined ? <p className="mt-2 flex items-center gap-1.5 text-xs text-muted-foreground"><CalendarDays className="size-3.5" aria-hidden="true" />{t('user.memberSince', { date: joined })}</p> : null}
          <ProfileStats person={person} />
        </div>
        <div className="grid justify-items-start gap-2 sm:justify-items-end">
          {person.isSelf
            ? <span className="text-sm text-muted-foreground">{t('user.self')}</span>
            : <Button type="button" variant={person.followedByMe ? 'secondary' : 'default'} aria-pressed={person.followedByMe} aria-label={person.followedByMe ? t('user.unfollowAria', { name: person.displayName }) : t('user.followAria', { name: person.displayName })} disabled={follow.pending} onClick={() => void toggleFollow()}>
              {person.followedByMe ? <UserRoundCheck data-icon="inline-start" aria-hidden="true" /> : <UserRoundPlus data-icon="inline-start" aria-hidden="true" />}
              {follow.pending ? t('user.followPending') : person.followedByMe ? t('user.followingAction') : t('user.follow')}
            </Button>}
          <ActionStatus message={follow.message} error={follow.error} className="max-w-52 text-xs" />
        </div>
      </CardContent>
    </Card>

    {person.pick && <section className="grid gap-2"><h2 className="text-lg font-semibold">{t('gallery.representative')}</h2><GalleryLink item={person.pick} /></section>}
    <section aria-labelledby="user-works-heading" className="grid gap-3">
      <header className="flex flex-wrap items-baseline justify-between gap-3">
        <h2 id="user-works-heading" className="text-lg font-semibold tracking-tight">{t('user.works.title')}</h2>
        <span className="text-xs text-muted-foreground tabular-nums">{t('user.works.count', { count: person.publicWorks })}</span>
      </header>
      {works.loading && !works.items.length
        ? <UserWorksSkeleton />
        : works.error && !works.items.length
          ? <ErrorBlock error={works.error} title={t('user.works.loadFailed')} onRetry={works.reload} />
          : works.items.length
            ? <>
              <ul className={workGrid}>
                {works.items.map((item, index) => <li key={item.work.id}><FeedCard item={item} eager={index < 4} onOpen={() => {}} /></li>)}
              </ul>
              {works.error
                ? <p role="alert" className="flex flex-wrap items-center justify-center gap-2 py-2 text-sm text-destructive">{t('user.works.loadFailed')}<Button type="button" size="xs" variant="outline" onClick={() => void works.loadMore()}>{t('common.retry')}</Button></p>
                : works.nextCursor
                  ? <div className="flex justify-center py-3"><Button type="button" variant="outline" disabled={works.loadingMore} onClick={() => void works.loadMore()}>{works.loadingMore ? <><Loader2 className="animate-spin" data-icon="inline-start" aria-hidden="true" />{t('user.works.loadingMore')}</> : t('user.works.loadMore')}</Button></div>
                  : <p className="py-2 text-center text-xs text-muted-foreground">{t('browse.allLoaded')}</p>}
            </>
            : <NoResults title={t('user.works.emptyTitle')} detail={t('user.works.emptyDetail')} />}
    </section>
  </PageFrame>
}

function PageFrame({ children }: { children: React.ReactNode }) {
  const { t } = useI18n()
  return <div className="grid min-w-0 gap-5">
    <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/" search={{}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('user.back')}</Link></Button>
    {children}
  </div>
}

function ProfileStats({ person }: { person: UserProfile }) {
  const { t } = useI18n()
  const stats = [
    { label: t('user.publicWorks'), value: person.publicWorks },
    { label: t('user.followers'), value: person.followers },
    { label: t('user.following'), value: person.following },
  ]
  return <dl className="mt-4 flex flex-wrap gap-x-8 gap-y-3">
    {stats.map(stat => <div key={stat.label}>
      <dt className="text-xs text-muted-foreground">{stat.label}</dt>
      <dd className="mt-0.5 text-lg font-semibold tabular-nums">{stat.value}</dd>
    </div>)}
  </dl>
}

function useUserWorks(userId: string, viewerId: string) {
  const [items, setItems] = useState<FeedItem[]>([])
  const [nextCursor, setNextCursor] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const [tick, setTick] = useState(0)
  const generation = useRef(0)

  useEffect(() => {
    const current = ++generation.current
    setItems([])
    setNextCursor(null)
    setLoading(true)
    setError(null)
    api.listUserWorks(userId, { limit: pageSize }).then(page => {
      if (generation.current !== current) return
      setItems(discoveryFeedItems(page.items))
      setNextCursor(page.nextCursor)
    }).catch(cause => {
      if (generation.current !== current) return
      setError(toApiError(cause))
    }).finally(() => {
      if (generation.current === current) setLoading(false)
    })
    return () => { generation.current += 1 }
  }, [userId, viewerId, tick])

  const loadMore = useCallback(async () => {
    if (!nextCursor || loadingMore) return
    const current = ++generation.current
    setLoadingMore(true)
    setError(null)
    try {
      const page = await api.listUserWorks(userId, { cursor: nextCursor, limit: pageSize })
      if (generation.current !== current) return
      setItems(previous => {
        const seen = new Set(previous.map(item => item.work.id))
        return [...previous, ...discoveryFeedItems(page.items).filter(item => !seen.has(item.work.id))]
      })
      setNextCursor(page.nextCursor)
    } catch (cause) {
      if (generation.current === current) setError(toApiError(cause))
    } finally {
      if (generation.current === current) setLoadingMore(false)
    }
  }, [loadingMore, nextCursor, userId])

  const reload = useCallback(() => setTick(value => value + 1), [])
  return { items, nextCursor, loading, loadingMore, error, loadMore, reload }
}

function UserWorksSkeleton() {
  return <div aria-hidden="true" className={workGrid}>
    {Array.from({ length: 6 }).map((_, index) => <div key={index} className="overflow-hidden rounded-xl border bg-card">
      <Skeleton className="aspect-[16/10] w-full rounded-none" />
      <div className="flex flex-col gap-2 p-3">
        <Skeleton className="h-4 w-4/5" />
        <Skeleton className="h-4 w-3/5" />
        <div className="flex gap-1 pt-1"><Skeleton className="h-5 w-12 rounded-full" /><Skeleton className="h-5 w-14 rounded-full" /></div>
      </div>
    </div>)}
  </div>
}
