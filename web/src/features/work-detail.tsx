import { WorkSequence } from './work-sequence'
import { WorkAuthor, WorkDiscussion } from './work-social'
import { ShareCard } from './share-card'
import { CreationPanel } from './creation'
import { Example } from './showcase'
import { RelatedWorks } from './related-works'
import { getRouteApi, Link, useNavigate, useRouter } from '@tanstack/react-router'
import { ChevronDown, Bookmark, Copy, Ellipsis, Flag, GitFork, Heart, Maximize2, Share2, Terminal } from 'lucide-react'
import { useRef, useState, type FormEvent, type ReactNode } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults, Note } from '@/components/review-ui'
import { WorkTagBadges } from '@/components/work-tags'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Textarea } from '@/components/ui/textarea'
import { api, ApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { canForkVersion, canViewWorkInstalls, hasPrereleaseAhead, selectFixedVersion, workVersionChannel } from '@/lib/api-mapping'
import { shouldOfferEmptyVersionBookmark, shouldOfferReport, showsIssuesEntry } from '@/lib/work-actions'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { consumeViewReferrerSource } from '@/lib/view-source'
import type { Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import {
  appealStatusText, copyrightSummary, formatCheckText, licenseSourceText, licenseSummary, moderationCategoryText,
  versionStatusText, workTypeLabel,
} from '@/lib/labels'
import { fixedPackageRef, normalizeSemver } from '@/lib/package-ref'
import { handoffActionLabel, handoffActionText, handoffKind, promptFileForVersion, type HandoffHarness } from '@/lib/handoff'
import { useAction, useApiQuery } from '@/lib/use-api'
import { canOpenImmersivePreview, mainDocumentPath } from '@/lib/version-file'
import { cn } from '@/lib/utils'
import { WorkCover } from '@/components/work-cover'
import { ImmersivePreviewAction } from './preview-sample'
import { WorkPreview } from './work-preview'
import { VersionEvidence } from './version-evidence'
import { PackageDownloadButton, WorkFiles } from './work-files'
import { ReportDialog } from './report-dialog'

const sectionLayout = 'min-w-0 scroll-mt-[calc(var(--yaji-header-height)+1rem)] outline-none'
const workRoute = getRouteApi('/works/$workId')

type Overlay = 'install' | 'share' | 'copy' | 'fork' | 'report'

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
  // 只在详情页入口消费一次导航来源；Issue/预览/Studio 的 getWork 不带统计头。
  const [viewSource] = useState<string | undefined>(() => consumeViewReferrerSource())
  const query = useApiQuery(['work', workId, requested, user?.id ?? 'guest'], async () => {
    if (requested !== undefined && requested.trim() === '') throw new ApiError(400, 'invalid_version_query', t('detail.invalidVersionQuery'))
    return api.getWork(workId, requested || undefined, { trackView: true, referrerSource: viewSource })
  })
  const versionsQuery = useApiQuery(['work-versions', workId, user?.id ?? 'guest'], () => api.listWorkVersions(workId))
  const view = query.data
  const selected = view ? selectFixedVersion(view, requested) : null

  if (query.loading) return <div className="grid gap-4"><LoadingBlock label={t('detail.loading')} /></div>
  if (query.error) {
    if (query.error.code === 'version_not_found' || query.error.code === 'invalid_version_query') {
      return <div className="grid gap-4">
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
        <NoResults title={t('detail.takenDown.title')} detail={user ? t('detail.takenDown.detailSignedIn') : t('detail.takenDown.detail')} />
        <div className="flex flex-wrap gap-2">
          {!user ? <Button type="button" variant="outline" onClick={() => { void navigate({ search: {}, replace: true }) }}>{t('common.retry')}</Button> : null}
          <Button asChild variant="ghost"><Link to="/" search={{}}>{t('detail.backToDiscover')}</Link></Button>
        </div>
      </div>
    }
    if (query.error.status === 404) return <div className="grid gap-4"><NoResults title={t('detail.invisible.title')} detail={t('detail.invisible.detail')} /></div>
    return <div className="grid gap-4"><ErrorBlock error={query.error} title={t('detail.loadFailed')} onRetry={query.reload} /></div>
  }
  if (!view || !selected) return <div className="grid gap-4"><LoadingBlock /></div>

  const work = view.work
  const versions = versionsQuery.data?.items ?? []
  if (!selected.version) {
    return <div className="grid min-w-0 gap-5">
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
      {versions.length ? <VersionListCard work={work} versions={versions} onSelect={onVersion} /> : null}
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
  const workMeta = work.tags.length || work.forkedFrom
    ? <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5 text-xs text-muted-foreground">
        <WorkTagBadges tags={work.tags} compact />
        {work.forkedFrom ? <span className="min-w-0 wrap-anywhere">{t('detail.forkedFrom', { author: work.forkedFrom.author, title: work.forkedFrom.title, version: work.forkedFrom.versionId })}</span> : null}
      </div>
    : null

  if (work.state !== 'taken_down' && version.status === 'published') {
    return <>
      {versionsQuery.error && <p role="status" className="mb-2 text-xs text-muted-foreground">{t('detail.versionsLoadFailed', { message: localizeApiErrorMessage(versionsQuery.error, language) })}</p>}
      <PublishedWork work={work} version={version} versions={mergedVersions} meta={workMeta} onWorkUpdate={patch => query.setData(current => current ? { ...current, work: { ...current.work, ...patch } } : current)} onVersionSelect={onVersion} />
    </>
  }

  return <div className="grid min-w-0 gap-5">
    <WorkHeader work={work} versions={mergedVersions} defaultVersionId={work.defaultVersionId} latestVersionId={work.latestVersion?.id ?? null} selectedVersionId={version.id} onVersion={onVersion} />
    {versionsQuery.error ? <p className="text-xs text-muted-foreground">{t('detail.versionsLoadFailed', { message: localizeApiErrorMessage(versionsQuery.error, language) })}</p> : null}
    {work.state === 'taken_down' ? <OwnerTakedownNotice work={work} /> : null}
    {work.state === 'archived' ? <Note title={t('detail.archivedBadge')}>{t('detail.archivedNote')}</Note> : null}
    {hasPrereleaseAhead(work) && work.latestVersion ? <Note title={t('common.prerelease')}>{t('detail.prereleaseNotice', { latest: work.latestVersion.semver, stable: mergedVersions.find(item => item.id === work.defaultVersionId)?.semver ?? version.semver })}</Note> : null}

    {work.state === 'taken_down'
      ? <TakenDownFiles work={work} version={version} versions={mergedVersions} onVersionSelect={onVersion} />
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
    <WorkCover work={work} eager className="hidden w-36 shrink-0 rounded-lg border md:block lg:w-40" />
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
            <SelectContent position="popper" align="end"><SelectGroup>{selectable.map(item => <SelectItem key={item.id} value={item.id}>{versionOptionLabel(t, item, defaultVersionId, latestVersionId)}</SelectItem>)}</SelectGroup></SelectContent>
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
      {item.status === 'published' || item.status === 'ready' ? <Button size="xs" variant="ghost" className="ml-auto" onClick={() => onSelect(item.id)}>{t('detail.viewThisVersion')}</Button> : null}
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
  const promptFile = promptFileForVersion(version)
  const handoff = handoffKind(work) !== null
  const { example: selectedExample, version: currentVersion } = workRoute.useSearch()
  const changeExample = workRoute.useNavigate()
  const example = version.showcase?.examples?.length ? version.showcase : null
  const exampleIndex = selectedExample && example?.examples?.[selectedExample - 1] ? selectedExample - 1 : 0
  function setExampleIndex(index: number) {
    void changeExample({ search: { version: currentVersion, example: index ? index + 1 : undefined }, replace: true, state: prev => prev, resetScroll: false })
  }
  const link = router.buildLocation({ to: '/works/$workId', params: { workId: work.id }, search: { version: version.id, example: exampleIndex ? exampleIndex + 1 : undefined } }).href
  const fixedLink = new URL(link, window.location.origin).href
  const primary = handoff ? handoffActionLabel(t, work) : promptFile ? t('detail.action.copyPrompt') : undefined
  const PrimaryIcon = handoff ? Terminal : Copy
  const collection = work.kind === 'doc' && work.docSubtype === 'collection'
  const bundle = work.kind === 'bundle'
  // §6.4/§8：关闭公开安装量后仅 owner/admin 看到真实值；浏览量是公开聚合值。
  const installsVisible = canViewWorkInstalls(work, user)
  const installsText = installsVisible && work.stats.installs !== null ? t('detail.stats.installs', { count: work.stats.installs }) : null
  const viewsText = work.stats.views !== null ? t('detail.stats.views', { count: work.stats.views }) : null
  const statsText = [installsText, viewsText].filter(Boolean).join(' · ')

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

  const primaryLabel = primary && version.prerelease ? t('detail.installPrerelease', { version: version.semver }) : primary
  const stage = useRef<HTMLElement>(null)
  const [showOriginal, setShowOriginal] = useState(false)
  const web = version.preview?.kind === 'web' && canOpenImmersivePreview(version)
  const selectable = versions.filter(item => item.status === 'published')
  const canReport = shouldOfferReport(work)
  const canDownload = work.packageName && (work.allowDownload || work.capabilities.canEdit)
  const [infoOpen, setInfoOpen] = useState(false)
  const renderPrimary = (className: string) => web && !bundle
    ? <ImmersivePreviewAction work={work} version={version} className={className} />
    : primaryLabel ? <Button type="button" className={className} onClick={usePrimary}><PrimaryIcon data-icon="inline-start" aria-hidden="true" />{primaryLabel}</Button> : null

  return <>
    <div className="work-layout">
      <div aria-hidden="true" className="work-halo"><WorkCover work={work} eager /></div>
      <div className="stage-area">
        <section ref={stage} id="work-preview" tabIndex={-1} aria-label={t('detail.preview.title')} className={cn('work-stage', web && 'web-stage')}>
          {example && !showOriginal ? <Example sample={example} index={exampleIndex} onSelect={setExampleIndex} />
            : bundle ? <div className="grid gap-4 p-5"><h2 className="text-lg font-semibold">{t('detail.files.title')}</h2><p className="text-sm text-muted-foreground">{t('detail.bundle.note')}</p><WorkFiles work={work} version={version} download /></div>
            : <WorkPreview work={work} version={version} />}
        </section>
        <div className="stage-footer">
          <div className="min-w-0">
            <h1 className="mb-3 text-2xl font-bold tracking-tight wrap-anywhere">{work.title}</h1>
            <WorkAuthor work={work} />
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <WorkSequence id={work.id} />
            <div className="stage-actions" aria-label={t('detail.action.aria')} role="group">
              <Button type="button" variant="secondary" title={t('detail.action.like')} aria-label={t(work.liked ? 'detail.action.liked' : 'detail.action.like')} aria-pressed={work.liked} disabled={action.pending} onClick={like}><Heart className={work.liked ? 'fill-current text-rose-400' : ''} aria-hidden="true" />{work.likes || null}</Button>
              <Button type="button" variant="secondary" title={t('detail.action.bookmark')} aria-label={t(work.bookmarked ? 'detail.action.unbookmarkAria' : 'detail.action.bookmarkAria')} aria-pressed={work.bookmarked} disabled={action.pending} onClick={bookmark}><Bookmark className={work.bookmarked ? 'fill-current' : ''} aria-hidden="true" /></Button>
              {work.visibility === 'public' && <Button type="button" variant="secondary" aria-label={t('detail.action.share')} title={t('detail.action.share')} onClick={() => setOverlay('share')}><Share2 aria-hidden="true" /></Button>}
              {document.fullscreenEnabled && <Button type="button" variant="secondary" aria-label={t('preview.modal.fullscreen')} title={t('preview.modal.fullscreen')} onClick={() => void stage.current?.requestFullscreen().catch(() => setMessage(t('common.retry')))}><Maximize2 aria-hidden="true" /></Button>}
              {(forkVisible || canReport) && <DropdownMenu><DropdownMenuTrigger asChild><Button type="button" variant="secondary" aria-label={t('detail.action.more')}><Ellipsis aria-hidden="true" /></Button></DropdownMenuTrigger>
                <DropdownMenuContent align="end"><DropdownMenuGroup>
                  {forkVisible && <DropdownMenuItem onSelect={() => authenticated(() => { if (forkable) { setOverlay('fork'); setForkError(null) } })}><GitFork aria-hidden="true" />{t('detail.action.fork')}</DropdownMenuItem>}
                  {canReport && <DropdownMenuItem onSelect={() => authenticated(() => setOverlay('report'))}><Flag aria-hidden="true" />{t('detail.action.report')}</DropdownMenuItem>}
                </DropdownMenuGroup></DropdownMenuContent>
              </DropdownMenu>}
            </div>
          </div>
        </div>
        <ActionStatus message={message || action.message} error={action.error} />
      </div>
      <aside className="work-rail" aria-label={t('exhibit.about')}>
        <div className="grid min-w-0 gap-3">
          <header className="flex flex-wrap items-center justify-between gap-1">
            <h2 className="text-lg font-semibold">{t('exhibit.about')}</h2>
            <Select value={version.id} onValueChange={onVersionSelect}>
              <SelectTrigger size="sm" className="max-w-full rounded-full border-none bg-secondary text-xs" aria-label={t('detail.versionSelectLabel')}><SelectValue>v{normalizeSemver(version.semver)}</SelectValue></SelectTrigger>
              <SelectContent position="popper" align="end"><SelectGroup>{selectable.map(item => <SelectItem key={item.id} value={item.id}>{versionOptionLabel(t, item, work.defaultVersionId, work.latestVersion?.id ?? null)}</SelectItem>)}</SelectGroup></SelectContent>
            </Select>
          </header>
          {work.visibility === 'private' && <span className="text-xs text-muted-foreground">{t('detail.action.privateNoShare')}</span>}
          {work.state === 'archived' && <Note title={t('detail.archivedBadge')}>{t('detail.archivedNote')}</Note>}
          {version.prerelease && <Note title={t('common.prerelease')}>{t('detail.prereleaseWarning', { version: version.semver })}</Note>}
          {version.showcase?.headline && <h3 className="text-[15px] font-medium wrap-anywhere">{version.showcase.headline}</h3>}
          {work.summary && <p className="text-sm leading-6 text-muted-foreground wrap-anywhere">{work.summary}</p>}
          {meta}
        </div>
        <CreationPanel key={version.id} work={work} version={version} exampleNumber={example && !showOriginal ? exampleIndex + 1 : undefined} />
        {example && <Button variant="outline" className="rounded-full" onClick={() => setShowOriginal(!showOriginal)}>{t(showOriginal ? 'creation.result' : 'creation.files')}</Button>}
        {showsIssuesEntry(work) && <WorkDiscussion work={work} />}
        <button className="info-link" type="button" onClick={() => setInfoOpen(true)}>{t('exhibit.technical')}<ChevronDown aria-hidden="true" className="size-4 -rotate-90" /></button>
        <div className="flex min-w-0 flex-wrap gap-2">
          {renderPrimary('flex-1 rounded-full bg-secondary text-secondary-foreground hover:bg-muted')}
          {canDownload && <PackageDownloadButton work={work} version={version} iconOnly={web || !!primaryLabel} className="rounded-full" />}
        </div>
      </aside>
    </div>
    {work.visibility === 'public' && work.state === 'active' && <RelatedWorks versionId={version.id} />}
    <Dialog open={infoOpen} onOpenChange={setInfoOpen}>
      <DialogContent className="max-h-[90dvh] grid-cols-1 gap-4 overflow-y-auto sm:max-w-3xl">
        <DialogHeader><DialogTitle>{t('exhibit.technical')}</DialogTitle><DialogDescription className="wrap-anywhere">{work.packageName || work.title} · {version.semver} · {workTypeLabel(t,work.kind,work.docSubtype)}</DialogDescription></DialogHeader>
        {statsText && <p className="text-xs text-muted-foreground" title={installsText ? t('analytics.installsDownloadedHint') : undefined}>{statsText}</p>}
        {hasPrereleaseAhead(work) && work.latestVersion && <Note title={t('common.prerelease')}>{t('detail.prereleaseNotice', { latest: work.latestVersion.semver, stable: versions.find(item => item.id === work.defaultVersionId)?.semver ?? version.semver })}</Note>}
        {!bundle && !collection && <section id="work-files" className="grid min-w-0 gap-3"><h2 className="font-semibold">{t('detail.files.title')}</h2><WorkFiles work={work} version={version} download={work.kind === 'doc'} /></section>}
        {collection && <CollectionCard work={work} version={version} />}
      <LicenseAndCopyright version={version} />
      <section id="work-requirements" tabIndex={-1} aria-labelledby="work-requirements-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-requirements-title">{t('detail.requirements.title')}</h2></CardTitle></CardHeader>
          <CardContent className="grid gap-3 text-sm">
            <p className="text-xs text-muted-foreground">{work.network || t('detail.requirements.noNetwork')}</p>
            {version.requirements.length ? <ul className="ml-5 grid list-disc gap-1">{version.requirements.map(item => <li key={item}>{item}</li>)}</ul> : <p className="text-muted-foreground">{t('detail.requirements.none')}</p>}
            <div className="grid gap-1 rounded-md border px-3 py-2 wrap-anywhere">
              <p>
                <span className="font-medium">{t('detail.requirements.source')}</span>
                {version.source ? [version.source.provider || version.source.type, version.source.author].filter(Boolean).join(' · ') : t('detail.requirements.sourceEmpty')}
              </p>
              {version.source?.url ? <a href={version.source.url} target="_blank" rel="nofollow noopener noreferrer" className="text-xs text-primary underline underline-offset-2">{version.source.url}</a> : null}
              {version.source?.ref || version.source?.commit || version.source?.path ? <p className="text-xs text-muted-foreground">{[version.source.ref, version.source.commit, version.source.path].filter(Boolean).join(' · ')}</p> : null}
              {version.source?.urlVisibleToOwner ? <p className="text-xs text-muted-foreground">{t('detail.requirements.sourceOwnerOnly', { url: version.source.urlVisibleToOwner })}</p> : null}
            </div>
          </CardContent>
        </Card>
      </section>
      <section id="work-versions" aria-label={t('detail.section.versions')} tabIndex={-1} className={sectionLayout}><VersionEvidence work={work} version={version} versions={versions} onSelectVersion={onVersionSelect} /></section>
      </DialogContent>
    </Dialog>
    <Dialog open={preflightOpen} onOpenChange={setPreflightOpen}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('detail.preflight.title')}</DialogTitle><DialogDescription>{t('detail.preflight.detail')}</DialogDescription></DialogHeader>
        <DialogFooter><Button variant="outline" onClick={() => setPreflightOpen(false)}>{t('common.cancel')}</Button><Button onClick={confirmPreflight}>{t('detail.preflight.confirm')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
    {overlay === 'install' ? <Acquire work={work} version={version} fixedLink={fixedLink} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'share' && work.visibility === 'public' ? <ShareDialog work={work} version={version} link={fixedLink} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'copy' && promptFile ? <PromptDialog work={work} version={version} filePath={promptFile.path} onClose={() => setOverlay(null)} /> : null}
    {overlay === 'fork' ? <Dialog open onOpenChange={open => { if (!open) setOverlay(null) }}><DialogContent>
      <DialogHeader><DialogTitle>{t('detail.fork.title')}</DialogTitle><DialogDescription>{t('detail.fork.description', { title: work.title, version: version.id })}</DialogDescription></DialogHeader>
      <p className="text-xs text-muted-foreground">{t('detail.license.license')}{t('common.colon')}{licenseSummary(t, version.license)}</p>
      <ActionStatus error={forkError ? new Error(forkError) : null} />
      <DialogFooter><Button variant="outline" onClick={() => setOverlay(null)}>{t('common.cancel')}</Button><Button onClick={() => void fork()} disabled={forkPending}>{forkPending ? t('detail.fork.creating') : t('detail.fork.create')}</Button></DialogFooter>
    </DialogContent></Dialog> : null}
    {overlay === 'report' && user && shouldOfferReport(work) ? <ReportDialog
      workId={work.id}
      workTitle={work.title}
      versionId={version.id}
      versions={versions}
      onClose={() => setOverlay(null)}
      onSubmitted={() => { setMessage(t('report.sentShort')); setOverlay(null); action.reset() }}
    /> : null}
  </>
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
  const [harness, setHarness] = useState<HandoffHarness>('Claude Code')
  const kind = handoffKind(work)
  const verb = kind === 'mcp' ? t('detail.acquire.verb.connect') : kind === 'plugin' ? t('detail.acquire.verb.get') : t('detail.acquire.verb.install')
  const text = handoffActionText(t, work, version, fixedLink, harness)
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

function ShareDialog({ work, version, link, onClose }: { work: WorkCard; version: VersionView; link: string; onClose: () => void }) {
  const { t } = useI18n()
  const ref = fixedPackageRef(work.packageName, version)
  return <Dialog open onOpenChange={open => { if (!open) onClose() }}><DialogContent className="max-h-[92dvh] grid-cols-1 overflow-y-auto wrap-anywhere">
    <DialogHeader>
      <DialogTitle>{t('detail.share.title')}</DialogTitle>
      <DialogDescription>{t('detail.share.detail', { title: work.title, version: `v${normalizeSemver(version.semver)}` })}</DialogDescription>
    </DialogHeader>
    <ShareCard work={work} version={version} link={link} />
    <div className="grid min-w-0 gap-2 text-xs">
      <span className="font-medium">{t('detail.share.label')}</span>
      <code className="select-all rounded-lg bg-muted p-2.5">{link}</code>
      {ref && <span className="select-all text-muted-foreground">{t('studio.slug.ref', { ref })}</span>}
    </div>
    <DialogFooter><ClipboardButton text={link} label={t('detail.share.action')} /></DialogFooter>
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
