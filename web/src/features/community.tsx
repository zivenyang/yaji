import { Link } from '@tanstack/react-router'
import { ChevronDown, Heart, SlidersHorizontal, Tags, X } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { WorkCover } from '@/components/work-cover'
import { WorkTagBadges } from '@/components/work-tags'
import { api, toApiError, type ApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { WorkEnvironment, WorkKind } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { toggleWorkTag, workEnvironments, workKinds, workTagKey } from '@/lib/domain'
import { useI18n } from '@/lib/i18n-context'
import { workEnvironmentLabel, workKindLabel } from '@/lib/labels'
import { discoveryFeedItems, feedCardVersionSearch, filterSavedFeedItems, savedFeedItems, savedUnavailableMessageKey, type FeedItem } from '@/lib/saved-feed'
import { collectWorkTags, usePublicTagOptions } from '@/lib/use-tags'

export type BrowseSearch = {
  q?: string
  kind?: WorkKind
  view?: 'saved'
  sort?: 'latest' | 'popular' | 'featured'
  env?: WorkEnvironment
  tags?: string[]
}

const batchSize = 24
const kinds = Object.keys(workKinds) as WorkKind[]
const environments = Object.keys(workEnvironments) as WorkEnvironment[]

export function BrowsePage({ search, onSearch }: { search: BrowseSearch; onSearch: (search: BrowseSearch) => void }) {
  const { user, openLogin, status: authStatus } = useAuth()
  const { t, language } = useI18n()
  const isSaved = search.view === 'saved'
  const tags = search.tags
  const sentinel = useRef<HTMLDivElement>(null)
  const moreButton = useRef<HTMLButtonElement>(null)
  const focusAfterLoad = useRef<number | null>(null)
  const taxonomy = usePublicTagOptions()
  const taxonomyOptions = useMemo(() => collectWorkTags(taxonomy.data?.items ?? []), [taxonomy.data])
  const tagLabels = useMemo(() => tags?.map(key => taxonomyOptions.find(tag => workTagKey(tag) === key) ?? key), [tags, taxonomyOptions])
  const feed = useWorksFeed(search, user?.id ?? null, user !== null, isSaved ? undefined : tagLabels)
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
    }, { rootMargin: '0px 0px 100px 0px' })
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

  const heading = isSaved ? t('browse.heading.saved') : search.q ? t('browse.heading.search') : t('browse.heading.discover')
  const hasFilters = !!search.q || !!search.kind || !!search.env || !!search.sort || !!tags?.length
  const clearFilters = () => onSearch(isSaved ? { view: 'saved' } : {})

  return <section aria-labelledby="browse-heading" className="grid min-w-0 gap-4">
    <div className="flex flex-wrap items-baseline justify-between gap-2">
      <div className="min-w-0">
        <h1 id="browse-heading" className="text-2xl font-semibold tracking-tight">{heading}</h1>
        {search.q ? <p className="mt-1 wrap-break-word text-sm text-muted-foreground">{t('browse.keyword', { q: search.q })}</p> : null}
      </div>
      {!isSaved || user ? <p role="status" className="text-xs text-muted-foreground">{t(feed.nextCursor ? 'browse.loadedMore' : 'browse.loaded', { count: feed.items.length })}</p> : null}
    </div>

    {isSaved && authStatus === 'loading'
      ? <LoadingBlock label={t('common.loadingSession')} />
      : isSaved && !user
      ? <Card>
        <CardHeader><CardTitle>{t('browse.savedLoginTitle')}</CardTitle><CardDescription>{t('browse.savedLoginDetail')}</CardDescription></CardHeader>
        <CardContent><Button type="button" onClick={openLogin}>{t('common.login')}</Button></CardContent>
      </Card>
      : <>
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-3" aria-label={t('browse.filterLabel')}>
          <div className="w-full min-w-0 overflow-x-auto p-1 -m-1 xl:w-auto">
            <ToggleGroup type="single" size="sm" variant="outline" spacing={1.5} aria-label={t('browse.kindLabel')} value={search.kind ?? 'all'} onValueChange={value => { if (value) onSearch({ ...search, kind: value === 'all' ? undefined : value as WorkKind }) }}>
              <ToggleGroupItem value="all">{t('common.all')}</ToggleGroupItem>
              {kinds.map(key => <ToggleGroupItem key={key} value={key}>{workKindLabel(t, key)}</ToggleGroupItem>)}
            </ToggleGroup>
          </div>
          <div className="flex flex-wrap items-center justify-start gap-2">
            <TagFilters options={tagOptions} selected={tags} onChange={value => onSearch({ ...search, tags: value })} />
            <Select value={search.env ?? 'all'} onValueChange={value => onSearch({ ...search, env: value === 'all' ? undefined : value as WorkEnvironment })}>
              <SelectTrigger size="sm" aria-label={t('browse.envLabel')}><SlidersHorizontal aria-hidden="true" /><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup><SelectItem value="all">{t('browse.envLabel')}</SelectItem>{environments.map(key => <SelectItem key={key} value={key}>{workEnvironmentLabel(t, key)}</SelectItem>)}</SelectGroup></SelectContent>
            </Select>
            <Select value={search.sort ?? 'default'} onValueChange={value => onSearch({ ...search, sort: value === 'latest' || value === 'popular' || value === 'featured' ? value : undefined })}>
              <SelectTrigger size="sm" aria-label={t('browse.sortLabel')}><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup><SelectItem value="default">{isSaved ? t('browse.sort.saved') : t('browse.sort.default')}</SelectItem><SelectItem value="latest">{t('browse.sort.latest')}</SelectItem><SelectItem value="popular">{t('browse.sort.popular')}</SelectItem>{!isSaved ? <SelectItem value="featured">{t('browse.sort.featured')}</SelectItem> : null}</SelectGroup></SelectContent>
            </Select>
          </div>
        </div>
        {tags?.length ? <ul aria-label={t('browse.selectedTags')} className="flex min-w-0 flex-wrap gap-1.5">
          {tags.map(key => {
            const label = tagOptions.find(tag => workTagKey(tag) === key) ?? key
            return <li key={key} className="min-w-0 max-w-full"><Button type="button" variant="secondary" size="xs" className="max-w-full" aria-label={t('browse.removeTag', { tag: label })} onClick={() => onSearch({ ...search, tags: toggleWorkTag(tags, key) })}><span className="truncate">{label}</span><X data-icon="inline-end" aria-hidden="true" /></Button></li>
          })}
        </ul> : null}

        {feed.loading && !feed.items.length ? <LoadingBlock label={t('browse.loading')} />
          : feed.error && !feed.items.length ? <ErrorBlock error={feed.error} title={t('browse.loadFailed')} onRetry={feed.reload} />
            : feed.items.length ? <>
              <div className="grid auto-rows-min grid-cols-1 items-start gap-4 min-[22.5rem]:grid-cols-2 sm:gap-5 md:grid-cols-3 min-[90rem]:grid-cols-4 min-[105rem]:grid-cols-5">
                {feed.items.map((item, index) => <FeedCard key={item.work.id} item={item} eager={index < 4} />)}
              </div>
              {feed.error ? <p role="alert" className="flex flex-wrap items-center justify-center gap-2 py-2 text-sm text-destructive">{t('browse.loadMoreFailed', { message: localizeApiErrorMessage(feed.error, language) })}<Button type="button" size="xs" variant="outline" onClick={() => void feed.loadMore()}>{t('common.retry')}</Button></p>
                : feed.nextCursor ? <div ref={sentinel} className="flex justify-center py-3">
                  <Button ref={moreButton} type="button" variant="outline" disabled={feed.loadingMore} onClick={event => { if (event.detail === 0) focusAfterLoad.current = feed.items.length; void feed.loadMore() }}>{feed.loadingMore ? t('browse.loadingMore') : t('browse.loadMore')}</Button>
                </div> : <p className="py-2 text-center text-xs text-muted-foreground">{isSaved ? t('browse.saved.allLoaded') : t('browse.allLoaded')}</p>}
            </> : <div className="grid gap-2">
              <NoResults title={isSaved ? (hasFilters ? t('browse.empty.savedFiltered') : t('browse.empty.saved')) : hasFilters ? t('browse.empty.filtered') : t('browse.empty.discover')}
                detail={isSaved ? (hasFilters ? t('browse.detail.savedFiltered') : t('browse.detail.saved')) : hasFilters ? t('browse.detail.filtered') : t('browse.detail.discover')} />
              {hasFilters ? <Button variant="outline" className="justify-self-start" onClick={clearFilters}>{t('browse.clearFilters')}</Button> : isSaved ? <Button variant="outline" asChild className="justify-self-start"><Link to="/" search={{}}>{t('browse.goDiscover')}</Link></Button> : null}
            </div>}
      </>}
  </section>
}

function useWorksFeed(search: BrowseSearch, userId: string | null, signedIn: boolean, tagLabels: string[] | undefined) {
  const [items, setItems] = useState<FeedItem[]>([])
  const [nextCursor, setNextCursor] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const [tick, setTick] = useState(0)
  const generation = useRef(0)
  const saved = search.view === 'saved'
  const blocked = saved && !signedIn
  const key = JSON.stringify([search.q, search.kind, search.sort, search.env, search.tags, tagLabels, search.view, userId, tick])

  useEffect(() => {
    const current = ++generation.current
    if (blocked) {
      setItems([])
      setNextCursor(null)
      setError(null)
      setLoading(false)
      return
    }
    const controller = new AbortController()
    let active = true
    setItems([])
    setNextCursor(null)
    setLoading(true)
    setError(null)
    // The saved feed is not the discovery endpoint with a flag: it reads the
    // saved fixed version and the server's readability verdict from
    // /api/me/bookmarks, then applies the browse filters on the client.
    const request = saved
      ? api.meBookmarks().then(page => ({
        items: filterSavedFeedItems(savedFeedItems(page.items), { q: search.q, kind: search.kind, env: search.env, tags: search.tags, sort: search.sort }),
        nextCursor: null,
      }))
      : api.listWorks({
        q: search.q,
        kind: search.kind,
        tags: tagLabels,
        environment: search.env,
        sort: search.sort,
        view: 'public',
        limit: batchSize,
      }).then(page => ({ items: discoveryFeedItems(page.items), nextCursor: page.nextCursor }))
    request.then(page => {
      if (!active || generation.current !== current) return
      setItems(page.items)
      setNextCursor(page.nextCursor)
      setLoading(false)
    }).catch((cause: unknown) => {
      if (!active || generation.current !== current) return
      setError(toApiError(cause))
      setLoading(false)
    })
    return () => { active = false; controller.abort() }
  }, [key]) // eslint-disable-line react-hooks/exhaustive-deps

  const loadMore = useCallback(async () => {
    if (!nextCursor || loadingMore) return
    const current = generation.current
    setLoadingMore(true)
    setError(null)
    try {
      const page = await api.listWorks({
        q: search.q, kind: search.kind, tags: tagLabels, environment: search.env,
        sort: search.sort, view: 'public',
        cursor: nextCursor, limit: batchSize,
      })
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
  }, [nextCursor, loadingMore, search.q, search.kind, tagLabels, search.env, search.sort])

  const reload = useCallback(() => setTick(value => value + 1), [])
  return { items, nextCursor, loading, loadingMore, error, loadMore, reload }
}

function TagFilters({ options, selected, onChange }: { options: string[]; selected?: string[]; onChange: (tags?: string[]) => void }) {
  const { t } = useI18n()
  return <DropdownMenu>
    <DropdownMenuTrigger asChild><Button type="button" size="sm" variant="outline"><Tags data-icon="inline-start" aria-hidden="true" />{selected?.length ? t('browse.tagFilterCount', { count: selected.length }) : t('browse.tagFilter')}<ChevronDown data-icon="inline-end" aria-hidden="true" /></Button></DropdownMenuTrigger>
    <DropdownMenuContent align="start" className="w-56 max-w-[calc(100vw-2rem)]">
      <DropdownMenuLabel>{t('browse.tagsMatchAny')}</DropdownMenuLabel>
      <DropdownMenuSeparator />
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

function FeedCard({ item, eager }: { item: FeedItem; eager: boolean }) {
  const { t } = useI18n()
  const { work, bookmark } = item
  const versionSearch = feedCardVersionSearch(item)
  const unavailableKey = bookmark && !bookmark.readable ? savedUnavailableMessageKey(bookmark) : null
  return <Card className="min-w-0 gap-0 p-0">
    <Link
      id={`feed-work-${work.id}`}
      to="/works/$workId"
      params={{ workId: work.id }}
      search={versionSearch}
      state={state => ({ ...state, yajiFromFeed: true })}
      aria-label={bookmark
        ? t(bookmark.readable ? 'browse.saved.viewFixed' : 'browse.saved.viewUnavailable', { title: work.title, version: bookmark.versionId })
        : t('browse.viewWork', { title: work.title })}
      className="block min-w-0 overflow-hidden rounded-[inherit] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
    >
      <div className="relative">
        <WorkCover kind={work.kind} cover={work.cover} sampleText={work.kind === 'prompt' ? work.summary : undefined} eager={eager} />
        {bookmark ? <Badge variant={bookmark.readable ? 'outline' : 'destructive'} className="absolute top-2 left-2" title={bookmark.versionId}>{bookmark.readable ? t('browse.saved.fixedVersion') : t('browse.saved.unavailable.badge')}</Badge> : null}
        <Badge variant="secondary" className="absolute right-2 bottom-2">{workKindLabel(t, work.kind)}</Badge>
      </div>
      <CardContent className="grid min-w-0 gap-1 p-3">
        <h2 title={work.title} className="truncate text-sm font-semibold sm:text-base">{work.title}</h2>
        <p className="truncate text-xs text-muted-foreground" title={work.summary}>{work.summary}</p>
        {bookmark && !bookmark.readable ? <p className="text-xs leading-relaxed text-destructive wrap-anywhere">{t(unavailableKey ?? 'browse.saved.unavailable.generic', { version: bookmark.versionId })}</p> : null}
        <div className="flex min-w-0 items-center justify-between gap-1.5 text-xs text-muted-foreground">
          <span className="truncate">{work.owner.displayName}{work.featured ? t('browse.featuredSuffix') : ''}</span>
          <span aria-label={t('browse.likes', { count: work.likes })} className="inline-flex shrink-0 items-center gap-1 tabular-nums"><Heart className="size-3" aria-hidden="true" />{work.likes}</span>
        </div>
        {work.tags.length ? <div className="pt-1"><WorkTagBadges tags={work.tags} limit={2} /></div> : null}
      </CardContent>
    </Link>
  </Card>
}
