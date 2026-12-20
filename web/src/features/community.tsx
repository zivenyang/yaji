import { FeedSequence, useFeedLinkState } from './work-sequence'
import { discoverySections, discoveryBatchSize as batchSize, creationCaption } from '@/lib/discovery'
import { GalleryStrip } from './gallery'
import { Spotlight } from './spotlight'
import { Link } from '@tanstack/react-router'
import { Bookmark, Compass, Download, GitFork, Hash, Heart, Loader2, LockKeyhole, SlidersHorizontal, UserRoundCheck, X } from 'lucide-react'
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import { WorkCover } from '@/components/work-cover'
import { api, toApiError, type ApiError } from '@/lib/api'
import { canViewWorkInstalls, workVersionChannel } from '@/lib/api-mapping'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { Recommendation, WorkEnvironment, WorkKind } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { toggleWorkTag, workTagKey } from '@/lib/domain'
import { feedSnapshotKey, patchFeedScroll, rememberFeedFocus, rememberFeature, readFeedSnapshot, shouldWriteFeedSnapshot, writeFeedSnapshot, type FeedSnapshot } from '@/lib/feed-snapshot'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'
import { workEnvironmentLabel, workKindLabel } from '@/lib/labels'
import { discoveryFeedItems, feedCardVersionSearch, filterSavedFeedItems, savedFeedItems, savedUnavailableMessageKey, type FeedItem } from '@/lib/saved-feed'
import { collectWorkTags, usePublicTagOptions } from '@/lib/use-tags'

const recommendationGraceMs = 180
const FeedFilterPanel = lazy(() => import('./feed-filter-panel'))

export type BrowseSearch = {
  q?: string
  kind?: WorkKind
  creation?: 'result' | 'method'
  view?: 'saved' | 'following'
  shelf?: 'explore'
  sort?: 'latest' | 'popular' | 'featured'
  env?: WorkEnvironment
  tags?: string[]
  /** false = 「隐藏已归档」；undefined = 默认包含归档作品。 */
  includeArchived?: boolean
}

type FeedSort = NonNullable<BrowseSearch['sort']>


export function BrowsePage({ search, onSearch }: { search: BrowseSearch; onSearch: (search: BrowseSearch) => void }) {
  const { user, openLogin, status: authStatus } = useAuth()
  const { t, language } = useI18n()
  const isSaved = search.view === 'saved'
  const isFollowing = search.view === 'following'
  const tags = search.tags
  const sentinel = useRef<HTMLDivElement>(null)
  const moreButton = useRef<HTMLButtonElement>(null)
  const focusAfterLoad = useRef<number | null>(null)
  const [filtersOpen, setFiltersOpen] = useState(false)
  const taxonomy = usePublicTagOptions(filtersOpen || !!tags?.length)
  const taxonomyOptions = taxonomy.options
  const tagLabels = useMemo(() => tags?.map(key => taxonomyOptions.find(tag => workTagKey(tag) === key) ?? key), [tags, taxonomyOptions])
  const isHome = !search.view && !search.creation && !search.q && !search.kind && !search.env && !search.sort && !tags?.length && search.includeArchived !== false
  const feed = useWorksFeed(isHome ? { ...search, sort: 'featured' } : search, user?.id ?? null, user !== null, isSaved ? undefined : tagLabels, isHome && !!user)
  // Tag filter options keep coming from the existing public discovery feed; the
  // saved view does not invent a private tag taxonomy endpoint.
  const tagOptions = useMemo(
    () => isSaved ? taxonomyOptions : collectWorkTags([...feed.items.map(item => item.work), ...taxonomy.items]),
    [isSaved, taxonomyOptions, feed.items, taxonomy.items],
  )
  useEffect(() => {
    const target = sentinel.current
    if (!feed.nextCursor || feed.loadingMore || !target || !('IntersectionObserver' in window)) return
    const observer = new IntersectionObserver(entries => {
      if (document.activeElement !== moreButton.current && entries.some(entry => entry.isIntersecting)) {
        observer.disconnect()
        void feed.loadMore()
      }
    }, { rootMargin: '0px 0px 160px 0px' })
    observer.observe(target)
    return () => observer.disconnect()
  }, [feed.nextCursor, feed.loadMore, feed.loadingMore])

  useEffect(() => {
    const index = focusAfterLoad.current
    if (index === null) return
    const item = feed.items[index]
    if (item) {
      document.getElementById(`feed-work-${item.work.id}`)?.focus()
      focusAfterLoad.current = null
    }
  }, [feed.items.length])

  const heading = search.creation
    ? t(search.creation === 'result' ? 'browse.heading.results' : 'browse.heading.methods')
    : isSaved ? t('browse.heading.saved') : isFollowing ? t('browse.heading.following') : search.q ? t('browse.heading.search') : t('browse.heading.discover')
  const hasFilters = !!search.q || !!search.kind || !!search.env || !!search.sort || !!tags?.length || search.includeArchived === false
  const filterCount = (tags?.length ?? 0) + [search.env, search.kind, search.sort, search.includeArchived === false].filter(Boolean).length
  const [feature, setFeature] = useState<{key:string;version:string} | null>(null)
  const selected = feature?.key === feed.cacheKey ? feature.version : readFeedSnapshot(feed.cacheKey)?.featuredVersion
  function select(version: string) {
    rememberFeature(feed.cacheKey, version)
    setFeature({key:feed.cacheKey,version})
  }
  const personalized = useMemo(() => isHome && feed.recommendations.length ? discoverySections(feed.items, feed.recommendations, selected) : null, [feed.items, feed.recommendations, isHome,selected])
  const personal = !!personalized?.personal && search.shelf !== 'explore'
  const {current,choices,cards} = useMemo(() => {
    if (personal && personalized) return personalized
    return isHome ? discoverySections(feed.items,[],selected) : {current:undefined,choices:[],cards:feed.items}
  }, [personal, personalized, feed.items, isHome,selected])
  const statusText = feedStatusText(feed, isSaved, isFollowing, user, t)
  const updateSearch = useCallback((next: BrowseSearch) => {
    onSearch(next)
    if (typeof window !== 'undefined') window.scrollTo({ top: 0, behavior: 'auto' })
  }, [onSearch])
  const clearFilters = () => updateSearch({ view: search.view, creation: search.creation, shelf: search.shelf })

  return <FeedSequence sequence={{ key: feed.cacheKey, viewer: user?.id ?? null, home: isHome, personal, featuredVersion:current?.work.defaultVersionId ?? undefined }}><section aria-labelledby="browse-heading" className="flex min-w-0 flex-col gap-2 sm:gap-3">
    {current && <Spotlight work={current.work} choices={choices} select={select} onOpen={feed.rememberPosition} />}
    <header className={isHome ? 'discovery-bar' : 'flex min-w-0 flex-wrap items-center gap-3 py-1'}>
      <h1 id="browse-heading" className={search.view ? 'shelf-title' : 'sr-only'}>{heading}</h1>
      {!search.view && <nav className="discovery-modes max-w-full flex-wrap" aria-label={t('browse.creationModes')}>
        {personalized?.personal && <Link to="/" search={{ shelf: undefined }} resetScroll={false} replace activeOptions={{ exact: true, explicitUndefined: true }} title={t('gallery.signals')} className={personal ? 'selected' : ''} aria-current={personal ? 'page' : undefined}>{t('gallery.forYou')}</Link>}
        {(['all', 'result', 'method'] as const).map(mode => {
          const selected = !personal && (search.creation ?? 'all') === mode
          const creation = mode === 'all' ? undefined : mode
          return <Link key={mode} data-creation-view={mode}
            to="/" search={{ ...search, creation, shelf: creation ? undefined : 'explore' }} replace
            activeOptions={{ exact: true }} className={selected ? 'selected' : ''} aria-current={selected ? 'page' : undefined}
          >{t(`browse.creation.${mode}`)}</Link>
        })}
      </nav>}
      {isHome && <GalleryStrip />}
      {!isHome && statusText && <span role="status" className="order-last text-xs text-muted-foreground tabular-nums md:order-none">{statusText}</span>}
      {(!isSaved && !isFollowing || user) && <div className="ml-auto">
        <FeedFilters open={filtersOpen} onOpenChange={setFiltersOpen} search={search} isSaved={isSaved} options={tagOptions} count={filterCount} hasFilters={hasFilters} onChange={updateSearch} onClear={clearFilters} />
      </div>}
    </header>

    {isFollowing && user ? <FollowingRail /> : null}

    {(isSaved || isFollowing) && authStatus === 'loading'
      ? <LoadingBlock label={t('common.loadingSession')} />
      : (isSaved || isFollowing) && !user
      ? <FeedLoginGate title={isSaved ? t('browse.savedLoginTitle') : t('browse.followingLoginTitle')} detail={isSaved ? t('browse.savedLoginDetail') : t('browse.followingLoginDetail')} onLogin={openLogin} goDiscover={<Button variant="outline" asChild><Link to="/" search={{}}>{t('browse.goDiscover')}</Link></Button>} />
      : <>
        <ActiveFilters search={search} tagOptions={tagOptions} isSaved={isSaved} onChange={updateSearch} onClear={clearFilters} />
        {feed.loading && !feed.items.length
          ? <FeedSkeleton />
          : feed.error && !feed.items.length
          ? <ErrorBlock error={feed.error} title={t('browse.loadFailed')} onRetry={feed.reload} />
          : feed.items.length
          ? <>
            <ul className="art-grid">
              {cards.map((item, index) => <li key={item.work.id}>
                <FeedCard item={item} eager={index < 5} onOpen={feed.rememberPosition} creationView={search.creation} />
                {search.creation && <CreationCaption item={item} mode={search.creation} />}
                {item.recommendation?.reason === 'creator'
                  ? <Link className="shelf-reason hover:underline" to="/users/$userId" params={{userId:item.work.owner.id}} onClick={feed.rememberPosition}><UserRoundCheck aria-hidden="true" /><span>{t('exhibit.moreBy',{name:item.work.owner.displayName})}</span></Link>
                  : item.recommendation && <Reason signal={item.recommendation} />}
              </li>)}
            </ul>
            {feed.error
              ? <p role="alert" className="flex flex-wrap items-center justify-center gap-2 py-2 text-sm text-destructive">
                {t('browse.loadMoreFailed', { message: localizeApiErrorMessage(feed.error, language) })}
                <Button type="button" size="xs" variant="outline" onClick={() => void feed.loadMore()}>{t('common.retry')}</Button>
              </p>
              : feed.nextCursor
              ? <div ref={sentinel} className="flex justify-center py-4">
                <Button ref={moreButton} type="button" variant="outline" disabled={feed.loadingMore} onClick={event => { if (event.detail === 0) focusAfterLoad.current = feed.items.length; void feed.loadMore() }}>
                  {feed.loadingMore ? <><Loader2 className="animate-spin" data-icon="inline-start" aria-hidden="true" />{t('browse.loadingMore')}</> : t('browse.loadMore')}
                </Button>
              </div>
              : <p className="py-2 text-center text-xs text-muted-foreground">{isSaved ? t('browse.saved.allLoaded') : t('browse.allLoaded')}</p>}
          </>
          : <EmptyResults isSaved={isSaved} isFollowing={isFollowing} creationView={search.creation} hasFilters={hasFilters} onClear={clearFilters} />}
      </>}
  </section></FeedSequence>
}

function feedStatusText(feed: ReturnType<typeof useWorksFeed>, isSaved: boolean, isFollowing: boolean, user: ReturnType<typeof useAuth>['user'], t: ReturnType<typeof useI18n>['t']) {
  if ((isSaved || isFollowing) && !user) return null
  if (feed.loading && !feed.items.length) return t('browse.loading')
  if (feed.error && !feed.items.length) return null
  if (!feed.items.length) return t('browse.count', { count: 0 })
  return t(feed.nextCursor ? 'browse.countMore' : 'browse.count', { count: feed.items.length })
}

function FeedFilters({ open, onOpenChange, search, isSaved, options, count, hasFilters, onChange, onClear }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  search: BrowseSearch
  isSaved: boolean
  options: string[]
  count: number
  hasFilters: boolean
  onChange: (next: BrowseSearch) => void
  onClear: () => void
}) {
  const { t } = useI18n()
  return <Sheet open={open} onOpenChange={onOpenChange}>
    <SheetTrigger asChild>
      <Button type="button" size="default" variant="outline" className="h-8 rounded-full border-0 bg-secondary px-3.5 text-xs" aria-haspopup="dialog" aria-label={count ? t('browse.filterButtonCount', { count }) : t('browse.filterButton')}>
        <SlidersHorizontal data-icon="inline-start" aria-hidden="true" />
        {t('browse.filterButton')}
        {count ? <Badge variant="secondary" className="ml-0.5 h-5 min-w-5 px-1.5 text-[11px] tabular-nums">{count}</Badge> : null}
      </Button>
    </SheetTrigger>
    {open && <Suspense fallback={<SheetContent side="bottom"><SheetTitle>{t('browse.filtersTitle')}</SheetTitle><SheetDescription>{t('common.loading')}</SheetDescription></SheetContent>}>
      <FeedFilterPanel search={search} isSaved={isSaved} options={options} hasFilters={hasFilters} onChange={onChange} onClear={onClear} />
    </Suspense>}
  </Sheet>
}

function ActiveFilters({ search, tagOptions, isSaved, onChange, onClear }: { search: BrowseSearch; tagOptions: string[]; isSaved: boolean; onChange: (next: BrowseSearch) => void; onClear: () => void }) {
  const { t } = useI18n()
  const chips: { key: string; label: string; remove: string; onRemove: () => void }[] = []
  if (search.kind) chips.push({
    key: 'kind', label: workKindLabel(t,search.kind), remove: t('browse.clearFilters'),
    onRemove: () => onChange({ ...search, kind: undefined }),
  })
  if (search.q) chips.push({
    key: 'q',
    label: t('browse.keyword', { q: search.q }),
    remove: t('browse.removeKeyword', { q: search.q }),
    onRemove: () => onChange({ ...search, q: undefined }),
  })
  for (const key of search.tags ?? []) {
    const label = tagOptions.find(tag => workTagKey(tag) === key) ?? key
    chips.push({
      key: `tag:${key}`,
      label,
      remove: t('browse.removeTag', { tag: label }),
      onRemove: () => onChange({ ...search, tags: toggleWorkTag(search.tags, key) }),
    })
  }
  if (search.env) {
    const label = workEnvironmentLabel(t, search.env)
    chips.push({
      key: 'env',
      label,
      remove: t('browse.removeEnv', { env: label }),
      onRemove: () => onChange({ ...search, env: undefined }),
    })
  }
  if (search.includeArchived === false) {
    chips.push({
      key: 'archived',
      label: t('browse.hideArchived'),
      remove: t('browse.clearFilters'),
      onRemove: () => onChange({ ...search, includeArchived: undefined }),
    })
  }
  if (search.sort) {
    const label = sortLabel(t, search.sort, isSaved)
    chips.push({
      key: 'sort',
      label: t('browse.sortChip', { value: label }),
      remove: t('browse.removeSort', { sort: label }),
      onRemove: () => onChange({ ...search, sort: undefined }),
    })
  }
  if (!chips.length) return null
  return <div role="group" className="flex min-w-0 flex-wrap items-center gap-1.5" aria-label={t('browse.activeFilters')}>
    {chips.map(chip => <Button key={chip.key} type="button" variant="secondary" size="xs" className="min-w-0 max-w-full" title={chip.label} aria-label={chip.remove} onClick={chip.onRemove}>
      <span className="min-w-0 truncate">{chip.label}</span><X data-icon="inline-end" aria-hidden="true" />
    </Button>)}
    <Button type="button" variant="ghost" size="xs" className="text-muted-foreground" onClick={onClear}>{t('browse.clearFilters')}</Button>
  </div>
}

function sortLabel(t: ReturnType<typeof useI18n>['t'], sort: FeedSort, isSaved: boolean) {
  switch (sort) {
    case 'latest': return t('browse.sort.latest')
    case 'popular': return t('browse.sort.popular')
    case 'featured': return t('browse.sort.featured')
    default: return isSaved ? t('browse.sort.saved') : t('browse.sort.default')
  }
}

function FeedLoginGate({ title, detail, onLogin, goDiscover }: { title: string; detail: string; onLogin: () => void; goDiscover: ReactNode }) {
  const { t } = useI18n()
  return <Empty className="border border-dashed py-14">
    <EmptyHeader>
      <EmptyMedia variant="icon"><LockKeyhole aria-hidden="true" /></EmptyMedia>
      <EmptyTitle>{title}</EmptyTitle>
      <EmptyDescription>{detail}</EmptyDescription>
    </EmptyHeader>
    <EmptyContent className="flex-row flex-wrap justify-center">
      <Button type="button" onClick={onLogin}>{t('common.login')}</Button>
      {goDiscover}
    </EmptyContent>
  </Empty>
}

function EmptyResults({ isSaved, isFollowing, creationView, hasFilters, onClear }: { isSaved: boolean; isFollowing: boolean; creationView?: BrowseSearch['creation']; hasFilters: boolean; onClear: () => void }) {
  const { t } = useI18n()
  const empty = creationView === 'result' ? 'results' : creationView === 'method' ? 'methods'
    : isSaved ? 'saved' : isFollowing ? 'following' : undefined
  const title = creationView
    ? t(creationView === 'result' ? 'browse.empty.results' : 'browse.empty.methods')
    : isSaved ? t(hasFilters ? 'browse.empty.savedFiltered' : 'browse.empty.saved')
      : isFollowing ? t(hasFilters ? 'browse.empty.followingFiltered' : 'browse.empty.following')
        : t(hasFilters ? 'browse.empty.filtered' : 'browse.empty.discover')
  const detail = empty ? t(`browse.detail.${empty}${hasFilters ? 'Filtered' : ''}`) : t(hasFilters ? 'browse.detail.filtered' : 'browse.detail.discover')
  return <div className="grid gap-3">
    <NoResults title={title} detail={detail} />
    <div className="flex flex-wrap justify-center gap-2">
      {hasFilters ? <Button type="button" variant="outline" onClick={onClear}>{t('browse.clearFilters')}</Button> : null}
      {(!isSaved || isFollowing) && !hasFilters ? <Button variant="outline" asChild><Link to="/" search={{}}>{t('browse.goDiscover')}</Link></Button> : null}
    </div>
  </div>
}

function FeedSkeleton() {
  return <div aria-hidden="true" className="art-grid">
    {Array.from({ length: 10 }, (_, index) => <Skeleton key={index} className="aspect-[16/9.3] rounded-2xl" />)}
  </div>
}

async function fetchDiscoveryFeed(search: BrowseSearch, tagLabels: string[] | undefined, targetCount: number, view: 'public' | 'following', signal: AbortSignal) {
  const collected: FeedItem[] = []
  const seen = new Set<string>()
  let cursor: string | undefined
  let nextCursor: string | null = null
  while (collected.length < targetCount) {
    const remaining = targetCount - collected.length
    const page = await api.listWorks({
      q: search.q,
      kind: search.kind,
      creation: search.creation,
      tags: tagLabels,
      environment: search.env,
      sort: search.sort,
      view,
      includeArchived: search.includeArchived,
      cursor,
      limit: Math.min(50, Math.max(1, remaining)),
    }, signal)
    for (const item of discoveryFeedItems(page.items)) {
      if (seen.has(item.work.id)) continue
      seen.add(item.work.id)
      collected.push(item)
    }
    nextCursor = page.nextCursor
    if (!page.items.length || !page.nextCursor) break
    cursor = page.nextCursor
  }
  return { items: collected.slice(0, targetCount), nextCursor }
}

function useWorksFeed(search: BrowseSearch, userId: string | null, signedIn: boolean, tagLabels: string[] | undefined, recommend: boolean) {
  const saved = search.view === 'saved'
  const following = search.view === 'following'
  const blocked = (saved || following) && !signedIn
  const cacheKey = feedSnapshotKey([search.q, search.kind, search.creation, search.sort, search.env, search.tags, search.view, search.includeArchived, userId, recommend])
  const requestKey = JSON.stringify([cacheKey, tagLabels])
  const initialRef = useRef<{ key: string; snapshot: FeedSnapshot | null } | null>(null)
  if (initialRef.current === null) {
    initialRef.current = { key: cacheKey, snapshot: blocked ? null : readFeedSnapshot(cacheKey) }
  }
  const restoredSnapshot = initialRef.current.key === cacheKey ? initialRef.current.snapshot : null
  const [items, setItems] = useState<FeedItem[]>(restoredSnapshot?.items ?? [])
  const [recommendations, setRecommendations] = useState<Recommendation[]>(restoredSnapshot?.recommendations ?? [])
  const [nextCursor, setNextCursor] = useState<string | null>(restoredSnapshot?.nextCursor ?? null)
  const [loading, setLoading] = useState(!restoredSnapshot && !blocked)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const [tick, setTick] = useState(0)
  const generation = useRef(0)
  const pageRequest = useRef<AbortController | null>(null)
  const hydratedKey = useRef<string | null>(restoredSnapshot ? cacheKey : null)
  // The key whose loaded response is allowed to be written into the snapshot.
  // It is cleared before a new request starts, so the previous category's cards
  // can never be written under the next category's key.
  const resolvedKey = useRef<string | null>(restoredSnapshot ? cacheKey : null)
  const pendingRestore = useRef<number | null>(restoredSnapshot?.items.length ? restoredSnapshot.scrollY : null)
  const responseVersion = useRef(0)
  const writtenVersion = useRef(restoredSnapshot ? 0 : -1)
  const cacheKeyRef = useRef(cacheKey)
  cacheKeyRef.current = cacheKey

  useEffect(() => {
    const current = ++generation.current
    pageRequest.current?.abort()
    pageRequest.current = null
    setLoadingMore(false)
    if (blocked) {
      hydratedKey.current = null
      resolvedKey.current = null
      pendingRestore.current = null
      setItems([])
      setNextCursor(null)
      setError(null)
      setLoading(false)
      return
    }
    const fromSnapshot = tick === 0 && hydratedKey.current === cacheKey && !!restoredSnapshot
    if (fromSnapshot) {
      // Restore the cards and reading position immediately, then revalidate the
      // same number of loaded cards in the background. Never flash a skeleton.
      resolvedKey.current = cacheKey
      setLoading(false)
    } else {
      hydratedKey.current = null
      resolvedKey.current = null
      pendingRestore.current = null
      setItems([])
      setNextCursor(null)
      setLoading(true)
    }
    setError(null)
    let active = true
    // Refresh exactly as many cards as were already loaded so returning from a
    // detail page does not collapse a multi-page feed back to page one.
    const targetCount = fromSnapshot ? Math.max(items.length, batchSize) : batchSize
    const controller = new AbortController()
    const request = saved
      ? api.meBookmarks(controller.signal).then(page => ({
        items: filterSavedFeedItems(savedFeedItems(page.items), { q: search.q, kind: search.kind, env: search.env, tags: search.tags, sort: search.sort, includeArchived: search.includeArchived }),
        nextCursor: null,
      }))
      : fetchDiscoveryFeed(search, tagLabels, targetCount, following ? 'following' : 'public', controller.signal)
    // Start in parallel. Give the optional ranking a short grace period only
    // after public cards arrive. Never reorder the grid under a reader's hand.
    const ranking = new AbortController()
    const picks = recommend ? api.recommendations(ranking.signal).catch(() => []) : Promise.resolve([])
    let timeout: number | undefined
    request.then(async page => {
      if (!active || generation.current !== current) return
      if (recommend) timeout = window.setTimeout(() => ranking.abort(), recommendationGraceMs)
      const ranked = await picks
      if (!active || generation.current !== current) return
      setItems(page.items)
      setRecommendations(ranked)
      setNextCursor(page.nextCursor)
      setLoading(false)
      resolvedKey.current = cacheKey
      responseVersion.current += 1
    }).catch((cause: unknown) => {
      if (!active || generation.current !== current) return
      setLoading(false)
      // A failed background refresh keeps the snapshot visible. Only replace an
      // empty feed with the explicit error state.
      if (!fromSnapshot || items.length === 0) setError(toApiError(cause))
    }).finally(() => { clearTimeout(timeout); ranking.abort() })
    return () => { active = false; controller.abort(); ranking.abort(); pageRequest.current?.abort(); clearTimeout(timeout) }
  }, [requestKey, tick]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (blocked) return
    let frame = 0
    const save = () => { frame = 0; patchFeedScroll(cacheKeyRef.current, window.scrollY) }
    const onScroll = () => { if (!frame) frame = window.requestAnimationFrame(save) }
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => {
      window.removeEventListener('scroll', onScroll)
      if (frame) window.cancelAnimationFrame(frame)
    }
  }, [blocked])

  useLayoutEffect(() => {
    if (blocked || loading || !items.length || pendingRestore.current === null) return
    const target = pendingRestore.current
    const frame = window.requestAnimationFrame(() => {
      const origin = restoredSnapshot?.focusId
      if (origin) {
        document.getElementById(origin)?.focus({ preventScroll: true })
        rememberFeedFocus(cacheKey)
      }
      window.scrollTo({ top: target, behavior: 'auto' })
      pendingRestore.current = null
    })
    return () => window.cancelAnimationFrame(frame)
  }, [blocked, loading, items.length, restoredSnapshot, cacheKey])

  useEffect(() => {
    if (!shouldWriteFeedSnapshot({
      resolvedKey: resolvedKey.current,
      cacheKey,
      responseVersion: responseVersion.current,
      writtenVersion: writtenVersion.current,
      blocked,
      loading,
      loadingMore,
      error: error !== null,
    })) return
    writtenVersion.current = responseVersion.current
    // If a background refresh resolves before the rAF scroll restore, retain the
    // intended position rather than briefly caching the detail page's scroll 0.
    writeFeedSnapshot(cacheKey, { items, recommendations, nextCursor, scrollY: pendingRestore.current ?? window.scrollY })
  }, [blocked, cacheKey, error, items, recommendations, loading, loadingMore, nextCursor])

  const loadMore = useCallback(async () => {
    if (!nextCursor || loadingMore || pageRequest.current) return
    const controller = new AbortController()
    pageRequest.current = controller
    // A manual/automatic load supersedes any in-flight background refresh; once
    // newer cards are appended the refresh must not replace them with page one.
    const current = ++generation.current
    setLoadingMore(true)
    setError(null)
    try {
      const page = await api.listWorks({
        q: search.q, kind: search.kind, creation: search.creation, tags: tagLabels, environment: search.env,
        sort: search.sort, view: following ? 'following' : 'public', includeArchived: search.includeArchived,
        cursor: nextCursor, limit: batchSize,
      }, controller.signal)
      if (generation.current !== current) return
      setItems(previous => {
        const seen = new Set(previous.map(item => item.work.id))
        return [...previous, ...discoveryFeedItems(page.items).filter(item => !seen.has(item.work.id))]
      })
      setNextCursor(page.nextCursor)
      responseVersion.current += 1
    } catch (cause) {
      if (!controller.signal.aborted && generation.current === current) setError(toApiError(cause))
    } finally {
      if (pageRequest.current === controller) pageRequest.current = null
      if (generation.current === current) setLoadingMore(false)
    }
  }, [nextCursor, loadingMore, search.q, search.kind, search.creation, tagLabels, search.env, search.sort, search.includeArchived, following])

  const rememberPosition = useCallback((event?: { currentTarget: HTMLElement }) => {
    if (blocked) return
    patchFeedScroll(cacheKeyRef.current, window.scrollY)
    rememberFeedFocus(cacheKeyRef.current, event?.currentTarget.id || undefined)
  }, [blocked])

  const reload = useCallback(() => setTick(value => value + 1), [])
  const resolved = !blocked && resolvedKey.current === cacheKey
  return { cacheKey, items: resolved ? items : [], recommendations: resolved && recommend ? recommendations : [],
    nextCursor: resolved ? nextCursor : null, loading, loadingMore, error, loadMore, reload, rememberPosition }
}

function FollowingRail() {
  const { user } = useAuth()
  const { t } = useI18n()
  const query = useApiQuery(['my-following', user?.id ?? 'guest'], () => api.myFollowing())
  if (query.loading) return <FollowingRailSkeleton />
  if (query.error || !query.data?.items.length) return null
  const people = query.data.items
  return <section aria-labelledby="following-rail-heading" className="min-w-0">
    <div className="mb-2 flex items-baseline justify-between gap-3">
      <h2 id="following-rail-heading" className="text-sm font-medium">{t('following.railTitle')}</h2>
      <span className="text-xs text-muted-foreground tabular-nums">{t('following.railCount', { count: people.length })}</span>
    </div>
    <div className="relative">
      <ul aria-label={t('following.railLabel')} className="flex min-w-0 snap-x snap-mandatory gap-2 overflow-x-auto overscroll-x-contain pb-2 [scrollbar-width:thin]">
        {people.map(person => <li key={person.id} className="shrink-0 snap-start">
          <Link to="/users/$userId" params={{ userId: person.id }} title={`@${person.username}`} className="group flex w-20 flex-col items-center gap-1.5 rounded-lg p-1.5 text-center outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
            <Avatar className="size-11 ring-1 ring-border shadow-sm transition-shadow group-hover:ring-foreground/25">
              <AvatarFallback className="bg-secondary text-sm font-semibold text-secondary-foreground">{person.displayName.slice(0, 1)}</AvatarFallback>
            </Avatar>
            <span className="w-full truncate text-xs text-foreground">{person.displayName}</span>
          </Link>
        </li>)}
      </ul>
      <div aria-hidden="true" className="pointer-events-none absolute inset-y-0 right-0 w-6 bg-gradient-to-l from-background to-transparent" />
    </div>
  </section>
}

function FollowingRailSkeleton() {
  return <div aria-hidden="true" className="grid gap-2">
    <Skeleton className="h-4 w-20" />
    <div className="flex gap-2">{Array.from({ length: 6 }).map((_, index) => <div key={index} className="flex w-20 flex-col items-center gap-1.5 p-1.5"><Skeleton className="size-11 rounded-full" /><Skeleton className="h-3 w-12" /></div>)}</div>
  </div>
}

export function FeedCard({ item, eager, onOpen, fromExhibition, creationView }: { fromExhibition?: boolean; creationView?: BrowseSearch['creation']; item: FeedItem; eager: boolean; onOpen: (event: { currentTarget: HTMLElement }) => void }) {
  const { t } = useI18n()
  const { user } = useAuth()
  const { work, bookmark } = item
  const linkState = useFeedLinkState()
  // showInstallCount=false 时公开面不显示安装量；owner/admin 仍看到真实值（不显示 0）。
  const installsVisible = canViewWorkInstalls(work, user)
  const versionSearch = feedCardVersionSearch(creationView || item.recommendation ? work.defaultVersionId : null)
  const unavailableKey = bookmark && !bookmark.readable ? savedUnavailableMessageKey(bookmark) : null
  const channel = workVersionChannel(work)
  const channelBadge = channel === 'prerelease-only'
    ? { label: t('common.prereleaseOnly'), variant: 'secondary' as const }
    : channel === 'none'
      ? { label: t('common.noAvailableVersion'), variant: 'outline' as const }
      : null
  const statusBadge = work.state === 'taken_down'
    ? { label: t('common.takenDown'), variant: 'destructive' as const }
    : work.state === 'archived'
      ? { label: t('common.archived'), variant: 'outline' as const }
      : bookmark?.readable ? { label: t('browse.saved.workLevel'), variant: 'secondary' as const } : null
  return <article data-feed-card className="art-tile">
    <WorkCover work={work} eager={eager} className="tile-media" />
    <Link id={`feed-work-${work.id}`} to="/works/$workId" params={{ workId: work.id }} search={versionSearch}
      state={fromExhibition ? state => ({...state, yajiExhibition: true}) : linkState} onClick={onOpen}
      aria-label={unavailableKey ? t('browse.viewWorkUnavailable', { title: work.title, reason: t(unavailableKey) }) : t('browse.viewWork', { title: work.title })}
      className="tile-open">
      <div className="tile-badges">
        {statusBadge && <Badge variant={statusBadge.variant}>{statusBadge.label}</Badge>}
        {channelBadge && <Badge variant="secondary">{channelBadge.label}</Badge>}
      </div>
      <h3>{work.title}</h3>
      {unavailableKey && <p className="line-clamp-2 text-xs">{t(unavailableKey)}</p>}
    </Link>
    <div className="tile-meta">
      {work.owner.id && <Link to="/users/$userId" params={{ userId: work.owner.id }} onClick={onOpen} aria-label={t('user.viewProfile', { name: work.owner.displayName })}>{work.owner.displayName}</Link>}
      {work.likes > 0 && <span aria-label={t('browse.likes', { count: work.likes })}><Heart aria-hidden="true" />{work.likes}</span>}
      {work.stats.bookmarks > 0 && <span aria-label={t('browse.bookmarksStat', { count: work.stats.bookmarks })}><Bookmark aria-hidden="true" />{work.stats.bookmarks}</span>}
      {installsVisible && !!work.stats.installs && <span aria-label={t('browse.installsStat', { count: work.stats.installs })}><Download aria-hidden="true" />{work.stats.installs}</span>}
    </div>
  </article>
}

function CreationCaption({ item, mode }: { item: FeedItem; mode: BrowseSearch['creation'] }) {
  const descriptor = creationCaption(item.work, mode)
  return descriptor ? <p title={descriptor} className="mt-2 line-clamp-2 px-0.5 text-xs leading-relaxed wrap-anywhere text-muted-foreground sm:text-sm">{descriptor}</p> : null
}

function Reason({ signal }: { signal: NonNullable<FeedItem['recommendation']> }) {
  const { t } = useI18n()
  const { reason, sourceTitle } = signal
  const [Icon, label] = reason === 'inspired' && sourceTitle ? [GitFork, t('gallery.inspired', { title: sourceTitle })]
    : reason === 'following' ? [UserRoundCheck, t('gallery.following')]
    : reason.startsWith('tag:') ? [Hash, t('gallery.tag', { tag: reason.slice(4) })]
    : [Compass, t('gallery.unexpected')]
  return <p className="shelf-reason" title={label}><Icon aria-hidden="true" /><span>{label}</span></p>
}
