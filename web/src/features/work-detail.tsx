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
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { canEditWorkTags, canForkVersion, selectFixedVersion } from '@/lib/api-mapping'
import type { FeedbackKind, VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { parseWorkTags } from '@/lib/domain'
import { useI18n } from '@/lib/i18n-context'
import { formatCheckText, validateWorkTagsText, versionStatusText, workKindLabel } from '@/lib/labels'
import type { Translate } from '@/lib/i18n'
import { useAction, useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'
import { ImmersivePreviewAction, WorkPreview } from './preview-sample'
import { VersionEvidence } from './version-evidence'
import { WorkFiles } from './work-files'

const detailSections = ['preview', 'files', 'requirements', 'versions'] as const
type DetailSection = (typeof detailSections)[number]
const sectionLayout = 'scroll-mt-[calc(var(--yaji-header-height)+var(--yaji-detail-nav-height)+1rem)] outline-none'
const workRoute = getRouteApi('/works/$workId')

function sectionLabel(t: Translate, section: DetailSection): string {
  switch (section) {
    case 'preview': return t('detail.section.preview')
    case 'files': return t('detail.section.files')
    case 'requirements': return t('detail.section.requirements')
    case 'versions': return t('detail.section.versions')
  }
}

type Overlay = 'install' | 'share' | 'copy' | 'fork' | FeedbackKind

function showSection(section: DetailSection) {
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
  const { t, language } = useI18n()
  const navigate = workRoute.useNavigate()
  const query = useApiQuery(['work', workId, requested, user?.id ?? 'guest'], async () => {
    if (requested !== undefined && requested.trim() === '') throw new ApiError(400, 'invalid_version_query', t('detail.invalidVersionQuery'))
    return api.getWork(workId, requested || undefined)
  })
  const versionsQuery = useApiQuery(['work-versions', workId, user?.id ?? 'guest'], () => api.listWorkVersions(workId))
  const view = query.data
  const selected = view ? selectFixedVersion(view, requested) : null

  if (query.loading) return <div className="grid gap-4"><BackToFeed /><LoadingBlock label={t('detail.loading')} /></div>
  if (query.error) {
    if (query.error.code === 'version_not_found' || query.error.code === 'invalid_version_query') {
      return <div className="grid gap-4">
        <BackToFeed />
        <NoResults title={t('detail.versionMissing.title')} detail={t('detail.versionMissing.detail')} />
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" onClick={() => { void navigate({ search: {}, replace: true, resetScroll: false }) }}>{t('detail.viewRecommended')}</Button>
          <Button asChild variant="ghost"><Link to="/" search={{}}>{t('detail.backToDiscover')}</Link></Button>
        </div>
      </div>
    }
    if (query.error.status === 404) return <div className="grid gap-4"><BackToFeed /><NoResults title={t('detail.invisible.title')} detail={t('detail.invisible.detail')} /></div>
    return <div className="grid gap-4"><BackToFeed /><ErrorBlock error={query.error} title={t('detail.loadFailed')} onRetry={query.reload} /></div>
  }
  if (!view || !selected) return <div className="grid gap-4"><BackToFeed /><LoadingBlock /></div>
  if (!selected.version) {
    return <div className="grid gap-4">
      <BackToFeed />
      <header className="grid min-w-0 gap-2"><h1 className="wrap-break-word text-3xl font-semibold tracking-tight">{view.work.title}</h1><p className="text-sm text-muted-foreground">{t('detail.owner', { name: view.work.owner.displayName })}</p></header>
      <Note title={requested ? t('detail.noVersion.title.fixed') : t('detail.noVersion.title.current')}>{requested ? t('detail.noVersion.detail.fixed') : t('detail.noVersion.detail.current')}</Note>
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
        <Badge variant="secondary">{workKindLabel(t, work.kind)}</Badge>
        <Badge variant="outline">{work.visibility === 'public' ? t('common.public') : t('common.private')}</Badge>
        {work.featured && work.visibility === 'public' ? <Badge variant="outline">{t('common.featured')}</Badge> : null}
        <Select value={version.id} onValueChange={onVersion}>
          <SelectTrigger size="sm" aria-label={t('detail.versionSelectLabel')}><SelectValue placeholder={t('detail.versionSelectPlaceholder')} /></SelectTrigger>
          <SelectContent><SelectGroup>{versions.map(item => <SelectItem key={item.id} value={item.id}>{t('detail.versionOption', { semver: item.semver, status: versionStatusText(t, item.status) })}{item.id === work.recommendedVersionId ? ` · ${t('common.recommended')}` : ''}</SelectItem>)}</SelectGroup></SelectContent>
        </Select>
      </div>
      <p className="max-w-3xl wrap-break-word text-sm leading-relaxed text-muted-foreground">{work.summary || t('detail.summaryEmpty')}</p>
      {canEditWorkTags(work, user) || work.tags.length ? <div className="flex min-w-0 flex-wrap items-center gap-2">
        <WorkTagBadges tags={work.tags} />
        {canEditWorkTags(work, user) ? <EditTagsDialog work={work} onUpdated={tags => query.setData(current => current ? { ...current, work: { ...current.work, tags } } : current)} /> : null}
      </div> : null}
      {work.forkedFrom ? <p className="text-sm text-muted-foreground">{t('detail.forkedFrom', { author: work.forkedFrom.author, title: work.forkedFrom.title, version: work.forkedFrom.versionId })}</p> : null}
      {versionsQuery.error ? <p className="text-xs text-muted-foreground">{t('detail.versionsLoadFailed', { message: localizeApiErrorMessage(versionsQuery.error, language) })}</p> : null}
    </header>

    {version.status === 'published'
      ? <PublishedWork work={work} version={version} versions={versions} onWorkUpdate={patch => query.setData(current => current ? { ...current, work: { ...current.work, ...patch } } : current)} onVersionSelect={onVersion} />
      : <div className="grid gap-4">
        <Note title={t('detail.versionStatusTitle', { status: versionStatusText(t, version.status) })}>
          {version.status === 'withdrawn' ? t('detail.withdrawnNote') : t('detail.unpublishedNote')}
        </Note>
        <Card><CardHeader><CardTitle>{t('detail.versionInfo')}</CardTitle><CardDescription>{version.id} · {version.semver} · {formatCheckText(t, version.formatCheck)}</CardDescription></CardHeader>
          <CardContent className="text-sm text-muted-foreground wrap-anywhere">{version.notes || t('detail.notesEmpty')}</CardContent></Card>
        {version.files.length ? <Card><CardHeader><CardTitle>{t('detail.filesCard')}</CardTitle><CardDescription>{t('detail.filesReadonly')}</CardDescription></CardHeader><CardContent><WorkFiles work={work} version={version} /></CardContent></Card> : null}
      </div>}
  </div>
}

function VersionListCard({ work, versions, onSelect }: { work: WorkCard; versions: VersionSummary[]; onSelect: (id: string) => void }) {
  const { t } = useI18n()
  return <Card><CardHeader><CardTitle>{t('detail.versionsEmptyTitle')}</CardTitle><CardDescription>{t('detail.versionsEmptyDescription')}</CardDescription></CardHeader>
    <CardContent><ul className="grid gap-1.5">{versions.map(item => <li key={item.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm"><span className="wrap-anywhere">{item.semver} · {item.id}</span><Badge variant="outline">{versionStatusText(t, item.status)}</Badge>{item.id === work.recommendedVersionId ? <Badge variant="secondary">{t('common.recommended')}</Badge> : null}<Button size="xs" variant="ghost" className="ml-auto" onClick={() => onSelect(item.id)}>{t('detail.viewThisVersion')}</Button></li>)}</ul></CardContent>
  </Card>
}

function EditTagsDialog({ work, onUpdated }: { work: WorkCard; onUpdated: (tags: string[]) => void }) {
  const { t, language } = useI18n()
  const action = useAction()
  const [open, setOpen] = useState(false)
  const [input, setInput] = useState('')
  const tags = parseWorkTags(input)
  const error = validateWorkTagsText(t, tags)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (error) return
    const result = await action.run(() => api.updateWork(work.id, { tags }), t('detail.tagsSaved'))
    if (result) {
      onUpdated(result.tags)
      setOpen(false)
    }
  }
  return <Dialog open={open} onOpenChange={value => { if (value) setInput(work.tags.join(language === 'en-US' ? ', ' : '、')); setOpen(value); action.reset() }}>
    <DialogTrigger asChild><Button type="button" size="xs" variant="ghost"><Tags data-icon="inline-start" aria-hidden="true" />{t('detail.editTags')}</Button></DialogTrigger>
    <DialogContent showCloseButton={false}>
      <DialogHeader><DialogTitle>{t('detail.editTagsTitle')}</DialogTitle><DialogDescription>{t('detail.editTagsDescription')}</DialogDescription></DialogHeader>
      <form className="grid gap-4" onSubmit={submit}>
        <FieldGroup><WorkTagInput value={input} count={tags.length} error={error} onChange={setInput} /></FieldGroup>
        <ActionStatus error={action.error} />
        <DialogFooter><DialogClose asChild><Button type="button" variant="outline">{t('common.cancel')}</Button></DialogClose><Button type="submit" disabled={!!error || action.pending}>{action.pending ? t('common.saving') : t('detail.saveTags')}</Button></DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function BackToFeed() {
  const { t } = useI18n()
  const router = useRouter()
  const fromFeed = useRouterState({ select: state => 'yajiFromFeed' in state.location.state && state.location.state.yajiFromFeed === true })
  return <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/" search={{}} onClick={event => {
    if (fromFeed && router.history.canGoBack() && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey) {
      event.preventDefault()
      router.history.back()
    }
  }}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('detail.backToFeed')}</Link></Button>
}

function PublishedWork({ work, version, versions, onWorkUpdate, onVersionSelect }: {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  onWorkUpdate: (patch: Partial<WorkCard>) => void
  onVersionSelect: (versionId: string) => void
}) {
  const { user, openLogin } = useAuth()
  const { t, language } = useI18n()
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
  const primary = work.kind === 'mcp' ? t('detail.action.handoff.mcp') : work.kind === 'plugin' ? t('detail.action.handoff.plugin') : work.kind === 'skill' ? t('detail.action.handoff.skill') : promptFile ? t('detail.action.copyPrompt') : undefined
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
    }, result => result.liked ? t('detail.like.added', { count: result.count }) : t('detail.like.removed', { count: result.count })) })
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
    }, result => result ? t('detail.bookmark.added', { version: version.id }) : t('detail.bookmark.removed')) })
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
      setForkError(localizeApiErrorMessage(cause, language) || t('detail.fork.failed'))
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
        setMessage(t('detail.copy.success'))
      } catch {
        setOverlay('copy')
      }
    } catch (cause) {
      setMessage(localizeApiErrorMessage(cause, language) || t('detail.copy.failed'))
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
      <nav aria-label={t('detail.sectionsLabel')} className="sticky top-[calc(var(--yaji-header-height)+1px)] z-20 flex h-[var(--yaji-detail-nav-height)] min-w-0 items-center gap-1 overflow-x-auto border-b bg-background px-1">
        {detailSections.map(id => <Button key={id} type="button" size="sm" variant="ghost" onClick={() => showSection(id)}>{sectionLabel(t, id)}</Button>)}
      </nav>
      <section id="work-preview" tabIndex={-1} aria-labelledby="work-preview-title" className={sectionLayout}>
        <Card className="gap-3">
          <CardHeader><CardTitle><h2 id="work-preview-title">{t('detail.preview.title')}</h2></CardTitle><CardDescription>{version.preview ? t('detail.preview.description.ticket') : t('detail.preview.description.none')}</CardDescription></CardHeader>
          <CardContent><WorkPreview work={work} version={version} /></CardContent>
        </Card>
      </section>
      <section id="work-files" tabIndex={-1} aria-labelledby="work-files-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-files-title">{t('detail.files.title')}</h2></CardTitle><CardDescription>{t('detail.files.description', { version: version.id })}</CardDescription></CardHeader>
          <CardContent><WorkFiles work={work} version={version} /></CardContent>
        </Card>
      </section>
      <section id="work-requirements" tabIndex={-1} aria-labelledby="work-requirements-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-requirements-title">{t('detail.requirements.title')}</h2></CardTitle><CardDescription>{work.network || t('detail.requirements.noNetwork')}</CardDescription></CardHeader>
          <CardContent className="grid gap-3 text-sm">
            {version.requirements.length ? <ul className="ml-5 grid list-disc gap-1">{version.requirements.map(item => <li key={item}>{item}</li>)}</ul> : <p className="text-muted-foreground">{t('detail.requirements.none')}</p>}
            {version.dependencies.length ? <div className="grid gap-2"><h3 className="font-medium">{t('detail.requirements.dependencies')}</h3><ul className="grid gap-1">{version.dependencies.map((dependency, index) => <li key={`${dependency.name}-${index}`} className="rounded-md border px-3 py-2 wrap-anywhere"><span className="font-medium">{dependency.name}</span> {dependency.version}<span className="block text-xs text-muted-foreground">{dependency.kind} · {dependency.instance}{dependency.namespace ? ` · ${dependency.namespace}` : ''}</span></li>)}</ul></div> : <p className="text-muted-foreground">{t('detail.requirements.noDependencies')}</p>}
            <p className="wrap-anywhere"><span className="font-medium">{t('detail.requirements.source')}</span>{version.source?.label || t('detail.requirements.sourceEmpty')}{version.source?.commit ? t('detail.requirements.sourceCommit', { commit: version.source.commit }) : ''}</p>
            {version.source?.urlVisibleToOwner ? <p className="text-xs text-muted-foreground wrap-anywhere">{t('detail.requirements.sourceOwnerOnly', { url: version.source.urlVisibleToOwner })}</p> : null}
            {version.taskSpec ? <dl className="grid gap-2"><div><dt className="font-medium">{t('detail.requirements.expected')}</dt><dd>{version.taskSpec.expected || t('detail.requirements.empty')}</dd></div><div><dt className="font-medium">{t('detail.requirements.example')}</dt><dd>{version.taskSpec.example || t('detail.requirements.empty')}</dd></div></dl> : null}
          </CardContent>
        </Card>
      </section>
      <section id="work-versions" aria-label={t('detail.section.versions')} tabIndex={-1} className={sectionLayout}><VersionEvidence work={work} version={version} versions={versions} onSelectVersion={onVersionSelect} /></section>
    </div>
    <aside aria-label={t('detail.action.aria')} className="min-w-0 lg:sticky lg:top-[calc(var(--yaji-header-height)+1rem)] lg:max-h-[calc(100dvh-var(--yaji-header-height)-2rem)] lg:overflow-y-auto">
      <Card className="gap-4">
        <CardHeader><CardTitle>{handoff ? t('detail.action.useInProject') : t('detail.action.workActions')}</CardTitle><CardDescription>{t('detail.action.currentVersion', { version: version.id, kind: workKindLabel(t, work.kind) })}</CardDescription></CardHeader>
        <CardContent className="grid gap-3">
          {renderPrimary('hidden w-full lg:inline-flex')}
          {handoff ? <p className="text-xs text-muted-foreground">{work.kind === 'plugin' ? t('detail.action.handoffHint.plugin') : work.kind === 'mcp' ? t('detail.action.handoffHint.mcp') : t('detail.action.handoffHint.skill')}</p> : null}
          <div className="grid grid-cols-2 gap-2">
            <Button type="button" size="sm" variant={work.liked ? 'secondary' : 'outline'} aria-pressed={work.liked} disabled={action.pending} onClick={() => void like()}><Heart aria-hidden="true" />{work.liked ? t('detail.action.liked') : t('detail.action.like')} {work.likes}</Button>
            <Button type="button" size="sm" variant={work.bookmarked ? 'secondary' : 'outline'} aria-pressed={work.bookmarked} disabled={action.pending} onClick={() => void bookmark()}><Bookmark aria-hidden="true" />{work.bookmarked ? t('detail.action.bookmarked') : t('detail.action.bookmark')}</Button>
          </div>
          {forkVisible ? <Button type="button" size="sm" variant="outline" className="w-full" onClick={() => authenticated(() => { if (forkable) { setOverlay('fork'); setForkError(null) } })}><GitFork data-icon="inline-start" aria-hidden="true" />{t('detail.action.fork')}</Button> : null}
          <Separator />
          <div className="flex flex-wrap items-center gap-1">
            {work.visibility === 'public' ? <Button type="button" variant="ghost" size="sm" onClick={() => setOverlay('share')}><Share2 data-icon="inline-start" aria-hidden="true" />{t('detail.action.share')}</Button> : <span className="px-2 text-xs text-muted-foreground">{t('detail.action.privateNoShare')}</span>}
            <Button type="button" variant="ghost" size="sm" onClick={() => authenticated(() => setOverlay('quality'))}><MessageSquare data-icon="inline-start" aria-hidden="true" />{t('detail.action.feedback')}</Button>
            <DropdownMenu><DropdownMenuTrigger asChild><Button type="button" variant="ghost" size="icon-sm" aria-label={t('detail.action.more')}><Ellipsis aria-hidden="true" /></Button></DropdownMenuTrigger>
              <DropdownMenuContent align="end"><DropdownMenuGroup><DropdownMenuItem onSelect={() => authenticated(() => setOverlay('report'))}><Flag aria-hidden="true" />{t('detail.action.report')}</DropdownMenuItem></DropdownMenuGroup></DropdownMenuContent>
            </DropdownMenu>
          </div>
          <ActionStatus message={message} error={action.error} />
        </CardContent>
      </Card>
    </aside>
    <div className={cn('fixed inset-x-0 bottom-0 z-20 grid items-center gap-2 border-t bg-background px-4 pt-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] lg:hidden', version.preview?.kind === 'web' || primary ? 'grid-cols-[minmax(0,1fr)_auto]' : 'justify-items-end')} aria-label={t('detail.action.quick')}>
      {renderPrimary('w-full')}
      <Button type="button" size="icon" variant={work.bookmarked ? 'secondary' : 'outline'} aria-label={work.bookmarked ? t('detail.action.unbookmarkAria') : t('detail.action.bookmarkAria')} aria-pressed={work.bookmarked} onClick={() => void bookmark()}><Bookmark aria-hidden="true" /></Button>
      <span role="status" className="col-span-2 text-xs text-muted-foreground">{message}</span>
    </div>
    {overlay === 'install' ? <Acquire work={work} version={version} fixedLink={fixedLink} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'share' ? <TextDialog title={t('detail.share.title')} detail={t('detail.share.detail', { title: work.title, version: version.id })} label={t('detail.share.label')} value={fixedLink} action={t('detail.share.action')} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'copy' && promptFile ? <PromptDialog work={work} version={version} filePath={promptFile.path} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'fork' ? <Dialog open onOpenChange={open => { if (!open) setOverlay(null) }}><DialogContent>
      <DialogHeader><DialogTitle>{t('detail.fork.title')}</DialogTitle><DialogDescription>{t('detail.fork.description', { title: work.title, version: version.id })}</DialogDescription></DialogHeader>
      <ActionStatus error={forkError ? new Error(forkError) : null} />
      <DialogFooter><Button variant="outline" onClick={() => setOverlay(null)}>{t('common.cancel')}</Button><Button onClick={() => void fork()} disabled={forkPending}>{forkPending ? t('detail.fork.creating') : t('detail.fork.create')}</Button></DialogFooter>
    </DialogContent></Dialog> : null}
    {(overlay === 'quality' || overlay === 'report') && user ? <FeedbackForm work={work} version={version} kind={overlay} onClose={() => setOverlay(null)} onSent={() => { setMessage(overlay === 'report' ? t('detail.feedback.sent.report') : t('detail.feedback.sent.quality')); setOverlay(null); action.reset() }} /> : null}
  </div>
}

function FeedbackForm({ work, version, kind, onClose, onSent }: { work: WorkCard; version: VersionView; kind: FeedbackKind; onClose: () => void; onSent: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [fieldError, setFieldError] = useState('')
  const report = kind === 'report'
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const get = (name: string) => String(form.get(name) ?? '').trim()
    const title = get('title'), expected = get('expected'), actual = get('actual')
    if (!title || !expected || !actual) { setFieldError(t('detail.feedback.required')); return }
    setFieldError('')
    const result = await action.run(() => api.submitFeedback(work.id, { versionId: version.id, kind, title, expected, actual, environment: get('environment') || undefined }))
    if (result) onSent()
  }
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
    <DialogHeader><DialogTitle>{report ? t('detail.feedback.reportTitle') : t('detail.feedback.qualityTitle')}</DialogTitle><DialogDescription>{t('detail.feedback.description', { title: work.title, version: version.id, handling: report ? t('detail.feedback.handling.report') : t('detail.feedback.handling.quality') })}</DialogDescription></DialogHeader>
    <form onSubmit={submit} className="grid gap-4">
      <FieldGroup>
        <Field><FieldLabel htmlFor="feedback-title">{t('detail.feedback.titleLabel')}</FieldLabel><Input id="feedback-title" name="title" required maxLength={80} /></Field>
        <Field><FieldLabel htmlFor="feedback-expected">{report ? t('detail.feedback.expectedReport') : t('detail.feedback.expectedQuality')}</FieldLabel><Textarea id="feedback-expected" name="expected" required maxLength={400} /></Field>
        <Field><FieldLabel htmlFor="feedback-actual">{report ? t('detail.feedback.actualReport') : t('detail.feedback.actualQuality')}</FieldLabel><Textarea id="feedback-actual" name="actual" required maxLength={400} /></Field>
        <Field><FieldLabel htmlFor="feedback-env">{t('detail.feedback.environment')}</FieldLabel><Input id="feedback-env" name="environment" maxLength={100} /><FieldDescription>{t('detail.feedback.environmentHint')}</FieldDescription></Field>
      </FieldGroup>
      {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
      <ActionStatus error={action.error} />
      <DialogFooter><Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button><Button type="submit" disabled={action.pending}>{action.pending ? t('detail.feedback.pending') : report ? t('detail.feedback.submitReport') : t('detail.feedback.submitQuality')}</Button></DialogFooter>
    </form>
  </DialogContent></Dialog>
}

function PromptDialog({ work, version, filePath, onClose }: { work: WorkCard; version: VersionView; filePath: string; onClose: () => void }) {
  const { t } = useI18n()
  const query = useApiQuery(['prompt-text', work.id, version.id, filePath], () => api.getFile(work.id, version.id, filePath))
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent>
    <DialogHeader><DialogTitle>{t('detail.copy.title')}</DialogTitle><DialogDescription>{t('detail.prompt.description', { title: work.title, version: version.id })}</DialogDescription></DialogHeader>
    {query.loading ? <LoadingBlock /> : query.error ? <ErrorBlock error={query.error} onRetry={query.reload} /> : <>
      <Field><FieldLabel htmlFor="prompt-text">{t('detail.copy.label')}</FieldLabel><Textarea id="prompt-text" readOnly value={query.data ?? ''} rows={6} /></Field>
      <DialogFooter><Button variant="outline" onClick={onClose}>{t('common.close')}</Button><ClipboardButton text={query.data ?? ''} label={t('detail.action.copyPrompt')} /></DialogFooter>
    </>}
  </DialogContent></Dialog>
}

function Acquire({ work, version, fixedLink, onClose }: { work: WorkCard; version: VersionView; fixedLink: string; onClose: () => void }) {
  const { t } = useI18n()
  const [harness, setHarness] = useState<'Claude Code' | 'Codex CLI'>('Claude Code')
  const verb = work.kind === 'mcp' ? t('detail.acquire.verb.connect') : work.kind === 'plugin' ? t('detail.acquire.verb.get') : t('detail.acquire.verb.install')
  const guidance = work.kind === 'plugin'
    ? t('detail.acquire.guidance.plugin')
    : work.kind === 'mcp'
      ? t('detail.acquire.guidance.mcp')
      : t('detail.acquire.guidance.skill')
  const text = `${t('detail.acquire.prompt', { guidance })}\n${JSON.stringify({ action: work.kind === 'mcp' ? 'connect' : work.kind === 'plugin' ? 'get' : 'install', harness, versionId: version.id, reference: fixedLink }, null, 2)}`
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
    <DialogHeader><DialogTitle>{t('detail.acquire.title', { verb })}</DialogTitle><DialogDescription>{t('detail.acquire.description', { title: work.title, version: version.id })}</DialogDescription></DialogHeader>
    <FieldGroup>
      <Field><FieldLabel htmlFor="acquire-harness">{t('detail.acquire.client')}</FieldLabel><Select value={harness} onValueChange={value => { if (value === 'Codex CLI' || value === 'Claude Code') setHarness(value) }}><SelectTrigger id="acquire-harness"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="Claude Code">Claude Code</SelectItem><SelectItem value="Codex CLI">Codex CLI</SelectItem></SelectGroup></SelectContent></Select></Field>
      <Field><FieldLabel htmlFor="acquire-text">{t('detail.acquire.request')}</FieldLabel><Textarea id="acquire-text" readOnly value={text} rows={6} /></Field>
    </FieldGroup>
    <p className="text-xs text-muted-foreground">{t('detail.acquire.footer', { version: version.id })}</p>
    <DialogFooter><Button variant="outline" onClick={onClose}>{t('detail.acquire.back')}</Button><ClipboardButton text={text} label={t('detail.acquire.copy')} /></DialogFooter>
  </DialogContent></Dialog>
}

function TextDialog({ title, detail, label, value, action, onClose }: { title: string; detail: string; label: string; value: string; action: string; onClose: () => void }) {
  const { t } = useI18n()
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent>
    <DialogHeader><DialogTitle>{title}</DialogTitle><DialogDescription>{detail}</DialogDescription></DialogHeader>
    <Field><FieldLabel htmlFor="action-text">{label}</FieldLabel><Textarea id="action-text" readOnly value={value} rows={3} /></Field>
    <DialogFooter><Button variant="outline" onClick={onClose}>{t('common.close')}</Button><ClipboardButton text={value} label={action} /></DialogFooter>
  </DialogContent></Dialog>
}

function ClipboardButton({ text, label }: { text: string; label: string }) {
  const { t } = useI18n()
  const [status, setStatus] = useState<'copied' | 'fallback' | null>(null)
  return <div className="grid justify-items-end gap-1">
    <Button type="button" onClick={async () => { try { await navigator.clipboard.writeText(text); setStatus('copied') } catch { setStatus('fallback') } }}><Copy data-icon="inline-start" aria-hidden="true" />{label}</Button>
    {status ? <p role="status" className="text-xs text-muted-foreground">{status === 'copied' ? t('common.copied') : t('common.copyFailed')}</p> : null}
  </div>
}
