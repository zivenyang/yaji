import { OutcomeLink, SourceCredits } from './work-credits'
import { WorkAbout } from './work-about'
import './work-detail.css'
import { CurationEditor } from './curate'
import { WorkAuthor, WorkDiscussion } from './work-social'
import { ShareCard } from './share-card'
import { CreationMethod, ReuseAction, useRecipe } from './creation'
import { RelatedWorks } from './related-works'
import { getRouteApi, Link, useRouter } from '@tanstack/react-router'
import { ChevronRight, Bookmark, Copy, Ellipsis, Flag, Pin, Heart, Maximize2, Share2, Activity, ExternalLink, BookHeart, ArrowLeft } from 'lucide-react'
import { lazy, Suspense, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults, Note } from '@/components/review-ui'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { api, ApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { hasPrereleaseAhead, selectFixedVersion, workVersionChannel } from '@/lib/api-mapping'
import { shouldOfferEmptyVersionBookmark, workActions, showsTopicsEntry } from '@/lib/work-actions'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { consumeViewReferrerSource } from '@/lib/view-source'
import { useI18n } from '@/lib/i18n-context'
import {
  appealStatusText, formatCheckText, moderationCategoryText, versionOptionLabel,
  versionStatusText, workTypeLabel,
} from '@/lib/labels'
import { normalizeSemver } from '@/lib/package-ref'
import { handoffActionText, handoffKind, type HandoffHarness } from '@/lib/handoff'
import { useAction, useApiQuery } from '@/lib/use-api'
import { canOpenImmersivePreview } from '@/lib/version-file'
import { WorkCover } from '@/components/work-cover'
import { PreviewStage } from './preview-stage'
import { experienceSearch } from '@/lib/experience'
import { WorkFiles } from './work-files'
import { ReportDialog } from './report-dialog'

const QualityDialog = lazy(() => import('./version-quality'))
const WorkInfo = lazy(() => import('./work-info'))
const workRoute = getRouteApi('/works/$workId')

type Overlay = 'install' | 'share' | 'report' | 'info' | 'history' | 'quality' | 'preflight'

export function WorkRoute() {
  const { workId } = workRoute.useParams()
  const { version } = workRoute.useSearch()
  const navigate = workRoute.useNavigate()
  return <WorkPage key={`${workId}:${version ?? 'default'}`} workId={workId} requested={version} onVersion={value => { void navigate({ search: previous => ({ version: value, topic: previous.topic }), state: previous => previous, replace: true, resetScroll: false }) }} />
}

function WorkPage({ workId, requested, onVersion }: { workId: string; requested?: string; onVersion: (version: string) => void }) {
  const { user } = useAuth()
  const { t, language } = useI18n()
  const navigate = workRoute.useNavigate()
  // 只在详情页入口消费一次导航来源；Issue/预览/Studio 的 getWork 不带统计头。
  const [viewSource] = useState<string | undefined>(() => consumeViewReferrerSource())
  const query = useApiQuery(['work', workId, requested, user?.id ?? 'guest'], async signal => {
    if (requested !== undefined && requested.trim() === '') throw new ApiError(400, 'invalid_version_query', t('detail.invalidVersionQuery'))
    return api.getWork(workId, requested || undefined, { trackView: true, referrerSource: viewSource, signal })
  })
  const view = query.data
  const selected = view ? selectFixedVersion(view, requested) : null
  const [versionRequest, setVersionRequest] = useState(0)
  // A visit only needs the pinned work. Unavailable versions need the list to recover.
  const needVersions = versionRequest > 0 || (!!view && (view.work.state === 'taken_down' || selected?.version?.status !== 'published'))
  const versionsQuery = useApiQuery(['work-versions', workId, user?.id, needVersions, versionRequest], async (signal) =>
    needVersions ? (await api.listWorkVersions(workId, signal)).items : [],
  )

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
  const versions = versionsQuery.loading || versionsQuery.error ? [] : versionsQuery.data ?? []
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
      {requested === undefined && work.state !== 'taken_down' && showsTopicsEntry(work) && <WorkDiscussion work={work} />}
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
  if (work.state !== 'taken_down' && version.status === 'published') {
    return (
      <PublishedWork
        work={work}
        version={version}
        versions={needVersions && !versionsQuery.loading && !versionsQuery.error ? versions : [currentSummary]}
        loadVersions={() => setVersionRequest(request => request + 1)}
        versionStatus={
          versionsQuery.error ? (
            <ErrorBlock error={versionsQuery.error} onRetry={versionsQuery.reload} />
          ) : versionsQuery.loading ? (
            <LoadingBlock />
          ) : null
        }
        onWorkUpdate={(patch) => query.setData((current) => ({ ...current, work: { ...current.work, ...patch } }))}
        onVersionSelect={onVersion}
      />
    )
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

function PublishedWork({
  work,
  version,
  versions,
  onWorkUpdate,
  onVersionSelect,
  loadVersions,
  versionStatus,
}: {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  loadVersions: () => void
  versionStatus: ReactNode
  onWorkUpdate: (patch: Partial<WorkCard>) => void
  onVersionSelect: (versionId: string) => void
}) {
  const { user, openLogin } = useAuth()
  const { t, language } = useI18n()
  const router = useRouter()
  const action = useAction()
  const [overlay, setOverlay] = useState<Overlay | null>(null)
  const recipe = useRecipe(work.id, version.id)
  const { example: selectedExample, version: currentVersion, part } = workRoute.useSearch()
  const [selectedFile, setSelectedFile] = useState(() =>
    currentVersion === version.id && part ? (version.files[part - 1]?.path ?? '') : '',
  )
  const changeExample = workRoute.useNavigate()
  const example = version.showcase?.examples?.length ? version.showcase : null
  const exampleIndex = selectedExample && example?.examples?.[selectedExample - 1] ? selectedExample - 1 : 0
  function setExampleIndex(index: number) {
    void changeExample({
      search: previous => ({ ...previous, version: currentVersion, example: index ? index + 1 : undefined, part: undefined }),
      replace: true,
      state: (prev) => prev,
      resetScroll: false,
    })
  }
  const link = router.buildLocation({
    to: '/works/$workId',
    params: { workId: work.id },
    search: experienceSearch(version, selectedFile, exampleIndex + 1),
  }).href
  const fixedLink = new URL(link, window.location.origin).href
  const actions = workActions(work, version, recipe.data, user?.id, selectedFile, exampleIndex)
  function authenticated(run: () => void) {
    if (user) run()
    else openLogin()
  }

  async function like() {
    authenticated(() => {
      void action.run(
        async () => {
          const result = await api.like(work.id)
          onWorkUpdate({ liked: result.liked, likes: result.count })
          return result
        },
        (result) =>
          result.liked ? t('detail.like.added', { count: result.count }) : t('detail.like.removed', { count: result.count }),
      )
    })
  }

  async function bookmark() {
    authenticated(() => {
      void action.run(
        async () => {
          if (work.bookmarked) {
            await api.unbookmark(work.id)
            onWorkUpdate({ bookmarked: false, stats: { ...work.stats, bookmarks: Math.max(0, work.stats.bookmarks - 1) } })
            return false
          }
          await api.bookmark(work.id)
          onWorkUpdate({ bookmarked: true, stats: { ...work.stats, bookmarks: work.stats.bookmarks + 1 } })
          return true
        },
        (result) => (result ? t('detail.bookmark.added') : t('detail.bookmark.removed')),
      )
    })
  }

  async function toggleRepresentative() {
    if (!actions.representative || !recipe.data) return
    const enabled = !recipe.data.picked
    const result = await action.run(
      () => api.setRepresentativeWork(work.id, version.id, enabled),
      t(enabled ? 'gallery.pinned' : 'gallery.unpinned'),
    )
    if (result) {
      recipe.setData((current) => ({ ...current, picked: result.enabled }))
    }
  }
  const stage = useRef<HTMLElement>(null)
  const web = version.preview?.kind === 'web' && canOpenImmersivePreview(version)
  const publicWork = work.visibility === 'public' && work.state === 'active'
  const canManage = user?.id === work.owner.id && work.visibility === 'public'
  const more = canManage || actions.report || web
  const close = () => setOverlay(null)
  const counts = new Intl.NumberFormat(language, { notation: 'compact', maximumFractionDigits: 1 })
  return (
    <>
      <div className="work-halo" aria-hidden="true">
        <WorkCover work={work} eager />
      </div>
      {work.state === 'archived' && <Note title={t('detail.archivedBadge')}>{t('detail.archivedNote')}</Note>}
      {version.prerelease && (
        <Note title={t('common.prerelease')}>{t('detail.prereleaseWarning', { version: version.semver })}</Note>
      )}
      <div className="work-layout">
        <div className="stage-area">
          <section ref={stage} id="work-preview" tabIndex={-1} aria-label={t('detail.preview.title')} className="work-stage">
            <PreviewStage
              work={work}
              version={version}
              selectedFile={selectedFile}
              onFile={setSelectedFile}
              exampleIndex={exampleIndex}
              onExample={setExampleIndex}
            />
          </section>
          <div className="stage-footer">
            <div className="work-identity">
              <h1>{work.title}</h1>
              <WorkAuthor work={work} />
            </div>
            <div className="stage-actions" aria-label={t('detail.action.aria')} role="group">
              {actions.like && (
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  title={t(work.liked ? 'detail.action.liked' : 'detail.action.like')}
                  aria-label={t(work.liked ? 'detail.action.liked' : 'detail.action.like')}
                  aria-pressed={work.liked}
                  disabled={action.pending}
                  onClick={like}
                >
                  <Heart className={work.liked ? 'fill-current text-rose-400' : ''} aria-hidden="true" />
                  <span className="social-label">{t(work.liked ? 'work.liked' : 'detail.action.like')}</span>
                  {work.likes > 0 && <span className="social-count">{counts.format(work.likes)}</span>}
                </Button>
              )}
              <Button
                type="button"
                size="sm"
                variant="secondary"
                title={t(work.bookmarked ? 'detail.action.unbookmarkAria' : 'detail.action.bookmarkAria')}
                aria-label={t(work.bookmarked ? 'detail.action.unbookmarkAria' : 'detail.action.bookmarkAria')}
                aria-pressed={work.bookmarked}
                disabled={action.pending}
                onClick={bookmark}
              >
                <Bookmark className={work.bookmarked ? 'fill-current' : ''} aria-hidden="true" />
                <span className="social-label">{t(work.bookmarked ? 'work.saved' : 'work.save')}</span>
                {work.stats.bookmarks > 0 && <span className="social-count">{counts.format(work.stats.bookmarks)}</span>}
              </Button>
              {actions.share && (
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  aria-label={t('detail.action.share')}
                  title={t('detail.action.share')}
                  onClick={() => setOverlay('share')}
                >
                  <Share2 aria-hidden="true" />
                  <span className="social-label">{t('detail.action.share')}</span>
                </Button>
              )}
              {document.fullscreenEnabled && (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="stage-fullscreen"
                  aria-label={t('view.fullscreen')}
                  title={t('view.fullscreen')}
                  onClick={() => void stage.current?.requestFullscreen().catch(() => action.setMessage(t('common.retry')))}
                >
                  <Maximize2 aria-hidden="true" />
                </Button>
              )}
              {more && (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button type="button" variant="ghost" size="icon" aria-label={t('detail.action.more')}>
                      <Ellipsis aria-hidden="true" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuGroup>
                      {web && (
                        <DropdownMenuItem asChild>
                          <Link
                            to="/preview/$workId"
                            params={{ workId: work.id }}
                            search={{ version: version.id }}
                            target="_blank"
                            rel="noopener noreferrer"
                          >
                            <ExternalLink />
                            {t('preview.openNewWindow')}
                          </Link>
                        </DropdownMenuItem>
                      )}
                      {actions.representative && (
                        <DropdownMenuItem disabled={action.pending} onSelect={() => void toggleRepresentative()}>
                          <Pin />
                          {t(recipe.data?.picked ? 'gallery.unpin' : 'gallery.pin')}
                        </DropdownMenuItem>
                      )}
                      {canManage && (
                        <DropdownMenuItem asChild>
                          <Link to="/studio/impact" search={{ workId: work.id }}>
                            <Activity />
                            {t('impact.title')}
                          </Link>
                        </DropdownMenuItem>
                      )}
                      {actions.report && (
                        <DropdownMenuItem
                          onSelect={() =>
                            authenticated(() => {
                              loadVersions()
                              setOverlay('report')
                            })
                          }
                        >
                          <Flag />
                          {t('detail.action.report')}
                        </DropdownMenuItem>
                      )}
                    </DropdownMenuGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </div>
          </div>
          <ActionStatus message={action.message} error={action.error} className="work-response" />
        </div>
        <aside className="work-rail" aria-label={t('exhibit.about')}>
          <WorkAbout
            work={work}
            version={version}
            versions={versions}
            loadVersions={loadVersions}
            versionStatus={versionStatus}
            onVersionSelect={onVersionSelect}
          />
          <button type="button" className="info-link" aria-haspopup="dialog" onClick={() => {
            loadVersions()
            setOverlay('quality')
          }}>
            <span className="font-semibold text-foreground">{t('quality.title')}</span>
            <span className="ml-auto text-xs">{t('quality.compare')}</span>
            <ChevronRight className="!ml-0" aria-hidden="true" />
          </button>
          {actions.reuse && <ReuseAction target={actions.reuse} />}
          {recipe.error && (
            <button className="text-left text-xs text-muted-foreground hover:underline" onClick={recipe.reload}>
              {t('creation.methodError')} · {t('common.retry')}
            </button>
          )}
          {showsTopicsEntry(work) && <WorkDiscussion work={work} version={version} />}
          {recipe.data && <SourceCredits items={recipe.data.sources} />}
          {publicWork && recipe.data && <OutcomeLink items={recipe.data.examples} />}
          <div className="work-tools">
            <CreationMethod recipe={recipe.data} version={version} />
            <button
              className="info-link"
              type="button"
              onClick={() => {
                loadVersions()
                setOverlay('info')
              }}
            >
              {t('exhibit.technical')}
              <ChevronRight aria-hidden="true" />
            </button>
          </div>
        </aside>
      </div>
      {publicWork && <RelatedWorks key={version.id} versionId={version.id} recipe={recipe.data} />}
      {(overlay === 'info' || overlay === 'history' || overlay === 'quality') && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) close()
          }}
        >
          <Suspense
            fallback={
              <DialogContent>
                <DialogTitle>{t(overlay === 'quality' ? 'quality.title' : 'exhibit.technical')}</DialogTitle>
                <DialogDescription>{t('common.loading')}</DialogDescription>
              </DialogContent>
            }
          >
            {overlay === 'quality' ? (
              <QualityDialog key={user?.id ?? 'guest'} work={work} version={version} versions={versions}
                versionStatus={versionStatus} onVersionSelect={onVersionSelect} loadVersions={loadVersions}
                onDetails={() => { loadVersions(); setOverlay('history') }} />
            ) : (
              <WorkInfo
                showHistory={overlay === 'history'}
                work={work}
                version={version}
                versions={versions}
                versionStatus={versionStatus}
                loadVersions={loadVersions}
                onVersionSelect={onVersionSelect}
                onAcquire={current => {
                  onWorkUpdate(current)
                  setOverlay(version.prerelease ? 'preflight' : 'install')
                }}
              />
            )}
          </Suspense>
        </Dialog>
      )}
      <Dialog
        open={overlay === 'preflight'}
        onOpenChange={(open) => {
          if (!open) close()
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('detail.preflight.title')}</DialogTitle>
            <DialogDescription>{t('detail.preflight.detail')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => { loadVersions(); setOverlay('info') }}>
              {t('common.cancel')}
            </Button>
            <Button onClick={() => setOverlay('install')}>{t('detail.preflight.confirm')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {overlay === 'install' ? (
        <Acquire work={work} version={version} fixedLink={fixedLink} onClose={() => setOverlay(null)} />
      ) : null}
      {overlay === 'share' && actions.share ? (
        <ShareDialog
          work={work}
          version={version}
          link={fixedLink}
          recommend={actions.recommend}
          onClose={close}
          onRecommended={(enabled) => {
            action.reset()
            action.setMessage(t(enabled ? 'exhibit.curated' : 'exhibit.removed'))
            close()
          }}
        />
      ) : null}
      {overlay === 'report' && user && actions.report ? (
        <ReportDialog
          workId={work.id}
          workTitle={work.title}
          versionId={version.id}
          versions={versions}
          onClose={() => setOverlay(null)}
          onSubmitted={() => {
            action.reset()
            action.setMessage(t('report.sentShort'))
            setOverlay(null)
          }}
        />
      ) : null}
    </>
  )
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

function ShareDialog({
  work,
  version,
  link,
  recommend,
  onRecommended,
  onClose,
}: {
  recommend: boolean
  onRecommended: (active: boolean) => void
  work: WorkCard
  version: VersionView
  link: string
  onClose: () => void
}) {
  const { t } = useI18n()
  const [curating, setCurating] = useState(false)
  if (recommend && curating)
    return (
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) onClose()
        }}
      >
        <DialogContent className="max-h-[90dvh] overflow-y-auto rounded-2xl">
          <DialogHeader>
            <button
              type="button"
              className="flex w-fit items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground"
              onClick={() => setCurating(false)}
            >
              <ArrowLeft className="size-4" />
              {t('detail.share.title')}
            </button>
            <DialogTitle className="wrap-anywhere">{work.title}</DialogTitle>
            <DialogDescription>{t('exhibit.curationHint')}</DialogDescription>
          </DialogHeader>
          <CurationEditor version={version.id} done={onRecommended} />
        </DialogContent>
      </Dialog>
    )
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent className="max-h-[92dvh] grid-cols-1 overflow-y-auto wrap-anywhere">
        <DialogHeader>
          <DialogTitle>{t('detail.share.title')}</DialogTitle>
          <DialogDescription>
            {t('detail.share.detail', { title: work.title, version: `v${normalizeSemver(version.semver)}` })}
          </DialogDescription>
        </DialogHeader>
        <ShareCard work={work} version={version} link={link} />
        <div className="grid min-w-0 gap-2 text-xs">
          <span className="font-medium">{t('detail.share.label')}</span>
          <code className="select-all rounded-lg bg-muted p-2.5">{link}</code>
        </div>
        <DialogFooter className="flex-wrap items-center sm:justify-between">
          {recommend && (
            <Button variant="secondary" type="button" onClick={() => setCurating(true)}>
              <BookHeart />
              {t('exhibit.curate')}
            </Button>
          )}
          <ClipboardButton text={link} label={t('detail.share.action')} />
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function ClipboardButton({ text, label }: { text: string; label: string }) {
  const { t } = useI18n()
  const [status, setStatus] = useState<'copied' | 'fallback' | null>(null)
  return <div className="grid justify-items-end gap-1">
    <Button type="button" onClick={async () => { try { await navigator.clipboard.writeText(text); setStatus('copied') } catch { setStatus('fallback') } }}><Copy data-icon="inline-start" aria-hidden="true" />{label}</Button>
    {status ? <p role="status" className="text-xs text-muted-foreground">{status === 'copied' ? t('common.copied') : t('common.copyFailed')}</p> : null}
  </div>
}
