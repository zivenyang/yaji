import { Link } from '@tanstack/react-router'
import { Bookmark, ChevronDown, Heart, SlidersHorizontal, Tags, X } from 'lucide-react'
import { useCallback, useEffect, useRef } from 'react'
import { WorkCover } from '@/components/work-cover'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { NoResults } from '@/components/review-ui'
import { WorkTagBadges } from '@/components/work-tags'
import { canReadWork, matchesWorkTags, publicWorkTags, toggleWorkTag, workEnvironments, workKinds, workLikes, workTagKey, type Work, type WorkEnvironment, type WorkKind, type WorkVersion } from '@/lib/domain'
import { useDemo } from '@/lib/demo-store'

export type BrowseSearch = { q?:string; kind?:WorkKind; view?:'featured'|'saved'; sort?:'latest'|'popular'; env?:WorkEnvironment; tags?:string[] }
const batchSize=12
const kinds=Object.entries(workKinds) as [WorkKind,string][]
const environments=Object.entries(workEnvironments) as [WorkEnvironment,string][]

export function BrowsePage({search,onSearch}: {search:BrowseSearch; onSearch:(search:BrowseSearch)=>void}) {
  const {data,role,setAccountOpen,feedCounts,setFeedCounts}=useDemo()
  const saved=role ? data.activity[role].saved : {}
  const isSaved=search.view==='saved'
  const tags=isSaved?undefined:search.tags
  const tagOptions=isSaved?[]:publicWorkTags(data.works)
  const q=(search.q ?? '').trim().toLowerCase()
  const key=JSON.stringify([q,search.kind,search.view,search.sort,search.env,tags,isSaved?role:null])
  const visibleCount=feedCounts[key]??batchSize
  const sentinel=useRef<HTMLDivElement>(null)
  const moreButton=useRef<HTMLButtonElement>(null)
  const focusAfterLoad=useRef<string|null>(null)

  const items=data.works.flatMap(work=>{
    if (!canReadWork(work,role)) return []
    if (!isSaved && work.visibility!=='public') return []
    const versionId=isSaved ? saved[work.id] : work.recommended
    const version=work.versions.find(entry=>entry.id===versionId)
    if (!version || (!isSaved && version.state!=='published')) return []
    if (search.view==='featured' && !work.featured) return []
    if (search.kind && work.kind!==search.kind) return []
    if (search.env && work.environment!==search.env) return []
    if (!matchesWorkTags(work,tags)) return []
    if (q && !`${work.title} ${work.summary} ${workKinds[work.kind]} ${work.maintainer} ${work.tags.join(' ')}`.toLowerCase().includes(q)) return []
    return [{work,version,likes:workLikes(data,work)}]
  })
  if (search.sort==='latest') items.sort((a,b)=>b.version.date.localeCompare(a.version.date))
  if (search.sort==='popular') items.sort((a,b)=>b.likes-a.likes)
  const hasMore=visibleCount<items.length
  const loadMore=useCallback(()=>setFeedCounts(counts=>({...counts,[key]:(counts[key]??batchSize)+batchSize})),[key,setFeedCounts])

  useEffect(()=>{
    const target=sentinel.current
    if (!hasMore || !target || !('IntersectionObserver' in window)) return
    const observer=new IntersectionObserver(entries=>{
      if (document.activeElement!==moreButton.current && entries.some(entry=>entry.isIntersecting)) {
        observer.disconnect()
        loadMore()
      }
    },{rootMargin:'0px 0px 100px 0px'})
    observer.observe(target)
    return ()=>observer.disconnect()
  },[hasMore,loadMore,visibleCount])

  useEffect(()=>{
    if (!focusAfterLoad.current) return
    document.getElementById(focusAfterLoad.current)?.focus()
    focusAfterLoad.current=null
  },[visibleCount])

  const heading=isSaved ? '我的收藏' : search.q ? '搜索结果' : '发现作品'
  const clearFilters=()=>onSearch(isSaved?{view:'saved'}:{})
  const sort=search.view==='featured'?'featured':search.sort??'default'
  return <section aria-labelledby="browse-heading" className="grid min-w-0 gap-4">
    <div className="flex flex-wrap items-baseline justify-between gap-2">
      <div className="min-w-0"><h1 id="browse-heading" className="text-2xl font-semibold tracking-tight">{heading}</h1>{search.q?<p className="mt-1 break-words text-sm text-muted-foreground">关键词：{search.q}</p>:null}</div>
      {(!isSaved||role)?<p role="status" className="text-xs text-muted-foreground">{items.length} 件作品</p>:null}
    </div>
    {isSaved&&!role ? <Card><CardHeader><CardTitle>登录后查看收藏</CardTitle><CardDescription>收藏只对自己可见，并记住当时选中的版本。</CardDescription></CardHeader><CardContent><Button onClick={()=>setAccountOpen(true)}>登录</Button></CardContent></Card> : <>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-3" aria-label="作品筛选">
        <div className="w-full min-w-0 overflow-x-auto p-1 -m-1 xl:w-auto">
          <ToggleGroup type="single" size="sm" variant="outline" spacing={1.5} aria-label="作品类型" value={search.kind??'all'} onValueChange={value=>{if(value)onSearch({...search,kind:value==='all'?undefined:value as WorkKind})}}>
            <ToggleGroupItem value="all">全部</ToggleGroupItem>
            {kinds.map(([key,label])=><ToggleGroupItem key={key} value={key}>{label}</ToggleGroupItem>)}
          </ToggleGroup>
        </div>
        <div className="flex flex-wrap items-center justify-start gap-2">
          {!isSaved?<TagFilters options={tagOptions} selected={tags} onChange={value=>onSearch({...search,tags:value})} />:null}
          <Select value={search.env??'all'} onValueChange={value=>onSearch({...search,env:value==='all'?undefined:value as WorkEnvironment})}>
            <SelectTrigger size="sm" aria-label="运行条件"><SlidersHorizontal aria-hidden="true" /><SelectValue /></SelectTrigger>
            <SelectContent><SelectGroup><SelectItem value="all">运行条件</SelectItem>{environments.map(([key,label])=><SelectItem key={key} value={key}>{label}</SelectItem>)}</SelectGroup></SelectContent>
          </Select>
          <Select value={sort} onValueChange={value=>onSearch({...search,sort:value==='latest'||value==='popular'?value:undefined,view:value==='featured'?'featured':isSaved?'saved':undefined})}>
            <SelectTrigger size="sm" aria-label="排序与精选"><SelectValue /></SelectTrigger>
            <SelectContent><SelectGroup><SelectItem value="default">{isSaved?'收藏顺序':'推荐排序'}</SelectItem><SelectItem value="latest">最新发布</SelectItem><SelectItem value="popular">最多点赞</SelectItem>{!isSaved?<SelectItem value="featured">仅看精选</SelectItem>:null}</SelectGroup></SelectContent>
          </Select>
        </div>
      </div>
      {tags?.length?<ul aria-label="已选标签" className="flex min-w-0 flex-wrap gap-1.5">
        {tags.map(key=>{
          const label=tagOptions.find(tag=>workTagKey(tag)===key)??key
          return <li key={key} className="min-w-0 max-w-full"><Button type="button" variant="secondary" size="xs" className="max-w-full" aria-label={`移除标签：${label}`} onClick={()=>onSearch({...search,tags:toggleWorkTag(tags,key)})}><span className="truncate">{label}</span><X data-icon="inline-end" aria-hidden="true" /></Button></li>
        })}
      </ul>:null}
      {items.length ? <>
        <div className="grid auto-rows-min grid-cols-1 items-start gap-4 min-[22.5rem]:grid-cols-2 sm:gap-5 md:grid-cols-3 min-[90rem]:grid-cols-4 min-[105rem]:grid-cols-5">
          {items.slice(0,visibleCount).map(({work,version,likes},index)=><FeedCard key={work.id} work={work} version={version} likes={likes} eager={index<4} />)}
        </div>
        {hasMore ? <div ref={sentinel} className="flex justify-center py-3"><Button ref={moreButton} variant="outline" type="button" onClick={event=>{
          if (event.detail===0) focusAfterLoad.current=`feed-work-${items[visibleCount].work.id}`
          loadMore()
        }}>加载更多作品</Button></div> : <p className="py-2 text-center text-xs text-muted-foreground">已浏览全部结果</p>}
      </> : <div className="grid gap-2"><NoResults title={isSaved&&!q&&!search.kind&&!search.env?'还没有收藏':'没有匹配的作品'} detail={isSaved?'收藏一个版本后可在这里继续查看。':'换个关键词，或清除筛选后继续发现。'} />
        {q||search.kind||search.env||tags?.length||search.view==='featured'?<Button variant="outline" className="justify-self-start" onClick={clearFilters}>清除筛选</Button>:isSaved?<Button variant="outline" asChild className="justify-self-start"><Link to="/" search={{}}>去发现</Link></Button>:null}
      </div>}
    </>}
  </section>
}

function TagFilters({options,selected,onChange}:{options:string[];selected?:string[];onChange:(tags?:string[])=>void}) {
  return <DropdownMenu>
    <DropdownMenuTrigger asChild><Button type="button" size="sm" variant="outline"><Tags data-icon="inline-start" aria-hidden="true" />标签筛选{selected?.length?`（${selected.length}）`:''}<ChevronDown data-icon="inline-end" aria-hidden="true" /></Button></DropdownMenuTrigger>
    <DropdownMenuContent align="start" className="w-56 max-w-[calc(100vw-2rem)]">
      <DropdownMenuLabel>匹配任一已选标签</DropdownMenuLabel>
      <DropdownMenuSeparator />
      <DropdownMenuGroup>
        {options.length?options.map(label=>{
          const key=workTagKey(label)
          return <DropdownMenuCheckboxItem key={key} checked={selected?.includes(key)??false} onSelect={event=>event.preventDefault()} onCheckedChange={()=>onChange(toggleWorkTag(selected,key))}><span className="wrap-anywhere">{label}</span></DropdownMenuCheckboxItem>
        }):<DropdownMenuItem disabled>暂无公开标签</DropdownMenuItem>}
      </DropdownMenuGroup>
      {selected?.length?<><DropdownMenuSeparator /><DropdownMenuGroup><DropdownMenuItem onSelect={()=>onChange(undefined)}>清除标签</DropdownMenuItem></DropdownMenuGroup></>:null}
    </DropdownMenuContent>
  </DropdownMenu>
}

function FeedCard({work,version,likes,eager}:{work:Work;version:WorkVersion;likes:number;eager:boolean}) {
  const withdrawn=version.state==='withdrawn'
  return <Card className="min-w-0 gap-0 p-0">
    <Link id={`feed-work-${work.id}`} to="/works/$workId" params={{workId:work.id}} search={{version:version.id}} state={state=>({...state,yajiFromFeed:true})} aria-label={`查看作品：${work.title}`} className="block min-w-0 overflow-hidden rounded-[inherit] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
      <div className="relative">
        {withdrawn?<div className="flex aspect-[16/10] items-center justify-center bg-muted"><Bookmark className="size-7 text-muted-foreground" aria-hidden="true" /></div>:<WorkCover work={work} eager={eager} />}
        <Badge variant="secondary" className="absolute right-2 bottom-2">{withdrawn?'已撤回':workKinds[work.kind]}</Badge>
      </div>
      <CardContent className="grid min-w-0 gap-1 p-3">
        <h2 title={work.title} className="truncate text-sm font-semibold sm:text-base">{work.title}</h2>
        {!withdrawn?<p className="truncate text-xs text-muted-foreground" title={work.summary}>{work.summary}</p>:null}
        <div className="flex min-w-0 items-center justify-between gap-1.5 text-xs text-muted-foreground">
          <span className="truncate">{work.maintainer}{work.featured?' · 精选':''}</span><span aria-label={`${likes} 个赞`} className="inline-flex shrink-0 items-center gap-1 tabular-nums"><Heart className="size-3" aria-hidden="true" />{likes}</span>
        </div>
        {!withdrawn&&work.tags.length?<div className="pt-1"><WorkTagBadges tags={work.tags} limit={2} /></div>:null}
      </CardContent>
    </Link>
  </Card>
}
