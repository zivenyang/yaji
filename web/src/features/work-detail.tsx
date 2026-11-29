import { getRouteApi, Link, useNavigate, useRouter, useRouterState } from '@tanstack/react-router'
import { ArrowLeft, Bookmark, Copy, Ellipsis, Flag, GitFork, Heart, MessageSquare, Share2, Tags, Terminal } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults, Note } from '@/components/review-ui'
import { WorkTagBadges, WorkTagInput } from '@/components/work-tags'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Textarea } from '@/components/ui/textarea'
import { api, ApiError } from '@/lib/api'
import { canEditWorkTags, canForkVersion, formatCheckLabel, selectFixedVersion, versionStatusLabel } from '@/lib/api-mapping'
import type { FeedbackKind, VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { parseWorkTags, validateWorkTags, workKinds } from '@/lib/domain'
import { useAction, useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'
import { ImmersivePreviewAction, WorkPreview } from './preview-sample'
import { VersionEvidence } from './version-evidence'
import { WorkFiles } from './work-files'

const detailSections = [['preview', '预览'], ['files', '目录'], ['requirements', '依赖'], ['versions', '版本与验证']] as const
const sectionLayout = 'scroll-mt-[calc(var(--yaji-header-height)+var(--yaji-detail-nav-height)+1rem)] outline-none'
const workRoute = getRouteApi('/works/$workId')

type Overlay = 'install' | 'share' | 'copy' | 'fork' | FeedbackKind

function showSection(section: typeof detailSections[number][0]) {
  const target = document.getElementById(`work-${section}`)
  target?.scrollIntoView({ block: 'start' })
  target?.focus({ preventScroll: true })
}

export function WorkRoute() {
  const { workId } = workRoute.useParams()
  const { version } = workRoute.useSearch()
  const navigate = workRoute.useNavigate()
  return <WorkPage key={`${workId}:${version ?? 'recommended'}`} workId={workId} requested={version} onVersion={value => { void navigate({ search: { version: value }, state: previous => previous, replace: true, resetScroll: false }) }} />
}

function WorkPage({ workId, requested, onVersion }: { workId: string; requested?: string; onVersion: (version: string) => void }) {
  const { user } = useAuth()
  const navigate = workRoute.useNavigate()
  const query = useApiQuery(['work', workId, requested, user?.id ?? 'guest'], async () => {
    if (requested !== undefined && requested.trim() === '') throw new ApiError(400, 'invalid_version_query', '版本参数格式不正确；固定链接不会自动回退到推荐版。')
    return api.getWork(workId, requested || undefined)
  })
  const versionsQuery = useApiQuery(['work-versions', workId, user?.id ?? 'guest'], () => api.listWorkVersions(workId))
  const view = query.data
  const selected = view ? selectFixedVersion(view, requested) : null

  if (query.loading) return <div className="grid gap-4"><BackToFeed /><LoadingBlock label="正在读取作品与固定版本…" /></div>
  if (query.error) {
    if (query.error.code === 'version_not_found' || query.error.code === 'invalid_version_query') {
      return <div className="grid gap-4">
        <BackToFeed />
        <NoResults title="找不到所选固定版本" detail="显式版本不存在、格式错误或已被移除。固定版链接不会自动回退到推荐版；可返回发现流或改看当前推荐版。" />
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" onClick={() => { void navigate({ search: {}, replace: true, resetScroll: false }) }}>改为查看推荐版</Button>
          <Button asChild variant="ghost"><Link to="/" search={{}}>返回发现</Link></Button>
        </div>
      </div>
    }
    if (query.error.status === 404) return <div className="grid gap-4"><BackToFeed /><NoResults title="作品不可见或不存在" detail="作品可能已转私、被移除，或当前账号无权访问。私有作品不会因猜测 ID 而暴露。" /></div>
    return <div className="grid gap-4"><BackToFeed /><ErrorBlock error={query.error} title="无法读取作品" onRetry={query.reload} /></div>
  }
  if (!view || !selected) return <div className="grid gap-4"><BackToFeed /><LoadingBlock /></div>
  if (!selected.version) {
    return <div className="grid gap-4">
      <BackToFeed />
      <header className="grid min-w-0 gap-2"><h1 className="wrap-break-word text-3xl font-semibold tracking-tight">{view.work.title}</h1><p className="text-sm text-muted-foreground">维护者：{view.work.owner.displayName}</p></header>
      <Note title={requested ? '固定版本不可用' : '当前没有推荐版本'}>{requested ? '服务端没有返回所选版本。固定链接不会自动回退。' : '维护者尚未设置推荐版本；可选择有权限查看的历史版本。'}</Note>
      {versionsQuery.data?.items.length ? <VersionListCard work={view.work} versions={versionsQuery.data.items} onSelect={onVersion} /> : null}
    </div>
  }

  const version = selected.version
  const work = view.work
  const currentSummary: VersionSummary = { id: version.id, workId: work.id, semver: version.semver, notes: version.notes, status: version.status, digest: version.digest, formatCheck: version.formatCheck, createdAt: version.createdAt, publishedAt: version.publishedAt }
  const versions = versionsQuery.data?.items.length
    ? (versionsQuery.data.items.some(item => item.id === version.id) ? versionsQuery.data.items : [currentSummary, ...versionsQuery.data.items])
    : [currentSummary]

  return <div className="grid min-w-0 gap-5">
    <BackToFeed />
    <header className="grid min-w-0 gap-3">
      <h1 className="wrap-break-word text-3xl font-semibold tracking-tight sm:text-4xl">{work.title}</h1>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
        <div className="flex items-center gap-2 font-medium"><Avatar size="sm"><AvatarFallback aria-hidden="true">{work.owner.displayName.slice(0, 1)}</AvatarFallback></Avatar><span>{work.owner.displayName}</span></div>
        <Badge variant="secondary">{workKinds[work.kind]}</Badge>
        <Badge variant="outline">{work.visibility === 'public' ? '公开' : '私有'}</Badge>
        {work.featured && work.visibility === 'public' ? <Badge variant="outline">精选</Badge> : null}
        <Select value={version.id} onValueChange={onVersion}>
          <SelectTrigger size="sm" aria-label="选择作品版本"><SelectValue placeholder="选择版本" /></SelectTrigger>
          <SelectContent><SelectGroup>{versions.map(item => <SelectItem key={item.id} value={item.id}>{item.semver} · {versionStatusLabel(item.status)}{item.id === work.recommendedVersionId ? ' · 推荐' : ''}</SelectItem>)}</SelectGroup></SelectContent>
        </Select>
      </div>
      <p className="max-w-3xl wrap-break-word text-sm leading-relaxed text-muted-foreground">{work.summary || '维护者未填写作品说明。'}</p>
      {canEditWorkTags(work, user) || work.tags.length ? <div className="flex min-w-0 flex-wrap items-center gap-2">
        <WorkTagBadges tags={work.tags} />
        {canEditWorkTags(work, user) ? <EditTagsDialog work={work} onUpdated={tags => query.setData(current => current ? { ...current, work: { ...current.work, tags } } : current)} /> : null}
      </div> : null}
      {work.forkedFrom ? <p className="text-sm text-muted-foreground">Fork 自 {work.forkedFrom.author} / {work.forkedFrom.title} · {work.forkedFrom.versionId}</p> : null}
      {versionsQuery.error ? <p className="text-xs text-muted-foreground">版本列表读取失败（{versionsQuery.error.message}）；当前仅显示已打开的固定版。</p> : null}
    </header>

    {version.status === 'published'
      ? <PublishedWork work={work} version={version} versions={versions} onWorkUpdate={patch => query.setData(current => current ? { ...current, work: { ...current.work, ...patch } } : current)} onVersionSelect={onVersion} />
      : <div className="grid gap-4">
        <Note title={`版本状态：${versionStatusLabel(version.status)}`}>
          {version.status === 'withdrawn' ? '此版本已撤回，不能再预览、下载或 Fork；固定链接不会自动回退到其他版本。' : '此版本尚未发布，仅作品所有者可见。发布后才能进行社区互动与预览。'}
        </Note>
        <Card><CardHeader><CardTitle>版本信息</CardTitle><CardDescription>{version.id} · {version.semver} · {formatCheckLabel(version.formatCheck)}</CardDescription></CardHeader>
          <CardContent className="text-sm text-muted-foreground wrap-anywhere">{version.notes || '未填写版本说明'}</CardContent></Card>
        {version.files.length ? <Card><CardHeader><CardTitle>目录</CardTitle><CardDescription>只读文件内容，不执行。</CardDescription></CardHeader><CardContent><WorkFiles work={work} version={version} /></CardContent></Card> : null}
      </div>}
  </div>
}

function VersionListCard({ work, versions, onSelect }: { work: WorkCard; versions: VersionSummary[]; onSelect: (id: string) => void }) {
  return <Card><CardHeader><CardTitle>版本快照</CardTitle><CardDescription>选择固定版本查看；不会自动切换。</CardDescription></CardHeader>
    <CardContent><ul className="grid gap-1.5">{versions.map(item => <li key={item.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm"><span className="wrap-anywhere">{item.semver} · {item.id}</span><Badge variant="outline">{versionStatusLabel(item.status)}</Badge>{item.id === work.recommendedVersionId ? <Badge variant="secondary">推荐</Badge> : null}<Button size="xs" variant="ghost" className="ml-auto" onClick={() => onSelect(item.id)}>查看此版</Button></li>)}</ul></CardContent>
  </Card>
}

function EditTagsDialog({ work, onUpdated }: { work: WorkCard; onUpdated: (tags: string[]) => void }) {
  const action = useAction()
  const [open, setOpen] = useState(false)
  const [input, setInput] = useState('')
  const tags = parseWorkTags(input)
  const error = validateWorkTags(tags)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (error) return
    const result = await action.run(() => api.updateWork(work.id, { tags }), '标签已保存；未创建新版本，也未改变可见范围。')
    if (result) {
      onUpdated(result.tags)
      setOpen(false)
    }
  }
  return <Dialog open={open} onOpenChange={value => { if (value) setInput(work.tags.join('、')); setOpen(value); action.reset() }}>
    <DialogTrigger asChild><Button type="button" size="xs" variant="ghost"><Tags data-icon="inline-start" aria-hidden="true" />编辑标签</Button></DialogTrigger>
    <DialogContent showCloseButton={false}>
      <DialogHeader><DialogTitle>编辑作品标签</DialogTitle><DialogDescription>标签用于发现与筛选。修改标签不会创建新版本，也不会改变作品可见范围。</DialogDescription></DialogHeader>
      <form className="grid gap-4" onSubmit={submit}>
        <FieldGroup><WorkTagInput value={input} count={tags.length} error={error} onChange={setInput} /></FieldGroup>
        <ActionStatus error={action.error} />
        <DialogFooter><DialogClose asChild><Button type="button" variant="outline">取消</Button></DialogClose><Button type="submit" disabled={!!error || action.pending}>{action.pending ? '正在保存…' : '保存标签'}</Button></DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function BackToFeed() {
  const router = useRouter()
  const fromFeed = useRouterState({ select: state => 'yajiFromFeed' in state.location.state && state.location.state.yajiFromFeed === true })
  return <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/" search={{}} onClick={event => {
    if (fromFeed && router.history.canGoBack() && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey) {
      event.preventDefault()
      router.history.back()
    }
  }}><ArrowLeft data-icon="inline-start" aria-hidden="true" />返回列表</Link></Button>
}

function PublishedWork({ work, version, versions, onWorkUpdate, onVersionSelect }: {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  onWorkUpdate: (patch: Partial<WorkCard>) => void
  onVersionSelect: (versionId: string) => void
}) {
  const { user, openLogin } = useAuth()
  const navigate = useNavigate()
  const router = useRouter()
  const action = useAction()
  const [overlay, setOverlay] = useState<Overlay | null>(null)
  const [forkPending, setForkPending] = useState(false)
  const [forkError, setForkError] = useState<string | null>(null)
  const [message, setMessage] = useState('')
  const forkable = canForkVersion(work, version, user)
  const forkVisible = work.visibility === 'public' && work.allowFork && version.status === 'published' && (!user || work.capabilities.canFork)
  const promptFile = version.files.find(file => file.path === 'prompt.txt' || file.path.endsWith('/prompt.txt'))
  const handoff = work.kind === 'skill' || work.kind === 'plugin' || work.kind === 'mcp'
  const link = router.buildLocation({ to: '/works/$workId', params: { workId: work.id }, search: { version: version.id } }).href
  const fixedLink = new URL(link, window.location.origin).href
  const primary = work.kind === 'mcp' ? '交给 Agent 连接' : work.kind === 'plugin' ? '交给 Agent 获取' : work.kind === 'skill' ? '交给 Agent 安装' : promptFile ? '复制提示词' : undefined
  const PrimaryIcon = handoff ? Terminal : Copy

  function authenticated(run: () => void) {
    if (user) run()
    else openLogin()
  }

  async function like() {
    authenticated(() => { void action.run(async () => {
      const result = await api.like(work.id)
      onWorkUpdate({ liked: result.liked, likes: result.count })
      return result
    }, result => result.liked ? `已点赞 · 共 ${result.count} 个赞` : `已取消点赞 · 共 ${result.count} 个赞`) })
  }

  async function bookmark() {
    authenticated(() => { void action.run(async () => {
      if (work.bookmarked) {
        await api.unbookmark(work.id)
        onWorkUpdate({ bookmarked: false })
        return false
      }
      await api.bookmark(work.id, version.id)
      onWorkUpdate({ bookmarked: true })
      return true
    }, result => result ? `已收藏固定版 ${version.id}` : '已取消收藏') })
  }

  async function fork() {
    if (!user) { openLogin(); return }
    setForkPending(true)
    setForkError(null)
    try {
      const forked = await api.forkVersion(work.id, version.id)
      setOverlay(null)
      void navigate({ to: '/works/$workId', params: { workId: forked.id } })
    } catch (cause) {
      setForkError(cause instanceof Error ? cause.message : 'Fork 未完成。')
    } finally {
      setForkPending(false)
    }
  }

  async function copyPrompt() {
    if (!promptFile) return
    try {
      const text = promptFile.text ?? await api.getFile(work.id, version.id, promptFile.path)
      try {
        await navigator.clipboard.writeText(text)
        setMessage('已复制提示词。')
      } catch {
        setOverlay('copy')
      }
    } catch (cause) {
      setMessage(cause instanceof Error ? cause.message : '无法读取提示词。')
    }
  }

  function usePrimary() {
    if (handoff) { setOverlay('install'); return }
    if (promptFile) void copyPrompt()
  }

  const renderPrimary = (className: string) => version.preview?.kind === 'web'
    ? <ImmersivePreviewAction work={work} version={version} className={className} />
    : primary ? <Button type="button" className={className} onClick={usePrimary}><PrimaryIcon data-icon="inline-start" aria-hidden="true" />{primary}</Button> : null

  return <div className="grid min-w-0 items-start gap-6 pb-18 lg:grid-cols-[minmax(0,1fr)_17rem] lg:pb-0 xl:grid-cols-[minmax(0,1fr)_19rem]">
    <div className="grid min-w-0 gap-5">
      <nav aria-label="详情分区" className="sticky top-[calc(var(--yaji-header-height)+1px)] z-20 flex h-[var(--yaji-detail-nav-height)] min-w-0 items-center gap-1 overflow-x-auto border-b bg-background px-1">
        {detailSections.map(([id, label]) => <Button key={id} type="button" size="sm" variant="ghost" onClick={() => showSection(id)}>{label}</Button>)}
      </nav>
      <section id="work-preview" tabIndex={-1} aria-labelledby="work-preview-title" className={sectionLayout}>
        <Card className="gap-3">
          <CardHeader><CardTitle><h2 id="work-preview-title">作品预览</h2></CardTitle><CardDescription>{version.preview ? '通过后端签发的独立预览票据运行；主站不执行作品 HTML。' : '此版本没有可运行预览。'}</CardDescription></CardHeader>
          <CardContent><WorkPreview work={work} version={version} /></CardContent>
        </Card>
      </section>
      <section id="work-files" tabIndex={-1} aria-labelledby="work-files-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-files-title">目录</h2></CardTitle><CardDescription>对应固定版本 {version.id} 的只读文件；HTML 与脚本按源码显示，不执行。</CardDescription></CardHeader>
          <CardContent><WorkFiles work={work} version={version} /></CardContent>
        </Card>
      </section>
      <section id="work-requirements" tabIndex={-1} aria-labelledby="work-requirements-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-requirements-title">依赖与使用条件</h2></CardTitle><CardDescription>{work.network || '维护者未声明运行条件。'}</CardDescription></CardHeader>
          <CardContent className="grid gap-3 text-sm">
            {version.requirements.length ? <ul className="ml-5 grid list-disc gap-1">{version.requirements.map(item => <li key={item}>{item}</li>)}</ul> : <p className="text-muted-foreground">没有声明使用条件；这不等于没有依赖。</p>}
            {version.dependencies.length ? <div className="grid gap-2"><h3 className="font-medium">固定依赖</h3><ul className="grid gap-1">{version.dependencies.map((dependency, index) => <li key={`${dependency.name}-${index}`} className="rounded-md border px-3 py-2 wrap-anywhere"><span className="font-medium">{dependency.name}</span> {dependency.version}<span className="block text-xs text-muted-foreground">{dependency.kind} · {dependency.instance}{dependency.namespace ? ` · ${dependency.namespace}` : ''}</span></li>)}</ul></div> : <p className="text-muted-foreground">未声明固定依赖。</p>}
            <p className="wrap-anywhere"><span className="font-medium">来源：</span>{version.source?.label || '未说明'}{version.source?.commit ? ` · commit ${version.source.commit}` : ''}</p>
            {version.source?.urlVisibleToOwner ? <p className="text-xs text-muted-foreground wrap-anywhere">来源地址仅所有者/管理员可见：{version.source.urlVisibleToOwner}</p> : null}
            {version.taskSpec ? <dl className="grid gap-2"><div><dt className="font-medium">预期产出</dt><dd>{version.taskSpec.expected || '未填写'}</dd></div><div><dt className="font-medium">示例用例</dt><dd>{version.taskSpec.example || '未填写'}</dd></div></dl> : null}
          </CardContent>
        </Card>
      </section>
      <section id="work-versions" aria-label="版本与验证" tabIndex={-1} className={sectionLayout}><VersionEvidence work={work} version={version} versions={versions} onSelectVersion={onVersionSelect} /></section>
    </div>
    <aside aria-label="作品操作" className="min-w-0 lg:sticky lg:top-[calc(var(--yaji-header-height)+1rem)] lg:max-h-[calc(100dvh-var(--yaji-header-height)-2rem)] lg:overflow-y-auto">
      <Card className="gap-4">
        <CardHeader><CardTitle>{handoff ? '在你的项目里使用' : '作品操作'}</CardTitle><CardDescription>当前版本 {version.id} · {workKinds[work.kind]}</CardDescription></CardHeader>
        <CardContent className="grid gap-3">
          {renderPrimary('hidden w-full lg:inline-flex')}
          {handoff ? <p className="text-xs text-muted-foreground">{work.kind === 'plugin' ? '把固定版本交给 Agent 核对并获取；Web 不自动安装或启用插件。' : work.kind === 'mcp' ? '把固定版本的连接请求交给本地 Agent；Web 不会自动连接或写入客户端配置。' : '把固定版本交给本地 Agent；Web 不直接修改工作区或安装 Skill。'}</p> : null}
          <div className="grid grid-cols-2 gap-2">
            <Button type="button" size="sm" variant={work.liked ? 'secondary' : 'outline'} aria-pressed={work.liked} disabled={action.pending} onClick={() => void like()}><Heart aria-hidden="true" />{work.liked ? '已点赞' : '点赞'} {work.likes}</Button>
            <Button type="button" size="sm" variant={work.bookmarked ? 'secondary' : 'outline'} aria-pressed={work.bookmarked} disabled={action.pending} onClick={() => void bookmark()}><Bookmark aria-hidden="true" />{work.bookmarked ? '已收藏' : '收藏此版'}</Button>
          </div>
          {forkVisible ? <Button type="button" size="sm" variant="outline" className="w-full" onClick={() => authenticated(() => { if (forkable) { setOverlay('fork'); setForkError(null) } })}><GitFork data-icon="inline-start" aria-hidden="true" />Fork 此版本</Button> : null}
          <Separator />
          <div className="flex flex-wrap items-center gap-1">
            {work.visibility === 'public' ? <Button type="button" variant="ghost" size="sm" onClick={() => setOverlay('share')}><Share2 data-icon="inline-start" aria-hidden="true" />分享</Button> : <span className="px-2 text-xs text-muted-foreground">私有作品不对外分享</span>}
            <Button type="button" variant="ghost" size="sm" onClick={() => authenticated(() => setOverlay('quality'))}><MessageSquare data-icon="inline-start" aria-hidden="true" />反馈</Button>
            <DropdownMenu><DropdownMenuTrigger asChild><Button type="button" variant="ghost" size="icon-sm" aria-label="更多作品操作"><Ellipsis aria-hidden="true" /></Button></DropdownMenuTrigger>
              <DropdownMenuContent align="end"><DropdownMenuGroup><DropdownMenuItem onSelect={() => authenticated(() => setOverlay('report'))}><Flag aria-hidden="true" />举报此版本</DropdownMenuItem></DropdownMenuGroup></DropdownMenuContent>
            </DropdownMenu>
          </div>
          <ActionStatus message={message} error={action.error} />
        </CardContent>
      </Card>
    </aside>
    <div className={cn('fixed inset-x-0 bottom-0 z-20 grid items-center gap-2 border-t bg-background px-4 pt-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] lg:hidden', version.preview?.kind === 'web' || primary ? 'grid-cols-[minmax(0,1fr)_auto]' : 'justify-items-end')} aria-label="快捷作品操作">
      {renderPrimary('w-full')}
      <Button type="button" size="icon" variant={work.bookmarked ? 'secondary' : 'outline'} aria-label={work.bookmarked ? '取消收藏此版本' : '收藏此版本'} aria-pressed={work.bookmarked} onClick={() => void bookmark()}><Bookmark aria-hidden="true" /></Button>
      <span role="status" className="col-span-2 text-xs text-muted-foreground">{message}</span>
    </div>
    {overlay === 'install' ? <Acquire work={work} version={version} fixedLink={fixedLink} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'share' ? <TextDialog title="分享作品" detail={`${work.title} · ${version.id} · 固定版本链接`} label="作品链接" value={fixedLink} action="复制链接" onClose={() => setOverlay(null)} /> : null}
    {overlay === 'copy' && promptFile ? <PromptDialog work={work} version={version} filePath={promptFile.path} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'fork' ? <Dialog open onOpenChange={open => { if (!open) setOverlay(null) }}><DialogContent>
      <DialogHeader><DialogTitle>Fork 此版本</DialogTitle><DialogDescription>把「{work.title} · {version.id}」的已发布快照复制到你的账号。新作品默认私有，不复制历史、点赞、收藏或验证记录。</DialogDescription></DialogHeader>
      <ActionStatus error={forkError ? new Error(forkError) : null} />
      <DialogFooter><Button variant="outline" onClick={() => setOverlay(null)}>取消</Button><Button onClick={() => void fork()} disabled={forkPending}>{forkPending ? '正在创建…' : '创建私有副本'}</Button></DialogFooter>
    </DialogContent></Dialog> : null}
    {(overlay === 'quality' || overlay === 'report') && user ? <FeedbackForm work={work} version={version} kind={overlay} onClose={() => setOverlay(null)} onSent={() => { setMessage(overlay === 'report' ? '举报已进入治理队列。可在「工作台 → 我提交的」查看状态。' : '问题已提交给维护者。可在「工作台 → 我提交的」查看状态。'); setOverlay(null); action.reset() }} /> : null}
  </div>
}

function FeedbackForm({ work, version, kind, onClose, onSent }: { work: WorkCard; version: VersionView; kind: FeedbackKind; onClose: () => void; onSent: () => void }) {
  const action = useAction()
  const [fieldError, setFieldError] = useState('')
  const report = kind === 'report'
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const get = (name: string) => String(form.get(name) ?? '').trim()
    const title = get('title'), expected = get('expected'), actual = get('actual')
    if (!title || !expected || !actual) { setFieldError('请填写必要说明，不能仅输入空格。'); return }
    setFieldError('')
    const result = await action.run(() => api.submitFeedback(work.id, { versionId: version.id, kind, title, expected, actual, environment: get('environment') || undefined }))
    if (result) onSent()
  }
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
    <DialogHeader><DialogTitle>{report ? '举报此版本' : '反馈版本问题'}</DialogTitle><DialogDescription>{work.title} · {version.id}。{report ? '由管理员处理，内部理由不会自动公开。' : '由作品维护者处理。'}不要提交密钥、对话或内部地址。</DialogDescription></DialogHeader>
    <form onSubmit={submit} className="grid gap-4">
      <FieldGroup>
        <Field><FieldLabel htmlFor="feedback-title">问题标题</FieldLabel><Input id="feedback-title" name="title" required maxLength={80} /></Field>
        <Field><FieldLabel htmlFor="feedback-expected">{report ? '期望处理' : '期望结果'}</FieldLabel><Textarea id="feedback-expected" name="expected" required maxLength={400} /></Field>
        <Field><FieldLabel htmlFor="feedback-actual">{report ? '举报说明' : '实际结果'}</FieldLabel><Textarea id="feedback-actual" name="actual" required maxLength={400} /></Field>
        <Field><FieldLabel htmlFor="feedback-env">运行条件（选填）</FieldLabel><Input id="feedback-env" name="environment" maxLength={100} /><FieldDescription>例如客户端版本与网络条件；不发送执行轨迹。</FieldDescription></Field>
      </FieldGroup>
      {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
      <ActionStatus error={action.error} />
      <DialogFooter><Button type="button" variant="outline" onClick={onClose}>取消</Button><Button type="submit" disabled={action.pending}>{action.pending ? '正在提交…' : `提交${report ? '举报' : '问题'}`}</Button></DialogFooter>
    </form>
  </DialogContent></Dialog>
}

function PromptDialog({ work, version, filePath, onClose }: { work: WorkCard; version: VersionView; filePath: string; onClose: () => void }) {
  const query = useApiQuery(['prompt-text', work.id, version.id, filePath], () => api.getFile(work.id, version.id, filePath))
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent>
    <DialogHeader><DialogTitle>复制提示词</DialogTitle><DialogDescription>{work.title} · {version.id}</DialogDescription></DialogHeader>
    {query.loading ? <LoadingBlock /> : query.error ? <ErrorBlock error={query.error} onRetry={query.reload} /> : <>
      <Field><FieldLabel htmlFor="prompt-text">提示词原文</FieldLabel><Textarea id="prompt-text" readOnly value={query.data ?? ''} rows={6} /></Field>
      <DialogFooter><Button variant="outline" onClick={onClose}>关闭</Button><ClipboardButton text={query.data ?? ''} label="复制提示词" /></DialogFooter>
    </>}
  </DialogContent></Dialog>
}

function Acquire({ work, version, fixedLink, onClose }: { work: WorkCard; version: VersionView; fixedLink: string; onClose: () => void }) {
  const [harness, setHarness] = useState<'Claude Code' | 'Codex CLI'>('Claude Code')
  const verb = work.kind === 'mcp' ? '连接' : work.kind === 'plugin' ? '获取插件' : '安装'
  const guidance = work.kind === 'plugin'
    ? '仅核对并获取包；不要自动安装、启用或执行其中内容。'
    : work.kind === 'mcp'
      ? '只在本地客户端发起连接并授权；不要代持凭据，不要自动写入配置。'
      : '只在获授权的当前项目中操作；有配置冲突则停止，不覆盖已有配置。'
  const text = `请通过已配置且受信的雅集官方 MCP 核对以下固定版引用，并检查摘要、依赖、客户端及权限。实例不匹配或权限不足时停止并说明。Web 不会自动安装或执行。${guidance}\n${JSON.stringify({ action: work.kind === 'mcp' ? 'connect' : work.kind === 'plugin' ? 'get' : 'install', harness, versionId: version.id, reference: fixedLink }, null, 2)}`
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
    <DialogHeader><DialogTitle>{`交给 Agent ${verb}`}</DialogTitle><DialogDescription>{work.title} · {version.id}。这里只生成交接请求；复制不会启动客户端、安装或执行任何操作。</DialogDescription></DialogHeader>
    <FieldGroup>
      <Field><FieldLabel htmlFor="acquire-harness">使用的客户端</FieldLabel><Select value={harness} onValueChange={value => { if (value === 'Codex CLI' || value === 'Claude Code') setHarness(value) }}><SelectTrigger id="acquire-harness"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="Claude Code">Claude Code</SelectItem><SelectItem value="Codex CLI">Codex CLI</SelectItem></SelectGroup></SelectContent></Select></Field>
      <Field><FieldLabel htmlFor="acquire-text">交接请求</FieldLabel><Textarea id="acquire-text" readOnly value={text} rows={6} /></Field>
    </FieldGroup>
    <p className="text-xs text-muted-foreground">切换版本请回到作品详情重新选择；此请求锁定 {version.id}。</p>
    <DialogFooter><Button variant="outline" onClick={onClose}>返回作品</Button><ClipboardButton text={text} label="复制给 Agent" /></DialogFooter>
  </DialogContent></Dialog>
}

function TextDialog({ title, detail, label, value, action, onClose }: { title: string; detail: string; label: string; value: string; action: string; onClose: () => void }) {
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent>
    <DialogHeader><DialogTitle>{title}</DialogTitle><DialogDescription>{detail}</DialogDescription></DialogHeader>
    <Field><FieldLabel htmlFor="action-text">{label}</FieldLabel><Textarea id="action-text" readOnly value={value} rows={3} /></Field>
    <DialogFooter><Button variant="outline" onClick={onClose}>关闭</Button><ClipboardButton text={value} label={action} /></DialogFooter>
  </DialogContent></Dialog>
}

function ClipboardButton({ text, label }: { text: string; label: string }) {
  const [status, setStatus] = useState<'copied' | 'fallback' | null>(null)
  return <div className="grid justify-items-end gap-1">
    <Button type="button" onClick={async () => { try { await navigator.clipboard.writeText(text); setStatus('copied') } catch { setStatus('fallback') } }}><Copy data-icon="inline-start" aria-hidden="true" />{label}</Button>
    {status ? <p role="status" className="text-xs text-muted-foreground">{status === 'copied' ? '已复制。' : '无法访问剪贴板，请从输入框手动复制。'}</p> : null}
  </div>
}
