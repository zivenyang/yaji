import { getRouteApi, Link } from '@tanstack/react-router'
import {
  ArrowUpRight,
  ArrowLeft,
  Award,
  Check,
  Compass,
  Heart,
  Loader2,
  LockKeyhole,
  Pin,
  Sparkles,
  Users,
  UserRoundCheck,
  UserRoundPlus,
  type LucideIcon,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { WorkCover } from '@/components/work-cover'
import { api, toApiError, type ApiError } from '@/lib/api'
import type { GalleryEntry, UserProfile, WorkCard } from '@/lib/api-types'
import type { Curation, Milestone } from '@/lib/exhibition'
import { bannerSource } from '@/lib/creator-art'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { useAction, useApiQuery } from '@/lib/use-api'
import { discoveryFeedItems, type FeedItem } from '@/lib/saved-feed'
import { usePreviewDialog } from './preview-provider'
import { FeedCard } from './community'
import { Curate } from './curate'
import { ExhibitionEditor, Portrait, type ExhibitionProps } from './exhibition-editor'
import { ExhibitionShare } from './exhibition-share'
import './exhibition.css'

const userRoute = getRouteApi('/users/$userId')
const workGrid = 'art-grid'
const pageSize = 24

export function UserSpaceRoute() {
  const { userId } = userRoute.useParams()
  const { user, status } = useAuth()
  if (status === 'loading') return <LoadingBlock />
  return <UserSpacePage key={`${userId}:${user?.id}`} userId={userId} viewerId={user?.id ?? 'guest'} />
}

function UserSpacePage({ userId, viewerId }: { userId: string; viewerId: string }) {
  const { t } = useI18n()
  const profile = useApiQuery(['user-profile', userId], () => api.getUserProfile(userId))
  const exhibition = useApiQuery(['exhibition', userId], (signal) => api.exhibition(userId, signal))
  const works = useUserWorks(userId, viewerId)
  if (profile.error || exhibition.error) {
    const error = profile.error ?? exhibition.error
    if (error?.status === 404) return <NoResults title={t('user.notFound.title')} detail={t('user.notFound.detail')} />
    return (
      <ErrorBlock
        error={error}
        onRetry={() => {
          profile.reload()
          exhibition.reload()
        }}
      />
    )
  }
  if (!profile.data || !exhibition.data) return <LoadingBlock label={t('user.loading')} />
  const person = profile.data,
    data = exhibition.data
  return (
    <div className="exhibition">
      <ExhibitionHeader person={person} data={data} saved={exhibition.reload} setProfile={profile.setData} />
      <Portfolio person={person} data={data} works={works} onChange={exhibition.reload} />
      {data.connections.length > 0 && (
        <section className="ex-relations">
          <h2 className="shelf-title">{t('exhibit.connections', { name: person.displayName })}</h2>
          <div>
            {data.connections.map((contact) => (
              <Link key={contact.id} to="/users/$userId" params={{ userId: contact.id }}>
                <WorkCover className="ex-related-cover" work={{ ...contact.work, id: contact.work.workId }} />
                <span className="grid min-w-0 gap-0.5">
                  <strong className="truncate">
                    {contact.name} <ArrowUpRight aria-hidden="true" />
                  </strong>
                  <span className="truncate text-sm text-muted-foreground">
                    {t(`exhibit.relation.${contact.reason}`, { title: contact.work.title })}
                  </span>
                </span>
              </Link>
            ))}
          </div>
        </section>
      )}
    </div>
  )
}

function ExhibitionHeader({
  person,
  data,
  saved,
  setProfile,
}: ExhibitionProps & { saved: () => void; setProfile: (p: UserProfile) => void }) {
  const { user, openLogin } = useAuth()
  const { t } = useI18n()
  const follow = useAction()
  async function toggle() {
    if (!user) {
      openLogin()
      return
    }
    const result = await follow.run(() => (person.followedByMe ? api.unfollowUser(person.id) : api.followUser(person.id)))
    if (result) setProfile({ ...person, followedByMe: result.followed, followers: result.followers })
  }
  return (
    <header className="ex-hero">
      <img className="ex-landscape" alt="" src={bannerSource(person.id, data)} />
      <Link className="ex-back" to="/" search={{}}>
        <ArrowLeft aria-hidden="true" />
        {t('user.back')}
      </Link>
      <div className="ex-identity">
        <Portrait person={person} data={data} />
        <div className="min-w-0">
          <h1>{person.displayName}</h1>
          <p className="truncate text-sm opacity-80">@{person.username}</p>
        </div>
      </div>
      {data.bio && <p className="ex-bio">{data.bio}</p>}
      <div className="ex-stats">
        <span>
          <b>{person.publicWorks}</b> {t('exhibit.works')}
        </span>
        <span>
          <b>{person.followers}</b> {t('user.followers')}
        </span>
        <span>
          <b>{person.following}</b> {t('user.following')}
        </span>
        {!!data.inspired && <span>{t('exhibit.inspiredCount', { count: data.inspired })}</span>}
      </div>
      <div className="ex-buttons">
        {person.isSelf ? (
          <ExhibitionEditor person={person} data={data} onSaved={saved} />
        ) : (
          <Button
            className="ex-primary rounded-full"
            aria-pressed={person.followedByMe}
            aria-label={
              person.followedByMe
                ? t('user.unfollowAria', { name: person.displayName })
                : t('user.followAria', { name: person.displayName })
            }
            disabled={follow.pending}
            onClick={toggle}
          >
            {person.followedByMe ? <UserRoundCheck /> : <UserRoundPlus />}
            {t(person.followedByMe ? 'user.followingAction' : 'user.follow')}
          </Button>
        )}
        <ExhibitionShare person={person} data={data} />
      </div>
      <ActionStatus error={follow.error} />
    </header>
  )
}

type Section = 'works' | 'inspired' | 'favorites' | 'milestones'
function Portfolio({
  person,
  data,
  works,
  onChange,
}: ExhibitionProps & { works: ReturnType<typeof useUserWorks>; onChange: () => void }) {
  const { t } = useI18n()
  const search = userRoute.useSearch()
  const inspired = data.curations.filter((c) => c.source),
    favorites = data.curations.filter((c) => !c.source)
  const awards = person.isSelf ? (data.milestones ?? []) : data.displayed
  const tabs: { id: Section; count: number }[] = [
    { id: 'works', count: person.publicWorks },
    { id: 'inspired', count: inspired.length },
    { id: 'favorites', count: favorites.length },
    { id: 'milestones', count: awards.length },
  ]
  const available = tabs.filter((tab) => tab.id === 'works' || tab.count > 0 || (person.isSelf && tab.id === 'milestones'))
  const current = available.find((tab) => tab.id === search.section)?.id ?? 'works'
  const remove = useAction()
  return (
    <section>
      <nav className="ex-tabs" aria-label={t('exhibit.title')}>
        {available.map((tab) => (
          <Link
            key={tab.id}
            to="/users/$userId"
            params={{ userId: person.id }}
            search={tab.id === 'works' ? {} : { section: tab.id }}
            resetScroll={false}
            replace
            className={current === tab.id ? 'selected' : ''}
          >
            {t(`exhibit.${tab.id}`)}
            {tab.count > 0 && <span>{tab.count}</span>}
          </Link>
        ))}
      </nav>
      {current === 'inspired' && (
        <p className="mb-4 text-sm text-muted-foreground">{t('exhibit.curatedFrom', { name: person.displayName })}</p>
      )}
      {current === 'works' ? (
        <PortfolioWorks person={person} works={works} />
      ) : current === 'milestones' ? (
        <MilestoneList person={person} data={data} earned={awards} reload={onChange} />
      ) : (
        <div className="ex-picks">
          {(current === 'inspired' ? inspired : favorites).map((item) => (
            <CuratedCard key={item.work.versionId} item={item} self={person.isSelf} onChange={onChange} />
          ))}
        </div>
      )}
      {person.isSelf && !!data.unavailable?.length && (
        <details className="mt-5 text-sm text-muted-foreground">
          <summary className="cursor-pointer">{t('exhibit.unavailable', { count: data.unavailable.length })}</summary>
          {data.unavailable.map((id) => (
            <div key={id} className="flex flex-wrap items-center gap-2">
              <code>{id}</code>
              <Button
                size="sm"
                variant="ghost"
                disabled={remove.pending}
                onClick={async () => {
                  if (await remove.run(() => api.setCuration(id, { enabled: false }))) onChange()
                }}
              >
                {t('exhibit.remove')}
              </Button>
            </div>
          ))}
          <ActionStatus error={remove.error} />
        </details>
      )}
    </section>
  )
}

function FixedLink({ work, children, className }: { work: GalleryEntry; children: ReactNode; className?: string }) {
  return (
    <Link
      to="/works/$workId"
      params={{ workId: work.workId }}
      search={{ version: work.versionId }}
      className={className}
      state={(state) => ({ ...state, yajiExhibition: true })}
    >
      {children}
    </Link>
  )
}

function PortfolioWorks({ person, works }: { person: UserProfile; works: ReturnType<typeof useUserWorks> }) {
  const { t } = useI18n()
  const pick = person.pick
  const preview = usePreviewDialog()
  const card = works.items.find((item) => item.work.id === pick?.workId)?.work
  const previewable =
    card && card.defaultVersionId === pick?.versionId && (card.previewAvailable || !!card.showcase?.examples?.length)
  const items = works.items.filter((item) => item.work.id !== pick?.workId)
  if (works.loading && !works.items.length) return <UserWorksSkeleton />
  if (works.error && !works.items.length)
    return <ErrorBlock error={works.error} title={t('user.works.loadFailed')} onRetry={works.reload} />
  if (!items.length && !pick) return <NoResults title={t('user.works.emptyTitle')} detail={t('user.works.emptyDetail')} />
  return (
    <>
      <ul className="ex-grid">
        {pick && (
          <li className="ex-lead">
            <FixedLink work={pick} className="ex-pin">
              <WorkCover work={{ ...pick, id: pick.workId }} eager className="size-full" />
              <span className="ex-stamp">
                <Pin aria-hidden="true" />
                {t('gallery.representative')}
              </span>
              <strong>
                {pick.title}
                <ArrowUpRight aria-hidden="true" />
              </strong>
            </FixedLink>
            {previewable && preview && (
              <Button
                size="sm"
                className="ex-try rounded-full"
                onClick={() => preview.openPreview(pick.workId, pick.versionId)}
              >
                {t('creation.open')}
              </Button>
            )}
          </li>
        )}
        {items.map((item, i) => (
          <li key={item.work.id}>
            <FeedCard item={item} eager={i < 6} onOpen={() => {}} fromExhibition />
          </li>
        ))}
      </ul>
      {works.error ? (
        <ErrorBlock error={works.error} onRetry={() => void works.loadMore()} />
      ) : (
        works.nextCursor && (
          <div className="flex justify-center pt-5">
            <Button type="button" variant="outline" disabled={works.loadingMore} onClick={() => void works.loadMore()}>
              {works.loadingMore && <Loader2 className="animate-spin" />}
              {t(works.loadingMore ? 'user.works.loadingMore' : 'user.works.loadMore')}
            </Button>
          </div>
        )
      )}
    </>
  )
}

function CuratedCard({ item, self, onChange }: { item: Curation; self: boolean; onChange: () => void }) {
  const { t } = useI18n()
  return (
    <article>
      <FixedLink className="ex-curated" work={item.work}>
        <WorkCover work={{ ...item.work, id: item.work.workId }} className="size-full" />
        <strong>
          {item.work.title}
          <ArrowUpRight aria-hidden="true" />
        </strong>
      </FixedLink>
      <div className="mt-3 flex flex-wrap items-center gap-2 text-sm">
        <Link to="/users/$userId" params={{ userId: item.authorId }}>
          {item.work.author}
        </Link>
        {item.source && (
          <FixedLink className="text-muted-foreground" work={item.source}>
            {t('exhibit.inspiredBy', { title: item.source.title })}
          </FixedLink>
        )}
        {self && (
          <div className="ml-auto">
            <Curate version={item.work.versionId} title={item.work.title} editing onChange={onChange} />
          </div>
        )}
      </div>
      {item.note && <blockquote>“{item.note}”</blockquote>}
    </article>
  )
}

const icons: Record<Milestone, LucideIcon> = {
  published: Compass,
  thanked: Heart,
  inspired: Sparkles,
  featured: Award,
  creators_10: Users,
  thanks_100: Heart,
}
function MilestoneList({ person, data, earned, reload }: ExhibitionProps & { earned: Milestone[]; reload: () => void }) {
  const { t } = useI18n()
  const update = useAction()
  async function toggle(id: Milestone) {
    const displayed = data.displayed.includes(id) ? data.displayed.filter((x) => x !== id) : [...data.displayed, id]
    if (await update.run(() => api.editExhibition({ displayed }))) reload()
  }
  return (
    <>
      {person.isSelf && (
        <p className="mb-4 text-sm text-muted-foreground">
          {t(earned.length ? 'exhibit.privateAwards' : 'exhibit.firstAward')}
        </p>
      )}
      <ActionStatus error={update.error} />
      <div className="ex-awards">
        {earned.map((id) => {
          const Icon = icons[id],
            visible = data.displayed.includes(id)
          return (
            <article key={id}>
              <Icon aria-hidden="true" />
              <h3>{t(`milestone.${id}`)}</h3>
              {person.isSelf && (
                <div className="flex flex-wrap gap-2">
                  <Button
                    size="sm"
                    className="rounded-full"
                    variant="secondary"
                    aria-pressed={visible}
                    disabled={update.pending}
                    onClick={() => void toggle(id)}
                  >
                    {visible ? <Check /> : <LockKeyhole />}
                    {t(visible ? 'exhibit.visible' : 'exhibit.private')}
                  </Button>
                  <ExhibitionShare person={person} data={data} milestone={id} />
                </div>
              )}
            </article>
          )
        })}
      </div>
    </>
  )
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
    api
      .listUserWorks(userId, { limit: pageSize })
      .then((page) => {
        if (generation.current !== current) return
        setItems(discoveryFeedItems(page.items))
        setNextCursor(page.nextCursor)
      })
      .catch((cause) => {
        if (generation.current !== current) return
        setError(toApiError(cause))
      })
      .finally(() => {
        if (generation.current === current) setLoading(false)
      })
    return () => {
      generation.current += 1
    }
  }, [userId, viewerId, tick])

  const loadMore = useCallback(async () => {
    if (!nextCursor || loadingMore) return
    const current = ++generation.current
    setLoadingMore(true)
    setError(null)
    try {
      const page = await api.listUserWorks(userId, { cursor: nextCursor, limit: pageSize })
      if (generation.current !== current) return
      setItems((previous) => {
        const seen = new Set(previous.map((item) => item.work.id))
        return [...previous, ...discoveryFeedItems(page.items).filter((item) => !seen.has(item.work.id))]
      })
      setNextCursor(page.nextCursor)
    } catch (cause) {
      if (generation.current === current) setError(toApiError(cause))
    } finally {
      if (generation.current === current) setLoadingMore(false)
    }
  }, [loadingMore, nextCursor, userId])

  const reload = useCallback(() => setTick((value) => value + 1), [])
  return { items, nextCursor, loading, loadingMore, error, loadMore, reload }
}

function UserWorksSkeleton() {
  return (
    <div aria-hidden="true" className={workGrid}>
      {Array.from({ length: 6 }).map((_, index) => (
        <div key={index} className="overflow-hidden rounded-xl border bg-card">
          <Skeleton className="aspect-[16/10] w-full rounded-none" />
          <div className="flex flex-col gap-2 p-3">
            <Skeleton className="h-4 w-4/5" />
            <Skeleton className="h-4 w-3/5" />
            <div className="flex gap-1 pt-1">
              <Skeleton className="h-5 w-12 rounded-full" />
              <Skeleton className="h-5 w-14 rounded-full" />
            </div>
          </div>
        </div>
      ))}
    </div>
  )
}
