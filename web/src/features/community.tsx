import { Link } from '@tanstack/react-router'
import { Bookmark, ChevronDown, Heart, SlidersHorizontal, Tags, X } from 'lucide-react'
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
import type { WorkCard, WorkEnvironment, WorkKind } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { toggleWorkTag, workEnvironments, workKinds, workTagKey } from '@/lib/domain'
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
const kinds = Object.entries(workKinds) as [WorkKind, string][]
const environments = Object.entries(workEnvironments) as [WorkEnvironment, string][]

export function BrowsePage({ search, onSearch }: { search: BrowseSearch; onSearch: (search: BrowseSearch) => void }) {
  const { user, openLogin, status: authStatus } = useAuth()
  const isSaved = search.view === 'saved'
  const tags = isSaved ? undefined : search.tags
  const sentinel = useRef<HTMLDivElement>(null)
  const moreButton = useRef<HTMLButtonElement>(null)
  const focusAfterLoad = useRef<number | null>(null)
  const taxonomy = usePublicTagOptions()
  const taxonomyOptions = useMemo(() => collectWorkTags(taxonomy.data?.items ?? []), [taxonomy.data])
  const tagLabels = useMemo(() => tags?.map(key => taxonomyOptions.find(tag => workTagKey(tag) === key) ?? key), [tags, taxonomyOptions])
  const feed = useWorksFeed(search, user?.id ?? null, user !== null, tagLabels)
  const tagOptions = useMemo(() => collectWorkTags([...feed.items, ...(taxonomy.data?.items ?? [])]), [feed.items, taxonomy.data])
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
    const work = feed.items[index]
    if (work) {
      document.getElementById(`feed-work-${work.id}`)?.focus()
      focusAfterLoad.current = null
    }
  }, [feed.items.length])

  const heading = isSaved ? '我的收藏' : search.q ? '搜索结果' : '发现作品'
  const hasFilters = !!search.q || !!search.kind || !!search.env || !!search.sort || !!tags?.length
  const clearFilters = () => onSearch(isSaved ? { view: 'saved' } : {})

  return <section aria-labelledby="browse-heading" className="grid min-w-0 gap-4">
    <div className="flex flex-wrap items-baseline justify-between gap-2">
      <div className="min-w-0">
        <h1 id="browse-heading" className="text-2xl font-semibold tracking-tight">{heading}</h1>
        {search.q ? <p className="mt-1 wrap-break-word text-sm text-muted-foreground">关键词：{search.q}</p> : null}
      </div>
      {!isSaved || user ? <p role="status" className="text-xs text-muted-foreground">已加载 {feed.items.length} 件{feed.nextCursor ? ' · 可继续加载' : ''}</p> : null}
    </div>

    {isSaved && authStatus === 'loading'
      ? <LoadingBlock label="正在读取登录状态…" />
      : isSaved && !user
      ? <Card>
        <CardHeader><CardTitle>登录后查看收藏</CardTitle><CardDescription>收藏只对自己可见，并记住当时选中的固定版本。</CardDescription></CardHeader>
        <CardContent><Button type="button" onClick={openLogin}>登录</Button></CardContent>
      </Card>
      : <>
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-3" aria-label="作品筛选">
          <div className="w-full min-w-0 overflow-x-auto p-1 -m-1 xl:w-auto">
            <ToggleGroup type="single" size="sm" variant="outline" spacing={1.5} aria-label="作品类型" value={search.kind ?? 'all'} onValueChange={value => { if (value) onSearch({ ...search, kind: value === 'all' ? undefined : value as WorkKind }) }}>
              <ToggleGroupItem value="all">全部</ToggleGroupItem>
              {kinds.map(([key, label]) => <ToggleGroupItem key={key} value={key}>{label}</ToggleGroupItem>)}
            </ToggleGroup>
          </div>
          <div className="flex flex-wrap items-center justify-start gap-2">
            {!isSaved ? <TagFilters options={tagOptions} selected={tags} onChange={value => onSearch({ ...search, tags: value })} /> : null}
            <Select value={search.env ?? 'all'} onValueChange={value => onSearch({ ...search, env: value === 'all' ? undefined : value as WorkEnvironment })}>
              <SelectTrigger size="sm" aria-label="运行条件"><SlidersHorizontal aria-hidden="true" /><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup><SelectItem value="all">运行条件</SelectItem>{environments.map(([key, label]) => <SelectItem key={key} value={key}>{label}</SelectItem>)}</SelectGroup></SelectContent>
            </Select>
            <Select value={search.sort ?? 'default'} onValueChange={value => onSearch({ ...search, sort: value === 'latest' || value === 'popular' || value === 'featured' ? value : undefined })}>
              <SelectTrigger size="sm" aria-label="排序与精选"><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup><SelectItem value="default">{isSaved ? '收藏顺序' : '默认（最新）'}</SelectItem><SelectItem value="latest">最新发布</SelectItem><SelectItem value="popular">最多点赞</SelectItem>{!isSaved ? <SelectItem value="featured">精选优先</SelectItem> : null}</SelectGroup></SelectContent>
            </Select>
          </div>
        </div>
        {tags?.length ? <ul aria-label="已选标签" className="flex min-w-0 flex-wrap gap-1.5">
          {tags.map(key => {
            const label = tagOptions.find(tag => workTagKey(tag) === key) ?? key
            return <li key={key} className="min-w-0 max-w-full"><Button type="button" variant="secondary" size="xs" className="max-w-full" aria-label={`移除标签：${label}`} onClick={() => onSearch({ ...search, tags: toggleWorkTag(tags, key) })}><span className="truncate">{label}</span><X data-icon="inline-end" aria-hidden="true" /></Button></li>
          })}
        </ul> : null}

        {feed.loading && !feed.items.length ? <LoadingBlock label="正在读取公开作品…" />
          : feed.error && !feed.items.length ? <ErrorBlock error={feed.error} title="无法加载作品" onRetry={feed.reload} />
            : feed.items.length ? <>
              <div className="grid auto-rows-min grid-cols-1 items-start gap-4 min-[22.5rem]:grid-cols-2 sm:gap-5 md:grid-cols-3 min-[90rem]:grid-cols-4 min-[105rem]:grid-cols-5">
                {feed.items.map((work, index) => <FeedCard key={work.id} work={work} eager={index < 4} />)}
              </div>
              {feed.error ? <p role="alert" className="flex flex-wrap items-center justify-center gap-2 py-2 text-sm text-destructive">加载更多失败：{feed.error.message}<Button type="button" size="xs" variant="outline" onClick={() => void feed.loadMore()}>重试</Button></p>
                : feed.nextCursor ? <div ref={sentinel} className="flex justify-center py-3">
                  <Button ref={moreButton} type="button" variant="outline" disabled={feed.loadingMore} onClick={event => { if (event.detail === 0) focusAfterLoad.current = feed.items.length; void feed.loadMore() }}>{feed.loadingMore ? '正在加载…' : '加载更多作品'}</Button>
                </div> : <p className="py-2 text-center text-xs text-muted-foreground">已浏览全部结果</p>}
            </> : <div className="grid gap-2">
              <NoResults title={isSaved ? (hasFilters ? '没有匹配的收藏' : '还没有收藏') : hasFilters ? '没有匹配的作品' : '发现流还没有公开作品'}
                detail={isSaved ? (hasFilters ? '换个关键词或清除筛选后再看收藏。' : '在作品详情收藏一个固定版本后可在这里继续查看。') : hasFilters ? '换个关键词，或清除筛选后继续发现。' : '公开作品需要先完成发布与必要的公开审批。'} />
              {hasFilters ? <Button variant="outline" className="justify-self-start" onClick={clearFilters}>清除筛选</Button> : isSaved ? <Button variant="outline" asChild className="justify-self-start"><Link to="/" search={{}}>去发现</Link></Button> : null}
            </div>}
      </>}
  </section>
}

function useWorksFeed(search: BrowseSearch, userId: string | null, signedIn: boolean, tagLabels: string[] | undefined) {
  const [items, setItems] = useState<WorkCard[]>([])
  const [nextCursor, setNextCursor] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const [tick, setTick] = useState(0)
  const generation = useRef(0)
  const blocked = search.view === 'saved' && !signedIn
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
    api.listWorks({
      q: search.q,
      kind: search.kind,
      tags: tagLabels,
      environment: search.env,
      sort: search.sort,
      view: search.view === 'saved' ? 'saved' : 'public',
      limit: batchSize,
    }).then(page => {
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
        sort: search.sort, view: search.view === 'saved' ? 'saved' : 'public',
        cursor: nextCursor, limit: batchSize,
      })
      if (generation.current !== current) return
      setItems(previous => {
        const seen = new Set(previous.map(work => work.id))
        return [...previous, ...page.items.filter(work => !seen.has(work.id))]
      })
      setNextCursor(page.nextCursor)
    } catch (cause) {
      if (generation.current === current) setError(toApiError(cause))
    } finally {
      if (generation.current === current) setLoadingMore(false)
    }
  }, [nextCursor, loadingMore, search.q, search.kind, tagLabels, search.env, search.sort, search.view])

  const reload = useCallback(() => setTick(value => value + 1), [])
  return { items, nextCursor, loading, loadingMore, error, loadMore, reload }
}

function TagFilters({ options, selected, onChange }: { options: string[]; selected?: string[]; onChange: (tags?: string[]) => void }) {
  return <DropdownMenu>
    <DropdownMenuTrigger asChild><Button type="button" size="sm" variant="outline"><Tags data-icon="inline-start" aria-hidden="true" />标签筛选{selected?.length ? `（${selected.length}）` : ''}<ChevronDown data-icon="inline-end" aria-hidden="true" /></Button></DropdownMenuTrigger>
    <DropdownMenuContent align="start" className="w-56 max-w-[calc(100vw-2rem)]">
      <DropdownMenuLabel>匹配任一已选标签</DropdownMenuLabel>
      <DropdownMenuSeparator />
      <DropdownMenuGroup>
        {options.length ? options.map(label => {
          const key = workTagKey(label)
          return <DropdownMenuCheckboxItem key={key} checked={selected?.includes(key) ?? false} onSelect={event => event.preventDefault()} onCheckedChange={() => onChange(toggleWorkTag(selected, key))}><span className="wrap-anywhere">{label}</span></DropdownMenuCheckboxItem>
        }) : <DropdownMenuItem disabled>暂无公开标签</DropdownMenuItem>}
      </DropdownMenuGroup>
      {selected?.length ? <><DropdownMenuSeparator /><DropdownMenuGroup><DropdownMenuItem onSelect={() => onChange(undefined)}>清除标签</DropdownMenuItem></DropdownMenuGroup></> : null}
    </DropdownMenuContent>
  </DropdownMenu>
}

function FeedCard({ work, eager }: { work: WorkCard; eager: boolean }) {
  return <Card className="min-w-0 gap-0 p-0">
    <Link id={`feed-work-${work.id}`} to="/works/$workId" params={{ workId: work.id }} state={state => ({ ...state, yajiFromFeed: true })} aria-label={`查看作品：${work.title}`} className="block min-w-0 overflow-hidden rounded-[inherit] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
      <div className="relative">
        <WorkCover kind={work.kind} cover={work.cover} sampleText={work.kind === 'prompt' ? work.summary : undefined} eager={eager} />
        <Badge variant="secondary" className="absolute right-2 bottom-2">{workKinds[work.kind]}</Badge>
      </div>
      <CardContent className="grid min-w-0 gap-1 p-3">
        <h2 title={work.title} className="truncate text-sm font-semibold sm:text-base">{work.title}</h2>
        <p className="truncate text-xs text-muted-foreground" title={work.summary}>{work.summary}</p>
        <div className="flex min-w-0 items-center justify-between gap-1.5 text-xs text-muted-foreground">
          <span className="truncate">{work.owner.displayName}{work.featured ? ' · 精选' : ''}</span>
          <span aria-label={`${work.likes} 个赞`} className="inline-flex shrink-0 items-center gap-1 tabular-nums"><Heart className="size-3" aria-hidden="true" />{work.likes}</span>
        </div>
        {work.tags.length ? <div className="pt-1"><WorkTagBadges tags={work.tags} limit={2} /></div> : null}
      </CardContent>
    </Link>
  </Card>
}
