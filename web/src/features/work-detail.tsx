import { getRouteApi, Link, useNavigate, useRouter, useRouterState } from '@tanstack/react-router'
import { ArrowLeft, Bookmark, Copy, Ellipsis, Flag, GitFork, Heart, MessageSquare, Share2, Tags, Terminal } from 'lucide-react'
import { useState, type FormEvent, type ReactNode } from 'react'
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
import { canEditWorkTags, canForkVersion, hasPrereleaseAhead, selectFixedVersion, workVersionChannel } from '@/lib/api-mapping'
import { shouldOfferEmptyVersionBookmark, shouldOfferFeedback } from '@/lib/work-actions'
import type { FeedbackKind, VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { parseWorkTags } from '@/lib/domain'
import type { Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import {
  appealStatusText, copyrightSummary, formatCheckText, licenseSourceText, licenseSummary, moderationCategoryText,
  validateWorkTagsText, versionStatusText, workTypeLabel,
} from '@/lib/labels'
import { fixedPackageRef } from '@/lib/package-ref'
import { useAction, useApiQuery } from '@/lib/use-api'
import { canOpenImmersivePreview, mainDocumentPath } from '@/lib/version-file'
import { cn } from '@/lib/utils'
import { WorkCover } from '@/components/work-cover'
import { ImmersivePreviewAction, WorkPreview } from './preview-sample'
import { VersionEvidence } from './version-evidence'
import { PackageDownloadButton, WorkFiles } from './work-files'

const sectionLayout = 'min-w-0 scroll-mt-[calc(var(--yaji-header-height)+1rem)] outline-none'
const workRoute = getRouteApi('/works/$workId')

type Overlay = 'install' | 'share' | 'copy' | 'fork' | FeedbackKind

export function WorkRoute() {
  const { workId } = workRoute.useParams()
  const { version } = workRoute.useSearch()
  const navigate = workRoute.useNavigate()
  return <WorkPage key={`${workId}:${version ?? 'default'}`} workId={workId} requested={version} onVersion={value => { void navigate({ search: { version: value }, state: previous => previous, replace: true, resetScroll: false }) }} />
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
    // 下架对非 owner 返回 410（或实例配置的 404）；不复用「不可见」文案。
    if (query.error.status === 410 || query.error.code === 'work_taken_down') {
      return <div className="grid gap-4">
        <BackToFeed />
        <NoResults title={t('detail.takenDown.title')} detail={user ? t('detail.takenDown.detailSignedIn') : t('detail.takenDown.detail')} />
        <div className="flex flex-wrap gap-2">
          {!user ? <Button type="button" variant="outline" onClick={() => { void navigate({ search: {}, replace: true }) }}>{t('common.retry')}</Button> : null}
          <Button asChild variant="ghost"><Link to="/" search={{}}>{t('detail.backToDiscover')}</Link></Button>
        </div>
      </div>
    }
    if (query.error.status === 404) return <div className="grid gap-4"><BackToFeed /><NoResults title={t('detail.invisible.title')} detail={t('detail.invisible.detail')} /></div>
    return <div className="grid gap-4"><BackToFeed /><ErrorBlock error={query.error} title={t('detail.loadFailed')} onRetry={query.reload} /></div>
  }
  if (!view || !selected) return <div className="grid gap-4"><BackToFeed /><LoadingBlock /></div>

  const work = view.work
  const versions = versionsQuery.data?.items ?? []
  if (!selected.version) {
    return <div className="grid min-w-0 gap-5">
      <BackToFeed />
      <WorkHeader work={work} versions={versions} defaultVersionId={work.defaultVersionId} latestVersionId={work.latestVersion?.id ?? null} selectedVersionId={null} onVersion={onVersion} />
      {work.state === 'taken_down' ? <OwnerTakedownNotice work={work} /> : null}
      {requested
        ? <Note title={t('detail.noVersion.title.fixed')}>{t('detail.noVersion.detail.fixed')}</Note>
        : workVersionChannel(work) === 'prerelease-only'
          ? <Note title={t('detail.prereleaseOnly.title')}>{t('detail.prereleaseOnly.detail', { version: work.latestVersion?.semver ?? '' })}</Note>
          : workVersionChannel(work) === 'none'
            ? <Note title={t('detail.noAvailableVersion.title')}>{t('detail.noAvailableVersion.detail')}</Note>
            : <Note title={t('detail.noVersion.title.current')}>{t('detail.noVersion.detail.current')}</Note>}
      {work.state === 'taken_down' ? <TakenDownFiles work={work} versions={versions} /> : null}
      {!requested && shouldOfferEmptyVersionBookmark(work) ? <EmptyVersionBookmark work={work} onWorkUpdate={patch => query.setData(current => current ? { ...current, work: { ...current.work, ...patch } } : current)} /> : null}
      {versions.filter(item => item.status === 'published').length ? <VersionListCard work={work} versions={versions} onSelect={onVersion} /> : null}
    </div>
  }

  const version = selected.version
  const currentSummary: VersionSummary = {
    id: version.id, workId: work.id, semver: version.semver, notes: version.notes, status: version.status,
    prerelease: version.prerelease, isDefault: work.defaultVersionId === version.id,
    isLatest: work.latestVersion?.id === version.id, digest: version.digest, dist: version.dist,
    license: version.license, copyright: version.copyright, licenseConflict: version.licenseConflict,
    licenseSource: version.licenseSource, formatCheck: version.formatCheck, createdAt: version.createdAt, publishedAt: version.publishedAt, withdrawnAt: version.withdrawnAt,
  }
  const mergedVersions = versions.length
    ? (versions.some(item => item.id === version.id) ? versions : [currentSummary, ...versions])
    : [currentSummary]
  const workMeta = work.tags.length || canEditWorkTags(work, user) || work.forkedFrom
    ? <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5 text-xs text-muted-foreground">
        <WorkTagBadges tags={work.tags} compact />
        {canEditWorkTags(work, user) ? <EditTagsDialog work={work} onUpdated={tags => query.setData(current => current ? { ...current, work: { ...current.work, tags } } : current)} /> : null}
        {work.forkedFrom ? <span className="min-w-0 wrap-anywhere">{t('detail.forkedFrom', { author: work.forkedFrom.author, title: work.forkedFrom.title, version: work.forkedFrom.versionId })}</span> : null}
      </div>
    : null

  return <div className="grid min-w-0 gap-5">
    <BackToFeed />
    <WorkHeader work={work} versions={mergedVersions} defaultVersionId={work.defaultVersionId} latestVersionId={work.latestVersion?.id ?? null} selectedVersionId={version.id} onVersion={onVersion} />
    {versionsQuery.error ? <p className="text-xs text-muted-foreground">{t('detail.versionsLoadFailed', { message: localizeApiErrorMessage(versionsQuery.error, language) })}</p> : null}
    {work.state === 'taken_down' ? <OwnerTakedownNotice work={work} /> : null}
    {work.state === 'archived' ? <Note title={t('detail.archivedBadge')}>{t('detail.archivedNote')}</Note> : null}
    {hasPrereleaseAhead(work) && work.latestVersion ? <Note title={t('common.prerelease')}>{t('detail.prereleaseNotice', { latest: work.latestVersion.semver, stable: mergedVersions.find(item => item.id === work.defaultVersionId)?.semver ?? version.semver })}</Note> : null}

    {work.state === 'taken_down'
      ? <TakenDownFiles work={work} version={version} versions={mergedVersions} onVersionSelect={onVersion} />
      : version.status === 'published'
        ? <PublishedWork work={work} version={version} versions={mergedVersions} meta={workMeta} onWorkUpdate={patch => query.setData(current => current ? { ...current, work: { ...current.work, ...patch } } : current)} onVersionSelect={onVersion} />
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

function WorkHeader({ work, versions, defaultVersionId, latestVersionId, selectedVersionId, onVersion }: {
  work: WorkCard
  versions: VersionSummary[]
  defaultVersionId: string | null
  latestVersionId: string | null
  selectedVersionId: string | null
  onVersion: (version: string) => void
}) {
  const { t } = useI18n()
  const channel = workVersionChannel(work)
  const selectable = versions.filter(item => item.status === 'published')
  return <header className="flex min-w-0 items-start gap-4">
    <WorkCover kind={work.kind} cover={work.cover} eager className="hidden w-36 shrink-0 rounded-lg border md:block lg:w-40" />
    <div className="grid min-w-0 flex-1 gap-3">
      <div className="flex min-w-0 flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-start sm:justify-between">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
            <span className="font-medium text-foreground">{workTypeLabel(t, work.kind, work.docSubtype)}</span>
            {work.kindStatus === 'pending' ? <Badge variant="outline">{t('kindStatus.pending')}</Badge> : null}
            <span aria-hidden="true">·</span>
            <Link to="/users/$userId" params={{ userId: work.owner.id }} aria-label={t('user.viewProfile', { name: work.owner.displayName })} className="inline-flex min-w-0 items-center gap-1.5 rounded-sm hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"><Avatar size="sm"><AvatarFallback aria-hidden="true">{work.owner.displayName.slice(0, 1)}</AvatarFallback></Avatar><span className="truncate">{work.owner.displayName}</span></Link>
            {work.visibility === 'private' ? <Badge variant="outline">{t('common.private')}</Badge> : null}
            {work.featured ? <Badge variant="outline">{t('common.featured')}</Badge> : null}
            {work.state === 'archived' ? <Badge variant="secondary">{t('detail.archivedBadge')}</Badge> : null}
            {work.state === 'taken_down' ? <Badge variant="destructive">{t('common.takenDown')}</Badge> : null}
            {channel === 'prerelease-only' ? <Badge variant="secondary">{t('common.prereleaseOnly')}</Badge> : null}
            {channel === 'none' ? <Badge variant="outline">{t('common.noAvailableVersion')}</Badge> : null}
            {hasPrereleaseAhead(work) ? <Badge variant="outline">{t('common.hasPrerelease')}</Badge> : null}
          </div>
          <h1 className="mt-2 max-w-4xl wrap-break-word text-2xl font-semibold tracking-tight sm:text-3xl">{work.title}</h1>
          {work.summary ? <p className="mt-2 line-clamp-2 max-w-3xl wrap-break-word text-sm leading-relaxed text-muted-foreground">{work.summary}</p> : null}
          {work.packageName ? <p className="mt-1 text-xs text-muted-foreground"><code className="wrap-anywhere">{work.packageName}</code></p> : null}
        </div>
        <div className="flex w-full min-w-0 items-center sm:w-auto sm:shrink-0">
          <Select value={selectedVersionId ?? ''} onValueChange={value => { if (value) onVersion(value) }}>
            <SelectTrigger size="sm" className="w-full min-w-0 overflow-hidden sm:w-auto [&_[data-slot=select-value]]:min-w-0" aria-label={t('detail.versionSelectLabel')}><SelectValue placeholder={channel === 'prerelease-only' ? t('detail.noDefaultVersion') : t('detail.versionSelectPlaceholder')} /></SelectTrigger>
            <SelectContent><SelectGroup>{selectable.map(item => <SelectItem key={item.id} value={item.id}>{versionOptionLabel(t, item, defaultVersionId, latestVersionId)}</SelectItem>)}</SelectGroup></SelectContent>
          </Select>
        </div>
      </div>
    </div>
  </header>
}

function versionOptionLabel(t: Translate, version: VersionSummary, defaultVersionId: string | null, latestVersionId: string | null): string {
  const badges = [versionStatusText(t, version.status)]
  if (version.prerelease) badges.push(t('detail.versionBadge.prerelease'))
  if (version.id === defaultVersionId) badges.push(t('detail.defaultVersionBadge'))
  else if (version.id === latestVersionId) badges.push(t('detail.versionBadge.latest'))
  return `${version.semver} · ${badges.join(' · ')}`
}

function VersionListCard({ work, versions, onSelect }: { work: WorkCard; versions: VersionSummary[]; onSelect: (id: string) => void }) {
  const { t } = useI18n()
  return <Card><CardHeader><CardTitle>{t('detail.versionsEmptyTitle')}</CardTitle><CardDescription>{t('detail.versionsEmptyDescription')}</CardDescription></CardHeader>
    <CardContent><ul className="grid gap-1.5">{versions.map(item => <li key={item.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm">
      <span className="wrap-anywhere">{item.semver} · {item.id}</span>
      <Badge variant="outline">{versionStatusText(t, item.status)}</Badge>
      {item.prerelease ? <Badge variant="secondary">{t('detail.versionBadge.prerelease')}</Badge> : null}
      {item.id === work.defaultVersionId || item.isDefault ? <Badge variant="secondary">{t('detail.defaultVersionBadge')}</Badge> : null}
      {item.id === work.latestVersion?.id || item.isLatest ? <Badge variant="outline">{t('detail.versionBadge.latest')}</Badge> : null}
      {item.status === 'published' ? <Button size="xs" variant="ghost" className="ml-auto" onClick={() => onSelect(item.id)}>{t('detail.viewThisVersion')}</Button> : null}
    </li>)}</ul></CardContent>
  </Card>
}

/** 下架作品：所有者可见的只读公告 + 理由摘要 + 申诉入口。 */
function OwnerTakedownNotice({ work }: { work: WorkCard }) {
  const { t } = useI18n()
  const moderation = useApiQuery(['work-moderation', work.id], () => api.workModeration(work.id))
  const appealAction = useAction()
  const [message, setMessage] = useState('')
  const [fieldError, setFieldError] = useState('')
  const action = moderation.data?.action
  const appeal = moderation.data?.appeal

  async function submitAppeal(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!message.trim()) { setFieldError(t('detail.appeal.required')); return }
    setFieldError('')
    const result = await appealAction.run(
      () => api.submitAppeal(work.id, { message: message.trim() }),
      t('detail.appeal.sent'),
    )
    if (result) { setMessage(''); moderation.reload() }
  }

  return <Card className="min-w-0 border-destructive/40">
    <CardHeader><CardTitle className="text-destructive">{t('detail.takenDown.title')}</CardTitle><CardDescription>{t('detail.takenDown.ownerNote')}</CardDescription></CardHeader>
    <CardContent className="grid min-w-0 gap-3 text-sm">
      {moderation.loading ? <LoadingBlock /> : moderation.error ? <ErrorBlock error={moderation.error} title={t('common.loadFailed')} onRetry={moderation.reload} /> : <>
        <dl className="grid gap-1">
          <div><dt className="inline font-medium">{t('detail.appeal.status')}{t('common.colon')}</dt><dd className="inline">{appeal ? appealStatusText(t, appeal.status) : t('common.notProvided')}</dd></div>
          {action ? <div><dt className="font-medium">{t('detail.takenDown.category', { category: moderationCategoryText(t, action.category) })}</dt>{action.reasonInternal ? <dd className="text-muted-foreground wrap-anywhere">{t('detail.takenDown.reason', { reason: action.reasonInternal })}</dd> : null}{action.reasonPublic ? <dd className="text-muted-foreground wrap-anywhere">{t('detail.takenDown.publicNotice', { notice: action.reasonPublic })}</dd> : null}</div> : <p className="text-muted-foreground">{t('detail.takenDown.missing')}</p>}
        </dl>
        {appeal ? <div className="grid gap-1 rounded-md border p-3">
          <p className="font-medium">{t('detail.appeal.status')}{t('common.colon')}<Badge variant="outline">{appeal.status === 'open' ? t('appealStatus.open') : appeal.status === 'accepted' ? t('appealStatus.accepted') : t('appealStatus.rejected')}</Badge></p>
          <p className="wrap-anywhere">{appeal.message}</p>
          {appeal.decisionReason ? <p className="text-muted-foreground wrap-anywhere">{t('detail.appeal.decisionReason', { reason: appeal.decisionReason })}</p> : null}
        </div> : moderation.data?.canAppeal ? <form onSubmit={submitAppeal} className="grid gap-3">
          <h3 className="font-medium">{t('detail.appeal.title')}</h3>
          <p className="text-xs text-muted-foreground">{t('detail.appeal.description')}</p>
          <FieldGroup><Field><FieldLabel htmlFor="appeal-message">{t('detail.appeal.message')}</FieldLabel><Textarea id="appeal-message" value={message} maxLength={1000} placeholder={t('detail.appeal.placeholder')} onChange={event => setMessage(event.target.value)} /></Field></FieldGroup>
          {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
          <ActionStatus message={appealAction.message} error={appealAction.error} />
          <Button type="submit" className="justify-self-start" disabled={appealAction.pending}>{appealAction.pending ? t('detail.appeal.pending') : t('detail.appeal.submit')}</Button>
        </form> : <p className="text-muted-foreground">{appeal ? t('detail.appeal.open') : t('detail.appeal.unavailable')}</p>}
      </>}
    </CardContent>
  </Card>
}

/** 下架作品只读：文件清单与版本证据保留，不提供安装/下载/Fork。 */
function TakenDownFiles({ work, version, versions = [], onVersionSelect }: {
  work: WorkCard
  version?: VersionView
  versions?: VersionSummary[]
  onVersionSelect?: (versionId: string) => void
}) {
  const { t } = useI18n()
  const fallbackQuery = useApiQuery(
    ['takedown-version', work.id, work.defaultVersionId ?? work.latestVersion?.id ?? 'none'],
    async () => {
      if (version) return version
      const versionId = work.defaultVersionId ?? work.latestVersion?.id
      if (!versionId) return null
      const view = await api.getWork(work.id, versionId)
      return view.version
    },
  )
  const shown = version ?? fallbackQuery.data
  if (!shown) return <p className="text-sm text-muted-foreground">{t('detail.noAvailableVersion.detail')}</p>
  return <div className="grid gap-4">
    <Card><CardHeader><CardTitle>{t('detail.filesCard')}</CardTitle><CardDescription>{t('detail.filesReadonly')}</CardDescription></CardHeader><CardContent><WorkFiles work={work} version={shown} /></CardContent></Card>
    {versions.length > 1 && onVersionSelect ? <VersionListCard work={work} versions={versions} onSelect={onVersionSelect} /> : null}
  </div>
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

function PublishedWork({ work, version, versions, meta, onWorkUpdate, onVersionSelect }: {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  meta?: ReactNode
  onWorkUpdate: (patch: Partial<WorkCard>) => void
  onVersionSelect: (versionId: string) => void
}) {
  const { user, openLogin } = useAuth()
  const { t, language } = useI18n()
  const navigate = useNavigate()
  const router = useRouter()
  const action = useAction()
  const [overlay, setOverlay] = useState<Overlay | null>(null)
  const [preflightOpen, setPreflightOpen] = useState(false)
  const [forkPending, setForkPending] = useState(false)
  const [forkError, setForkError] = useState<string | null>(null)
  const [message, setMessage] = useState('')
  const forkable = canForkVersion(work, version, user)
  const forkVisible = work.visibility === 'public' && work.allowFork && version.status === 'published' && (!user || work.capabilities.canFork)
  const promptFile = version.files.find(file => file.path === 'prompt.txt' || file.path === 'prompt.md' || file.path.endsWith('/prompt.txt') || file.path.endsWith('/prompt.md'))
  const handoff = work.kind === 'skill' || work.kind === 'plugin' || work.kind === 'mcp'
  const link = router.buildLocation({ to: '/works/$workId', params: { workId: work.id }, search: { version: version.id } }).href
  const fixedLink = new URL(link, window.location.origin).href
  const primary = work.kind === 'mcp' ? t('detail.action.handoff.mcp') : work.kind === 'plugin' ? t('detail.action.handoff.plugin') : work.kind === 'skill' ? t('detail.action.handoff.skill') : promptFile ? t('detail.action.copyPrompt') : undefined
  const PrimaryIcon = handoff ? Terminal : Copy
  const collection = work.kind === 'doc' && work.docSubtype === 'collection'
  const bundle = work.kind === 'bundle'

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
      await api.bookmark(work.id)
      onWorkUpdate({ bookmarked: true })
      return true
    }, result => result ? t('detail.bookmark.added') : t('detail.bookmark.removed')) })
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
    if (version.prerelease) { setPreflightOpen(true); return }
    if (handoff) { setOverlay('install'); return }
    if (promptFile) void copyPrompt()
  }

  function confirmPreflight() {
    setPreflightOpen(false)
    if (handoff) setOverlay('install')
    else if (promptFile) void copyPrompt()
    else setMessage(t('detail.preflight.confirm'))
  }

  const primaryLabel = version.prerelease ? t('detail.installPrerelease', { version: version.semver }) : primary
  const showPrimary = (version.preview?.kind === 'web' && canOpenImmersivePreview(version)) || !!primaryLabel
  const renderPrimary = (className: string) => version.preview?.kind === 'web' && canOpenImmersivePreview(version) && !bundle
    ? <ImmersivePreviewAction work={work} version={version} className={className} />
    : primaryLabel ? <Button type="button" className={className} onClick={usePrimary}><PrimaryIcon data-icon="inline-start" aria-hidden="true" />{primaryLabel}</Button> : null

  return <div className="grid min-w-0 items-start gap-6 pb-18 lg:grid-cols-[minmax(0,1fr)_17rem] lg:pb-0 xl:grid-cols-[minmax(0,1fr)_19rem]">
    <div className="grid min-w-0 gap-5">
      {bundle
        ? <Card><CardHeader><CardTitle>{t('detail.files.title')}</CardTitle><CardDescription>{t('detail.bundle.note')}</CardDescription></CardHeader><CardContent className="grid gap-3"><WorkFiles work={work} version={version} download /></CardContent></Card>
        : <section id="work-preview" tabIndex={-1} aria-labelledby="work-preview-title" className={sectionLayout}>
          <h2 id="work-preview-title" className="sr-only">{t('detail.preview.title')}</h2>
          <WorkPreview work={work} version={version} />
        </section>}
      {meta}
      {collection ? <CollectionCard work={work} version={version} /> : null}
      <LicenseAndCopyright version={version} />
      <section id="work-requirements" tabIndex={-1} aria-labelledby="work-requirements-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-requirements-title">{t('detail.requirements.title')}</h2></CardTitle></CardHeader>
          <CardContent className="grid gap-3 text-sm">
            <p className="text-xs text-muted-foreground">{work.network || t('detail.requirements.noNetwork')}</p>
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
    <aside aria-label={t('detail.action.aria')} className="grid min-w-0 gap-4 self-start lg:sticky lg:top-[calc(var(--yaji-header-height)+1rem)] lg:max-h-[calc(100dvh-var(--yaji-header-height)-2rem)] lg:overflow-y-auto">
      <Card className="gap-4">
        <CardHeader><CardTitle>{handoff ? t('detail.action.useInProject') : t('detail.action.workActions')}</CardTitle></CardHeader>
        <CardContent className="grid gap-3">
          {version.prerelease ? <Note title={t('common.prerelease')}>{t('detail.prereleaseWarning', { version: version.semver })}</Note> : null}
          {renderPrimary('hidden w-full lg:inline-flex')}
          {work.packageName ? <PackageDownloadButton work={work} version={version} className="w-full" /> : null}
          <p className="text-xs text-muted-foreground">{work.stats.installs !== null ? t('detail.stats.installs', { count: work.stats.installs }) : ''}{work.stats.views !== null ? `${work.stats.installs !== null ? ' · ' : ''}${t('detail.stats.views', { count: work.stats.views })}` : ''}</p>
          <div className="grid grid-cols-2 gap-2">
            <Button type="button" size="sm" variant={work.liked ? 'secondary' : 'outline'} aria-pressed={work.liked} disabled={action.pending} onClick={() => void like()}><Heart aria-hidden="true" />{work.liked ? t('detail.action.liked') : t('detail.action.like')} {work.likes}</Button>
            <Button type="button" size="sm" variant={work.bookmarked ? 'secondary' : 'outline'} aria-pressed={work.bookmarked} disabled={action.pending} onClick={() => void bookmark()}><Bookmark aria-hidden="true" />{work.bookmarked ? t('detail.action.bookmarked') : t('detail.action.bookmark')}</Button>
          </div>
          <p className="text-xs text-muted-foreground">{t('detail.bookmark.hint')}</p>
          {forkVisible ? <Button type="button" size="sm" variant="outline" className="w-full" onClick={() => authenticated(() => { if (forkable) { setOverlay('fork'); setForkError(null) } })}><GitFork data-icon="inline-start" aria-hidden="true" />{t('detail.action.fork')}</Button> : null}
          <Separator />
          <div className="flex flex-wrap items-center gap-1">
            {work.visibility === 'public' ? <Button type="button" variant="ghost" size="sm" onClick={() => setOverlay('share')}><Share2 data-icon="inline-start" aria-hidden="true" />{t('detail.action.share')}</Button> : <span className="px-2 text-xs text-muted-foreground">{t('detail.action.privateNoShare')}</span>}
            {shouldOfferFeedback(work) ? <Button type="button" variant="ghost" size="sm" onClick={() => authenticated(() => setOverlay('quality'))}><MessageSquare data-icon="inline-start" aria-hidden="true" />{t('detail.action.feedback')}</Button> : null}
            <DropdownMenu><DropdownMenuTrigger asChild><Button type="button" variant="ghost" size="icon-sm" aria-label={t('detail.action.more')}><Ellipsis aria-hidden="true" /></Button></DropdownMenuTrigger>
              <DropdownMenuContent align="end"><DropdownMenuGroup>{shouldOfferFeedback(work) ? <DropdownMenuItem onSelect={() => authenticated(() => setOverlay('report'))}><Flag aria-hidden="true" />{t('detail.action.report')}</DropdownMenuItem> : null}</DropdownMenuGroup></DropdownMenuContent>
            </DropdownMenu>
          </div>
          <ActionStatus message={message} error={action.error} />
        </CardContent>
      </Card>
      {/* 文件清单在操作卡下方，与版本证据分开 */}
      {!bundle && !collection ? <section id="work-files" tabIndex={-1} aria-labelledby="work-files-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-files-title">{t('detail.files.title')}</h2></CardTitle></CardHeader>
          <CardContent><WorkFiles work={work} version={version} download={work.kind === 'doc'} /></CardContent>
        </Card>
      </section> : null}
    </aside>
    <div className="fixed inset-x-0 bottom-0 z-20 flex items-center gap-2 border-t bg-background px-4 pt-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] lg:hidden" aria-label={t('detail.action.quick')}>
      {renderPrimary('min-w-0 flex-1 overflow-hidden text-ellipsis whitespace-nowrap text-xs')}
      {work.packageName && showPrimary ? <PackageDownloadButton work={work} version={version} iconOnly className="shrink-0" /> : null}
      <Button type="button" size="icon" variant={work.bookmarked ? 'secondary' : 'outline'} aria-label={work.bookmarked ? t('detail.action.unbookmarkAria') : t('detail.action.bookmarkAria')} aria-pressed={work.bookmarked} onClick={() => void bookmark()} className={showPrimary ? undefined : 'ml-auto'}><Bookmark aria-hidden="true" /></Button>
      <span role="status" className="sr-only">{message}</span>
    </div>
    <Dialog open={preflightOpen} onOpenChange={setPreflightOpen}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('detail.preflight.title')}</DialogTitle><DialogDescription>{t('detail.preflight.detail')}</DialogDescription></DialogHeader>
        <DialogFooter><Button variant="outline" onClick={() => setPreflightOpen(false)}>{t('common.cancel')}</Button><Button onClick={confirmPreflight}>{t('detail.preflight.confirm')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
    {overlay === 'install' ? <Acquire work={work} version={version} fixedLink={fixedLink} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'share' ? <TextDialog title={t('detail.share.title')} detail={t('detail.share.detail', { title: work.title, version: version.id })} label={t('detail.share.label')} value={fixedLink} action={t('detail.share.action')} extra={work.packageName ? fixedPackageRef(work.packageName, version) : ''} extraLabel={t('studio.slug.ref', { ref: fixedPackageRef(work.packageName, version) })} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'copy' && promptFile ? <PromptDialog work={work} version={version} filePath={promptFile.path} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'fork' ? <Dialog open onOpenChange={open => { if (!open) setOverlay(null) }}><DialogContent>
      <DialogHeader><DialogTitle>{t('detail.fork.title')}</DialogTitle><DialogDescription>{t('detail.fork.description', { title: work.title, version: version.id })}</DialogDescription></DialogHeader>
      <p className="text-xs text-muted-foreground">{t('detail.license.license')}{t('common.colon')}{licenseSummary(t, version.license)}</p>
      <ActionStatus error={forkError ? new Error(forkError) : null} />
      <DialogFooter><Button variant="outline" onClick={() => setOverlay(null)}>{t('common.cancel')}</Button><Button onClick={() => void fork()} disabled={forkPending}>{forkPending ? t('detail.fork.creating') : t('detail.fork.create')}</Button></DialogFooter>
    </DialogContent></Dialog> : null}
    {(overlay === 'quality' || overlay === 'report') && user && shouldOfferFeedback(work) ? <FeedbackForm work={work} version={version} kind={overlay} onClose={() => setOverlay(null)} onSent={() => { setMessage(overlay === 'report' ? t('detail.feedback.sent.report') : t('detail.feedback.sent.quality')); setOverlay(null); action.reset() }} /> : null}
  </div>
}

/** 文档集：有 README/index 时标出主文档，否则说明目录由文件清单生成。 */
function CollectionCard({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  const mainDocument = mainDocumentPath(version)
  return <Card>
    <CardHeader>
      <CardTitle><h2>{t('detail.collection.title')}</h2></CardTitle>
      <CardDescription>{mainDocument ? `${t('detail.collection.main')} · ${mainDocument}` : t('detail.collection.generated')}</CardDescription>
    </CardHeader>
    <CardContent><WorkFiles work={work} version={version} download /></CardContent>
  </Card>
}

/** 协议/版权是版本快照；冲突以作者选择为准（§3.3.8）。 */
function LicenseAndCopyright({ version }: { version: VersionView }) {
  const { t } = useI18n()
  const license = version.license
  return <Card>
    <CardHeader><CardTitle><h2>{t('detail.license.title')}</h2></CardTitle><CardDescription>{t('detail.license.source', { source: licenseSourceText(t, version.licenseSource) })}</CardDescription></CardHeader>
    <CardContent className="grid gap-2 text-sm">
      <dl className="grid gap-2">
        <div><dt className="font-medium">{t('detail.license.license')}</dt><dd>{licenseSummary(t, license)}{license?.kind === 'spdx' && license.id ? <span className="text-muted-foreground"> · {license.name}</span> : null}</dd></div>
        {license?.file ? <div><dt className="font-medium">{t('detail.license.file', { file: license.file })}</dt></div> : null}
        <div><dt className="font-medium">{t('detail.license.copyright')}</dt><dd>{copyrightSummary(t, version.copyright)}</dd></div>
      </dl>
      {version.licenseConflict ? <p role="note" className="text-sm text-destructive">{t('detail.license.conflict')}</p> : null}
      {license?.text ? <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">{t('detail.license.viewText')}</summary><pre className="mt-1 max-h-64 overflow-auto rounded bg-muted p-2 whitespace-pre-wrap wrap-anywhere">{license.text}</pre></details>
        : license?.url ? <a href={license.url} target="_blank" rel="noreferrer" className="text-xs underline underline-offset-2">{t('detail.license.viewText')}</a> : null}
    </CardContent>
  </Card>
}

function EmptyVersionBookmark({ work, onWorkUpdate }: { work: WorkCard; onWorkUpdate: (patch: Partial<WorkCard>) => void }) {
  const { user, openLogin } = useAuth()
  const { t } = useI18n()
  const action = useAction()
  async function toggle() {
    if (!user) { openLogin(); return }
    void action.run(async () => {
      if (work.bookmarked) {
        await api.unbookmark(work.id)
        onWorkUpdate({ bookmarked: false })
        return false
      }
      await api.bookmark(work.id)
      onWorkUpdate({ bookmarked: true })
      return true
    }, result => result ? t('detail.bookmark.added') : t('detail.bookmark.removed'))
  }
  return <Card>
    <CardHeader><CardTitle>{t('detail.action.workActions')}</CardTitle><CardDescription>{t('detail.bookmark.hint')}</CardDescription></CardHeader>
    <CardContent className="grid gap-3">
      <Button type="button" variant={work.bookmarked ? 'secondary' : 'outline'} aria-pressed={work.bookmarked} disabled={action.pending} onClick={() => void toggle()} className="justify-self-start">
        <Bookmark aria-hidden="true" />{work.bookmarked ? t('detail.action.bookmarked') : t('detail.action.bookmark')}
      </Button>
      <ActionStatus message={action.message} error={action.error} />
    </CardContent>
  </Card>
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
  const reference = work.packageName ? fixedPackageRef(work.packageName, version) : fixedLink
  const text = `${t('detail.acquire.prompt', { guidance })}\n${JSON.stringify({ action: work.kind === 'mcp' ? 'connect' : work.kind === 'plugin' ? 'get' : 'install', harness, versionId: version.id, reference, link: fixedLink }, null, 2)}`
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
    <DialogHeader><DialogTitle>{t('detail.acquire.title', { verb })}</DialogTitle><DialogDescription>{t('detail.acquire.description', { title: work.title, version: version.id })}</DialogDescription></DialogHeader>
    {version.prerelease ? <Note title={t('common.prerelease')}>{t('detail.prereleaseWarning', { version: version.semver })}</Note> : null}
    <FieldGroup>
      <Field><FieldLabel htmlFor="acquire-harness">{t('detail.acquire.client')}</FieldLabel><Select value={harness} onValueChange={value => { if (value === 'Codex CLI' || value === 'Claude Code') setHarness(value) }}><SelectTrigger id="acquire-harness"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="Claude Code">Claude Code</SelectItem><SelectItem value="Codex CLI">Codex CLI</SelectItem></SelectGroup></SelectContent></Select></Field>
      <Field><FieldLabel htmlFor="acquire-text">{t('detail.acquire.request')}</FieldLabel><Textarea id="acquire-text" readOnly value={text} rows={6} /></Field>
    </FieldGroup>
    <p className="text-xs text-muted-foreground">{t('detail.acquire.footer', { version: version.id })}</p>
    <DialogFooter><Button variant="outline" onClick={onClose}>{t('detail.acquire.back')}</Button><ClipboardButton text={text} label={t('detail.acquire.copy')} /></DialogFooter>
  </DialogContent></Dialog>
}

function TextDialog({ title, detail, label, value, action, extra, extraLabel, onClose }: { title: string; detail: string; label: string; value: string; action: string; extra?: string; extraLabel?: string; onClose: () => void }) {
  const { t } = useI18n()
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent>
    <DialogHeader><DialogTitle>{title}</DialogTitle><DialogDescription>{detail}</DialogDescription></DialogHeader>
    <Field><FieldLabel htmlFor="action-text">{label}</FieldLabel><Textarea id="action-text" readOnly value={value} rows={3} /></Field>
    {extra ? <Field><FieldLabel htmlFor="action-ref">{extraLabel}</FieldLabel><Textarea id="action-ref" readOnly value={extra} rows={2} /></Field> : null}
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
