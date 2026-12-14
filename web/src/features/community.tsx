import { GalleryStrip } from './gallery'
import { Spotlight } from './spotlight'
import { Link } from '@tanstack/react-router'
import { Archive, ArrowUpDown, Bookmark, ChevronDown, Download, Heart, Loader2, LockKeyhole, Play, SlidersHorizontal, Tags, X } from 'lucide-react'
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Sheet, SheetClose, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { WorkCover } from '@/components/work-cover'
import { WorkTagBadges } from '@/components/work-tags'
import { api, toApiError, type ApiError } from '@/lib/api'
import { canViewWorkInstalls, hasPrereleaseAhead, workVersionChannel } from '@/lib/api-mapping'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { WorkEnvironment, WorkKind } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { toggleWorkTag, workEnvironments, workKinds, workTagKey } from '@/lib/domain'
import { feedSnapshotKey, patchFeedScroll, readFeedSnapshot, shouldWriteFeedSnapshot, writeFeedSnapshot, type FeedSnapshot } from '@/lib/feed-snapshot'
import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'
import { useApiQuery } from '@/lib/use-api'
import { workEnvironmentLabel, workKindLabel } from '@/lib/labels'
import { discoveryFeedItems, feedCardVersionSearch, filterSavedFeedItems, savedFeedItems, savedUnavailableMessageKey, type FeedItem } from '@/lib/saved-feed'
import { collectWorkTags, usePublicTagOptions } from '@/lib/use-tags'
import { usePreviewDialog } from './preview-provider'

export type BrowseSearch = {
  q?: string
  kind?: WorkKind
  view?: 'saved' | 'following'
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
  const kindScrollRef = useRef<HTMLDivElement>(null)
  const [filtersOpen, setFiltersOpen] = useState(false)
  const taxonomy = usePublicTagOptions()
  const taxonomyOptions = useMemo(() => collectWorkTags(taxonomy.data?.items ?? []), [taxonomy.data])
  const tagLabels = useMemo(() => tags?.map(key => taxonomyOptions.find(tag => workTagKey(tag) === key) ?? key), [tags, taxonomyOptions])
  const isHome = !search.view && !search.q && !search.kind && !search.env && !search.sort && !tags?.length && search.includeArchived !== false
  const feed = useWorksFeed(isHome ? { ...search, sort: 'featured' } : search, user?.id ?? null, user !== null, isSaved ? undefined : tagLabels)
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

  useEffect(() => {
    const container = kindScrollRef.current
    if (!container) return
    // Direct links and back navigation can put the selected kind outside the
    // horizontal viewport on narrow screens. Scroll only this strip, never the
    // page, so the active category is always visible.
    const frame = window.requestAnimationFrame(() => {
      const active = container.querySelector<HTMLElement>('[data-state="on"]')
      if (!active) return
      const viewport = container.getBoundingClientRect()
      const selected = active.getBoundingClientRect()
      if (selected.left < viewport.left) container.scrollLeft += selected.left - viewport.left - 8
      else if (selected.right > viewport.right) container.scrollLeft += selected.right - viewport.right + 24
    })
    return () => window.cancelAnimationFrame(frame)
  }, [search.kind, language])

  const heading = isSaved ? t('browse.heading.saved') : isFollowing ? t('browse.heading.following') : search.q ? t('browse.heading.search') : t('browse.heading.discover')
  const hasFilters = !!search.q || !!search.kind || !!search.env || !!search.sort || !!tags?.length || search.includeArchived === false
  const hideArchived = search.includeArchived === false
  const narrowFilterCount = (tags?.length ?? 0) + (search.env ? 1 : 0)
  const highlights = isHome ? feed.items.filter(({ work }) => work.featured && work.showcase && work.defaultVersionId && work.state === 'active').slice(0, 2) : []
  const remaining = highlights.length ? feed.items.filter(item => !highlights.includes(item)) : feed.items
  const statusText = feedStatusText(feed, isSaved, isFollowing, user, t)
  const updateSearch = useCallback((next: BrowseSearch) => {
    onSearch(next)
    if (typeof window !== 'undefined') window.scrollTo({ top: 0, behavior: 'auto' })
  }, [onSearch])
  const clearFilters = () => updateSearch(isSaved ? { view: 'saved' } : isFollowing ? { view: 'following' } : {})

  return <section aria-labelledby="browse-heading" className="flex min-w-0 flex-col gap-2 sm:gap-3">
    {highlights.length > 0 && <div aria-label={t('creation.spotlight')} className={cn('mb-3 grid min-w-0 gap-6 border-b pb-6 md:mb-5', highlights.length === 2 && 'md:grid-cols-[1.3fr_1fr]')}>
      {highlights.map(({work}) => <Spotlight key={`${work.defaultVersionId}:${work.bookmarked}`} work={work} onOpen={feed.rememberPosition} />)}
    </div>}
    {isHome && <GalleryStrip key={user?.id ?? 'guest'} />}
    <header className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
      <h1 id="browse-heading" className="text-2xl font-semibold tracking-tight">{highlights.length && remaining.length ? t('creation.more') : heading}</h1>
      {statusText ? <p role="status" className="text-xs text-muted-foreground tabular-nums">{statusText}</p> : null}
    </header>

    {isFollowing && user ? <FollowingRail /> : null}

    {(isSaved || isFollowing) && authStatus === 'loading'
      ? <LoadingBlock label={t('common.loadingSession')} />
      : (isSaved || isFollowing) && !user
      ? <FeedLoginGate title={isSaved ? t('browse.savedLoginTitle') : t('browse.followingLoginTitle')} detail={isSaved ? t('browse.savedLoginDetail') : t('browse.followingLoginDetail')} onLogin={openLogin} goDiscover={<Button variant="outline" asChild><Link to="/" search={{}}>{t('browse.goDiscover')}</Link></Button>} />
      : <>
        <div role="group" aria-label={t('browse.filterLabel')} className="flex min-w-0 flex-col gap-2 border-b py-1.5">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <div className="relative min-w-0 flex-1 xl:flex-none">
              <div ref={kindScrollRef} className="overflow-x-auto overscroll-x-contain px-0.5 py-0.5 pr-6 [-ms-overflow-style:none] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
                <KindFilter value={search.kind} onChange={kind => updateSearch({ ...search, kind })} />
              </div>
              <div aria-hidden="true" className="pointer-events-none absolute inset-y-0 right-0 w-5 bg-gradient-to-l from-background to-transparent xl:hidden" />
            </div>
            <div className="ml-auto flex shrink-0 flex-wrap items-center justify-end gap-2">
              <div className="hidden items-center gap-2 xl:flex">
                <TagFilterMenu options={tagOptions} selected={tags} onChange={value => updateSearch({ ...search, tags: value })} />
                <EnvironmentFilter value={search.env} onChange={env => updateSearch({ ...search, env })} />
                <HideArchivedToggle hide={hideArchived} onChange={hide => updateSearch({ ...search, includeArchived: hide ? false : undefined })} />
                <SortFilter value={search.sort} isSaved={isSaved} onChange={sort => updateSearch({ ...search, sort })} />
              </div>
              <MobileFilters
                open={filtersOpen}
                onOpenChange={setFiltersOpen}
                search={search}
                isSaved={isSaved}
                options={tagOptions}
                count={narrowFilterCount}
                hasFilters={hasFilters}
                onChange={updateSearch}
                onClear={clearFilters}
              />
            </div>
          </div>
          <ActiveFilters
            search={search}
            tagOptions={tagOptions}
            isSaved={isSaved}
            onChange={updateSearch}
            onClear={clearFilters}
          />
        </div>

        {feed.loading && !feed.items.length
          ? <FeedSkeleton />
          : feed.error && !feed.items.length
          ? <ErrorBlock error={feed.error} title={t('browse.loadFailed')} onRetry={feed.reload} />
          : feed.items.length
          ? <>
            <ul className={cn("grid grid-cols-1 items-stretch gap-3 [&>li]:min-w-0 sm:gap-3.5 lg:gap-4 md:grid-cols-3 min-[80rem]:grid-cols-4 min-[90rem]:grid-cols-5 min-[105rem]:grid-cols-6", isSaved ? "min-[24rem]:grid-cols-2" : "min-[20rem]:grid-cols-2")}>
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
  </section>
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
    className="h-10 w-max gap-0 rounded-lg bg-muted p-1 xl:h-9"
  >
    <ToggleGroupItem value="all" className="h-8 rounded-md px-2.5 text-sm text-muted-foreground sm:px-3 xl:h-7 data-[state=on]:bg-background data-[state=on]:text-foreground data-[state=on]:shadow-sm">{t('common.all')}</ToggleGroupItem>
    {kinds.map(key => <ToggleGroupItem key={key} value={key} className="h-8 rounded-md px-2.5 text-sm text-muted-foreground sm:px-3 xl:h-7 data-[state=on]:bg-background data-[state=on]:text-foreground data-[state=on]:shadow-sm">{workKindLabel(t, key)}</ToggleGroupItem>)}
  </ToggleGroup>
}

function TagFilterMenu({ options, selected, onChange }: { options: string[]; selected?: string[]; onChange: (tags?: string[]) => void }) {
  const { t } = useI18n()
  const count = selected?.length ?? 0
  return <DropdownMenu>
    <DropdownMenuTrigger asChild>
      <Button type="button" size="sm" variant="outline" aria-label={count ? t('browse.tagFilterCount', { count }) : t('browse.tagFilter')}>
        <Tags data-icon="inline-start" aria-hidden="true" />{t('browse.tagFilter')}
        {count ? <Badge variant="secondary" className="ml-0.5 h-5 min-w-5 px-1.5 text-[11px] tabular-nums">{count}</Badge> : null}
        <ChevronDown data-icon="inline-end" aria-hidden="true" />
      </Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="start" className="max-h-80 w-64 max-w-[calc(100vw-2rem)] overflow-y-auto">
      <DropdownMenuGroup>
        {options.length ? options.map(label => {
          const key = workTagKey(label)
          return <DropdownMenuCheckboxItem key={key} checked={selected?.includes(key) ?? false} onSelect={event => event.preventDefault()} onCheckedChange={() => onChange(toggleWorkTag(selected, key))}><span className="wrap-anywhere">{label}</span></DropdownMenuCheckboxItem>
        }) : <DropdownMenuItem disabled>{t('browse.noPublicTags')}</DropdownMenuItem>}
      </DropdownMenuGroup>
      {selected?.length ? <><DropdownMenuSeparator /><DropdownMenuGroup><DropdownMenuItem onSelect={() => onChange(undefined)}>{t('browse.clearTags')}</DropdownMenuItem></DropdownMenuGroup></> : null}
    </DropdownMenuContent>
  </DropdownMenu>
}

function EnvironmentFilter({ value, onChange }: { value?: WorkEnvironment; onChange: (env?: WorkEnvironment) => void }) {
  const { t } = useI18n()
  return <Select value={value ?? 'all'} onValueChange={next => onChange(next === 'all' ? undefined : next as WorkEnvironment)}>
    <SelectTrigger size="sm" aria-label={t('browse.envLabel')}><SlidersHorizontal aria-hidden="true" /><SelectValue /></SelectTrigger>
    <SelectContent><SelectGroup>
      <SelectItem value="all">{t('browse.envLabel')}</SelectItem>
      {environments.map(key => <SelectItem key={key} value={key}>{workEnvironmentLabel(t, key)}</SelectItem>)}
    </SelectGroup></SelectContent>
  </Select>
}

function HideArchivedToggle({ hide, onChange }: { hide: boolean; onChange: (hide: boolean) => void }) {
  const { t } = useI18n()
  return <Button type="button" size="sm" variant={hide ? 'secondary' : 'outline'} aria-pressed={hide} title={t('browse.hideArchivedHint')} onClick={() => onChange(!hide)}>
    <Archive data-icon="inline-start" aria-hidden="true" />{t('browse.hideArchived')}
  </Button>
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

function MobileFilters({ open, onOpenChange, search, isSaved, options, count, hasFilters, onChange, onClear }: {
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
      <Button type="button" size="default" variant="outline" className="xl:hidden" aria-haspopup="dialog" aria-label={count ? t('browse.filterButtonCount', { count }) : t('browse.filterButton')}>
        <SlidersHorizontal data-icon="inline-start" aria-hidden="true" />
        {t('browse.filterButton')}
        {count ? <Badge variant="secondary" className="ml-0.5 h-5 min-w-5 px-1.5 text-[11px] tabular-nums">{count}</Badge> : null}
      </Button>
    </SheetTrigger>
    <SheetContent side="bottom" className="max-h-[88dvh] gap-0 p-0">
      <SheetHeader className="border-b px-4 py-4 text-left">
        <SheetTitle>{t('browse.filtersTitle')}</SheetTitle>
        <SheetDescription className="sr-only">{t('browse.filtersDescription')}</SheetDescription>
      </SheetHeader>
      <div className="min-h-0 flex-1 overflow-y-auto">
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

function useWorksFeed(search: BrowseSearch, userId: string | null, signedIn: boolean, tagLabels: string[] | undefined) {
  const saved = search.view === 'saved'
  const following = search.view === 'following'
  const blocked = (saved || following) && !signedIn
  const cacheKey = feedSnapshotKey([search.q, search.kind, search.sort, search.env, search.tags, search.view, search.includeArchived, userId])
  const requestKey = JSON.stringify([search.q, search.kind, search.sort, search.env, search.tags, tagLabels, search.view, search.includeArchived, userId])
  const initialRef = useRef<{ key: string; snapshot: FeedSnapshot | null } | null>(null)
  if (initialRef.current === null) {
    initialRef.current = { key: cacheKey, snapshot: blocked ? null : readFeedSnapshot(cacheKey) }
  }
  const restoredSnapshot = initialRef.current.key === cacheKey ? initialRef.current.snapshot : null
  const [items, setItems] = useState<FeedItem[]>(restoredSnapshot?.items ?? [])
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
    request.then(page => {
      if (!active || generation.current !== current) return
      setItems(page.items)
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
    return () => { active = false }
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
    writeFeedSnapshot(cacheKey, { items, nextCursor, scrollY: pendingRestore.current ?? window.scrollY })
  }, [blocked, cacheKey, error, items, loading, loadingMore, nextCursor])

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
  return { items, nextCursor, loading, loadingMore, error, loadMore, reload, rememberPosition }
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

export function FeedCard({ item, eager, onOpen }: { item: FeedItem; eager: boolean; onOpen: () => void }) {
  const { t } = useI18n()
  const { user } = useAuth()
  const preview = usePreviewDialog()
  const { work, bookmark } = item
  const canPreview = !!preview && (work.previewAvailable || !!work.showcase?.after) && !!work.defaultVersionId && !(bookmark && !bookmark.readable)
  function openCard(event: MouseEvent<HTMLAnchorElement>) {
    onOpen()
    if (!canPreview || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return
    event.preventDefault()
    preview?.openPreview(work.id, work.defaultVersionId ?? undefined)
  }
  // showInstallCount=false 时公开面不显示安装量；owner/admin 仍看到真实值（不显示 0）。
  const installsVisible = canViewWorkInstalls(work, user)
  const versionSearch = feedCardVersionSearch()
  const unavailableKey = bookmark && !bookmark.readable ? savedUnavailableMessageKey(bookmark) : null
  const channel = workVersionChannel(work)
  const channelBadge = channel === 'prerelease-only'
    ? { label: t('common.prereleaseOnly'), variant: 'secondary' as const }
    : channel === 'none'
      ? { label: t('common.noAvailableVersion'), variant: 'outline' as const }
      : hasPrereleaseAhead(work) ? { label: t('common.hasPrerelease'), variant: 'outline' as const } : null
  const statusBadge = work.state === 'taken_down'
    ? { label: t('common.takenDown'), variant: 'destructive' as const }
    : work.state === 'archived'
      ? { label: t('common.archived'), variant: 'outline' as const }
      : bookmark?.readable ? { label: t('browse.saved.workLevel'), variant: 'secondary' as const } : null
  const authorContent = <>
    <Avatar className="hidden size-4 shrink-0 min-[22.5rem]:inline-flex"><AvatarFallback className="text-[9px]">{work.owner.displayName.slice(0, 1)}</AvatarFallback></Avatar>
    <span className="truncate" title={work.owner.displayName}>{work.owner.displayName}</span>
  </>
  return <Card data-feed-card className="group relative h-full min-w-0 gap-0 overflow-hidden rounded-xl p-0 shadow-none transition-colors hover:border-foreground/25 focus-within:ring-2 focus-within:ring-ring focus-within:ring-offset-2 focus-within:ring-offset-background">
    <Link
      id={`feed-work-${work.id}`}
      to="/works/$workId"
      params={{ workId: work.id }}
      search={versionSearch}
      state={state => ({ ...state, yajiFromFeed: true })}
      onClick={openCard}
      aria-label={bookmark && !bookmark.readable
        ? t('browse.viewWorkUnavailable', { title: work.title, reason: t(unavailableKey ?? 'browse.saved.unavailable.generic') })
        : bookmark
          ? t('browse.saved.viewWork', { title: work.title })
          : canPreview ? t('browse.previewWork', { title: work.title }) : t('browse.viewWork', { title: work.title })}
      className="absolute inset-0 z-0 rounded-[inherit] outline-none"
    />
    <div className="pointer-events-none relative z-0 flex h-full min-w-0 flex-col">
      <div className="relative">
        <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} sampleText={work.kind === 'prompt' ? work.summary : undefined} eager={eager} />
        {canPreview ? <span aria-hidden="true" className="pointer-events-none absolute right-2 bottom-2 z-10 inline-grid size-7 place-items-center rounded-full bg-foreground/70 text-background opacity-0 shadow-sm transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 max-sm:opacity-100"><Play className="size-3 fill-current" /></span> : null}
        {statusBadge || channelBadge ? <div className="pointer-events-none absolute inset-x-2 top-2 z-10 flex flex-wrap items-start justify-between gap-1">
          {statusBadge ? <Badge variant={statusBadge.variant} className="max-w-full truncate shadow-sm" aria-hidden="true">{statusBadge.label}</Badge> : null}
          {channelBadge ? <Badge variant={channelBadge.variant} className="max-w-full truncate bg-background/90 shadow-sm" aria-hidden="true">{channelBadge.label}</Badge> : null}
        </div> : null}
      </div>
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 p-2 sm:gap-2 sm:p-3">
        <h2 title={work.title} className="line-clamp-2 text-[15px] leading-5 font-semibold tracking-tight wrap-break-word">{work.showcase?.headline ?? work.title}</h2>
        {work.tags.length ? <WorkTagBadges tags={work.tags} limit={2} variant="secondary" compact /> : null}
        {bookmark && !bookmark.readable ? <p className="line-clamp-3 text-xs leading-4 text-destructive wrap-break-word">{t(unavailableKey ?? 'browse.saved.unavailable.generic')}</p> : null}
        <div className="mt-auto flex min-w-0 items-center justify-between gap-2 text-xs text-muted-foreground">
          <span className="flex min-w-0 items-center gap-1">
            <span className="shrink-0 font-medium text-foreground/80">{workKindLabel(t, work.kind)}</span>
            <span aria-hidden="true" className="text-muted-foreground/60">·</span>
            {work.owner.id
              ? <Link to="/users/$userId" params={{ userId: work.owner.id }} aria-label={t('user.viewProfile', { name: work.owner.displayName })} className="pointer-events-auto relative z-10 inline-flex min-w-0 items-center gap-1 rounded-sm focus-visible:outline-2 focus-visible:outline-ring">{authorContent}</Link>
              : <span className="inline-flex min-w-0 items-center gap-1">{authorContent}</span>}
          </span>
          <span className="inline-flex shrink-0 items-center gap-2 tabular-nums">
            {work.likes > 0 && <span className="inline-flex items-center gap-1" aria-label={t('browse.likes', { count: work.likes })}><Heart className="size-3.5" aria-hidden="true" />{work.likes}</span>}
            {work.stats.bookmarks > 0 && <span className="inline-flex items-center gap-1" aria-label={t('browse.bookmarksStat', { count: work.stats.bookmarks })}><Bookmark className="size-3.5" aria-hidden="true" />{work.stats.bookmarks}</span>}
            {installsVisible && !!work.stats.installs ? <span className="inline-flex items-center gap-1" title={`${t('analytics.installsDownloaded')} · ${t('analytics.installsDownloadedHint')}`} aria-label={t('browse.installsStat', { count: work.stats.installs })}><Download className="size-3.5" aria-hidden="true" />{work.stats.installs}</span> : null}
          </span>
        </div>
      </div>
    </div>
  </Card>
}
