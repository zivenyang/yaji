import { FeedSequence, useFeedLinkState } from './work-sequence'
import { discoverySections, spotlightAlternatives } from '@/lib/discovery'
import { GalleryStrip } from './gallery'
import { Spotlight } from './spotlight'
import { Link } from '@tanstack/react-router'
import { Archive, ArrowUpDown, Bookmark, ChevronLeft, ChevronRight, Compass, Download, GitFork, Hash, Heart, Loader2, LockKeyhole, Play, SlidersHorizontal, UserRoundCheck, X } from 'lucide-react'
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Sheet, SheetClose, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { WorkCover } from '@/components/work-cover'
import { api, toApiError, type ApiError } from '@/lib/api'
import { canViewWorkInstalls, workVersionChannel } from '@/lib/api-mapping'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { Recommendation, WorkEnvironment, WorkKind } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { toggleWorkTag, workEnvironments, workKinds, workTagKey } from '@/lib/domain'
import { feedSnapshotKey, patchFeedScroll, rememberShelf, readFeedSnapshot, shouldWriteFeedSnapshot, writeFeedSnapshot, type FeedSnapshot } from '@/lib/feed-snapshot'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'
import { workEnvironmentLabel, workKindLabel } from '@/lib/labels'
import { discoveryFeedItems, feedCardVersionSearch, filterSavedFeedItems, savedFeedItems, savedUnavailableMessageKey, type FeedItem } from '@/lib/saved-feed'
import { collectWorkTags, usePublicTagOptions } from '@/lib/use-tags'
import { usePreviewDialog } from './preview-provider'

export type BrowseSearch = {
  q?: string
  kind?: WorkKind
  view?: 'saved' | 'following'
  shelf?: 'explore'
  sort?: 'latest' | 'popular' | 'featured'
  env?: WorkEnvironment
  tags?: string[]
  /** false = 「隐藏已归档」；undefined = 默认包含归档作品。 */
  includeArchived?: boolean
}

type FeedSort = NonNullable<BrowseSearch['sort']>

const batchSize = 24
const kinds = Object.keys(workKinds) as WorkKind[]
const environments = Object.keys(workEnvironments) as WorkEnvironment[]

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
  const taxonomy = usePublicTagOptions()
  const taxonomyOptions = useMemo(() => collectWorkTags(taxonomy.data?.items ?? []), [taxonomy.data])
  const tagLabels = useMemo(() => tags?.map(key => taxonomyOptions.find(tag => workTagKey(tag) === key) ?? key), [tags, taxonomyOptions])
  const isHome = !search.view && !search.q && !search.kind && !search.env && !search.sort && !tags?.length && search.includeArchived !== false
  const feed = useWorksFeed(isHome ? { ...search, sort: 'featured' } : search, user?.id ?? null, user !== null, isSaved ? undefined : tagLabels, isHome && !!user)
  // Tag filter options keep coming from the existing public discovery feed; the
  // saved view does not invent a private tag taxonomy endpoint.
  const tagOptions = useMemo(
    () => isSaved ? taxonomyOptions : collectWorkTags([...feed.items.map(item => item.work), ...(taxonomy.data?.items ?? [])]),
    [isSaved, taxonomyOptions, feed.items, taxonomy.data],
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

  const heading = isSaved ? t('browse.heading.saved') : isFollowing ? t('browse.heading.following') : search.q ? t('browse.heading.search') : t('browse.heading.discover')
  const hasFilters = !!search.q || !!search.kind || !!search.env || !!search.sort || !!tags?.length || search.includeArchived === false
  const filterCount = (tags?.length ?? 0) + [search.env, search.kind, search.sort, search.includeArchived === false].filter(Boolean).length
  const personalized = useMemo(() => isHome && feed.recommendations.length ? discoverySections(feed.items, feed.recommendations) : null, [feed.items, feed.recommendations, isHome])
  const canSwitch = !!personalized?.shelf[0]?.recommendation
  const personal = canSwitch && search.shelf !== 'explore'
  const { highlights, shelf, remaining } = useMemo(() => {
    if (personal && personalized) return personalized
    return isHome ? discoverySections(feed.items) : { highlights: [], shelf: [], remaining: feed.items }
  }, [personal, personalized, feed.items, isHome])
  const statusText = feedStatusText(feed, isSaved, isFollowing, user, t)
  const updateSearch = useCallback((next: BrowseSearch) => {
    onSearch(next)
    if (typeof window !== 'undefined') window.scrollTo({ top: 0, behavior: 'auto' })
  }, [onSearch])
  const clearFilters = () => updateSearch(isSaved ? { view: 'saved' } : isFollowing ? { view: 'following' } : {})

  return <FeedSequence sequence={{ key: feed.cacheKey, viewer: user?.id ?? null, home: isHome, personal }}><section aria-labelledby="browse-heading" className="flex min-w-0 flex-col gap-2 sm:gap-3">
    {highlights.length > 0 && <Spotlight works={highlights.map(item => item.work)} alternatives={spotlightAlternatives(shelf, remaining)} onOpen={feed.rememberPosition} />}
    {(shelf.length > 0 || canSwitch) && <WorkShelf cacheKey={feed.cacheKey} items={shelf} switchable={canSwitch} personal={personal} onOpen={feed.rememberPosition} />}
    {isHome && <GalleryStrip />}
    <header className="flex min-w-0 flex-wrap items-center gap-3 py-1">
      <h1 id="browse-heading" className="shelf-title">{isHome && shelf.length ? t('creation.more') : heading}</h1>
      {!isHome && statusText && <span role="status" className="text-xs text-muted-foreground tabular-nums">{statusText}</span>}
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
              {remaining.map((item, index) => <li key={item.work.id}>
                <FeedCard item={item} eager={index < 4} onOpen={feed.rememberPosition} />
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
          : <EmptyResults isSaved={isSaved} isFollowing={isFollowing} hasFilters={hasFilters} onClear={clearFilters} />}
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

function KindFilter({ value, onChange }: { value?: WorkKind; onChange: (kind?: WorkKind) => void }) {
  const { t } = useI18n()
  return <ToggleGroup
    type="single"
    size="sm"
    aria-label={t('browse.kindLabel')}
    value={value ?? 'all'}
    onValueChange={next => { if (next) onChange(next === 'all' ? undefined : next as WorkKind) }}
    className="flex w-full flex-wrap justify-start gap-2"
  >
    <ToggleGroupItem value="all" className="h-8 rounded-md px-2.5 text-sm text-muted-foreground sm:px-3 xl:h-7 data-[state=on]:bg-foreground data-[state=on]:text-background data-[state=on]:shadow-sm">{t('common.all')}</ToggleGroupItem>
    {kinds.map(key => <ToggleGroupItem key={key} value={key} className="h-8 rounded-md px-2.5 text-sm text-muted-foreground sm:px-3 xl:h-7 data-[state=on]:bg-foreground data-[state=on]:text-background data-[state=on]:shadow-sm">{workKindLabel(t, key)}</ToggleGroupItem>)}
  </ToggleGroup>
}

function SortFilter({ value, isSaved, onChange, fullWidth = false }: { value?: FeedSort; isSaved: boolean; onChange: (sort?: FeedSort) => void; fullWidth?: boolean }) {
  const { t } = useI18n()
  return <Select value={value ?? 'default'} onValueChange={next => onChange(next === 'latest' || next === 'popular' || next === 'featured' ? next : undefined)}>
    <SelectTrigger size={fullWidth ? 'default' : 'sm'} aria-label={t('browse.sortLabel')} className={fullWidth ? 'w-full' : undefined}><ArrowUpDown aria-hidden="true" /><SelectValue /></SelectTrigger>
    <SelectContent><SelectGroup>
      <SelectItem value="default">{isSaved ? t('browse.sort.saved') : t('browse.sort.default')}</SelectItem>
      <SelectItem value="latest">{t('browse.sort.latest')}</SelectItem>
      <SelectItem value="popular">{t('browse.sort.popular')}</SelectItem>
      {!isSaved ? <SelectItem value="featured">{t('browse.sort.featured')}</SelectItem> : null}
    </SelectGroup></SelectContent>
  </Select>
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
  const tags = search.tags
  return <Sheet open={open} onOpenChange={onOpenChange}>
    <SheetTrigger asChild>
      <Button type="button" size="default" variant="outline" className="h-8 rounded-full border-0 bg-secondary px-3.5 text-xs" aria-haspopup="dialog" aria-label={count ? t('browse.filterButtonCount', { count }) : t('browse.filterButton')}>
        <SlidersHorizontal data-icon="inline-start" aria-hidden="true" />
        {t('browse.filterButton')}
        {count ? <Badge variant="secondary" className="ml-0.5 h-5 min-w-5 px-1.5 text-[11px] tabular-nums">{count}</Badge> : null}
      </Button>
    </SheetTrigger>
    <SheetContent side="bottom" className="mx-auto max-h-[88dvh] max-w-2xl gap-0 p-0">
      <SheetHeader className="border-b px-4 py-4 text-left">
        <SheetTitle>{t('browse.filtersTitle')}</SheetTitle>
        <SheetDescription className="sr-only">{t('browse.filtersDescription')}</SheetDescription>
      </SheetHeader>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <section className="grid gap-2 px-4 py-4">
          <h3 className="text-sm font-medium">{t('browse.kindLabel')}</h3>
          <KindFilter value={search.kind} onChange={kind => onChange({ ...search, kind })} />
        </section>
        <Separator />
        <section className="grid gap-2 px-4 py-4" aria-labelledby="mobile-tag-filter-heading">
          <h3 id="mobile-tag-filter-heading" className="text-sm font-medium">{t('browse.tagFilter')}</h3>
          {options.length ? <ToggleGroup
            type="multiple"
            variant="outline"
            size="default"
            spacing={2}
            value={tags ?? []}
            onValueChange={next => onChange({ ...search, tags: next.length ? next : undefined })}
            className="flex w-full flex-wrap justify-start"
            aria-label={t('browse.tagFilter')}
          >
            {options.map(label => {
              const key = workTagKey(label)
              return <ToggleGroupItem key={key} value={key} className="max-w-full data-[state=on]:border-foreground/30 data-[state=on]:bg-secondary data-[state=on]:font-medium"><span className="truncate">{label}</span></ToggleGroupItem>
            })}
          </ToggleGroup> : <p className="text-sm text-muted-foreground">{t('browse.noPublicTags')}</p>}
          {tags?.length ? <Button type="button" variant="ghost" size="xs" className="justify-self-start text-muted-foreground" onClick={() => onChange({ ...search, tags: undefined })}>{t('browse.clearTags')}</Button> : null}
        </section>
        <Separator />
        <section className="grid gap-2 px-4 py-4" aria-labelledby="mobile-env-filter-heading">
          <h3 id="mobile-env-filter-heading" className="text-sm font-medium">{t('browse.envLabel')}</h3>
          <ToggleGroup
            type="single"
            variant="outline"
            size="default"
            spacing={2}
            value={search.env ?? 'all'}
            onValueChange={next => { if (!next) return; onChange({ ...search, env: next === 'all' ? undefined : next as WorkEnvironment }) }}
            className="flex w-full flex-wrap justify-start"
            aria-label={t('browse.envLabel')}
          >
            <ToggleGroupItem value="all" className="data-[state=on]:border-foreground/30 data-[state=on]:bg-secondary data-[state=on]:font-medium">{t('common.all')}</ToggleGroupItem>
            {environments.map(key => <ToggleGroupItem key={key} value={key} className="data-[state=on]:border-foreground/30 data-[state=on]:bg-secondary data-[state=on]:font-medium">{workEnvironmentLabel(t, key)}</ToggleGroupItem>)}
          </ToggleGroup>
        </section>
        <Separator />
        <section className="grid gap-2 px-4 py-4" aria-labelledby="mobile-archived-filter-heading">
          <h3 id="mobile-archived-filter-heading" className="text-sm font-medium">{t('browse.archivedBadge')}</h3>
          <Button type="button" variant="outline" size="sm" className="w-full justify-start" aria-pressed={search.includeArchived === false} onClick={() => onChange({ ...search, includeArchived: search.includeArchived === false ? undefined : false })}>
            <Archive data-icon="inline-start" aria-hidden="true" />{t('browse.hideArchived')}
          </Button>
          <p className="text-xs text-muted-foreground">{t('browse.hideArchivedHint')}</p>
        </section>
        <Separator />
        <section className="grid gap-2 px-4 py-4" aria-labelledby="mobile-sort-filter-heading">
          <h3 id="mobile-sort-filter-heading" className="text-sm font-medium">{t('browse.sortLabel')}</h3>
          <SortFilter value={search.sort} isSaved={isSaved} onChange={sort => onChange({ ...search, sort })} fullWidth />
        </section>
      </div>
      <SheetFooter className="flex-row items-center justify-between gap-2 border-t px-4 py-3">
        <Button type="button" variant="ghost" size="sm" onClick={onClear} disabled={!hasFilters}>{t('browse.clearFilters')}</Button>
        <SheetClose asChild><Button type="button" size="sm">{t('browse.viewResults')}</Button></SheetClose>
      </SheetFooter>
    </SheetContent>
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

function EmptyResults({ isSaved, isFollowing, hasFilters, onClear }: { isSaved: boolean; isFollowing: boolean; hasFilters: boolean; onClear: () => void }) {
  const { t } = useI18n()
  const title = isSaved
    ? (hasFilters ? t('browse.empty.savedFiltered') : t('browse.empty.saved'))
    : isFollowing
      ? (hasFilters ? t('browse.empty.followingFiltered') : t('browse.empty.following'))
      : hasFilters ? t('browse.empty.filtered') : t('browse.empty.discover')
  const detail = isSaved
    ? (hasFilters ? t('browse.detail.savedFiltered') : t('browse.detail.saved'))
    : isFollowing
      ? (hasFilters ? t('browse.detail.followingFiltered') : t('browse.detail.following'))
      : hasFilters ? t('browse.detail.filtered') : t('browse.detail.discover')
  return <div className="grid gap-3">
    <NoResults title={title} detail={detail} />
    <div className="flex flex-wrap justify-center gap-2">
      {hasFilters ? <Button type="button" variant="outline" onClick={onClear}>{t('browse.clearFilters')}</Button> : null}
      {(!isSaved || isFollowing) && !hasFilters ? <Button variant="outline" asChild><Link to="/" search={{}}>{t('browse.goDiscover')}</Link></Button> : null}
    </div>
  </div>
}

function FeedSkeleton() {
  return <div>
    <div aria-hidden="true" className="grid grid-cols-1 gap-3 min-[20rem]:grid-cols-2 sm:gap-3.5 lg:gap-4 md:grid-cols-3 min-[80rem]:grid-cols-4 min-[90rem]:grid-cols-5 min-[105rem]:grid-cols-6">
      {Array.from({ length: 10 }).map((_, index) => <div key={index} className="overflow-hidden rounded-xl border bg-card">
        <Skeleton className="aspect-[16/10] w-full rounded-none" />
        <div className="flex flex-col gap-2 p-3">
          <Skeleton className="h-4 w-4/5" />
          <Skeleton className="h-4 w-3/5" />
          <div className="flex gap-1 pt-1"><Skeleton className="h-5 w-12 rounded-full" /><Skeleton className="h-5 w-14 rounded-full" /></div>
          <div className="mt-auto flex items-center justify-between gap-3 pt-1"><Skeleton className="h-3 w-16" /><Skeleton className="h-3 w-8" /></div>
        </div>
      </div>)}
    </div>
  </div>
}

async function fetchDiscoveryFeed(search: BrowseSearch, tagLabels: string[] | undefined, targetCount: number, view: 'public' | 'following' = 'public') {
  const collected: FeedItem[] = []
  const seen = new Set<string>()
  let cursor: string | undefined
  let nextCursor: string | null = null
  while (collected.length < targetCount) {
    const remaining = targetCount - collected.length
    const page = await api.listWorks({
      q: search.q,
      kind: search.kind,
      tags: tagLabels,
      environment: search.env,
      sort: search.sort,
      view,
      includeArchived: search.includeArchived,
      cursor,
      limit: Math.min(50, Math.max(1, remaining)),
    })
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
  const cacheKey = feedSnapshotKey([search.q, search.kind, search.sort, search.env, search.tags, search.view, search.includeArchived, userId, recommend])
  const requestKey = JSON.stringify([search.q, search.kind, search.sort, search.env, search.tags, tagLabels, search.view, search.includeArchived, userId, recommend])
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
    const request = saved
      ? api.meBookmarks().then(page => ({
        items: filterSavedFeedItems(savedFeedItems(page.items), { q: search.q, kind: search.kind, env: search.env, tags: search.tags, sort: search.sort, includeArchived: search.includeArchived }),
        nextCursor: null,
      }))
      : fetchDiscoveryFeed(search, tagLabels, targetCount, following ? 'following' : 'public')
    // Start both requests together. A missing or slow private result must not
    // prevent the public collection from rendering.
    const controller = new AbortController()
    const timeout = recommend ? window.setTimeout(() => controller.abort(), 2500) : undefined
    const picks = recommend ? api.recommendations(controller.signal).catch(() => []) : Promise.resolve([])
    Promise.all([request, picks]).then(([page, ranked]) => {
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
    })
    return () => { active = false; controller.abort(); clearTimeout(timeout) }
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
      window.scrollTo({ top: target, behavior: 'auto' })
      pendingRestore.current = null
    })
    return () => window.cancelAnimationFrame(frame)
  }, [blocked, loading, items.length])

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
    if (!nextCursor || loadingMore) return
    // A manual/automatic load supersedes any in-flight background refresh; once
    // newer cards are appended the refresh must not replace them with page one.
    const current = ++generation.current
    setLoadingMore(true)
    setError(null)
    try {
      const page = await api.listWorks({
        q: search.q, kind: search.kind, tags: tagLabels, environment: search.env,
        sort: search.sort, view: following ? 'following' : 'public', includeArchived: search.includeArchived,
        cursor: nextCursor, limit: batchSize,
      })
      if (generation.current !== current) return
      setItems(previous => {
        const seen = new Set(previous.map(item => item.work.id))
        return [...previous, ...discoveryFeedItems(page.items).filter(item => !seen.has(item.work.id))]
      })
      setNextCursor(page.nextCursor)
      responseVersion.current += 1
    } catch (cause) {
      if (generation.current === current) setError(toApiError(cause))
    } finally {
      if (generation.current === current) setLoadingMore(false)
    }
  }, [nextCursor, loadingMore, search.q, search.kind, tagLabels, search.env, search.sort, search.includeArchived, following])

  const rememberPosition = useCallback(() => {
    if (!blocked) patchFeedScroll(cacheKeyRef.current, window.scrollY)
  }, [blocked])

  const reload = useCallback(() => setTick(value => value + 1), [])
  const ranked = recommend && resolvedKey.current === cacheKey ? recommendations : []
  return { cacheKey, items, recommendations: ranked, nextCursor, loading, loadingMore, error, loadMore, reload, rememberPosition }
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

export function FeedCard({ item, eager, onOpen, fromExhibition }: { fromExhibition?: boolean; item: FeedItem; eager: boolean; onOpen: () => void }) {
  const { t } = useI18n()
  const { user } = useAuth()
  const preview = usePreviewDialog()
  const { work, bookmark } = item
  const linkState = useFeedLinkState()
  const canPreview = !!preview && (work.previewAvailable || !!work.showcase?.examples?.length) && !!work.defaultVersionId && !(bookmark && !bookmark.readable)
  // showInstallCount=false 时公开面不显示安装量；owner/admin 仍看到真实值（不显示 0）。
  const installsVisible = canViewWorkInstalls(work, user)
  const versionSearch = item.recommendation ? { version: work.defaultVersionId ?? undefined } : feedCardVersionSearch()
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
    {canPreview && <button type="button" className="quick-view" aria-label={t('browse.previewWork', { title: work.title })} onClick={() => preview.openPreview(work.id, work.defaultVersionId ?? undefined)}><Play aria-hidden="true" className="size-3.5 fill-current" /></button>}
  </article>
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

function WorkShelf({ cacheKey, items, personal, switchable, onOpen }: { cacheKey: string; items: FeedItem[]; personal: boolean; switchable: boolean; onOpen: () => void }) {
  const { t } = useI18n()
  const rail = useRef<HTMLUListElement>(null)
  useLayoutEffect(() => {
    if (!rail.current) return
    const position = readFeedSnapshot(cacheKey)?.shelf
    rail.current.scrollLeft = position?.personal === personal ? position.left : 0
  }, [cacheKey, personal])
  function openItem() {
    rememberShelf(cacheKey, personal, rail.current?.scrollLeft ?? 0)
    onOpen()
  }
  const [edges, setEdges] = useState({ first: true, last: true })
  useEffect(() => {
    const node = rail.current
    if (!node) return
    const update = () => setEdges({ first: node.scrollLeft < 2, last: node.scrollWidth - node.scrollLeft - node.clientWidth < 2 })
    const watch = new ResizeObserver(update)
    watch.observe(node)
    node.addEventListener('scroll', update, { passive: true })
    update()
    return () => { watch.disconnect(); node.removeEventListener('scroll', update) }
  }, [items.length, personal])
  function slide(direction: number) {
    const node = rail.current
    if (node) node.scrollBy({ left: direction * node.clientWidth * .8, behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth' })
  }
  return <section className="shelf" data-switchable={switchable} aria-label={t(personal ? 'gallery.forYou' : 'exhibit.explore')}>
    <div className="mb-4 flex items-center gap-2">
      {switchable ? <nav className="shelf-tabs mr-auto" aria-label={t('nav.discover')}>
        <Link to="/" search={{}} resetScroll={false} replace title={t('gallery.signals')} className={personal ? 'selected' : ''} activeOptions={{ exact: true, includeSearch: true }}>{t('gallery.forYou')}</Link>
        <Link to="/" search={{ shelf: 'explore' }} resetScroll={false} replace className={!personal ? 'selected' : ''} activeOptions={{ exact: true, includeSearch: true }}>{t('exhibit.explore')}</Link>
      </nav> : <h2 className="shelf-title mr-auto">{t('exhibit.explore')}</h2>}
      {!(edges.first && edges.last) && <>
        <Button variant="secondary" className="rounded-full" size="icon-sm" aria-label={t('exhibit.previous')} disabled={edges.first} onClick={() => slide(-1)}><ChevronLeft /></Button>
        <Button variant="secondary" className="rounded-full" size="icon-sm" aria-label={t('exhibit.next')} disabled={edges.last} onClick={() => slide(1)}><ChevronRight /></Button>
      </>}
    </div>
    {items.length > 0 && <ul ref={rail} className="art-shelf">
      {items.map((item, index) => <li key={item.work.id}>
        <FeedCard item={item} eager={index < 5} onOpen={openItem} />
        {item.recommendation?.reason === 'creator'
          ? <Link className="shelf-reason hover:underline" to="/users/$userId" params={{userId:item.work.owner.id}} onClick={openItem}><UserRoundCheck aria-hidden="true" /><span>{t('exhibit.moreBy',{name:item.work.owner.displayName})}</span></Link>
          : item.recommendation && <Reason signal={item.recommendation} />}
      </li>)}
    </ul>}
  </section>
}
