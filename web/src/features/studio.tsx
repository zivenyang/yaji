import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, ArrowUpRight, CalendarDays, ChartNoAxesColumn, Check, ChevronRight, Copy, Ellipsis, ExternalLink, FileText, FolderUp, GitBranch, Globe2, ImagePlus, Lock, Package, Plus, Search, Sparkles, Upload, X } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, ErrorDetails, FormError, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { NoResults, Note, PageHeading } from '@/components/review-ui'
import { WorkCover, workKindIcons } from '@/components/work-cover'
import { WorkFiles } from './work-files'
import { WorkPreview } from './preview-sample'
import { WorkTagBadges, WorkTagInput } from '@/components/work-tags'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { api, ApiError } from '@/lib/api'
import { ownPendingApprovals, showsApprovalQueue } from '@/lib/approval-visibility'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type {
  CopyrightDeclaration, DocSubtype, Issue, LegalDetection, LicenseDeclaration, Report, User, VersionSummary,
  VersionUploadResult, VersionView, WorkCard, WorkKind,
} from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { creatableWorkKinds, parseWorkTags, type WorkKind as DomainWorkKind } from '@/lib/domain'
import type { Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import {
  approvalStatusText, confidenceText, copyrightSummary, describeVersionTimeText, displayDateTime,
  issueStateReasonText, issueStateText, kindSourceText, kindStatusText, licenseSourceText, licenseSummary,
  reportCategoryText, reportStatusText, validateWorkTagsText, versionStatusText, workTypeLabel,
} from '@/lib/labels'
import { isWorkOwner } from '@/lib/api-mapping'
import { buildLegalDefaults, legalDefaultsForm, type LegalDefaultsForm } from '@/lib/legal-defaults'
import { localizeLegalWarning, sanitizeCopyright, visibleCopyrightNotices } from '@/lib/legal-display'
import { legalDetectionForTarget, selectLegalTargetId } from '@/lib/studio-legal'
import { fixedPackageRef, isPrereleaseSemver, packageSlug, validateSlugInput } from '@/lib/package-ref'
import { publishSuccessMessage } from '@/lib/publish-message'
import { createStoreZip, filesToZipEntries } from '@/lib/zip-store'
import { listStoredUploads, localStorageUploadStore, MULTIPART_PART_SIZE, planUpload, uploadStoreKey, uploadZipMultipart, type StoredUpload, type UploadProgress } from '@/lib/multipart-upload'
import { useAction, useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'

const studioRoute = getRouteApi('/studio')
const studioWorkRoute = getRouteApi('/studio/works/$workId')
const studioNewVersionRoute = getRouteApi('/studio/works/$workId/versions/new')
const studioVersionRoute = getRouteApi('/studio/works/$workId/versions/$versionId')
const kindEntries = [...creatableWorkKinds] as DomainWorkKind[]

export function StudioPage() {
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <div className="grid gap-4">
    <PageHeading category={t('studio.category')} title={t('studio.title')} description={t('studio.description')} />
    <LoginRequired title={t('studio.loginTitle')} detail={t('studio.loginDetail')} />
  </div>
  return <StudioContent user={user} />
}

function StudioContent({ user }: { user: User }) {
  const { t } = useI18n()
  const { instance } = useAuth()
  const search = studioRoute.useSearch()
  const navigate = studioRoute.useNavigate()
  const [createOpen, setCreateOpen] = useState(search.create === '1')
  const [showArchived, setShowArchived] = useState(false)
  useEffect(() => { if (search.create === '1') setCreateOpen(true) }, [search.create])
  const worksQuery = useApiQuery(['me-works', user.id], () => api.meWorks())
  // 待办 = 我维护作品上的 Issues（role=owner）；我提交的 = 我创建的 Issues + 举报。
  const todoQuery = useApiQuery(['my-issues-owner', user.id], () => api.allMyIssues('owner'))
  const authoredQuery = useApiQuery(['my-issues-author', user.id], () => api.allMyIssues('author'))
  const reportsQuery = useApiQuery(['my-reports', user.id], () => api.allMyReports())

  function closeCreate() {
    setCreateOpen(false)
    if (search.create === '1') void navigate({ search: {}, replace: true })
  }

  const works = worksQuery.data?.items ?? []
  const activeWorks = works.filter(work => work.state !== 'archived')
  const archivedWorks = works.filter(work => work.state === 'archived')
  const displayedWorks = showArchived ? archivedWorks : activeWorks
  const todoItems = (todoQuery.data?.items ?? []).filter(issue => issue.state === 'open')
  const authoredItems = authoredQuery.data?.items ?? []
  const reportItems = reportsQuery.data?.items ?? []
  const submittedCount = authoredItems.length + reportItems.length
  const publicCount = activeWorks.filter(work => work.visibility === 'public').length
  useEffect(() => { if (showArchived && archivedWorks.length === 0) setShowArchived(false) }, [showArchived, archivedWorks.length])

  return <div className="grid gap-5">
    <header className="flex flex-wrap items-end justify-between gap-3">
      <h1 className="text-2xl font-semibold tracking-tight">{t('studio.title')}</h1>
      <div className="flex flex-wrap items-center gap-2">
        <Button asChild variant="outline"><Link to="/studio/analytics" search={{}}><ChartNoAxesColumn data-icon="inline-start" aria-hidden="true" />{t('analytics.enter')}</Link></Button>
        <Button type="button" onClick={() => setCreateOpen(true)}><Plus data-icon="inline-start" aria-hidden="true" />{t('studio.newWork')}</Button>
      </div>
    </header>

    <dl className="grid grid-cols-2 gap-2 sm:grid-cols-4">
      <StudioStat label={t('studio.stats.works')} value={worksQuery.loading || worksQuery.error ? null : works.length} />
      <StudioStat label={t('studio.stats.public')} value={worksQuery.loading || worksQuery.error ? null : publicCount} />
      <StudioStat label={t('studio.stats.private')} value={worksQuery.loading || worksQuery.error ? null : activeWorks.length - publicCount} />
      <StudioStat label={t('studio.stats.todo')} value={todoQuery.loading || todoQuery.error ? null : todoItems.length} />
    </dl>

    {showsApprovalQueue(instance.publishReview) ? <OwnPendingApprovals userId={user.id} /> : null}

    <Tabs defaultValue="works">
      <TabsList aria-label={t('studio.tabsLabel')} className="h-auto max-w-full flex-wrap justify-start">
        <TabsTrigger value="works" className="gap-1.5">{t('studio.tab.works')}<span className="text-xs text-muted-foreground tabular-nums">{works.length}</span></TabsTrigger>
        <TabsTrigger value="todo" className="gap-1.5">{t('studio.tab.todo')}<span className="text-xs text-muted-foreground tabular-nums">{todoItems.length}</span></TabsTrigger>
        <TabsTrigger value="submitted" className="gap-1.5">{t('studio.tab.submitted')}<span className="text-xs text-muted-foreground tabular-nums">{submittedCount}</span></TabsTrigger>
      </TabsList>
      <TabsContent value="works" className="grid gap-3">
        {archivedWorks.length ? <div role="group" aria-label={t('studio.tab.works')} className="inline-flex justify-self-start rounded-lg border bg-muted/40 p-0.5">
          <Button type="button" size="xs" variant={!showArchived ? 'secondary' : 'ghost'} onClick={() => setShowArchived(false)}>{t('studio.works.active')} <span className="tabular-nums">{activeWorks.length}</span></Button>
          <Button type="button" size="xs" variant={showArchived ? 'secondary' : 'ghost'} onClick={() => setShowArchived(true)}>{t('studio.works.archived')} <span className="tabular-nums">{archivedWorks.length}</span></Button>
        </div> : null}
        {worksQuery.loading ? <LoadingBlock label={t('studio.works.loading')} />
          : worksQuery.error ? <ErrorBlock error={worksQuery.error} title={t('studio.works.failed')} onRetry={worksQuery.reload} />
            : displayedWorks.length ? <ul className="grid grid-cols-1 items-stretch gap-3 min-[20rem]:grid-cols-2 lg:gap-4 xl:grid-cols-3">
              {displayedWorks.map(work => <li key={work.id} className="min-w-0"><StudioWorkCard work={work} /></li>)}
            </ul>
              : <NoResults title={showArchived ? t('studio.works.emptyArchivedTitle') : archivedWorks.length ? t('studio.works.emptyActiveTitle') : t('studio.works.emptyTitle')} detail={showArchived ? t('studio.works.emptyArchivedDetail') : archivedWorks.length ? t('studio.works.emptyActiveDetail') : t('studio.works.emptyDetail')} />}
      </TabsContent>
      <TabsContent value="todo" className="grid gap-3">
        {todoQuery.loading ? <LoadingBlock label={t('studio.todo.loading')} />
          : todoQuery.error ? <ErrorBlock error={todoQuery.error} title={t('studio.todo.failed')} onRetry={todoQuery.reload} />
            : todoItems.length ? <div className="grid gap-3"><p className="text-xs text-muted-foreground">{t('studio.todo.description')}</p>{todoItems.map(issue => <StudioIssueRow key={issue.id} issue={issue} mode="todo" />)}</div>
              : <NoResults title={t('studio.todo.emptyTitle')} detail={t('studio.todo.emptyDetail')} />}
      </TabsContent>
      <TabsContent value="submitted" className="grid gap-4">
        <section className="grid gap-2">
          <h2 className="text-base font-semibold">{t('studio.submitted.issuesTitle')} <span className="text-sm font-normal text-muted-foreground tabular-nums">{authoredItems.length}</span></h2>
          {authoredQuery.loading ? <LoadingBlock label={t('studio.submitted.issuesLoading')} />
            : authoredQuery.error ? <ErrorBlock error={authoredQuery.error} title={t('studio.submitted.issuesFailed')} onRetry={authoredQuery.reload} />
              : authoredItems.length ? authoredItems.map(issue => <StudioIssueRow key={issue.id} issue={issue} mode="submitted" />)
                : <NoResults title={t('studio.submitted.issuesEmptyTitle')} detail={t('studio.submitted.issuesEmptyDetail')} />}
        </section>
        <section className="grid gap-2">
          <h2 className="text-base font-semibold">{t('studio.submitted.reportsTitle')} <span className="text-sm font-normal text-muted-foreground tabular-nums">{reportItems.length}</span></h2>
          {reportsQuery.loading ? <LoadingBlock label={t('studio.submitted.reportsLoading')} />
            : reportsQuery.error ? <ErrorBlock error={reportsQuery.error} title={t('studio.submitted.reportsFailed')} onRetry={reportsQuery.reload} />
              : reportItems.length ? reportItems.map(report => <SubmittedReportCard key={report.id} report={report} />)
                : <NoResults title={t('studio.submitted.reportsEmptyTitle')} detail={t('studio.submitted.reportsEmptyDetail')} />}
        </section>
      </TabsContent>
    </Tabs>
    <CreateWorkDialog open={createOpen} onClose={closeCreate} />
  </div>
}

function OwnPendingApprovals({ userId }: { userId: string }) {
  const { t, language } = useI18n()
  const query = useApiQuery(['my-approvals', userId], () => api.approvals('pending'))
  const own = ownPendingApprovals(query.data?.items ?? [], userId)
  if (!own.length) return null
  return <Card>
    <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
      <CardTitle className="text-base">{t('studio.approvals.title')} <Badge variant="secondary">{own.length}</Badge></CardTitle>
      <Button type="button" size="xs" variant="outline" onClick={query.reload}>{t('studio.approvals.refresh')}</Button>
    </CardHeader>
    <CardContent className="grid gap-2">
      <p className="text-xs text-muted-foreground">{t('studio.approvals.description')}</p>
      {own.map(approval => <div key={approval.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm">
        <span className="font-medium">{t('admin.approvalAction.work.publish')}</span>
        <Badge variant="outline">{approvalStatusText(t, approval.status)}</Badge>
        <span className="ml-auto text-xs text-muted-foreground">{displayDateTime(t, language, approval.createdAt)}</span>
      </div>)}
    </CardContent>
  </Card>
}

function StudioStat({ label, value }: { label: string; value: number | null }) {
  return <div className="rounded-lg border bg-card px-3 py-2">
    <dt className="text-xs text-muted-foreground">{label}</dt>
    <dd className="mt-0.5 text-lg font-semibold tabular-nums">{value === null ? '—' : value}</dd>
  </div>
}

function channelLabel(t: Translate, work: WorkCard): string {
  if (work.defaultVersionId) return t('studio.work.channel.stable')
  if (work.latestVersion?.prerelease) return t('studio.work.channel.prereleaseOnly')
  if (work.latestVersion) return t('studio.work.channel.stable')
  return t('studio.work.channel.none')
}

function StudioWorkCard({ work }: { work: WorkCard }) {
  const { t } = useI18n()
  const visibility = work.visibility === 'public' ? t('visibility.public') : t('visibility.private')
  return <Link to="/studio/works/$workId" params={{ workId: work.id }} className="group block h-full min-w-0 overflow-hidden rounded-xl border bg-card transition-colors hover:border-foreground/25 focus-visible:outline-2 focus-visible:outline-ring">
    <div className="relative">
      <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} />
      <Badge variant={work.visibility === 'public' ? 'secondary' : 'outline'} className="absolute top-2 left-2 bg-background/90 shadow-sm">{visibility}</Badge>
      {work.state !== 'active' ? <Badge variant={work.state === 'taken_down' ? 'destructive' : 'outline'} className={cn('absolute top-2 right-2 shadow-sm', work.state === 'taken_down' ? 'bg-destructive text-white' : 'bg-background/90')}>{work.state === 'taken_down' ? t('common.takenDown') : t('studio.archived')}</Badge> : null}
      {work.draftVersionCount > 0 ? <Badge variant="outline" className="absolute bottom-2 left-2 border-amber-500/40 bg-background/90 text-amber-700 shadow-sm dark:text-amber-300">{t('studio.work.draftCount', { count: work.draftVersionCount })}</Badge> : null}
    </div>
    <div className="flex min-w-0 flex-col gap-2 p-3">
      <h2 className="line-clamp-2 text-[15px] leading-5 font-semibold tracking-tight wrap-break-word">{work.title}</h2>
      <p className="text-xs text-muted-foreground">{workTypeLabel(t, work.kind, work.docSubtype)} · {channelLabel(t, work)}</p>
      {work.tags.length ? <WorkTagBadges tags={work.tags} limit={2} variant="secondary" compact /> : null}
      <div className="mt-auto flex items-center justify-between gap-2 pt-1 text-xs text-muted-foreground">
        <span>{t('studio.work.maintain')}</span><ArrowUpRight className="size-4 transition-transform group-hover:-translate-y-0.5 group-hover:translate-x-0.5" aria-hidden="true" />
      </div>
    </div>
  </Link>
}

function VisibilityActions({ work, onChanged }: { work: WorkCard; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [approvalId, setApprovalId] = useState<string | null>(null)
  const [confirmPrivate, setConfirmPrivate] = useState(false)

  async function change(visibility: 'public' | 'private') {
    const result = await action.run(() => api.setVisibility(work.id, visibility))
    if (!result) return
    if (result.approvalRequired) {
      // manual 模式才可能出现；auto 模式服务端直接返回 200。
      setApprovalId(result.approvalId)
      action.setMessage(t('studio.visibility.approvalRequired', { id: result.approvalId ?? t('studio.visibility.approvalIdFallback') }))
      onChanged()
      return
    }
    setApprovalId(null)
    action.setMessage(visibility === 'public' ? t('studio.visibility.publicDone') : t('studio.visibility.privateDone'))
    onChanged()
  }

  return <div className="grid gap-2">
    <div className="flex flex-wrap items-center gap-2">
      <Badge variant="outline">{work.visibility === 'public' ? t('studio.visibility.public') : t('studio.visibility.private')}</Badge>
      {work.visibility === 'private'
        ? <Button type="button" size="sm" variant="outline" disabled={action.pending} onClick={() => void change('public')}>{t('studio.visibility.requestPublic')}</Button>
        : <Button type="button" size="sm" variant="ghost" disabled={action.pending} onClick={() => setConfirmPrivate(true)}>{t('studio.visibility.makePrivate')}</Button>}
    </div>
    {approvalId ? <p className="text-xs text-muted-foreground wrap-anywhere">{t('studio.visibility.pendingNote')}</p> : null}
    <ActionStatus message={action.message} error={action.error} />
    <Dialog open={confirmPrivate} onOpenChange={setConfirmPrivate}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('studio.visibility.confirmTitle')}</DialogTitle><DialogDescription>{t('studio.visibility.confirmDetail')}</DialogDescription></DialogHeader>
        <DialogFooter><Button variant="outline" onClick={() => setConfirmPrivate(false)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={action.pending} onClick={() => { setConfirmPrivate(false); void change('private') }}>{t('studio.visibility.makePrivate')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
}

/** Create a work; the cover belongs to the work card, not to a version. */
function CreateWorkDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const navigate = studioRoute.useNavigate()
  const action = useAction()
  const [title, setTitle] = useState('')
  const [summary, setSummary] = useState('')
  const [tagInput, setTagInput] = useState('')
  const [cover, setCover] = useState('notes')
  const [coverFile, setCoverFile] = useState<File | null>(null)
  const [localCover, setLocalCover] = useState<string | null>(null)
  const [fieldError, setFieldError] = useState('')
  const tags = parseWorkTags(tagInput)
  const tagError = validateWorkTagsText(t, tags)
  useEffect(() => {
    if (!coverFile) { setLocalCover(null); return }
    const url = URL.createObjectURL(coverFile)
    setLocalCover(url)
    return () => URL.revokeObjectURL(url)
  }, [coverFile])
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const cleanTitle = title.trim()
    if (!cleanTitle) { setFieldError(t('studio.create.titleRequired')); return }
    const work = await action.run(() => api.createWork({ title: cleanTitle, summary: summary.trim(), tags, cover, allowFork: false }))
    if (!work) return
    if (coverFile) {
      await action.run(() => api.uploadWorkCover(work.id, coverFile), t('studio.cover.uploaded'))
    }
    setTitle('')
    setSummary('')
    setTagInput('')
    setCover('notes')
    setCoverFile(null)
    setFieldError('')
    onClose()
    void navigate({ to: '/studio/works/$workId', params: { workId: work.id } })
  }
  function close() {
    setTitle('')
    setSummary('')
    setTagInput('')
    setCover('notes')
    setCoverFile(null)
    setFieldError('')
    action.reset()
    onClose()
  }
  return <Dialog open={open} onOpenChange={value => { if (!value) close() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto p-0 sm:max-w-4xl">
      <div className="grid md:grid-cols-[minmax(0,0.82fr)_minmax(0,1.18fr)]">
        <aside className="hidden border-r bg-muted/30 p-6 md:block">
          <div className="sticky top-6 grid gap-4">
            <CoverPreview kind={null} cover={coverFile ? 'upload:preview' : cover} src={localCover} title={title} summary={summary} tags={tags} />
            <div className="flex flex-wrap gap-2">
              <Badge variant="secondary"><Lock className="size-3" aria-hidden="true" />{t('studio.create.privateBadge')}</Badge>
              <Badge variant="outline"><Sparkles className="size-3" aria-hidden="true" />{t('studio.create.kindPending')}</Badge>
            </div>
          </div>
        </aside>
        <div className="p-5 sm:p-6">
          <DialogHeader><DialogTitle>{t('studio.create.title')}</DialogTitle></DialogHeader>
          <form onSubmit={submit} className="mt-5 grid gap-4">
            <div className="md:hidden"><CoverPreview kind={null} cover={coverFile ? 'upload:preview' : cover} src={localCover} title={title} summary={summary} tags={tags} /></div>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="new-title">{t('studio.create.titleLabel')}</FieldLabel>
                <Input id="new-title" name="title" maxLength={80} required autoFocus value={title} placeholder={t('studio.create.titlePlaceholder')} onChange={event => setTitle(event.target.value)} />
              </Field>
              <Field>
                <FieldLabel htmlFor="new-summary">{t('studio.create.summaryLabel')}</FieldLabel>
                <Textarea id="new-summary" name="summary" maxLength={400} rows={3} value={summary} placeholder={t('studio.create.summaryPlaceholder')} onChange={event => setSummary(event.target.value)} />
              </Field>
              <WorkTagInput value={tagInput} count={tags.length} error={tagError} onChange={setTagInput} />
              <Field>
                <FieldLabel>{t('studio.cover.title')}</FieldLabel>
                <CoverGallery value={cover} title={title} kind={null} src={localCover} uploadSelected={!!coverFile} onSelect={key => { setCoverFile(null); setCover(key) }} onUpload={setCoverFile} />
              </Field>
            </FieldGroup>
            <ActionStatus message={action.message} error={action.error} />
            <FormError message={fieldError} />
            <DialogFooter className="border-t pt-4">
              <Button type="button" variant="outline" onClick={close}>{t('common.cancel')}</Button>
              <Button type="submit" disabled={action.pending || !!tagError}>{action.pending ? t('studio.create.creating') : t('studio.create.submit')}</Button>
            </DialogFooter>
          </form>
        </div>
      </div>
    </DialogContent>
  </Dialog>
}

const coverTemplateKeys = ['notes', 'ridge', 'city', 'atlas', 'letters', 'mapkit', 'connector', 'tide', 'spectrum'] as const
const coverOptionKeys = [...coverTemplateKeys, 'title'] as const
type CoverOptionKey = (typeof coverOptionKeys)[number]

const versionStatusBorder: Record<string, string> = {
  ready: 'border-l-amber-500',
  published: 'border-l-emerald-500',
  withdrawn: 'border-l-zinc-400',
  quarantined: 'border-l-destructive',
}

function coverTemplateLabel(t: Translate, key: CoverOptionKey): string {
  return t(`studio.cover.template.${key}`)
}

/** Visual cover preview used by create/edit dialogs. */
function CoverPreview({ kind, cover, src, title, summary, tags }: {
  kind: WorkKind | null
  cover: string
  src?: string | null
  title: string
  summary?: string
  tags?: string[]
}) {
  const { t } = useI18n()
  return <div className="grid gap-3">
    <p className="text-[11px] font-medium tracking-wide text-muted-foreground uppercase">{t('studio.cover.preview')}</p>
    <div className="overflow-hidden rounded-xl border bg-muted shadow-sm">
      <WorkCover kind={kind} cover={cover} src={src} title={title} eager className="w-full" />
    </div>
    <div className="grid gap-1">
      <p className="line-clamp-2 text-base font-semibold tracking-tight">{title.trim() || t('studio.cover.previewTitle')}</p>
      {tags?.length ? <div className="flex flex-wrap gap-1.5">{tags.slice(0, 3).map(tag => <span key={tag} className="rounded-full bg-muted px-2 py-0.5 text-[11px] text-muted-foreground">{tag}</span>)}</div> : null}
      {summary?.trim() ? <p className="mt-1 line-clamp-3 text-sm leading-relaxed text-muted-foreground">{summary.trim()}</p> : null}
    </div>
  </div>
}

/** A visual grid: template covers, generated title cover, and optional upload tile. */
function CoverGallery({ value, title, kind, src, disabled = false, uploadSelected = false, onSelect, onUpload }: {
  value: string
  title: string
  kind: WorkKind | null
  src?: string | null
  disabled?: boolean
  uploadSelected?: boolean
  onSelect: (key: string) => void
  onUpload?: (file: File) => void
}) {
  const { t } = useI18n()
  const inputRef = useRef<HTMLInputElement>(null)
  const uploaded = uploadSelected || value.startsWith('upload:')
  return <div className="grid gap-2">
    <div className="grid grid-cols-3 gap-2 sm:grid-cols-5">
      {coverOptionKeys.map(key => {
        const selected = value === key && !uploadSelected
        const label = coverTemplateLabel(t, key)
        return <button
          key={key}
          type="button"
          aria-pressed={selected}
          aria-label={t('studio.cover.select', { name: label })}
          disabled={disabled}
          onClick={() => onSelect(key)}
          className={cn('group relative overflow-hidden rounded-lg border text-left transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60', selected ? 'border-foreground ring-2 ring-foreground ring-offset-2 ring-offset-background' : 'border-border hover:-translate-y-0.5 hover:border-foreground/40 hover:shadow-sm')}
        >
          <WorkCover kind={kind} cover={key} src={key === 'title' ? null : src} title={title} className="w-full" />
          <span className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/40 to-transparent px-2 pb-1.5 pt-5 text-[11px] font-medium text-white">{label}</span>
          {selected ? <span className="absolute right-1.5 top-1.5 grid size-5 place-items-center rounded-full bg-white text-black shadow"><Check className="size-3" aria-hidden="true" /></span> : null}
        </button>
      })}
    </div>
    {onUpload ? <button
      type="button"
      aria-pressed={uploaded}
      aria-label={t('studio.cover.upload')}
      disabled={disabled}
      onClick={() => inputRef.current?.click()}
      className={cn('flex h-10 items-center justify-center gap-2 rounded-lg border border-dashed text-xs font-medium transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60', uploaded ? 'border-foreground bg-muted/60' : 'border-border text-muted-foreground hover:border-foreground/40 hover:bg-muted/50')}
    >
      {uploaded && src ? <img src={src} alt="" className="size-6 rounded object-cover" /> : <ImagePlus className="size-4" aria-hidden="true" />}
      {uploaded ? t('studio.cover.replaceUpload') : t('studio.cover.uploadTile')}
      {uploaded ? <Check className="size-3.5" aria-hidden="true" /> : null}
    </button> : null}
    {onUpload ? <input ref={inputRef} type="file" accept="image/png,image/jpeg,image/gif" className="sr-only" onChange={event => { const file = event.target.files?.[0]; if (file) onUpload(file); event.target.value = '' }} /> : null}
  </div>
}

export function StudioWorkRoute() {
  const { workId } = studioWorkRoute.useParams()
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <LoginRequired title={t('studio.upload.loginTitle')} detail={t('studio.upload.loginDetail')} />
  return <WorkStudioContent workId={workId} user={user} />
}

function WorkStudioContent({ workId, user }: { workId: string; user: User }) {
  const { t, language } = useI18n()
  const navigate = studioWorkRoute.useNavigate()
  const workQuery = useApiQuery(['studio-work', workId, user.id], () => api.getWork(workId))
  const versionsQuery = useApiQuery(['studio-versions', workId], () => api.listWorkVersions(workId))
  const [filter, setFilter] = useState<'all' | 'published' | 'ready' | 'withdrawn'>('all')
  const [versionSearch, setVersionSearch] = useState('')
  const [infoOpen, setInfoOpen] = useState(false)
  const [archiveConfirm, setArchiveConfirm] = useState(false)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [deleteTitle, setDeleteTitle] = useState('')
  const lifecycle = useAction()

  if (workQuery.loading && !workQuery.data) return <div className="grid gap-4"><LoadingBlock label={t('studio.upload.loadingWork')} /></div>
  if (workQuery.error && !workQuery.data) {
    if (workQuery.error.status === 404) return <NoResults title={t('studio.upload.notFoundTitle')} detail={t('studio.upload.notFoundDetail')} />
    return <div className="grid gap-4"><ErrorBlock error={workQuery.error} title={t('detail.loadFailed')} onRetry={workQuery.reload} /></div>
  }
  const work = workQuery.data?.work
  if (!work) return <LoadingBlock />
  const currentWork = work
  const archivedWork = work.state === 'archived'
  if (!work.capabilities.canEdit && !(archivedWork && isWorkOwner(work, user))) return <div className="grid gap-4"><NoResults title={t('studio.upload.noPermissionTitle')} detail={t('studio.upload.noPermissionDetail')} /><Button asChild variant="outline" className="justify-self-start"><Link to="/studio" search={{}}>{t('studio.upload.back')}</Link></Button></div>

  const versions = versionsQuery.data?.items ?? []
  const drafts = versions.filter(version => version.status === 'ready')
  const published = versions.filter(version => version.status === 'published')
  const archived = work.state === 'archived'
  const normalizedSearch = versionSearch.trim().toLowerCase()
  const visibleVersions = versions.filter(version => (filter === 'all' || version.status === filter) && (!normalizedSearch || [version.semver, version.notes, licenseSummary(t, version.license), copyrightSummary(t, version.copyright)].filter(Boolean).join(' ').toLowerCase().includes(normalizedSearch)))
  const counts = { all: versions.length, published: published.length, ready: drafts.length, withdrawn: versions.filter(version => version.status === 'withdrawn').length }
  const defaultVersion = versions.find(version => version.id === work.defaultVersionId)
  const kindLabel = workTypeLabel(t, work.kind, work.docSubtype)
  const visibleTags = work.tags.filter(tag => tag !== kindLabel)
  const KindIcon = work.kind ? workKindIcons[work.kind] : Sparkles

  async function archiveWork() {
    const result = await lifecycle.run(() => api.archiveWork(currentWork.id), t('studio.archive.success'))
    if (result) { setArchiveConfirm(false); workQuery.reload(); versionsQuery.reload() }
  }
  async function unarchiveWork() {
    const result = await lifecycle.run(() => api.unarchiveWork(currentWork.id), t('studio.unarchive.success'))
    if (result) { workQuery.reload(); versionsQuery.reload() }
  }
  async function deleteWork() {
    if (deleteTitle.trim() !== currentWork.title) return
    const result = await lifecycle.run(() => api.deleteWork(currentWork.id), t('studio.delete.success'))
    if (result) { setDeleteOpen(false); void navigate({ to: '/studio', search: {} }) }
  }

  const createVersionLink = <Button asChild><Link to="/studio/works/$workId/versions/new" params={{ workId: currentWork.id }} search={{}}><Plus data-icon="inline-start" aria-hidden="true" />{t('studio.versions.create')}</Link></Button>

  return <div className="grid gap-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <Button asChild variant="ghost" size="sm" className="justify-self-start" aria-label={t('studio.upload.back')}><Link to="/studio" search={{}}><ArrowLeft data-icon="inline-start" aria-hidden="true" /><span className="hidden sm:inline">{t('studio.upload.back')}</span></Link></Button>
      <div className="flex flex-wrap items-center gap-1">
        <Button asChild variant="outline" size="sm" aria-label={t('analytics.enterWork')}><Link to="/studio/works/$workId/analytics" params={{ workId: work.id }} search={{}}><ChartNoAxesColumn data-icon="inline-start" aria-hidden="true" /><span className="hidden sm:inline">{t('analytics.enterWork')}</span></Link></Button>
        <Button asChild variant="outline" size="sm" aria-label={t('studio.viewWork')}><Link to="/works/$workId" params={{ workId: work.id }} search={{}}><ExternalLink data-icon="inline-start" aria-hidden="true" /><span className="hidden sm:inline">{t('studio.viewWork')}</span></Link></Button>
        {!archived ? <Button variant="outline" size="sm" aria-label={t('studio.workInfo.edit')} onClick={() => setInfoOpen(true)}><PencilIcon /><span className="hidden sm:inline">{t('studio.workInfo.edit')}</span></Button> : null}
        <DropdownMenu>
          <DropdownMenuTrigger asChild><Button type="button" size="icon" variant="ghost" aria-label={t('studio.lifecycle.more')}><Ellipsis aria-hidden="true" /></Button></DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            {archived ? <DropdownMenuItem onSelect={() => void unarchiveWork()}>{t('studio.lifecycle.unarchive')}</DropdownMenuItem>
              : <DropdownMenuItem onSelect={() => { lifecycle.reset(); setArchiveConfirm(true) }}>{t('studio.lifecycle.archive')}</DropdownMenuItem>}
            <DropdownMenuSeparator />
            <DropdownMenuItem className="text-destructive" onSelect={() => { lifecycle.reset(); setDeleteTitle(''); setDeleteOpen(true) }}>{t('studio.lifecycle.delete')}</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>

    <section className="overflow-hidden rounded-xl border bg-card">
      <div className="flex flex-col md:flex-row">
        <div className="w-full shrink-0 border-b bg-muted/20 md:w-80 md:border-b-0 md:border-r">
          <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} eager className="w-full" />
        </div>
        <div className="min-w-0 flex-1 p-5">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary"><KindIcon className="size-3" aria-hidden="true" />{kindLabel}</Badge>
            <Badge variant="outline">{work.visibility === 'public' ? <Globe2 className="size-3" aria-hidden="true" /> : <Lock className="size-3" aria-hidden="true" />}{work.visibility === 'public' ? t('visibility.public') : t('visibility.private')}</Badge>
            <Badge variant="outline"><Package className="size-3" aria-hidden="true" />{defaultVersion ? displaySemver(defaultVersion.semver) : t('studio.work.noVersion')}</Badge>
            {work.state === 'archived' ? <Badge variant="secondary">{t('studio.archived')}</Badge> : null}
            {work.state === 'taken_down' ? <Badge variant="destructive">{t('common.takenDown')}</Badge> : null}
          </div>
          <h1 className="mt-3 wrap-break-word text-2xl font-semibold tracking-tight sm:text-3xl">{work.title}</h1>
          {work.packageName ? <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground"><code className="wrap-anywhere">{work.packageName}</code><Button type="button" size="icon-xs" variant="ghost" aria-label={t('studio.workInfo.copyPackage')} onClick={() => void navigator.clipboard?.writeText(work.packageName ?? '')}><Copy aria-hidden="true" /></Button></div> : null}
          {work.summary ? <p className="mt-2 line-clamp-3 max-w-[70ch] text-sm leading-relaxed text-muted-foreground">{work.summary}</p> : null}
          <div className="mt-3 flex flex-wrap items-center gap-3">
            {visibleTags.length ? <WorkTagBadges tags={visibleTags} /> : null}
            <span className="flex items-center gap-1 text-xs text-muted-foreground"><CalendarDays className="size-3.5" aria-hidden="true" />{work.publishedAt ? displayDateTime(t, language, work.publishedAt) : t('studio.workInfo.notPublished')}</span>
          </div>
        </div>
      </div>
    </section>

    {archived ? <Note title={t('studio.archivedReadOnlyTitle')}>{t('studio.archivedReadOnlyDetail')}</Note> : null}
    {work.state === 'taken_down' ? <Note title={t('detail.takenDown.ownerNote')} destructive><Link to="/works/$workId" params={{ workId: work.id }} className="underline underline-offset-2">{t('studio.viewWork')}</Link></Note> : null}


    <div className="grid min-w-0 items-start gap-5 lg:grid-cols-[minmax(0,1fr)_18rem]">
      <section className="grid min-w-0 gap-4">
        <Card>
          <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2">
              <CardTitle>{t('studio.versions.title')}</CardTitle>
              <Badge variant="secondary" className="tabular-nums">{versions.length}</Badge>
            </div>
            {!archived ? createVersionLink : null}
          </CardHeader>
          <CardContent className="grid gap-3">
            {drafts.length > 0 ? <div className="flex flex-wrap items-center gap-3 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2.5">
              <span className="grid size-8 shrink-0 place-items-center rounded-full bg-amber-500/15 text-amber-600 dark:text-amber-400"><PencilIcon /></span>
              <p className="text-sm font-medium">{t('studio.versions.draftReady', { count: drafts.length })}</p>
              <Button asChild size="sm" className="ml-auto"><Link to="/studio/works/$workId/versions/$versionId" params={{ workId: work.id, versionId: drafts[0].id }} search={{}}>{t('studio.versions.draftAction')}<ChevronRight data-icon="inline-end" aria-hidden="true" /></Link></Button>
            </div> : null}
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative min-w-48 flex-1 sm:max-w-64">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
                <Input value={versionSearch} onChange={event => setVersionSearch(event.target.value)} placeholder={t('studio.versions.searchPlaceholder')} aria-label={t('studio.versions.searchPlaceholder')} className="h-8 pl-8" />
              </div>
              <div className="flex flex-wrap gap-1">
                {(['all', 'published', 'ready', 'withdrawn'] as const).map(key => <Button key={key} type="button" size="xs" variant={filter === key ? 'secondary' : 'ghost'} onClick={() => setFilter(key)}>{t(`studio.versionFilter.${key}`)} <span className="ml-1 tabular-nums text-muted-foreground">{counts[key]}</span></Button>)}
              </div>
            </div>
            {versionsQuery.loading ? <LoadingBlock label={t('studio.versions.loading')} />
              : versionsQuery.error ? <ErrorBlock error={versionsQuery.error} title={t('studio.versions.failedTitle')} onRetry={versionsQuery.reload} />
                : visibleVersions.length ? <ol className="grid gap-2">
                  {visibleVersions.map(version => {
                    const legalLine = [...new Set([licenseSummary(t, version.license), copyrightSummary(t, version.copyright)])].filter(Boolean).join(' · ')
                    return <li key={version.id} className={cn('grid min-w-0 gap-2 rounded-lg border border-l-4 bg-card p-3', versionStatusBorder[version.status] ?? 'border-l-border')}>
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <span className="text-base font-semibold tabular-nums wrap-anywhere">{displaySemver(version.semver)}</span>
                        <Badge variant={version.status === 'quarantined' ? 'destructive' : version.status === 'ready' ? 'secondary' : 'outline'}>{versionStatusText(t, version.status)}</Badge>
                        {version.prerelease ? <Badge variant="secondary">{t('studio.version.badgePrerelease')}</Badge> : null}
                        {version.isDefault || version.id === work.defaultVersionId ? <Badge variant="secondary">{t('studio.version.badgeDefault')}</Badge> : null}
                        {version.isLatest || version.id === work.latestVersion?.id ? <Badge variant="outline">{t('studio.version.badgeLatest')}</Badge> : null}
                        <Button asChild size="sm" variant={version.status === 'ready' ? 'default' : 'outline'} className="ml-auto"><Link to="/studio/works/$workId/versions/$versionId" params={{ workId: work.id, versionId: version.id }} search={{}}>{version.status === 'ready' ? t('studio.versions.continuePublish') : t('studio.versions.viewDetail')}</Link></Button>
                      </div>
                      <p className="line-clamp-2 text-sm text-muted-foreground wrap-anywhere">{version.notes || t('detail.notesEmpty')}</p>
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                        <span className="flex items-center gap-1"><CalendarDays className="size-3.5" aria-hidden="true" />{describeVersionTimeText(t, language, version)}</span>
                        {version.digest ? <code className="wrap-anywhere" title={version.digest}>{version.digest.slice(0, 19)}…</code> : null}
                        {legalLine ? <span className="wrap-anywhere">{legalLine}</span> : null}
                      </div>
                    </li>
                  })}
                </ol> : <div className="grid justify-items-center gap-3 py-8 text-center">
                  <span className="grid size-12 place-items-center rounded-full bg-muted text-muted-foreground"><Upload className="size-5" aria-hidden="true" /></span>
                  <div className="grid gap-1"><p className="text-sm font-medium">{normalizedSearch ? t('studio.versions.emptySearch') : filter === 'all' ? t('studio.versions.emptyTitle') : t('studio.versions.emptyFiltered')}</p>{!normalizedSearch && filter === 'all' ? <p className="text-xs text-muted-foreground">{t('studio.newVersion.dropHint')}</p> : null}</div>
                  {normalizedSearch ? <Button type="button" size="sm" variant="outline" onClick={() => setVersionSearch('')}>{t('studio.versions.clearSearch')}</Button> : filter === 'all' && !archived ? createVersionLink : null}
                </div>}
          </CardContent>
        </Card>
      </section>

      <aside className="grid min-w-0 gap-4 self-start lg:sticky lg:top-[calc(var(--yaji-header-height)+1rem)]">
        {!archived ? <PackageNameCard work={work} versions={versions} onChanged={() => { workQuery.reload(); versionsQuery.reload() }} /> : null}
        {!archived ? <WorkSettingsCard work={work} onChanged={() => { workQuery.reload(); versionsQuery.reload() }} /> : null}
        {!archived ? <Card>
          <CardHeader className="pb-3"><CardTitle className="flex items-center gap-2 text-base">{work.visibility === 'public' ? <Globe2 className="size-4 text-muted-foreground" aria-hidden="true" /> : <Lock className="size-4 text-muted-foreground" aria-hidden="true" />}{t('studio.visibilityCard.title')}</CardTitle></CardHeader>
          <CardContent className="grid gap-2"><VisibilityActions work={work} onChanged={workQuery.reload} /></CardContent>
        </Card> : null}
        <Card>
          <CardHeader className="pb-3"><CardTitle className="text-base">{t('studio.lifecycle.title')}</CardTitle></CardHeader>
          <CardContent className="grid gap-2">
            {archived ? <Button type="button" variant="outline" disabled={lifecycle.pending} onClick={() => void unarchiveWork()}>{t('studio.lifecycle.unarchive')}</Button>
              : <Button type="button" variant="outline" disabled={lifecycle.pending} onClick={() => { lifecycle.reset(); setArchiveConfirm(true) }}>{t('studio.lifecycle.archive')}</Button>}
            <Button type="button" variant="destructive" disabled={lifecycle.pending} onClick={() => { lifecycle.reset(); setDeleteTitle(''); setDeleteOpen(true) }}>{t('studio.lifecycle.delete')}</Button>
            <ActionStatus message={lifecycle.message} error={lifecycle.error} />
          </CardContent>
        </Card>
      </aside>
    </div>

    <WorkInfoDialog work={work} open={infoOpen} onOpenChange={setInfoOpen} onSaved={() => { workQuery.reload(); versionsQuery.reload() }} />
    <Dialog open={archiveConfirm} onOpenChange={setArchiveConfirm}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('studio.archive.title')}</DialogTitle><DialogDescription>{t('studio.archive.description')}</DialogDescription></DialogHeader>
        <ActionStatus error={lifecycle.error} />
        <DialogFooter><Button variant="outline" onClick={() => setArchiveConfirm(false)}>{t('common.cancel')}</Button><Button disabled={lifecycle.pending} onClick={() => void archiveWork()}>{lifecycle.pending ? t('studio.archive.pending') : t('studio.archive.confirm')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
    <Dialog open={deleteOpen} onOpenChange={open => { setDeleteOpen(open); if (open) { lifecycle.reset(); setDeleteTitle('') } }}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('studio.delete.title')}</DialogTitle><DialogDescription>{t('studio.delete.description')}</DialogDescription></DialogHeader>
        <Field><FieldLabel htmlFor="delete-work-title">{t('studio.delete.input')}</FieldLabel><Input id="delete-work-title" value={deleteTitle} placeholder={work.title} onChange={event => setDeleteTitle(event.target.value)} /></Field>
        <ActionStatus error={lifecycle.error} />
        <DialogFooter><Button variant="outline" onClick={() => setDeleteOpen(false)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={lifecycle.pending || deleteTitle.trim() !== work.title} onClick={() => void deleteWork()}>{lifecycle.pending ? t('studio.delete.pending') : t('studio.delete.confirm')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
}

function PencilIcon() {
  return <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>
}

function WorkInfoDialog({ work, open, onOpenChange, onSaved }: { work: WorkCard; open: boolean; onOpenChange: (open: boolean) => void; onSaved: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [title, setTitle] = useState(work.title)
  const [summary, setSummary] = useState(work.summary)
  const [tagInput, setTagInput] = useState(work.tags.join('、'))
  const [cover, setCover] = useState(work.cover || 'notes')
  const [coverDirty, setCoverDirty] = useState(false)
  const [file, setFile] = useState<File | null>(null)
  const [localPreview, setLocalPreview] = useState<string | null>(null)
  const tags = parseWorkTags(tagInput)
  const tagError = validateWorkTagsText(t, tags)

  useEffect(() => {
    if (!open) return
    setTitle(work.title)
    setSummary(work.summary)
    setTagInput(work.tags.join('、'))
    setCover(work.cover || 'notes')
    setCoverDirty(false)
    setFile(null)
    action.reset()
  }, [open, work.id, work.title, work.summary, work.tags, work.cover]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!file) { setLocalPreview(null); return }
    const url = URL.createObjectURL(file)
    setLocalPreview(url)
    return () => URL.revokeObjectURL(url)
  }, [file])

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!title.trim()) return
    const updated = await action.run(() => api.updateWork(work.id, {
      title: title.trim(), summary, tags, ...(coverDirty && !file ? { cover } : {}),
    }))
    if (!updated) return
    if (file) {
      const withCover = await action.run(() => api.uploadWorkCover(work.id, file))
      if (!withCover) return
    }
    onOpenChange(false)
    onSaved()
  }

  const previewCover = file ? 'upload:preview' : cover
  const previewSrc = file ? localPreview : work.coverUrl

  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto p-0 sm:max-w-4xl">
      <div className="grid md:grid-cols-[minmax(0,0.82fr)_minmax(0,1.18fr)]">
        <aside className="hidden border-r bg-muted/30 p-6 md:block">
          <div className="sticky top-6 grid gap-4">
            <CoverPreview kind={work.kind} cover={previewCover} src={previewSrc} title={title} summary={summary} tags={tags} />
            <div className="flex flex-wrap gap-2">
              <Badge variant="outline">{work.visibility === 'public' ? t('visibility.public') : t('visibility.private')}</Badge>
              <Badge variant="secondary">{workTypeLabel(t, work.kind, work.docSubtype)}</Badge>
            </div>
          </div>
        </aside>
        <div className="p-5 sm:p-6">
          <DialogHeader><DialogTitle>{t('studio.workInfo.edit')}</DialogTitle></DialogHeader>
          <form className="mt-5 grid gap-4" onSubmit={save}>
            <div className="md:hidden"><CoverPreview kind={work.kind} cover={previewCover} src={previewSrc} title={title} summary={summary} tags={tags} /></div>
            <FieldGroup>
              <Field><FieldLabel htmlFor="work-info-title">{t('studio.create.titleLabel')}</FieldLabel><Input id="work-info-title" value={title} maxLength={80} onChange={event => setTitle(event.target.value)} /></Field>
              <Field><FieldLabel htmlFor="work-info-summary">{t('studio.create.summaryLabel')}</FieldLabel><Textarea id="work-info-summary" value={summary} maxLength={1000} rows={3} onChange={event => setSummary(event.target.value)} /></Field>
              <WorkTagInput value={tagInput} count={tags.length} error={tagError} onChange={setTagInput} />
              <Field>
                <FieldLabel>{t('studio.cover.title')}</FieldLabel>
                <CoverGallery
                  value={cover}
                  title={title}
                  kind={work.kind}
                  src={previewSrc}
                  uploadSelected={!!file}
                  disabled={action.pending}
                  onSelect={key => { setFile(null); setCover(key); setCoverDirty(true) }}
                  onUpload={selected => { setFile(selected); setCoverDirty(true) }}
                />
              </Field>
            </FieldGroup>
            <ActionStatus message={action.message} error={action.error} />
            <DialogFooter className="border-t pt-4">
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
              <Button type="submit" disabled={action.pending || !!tagError}>{action.pending ? t('common.saving') : t('common.save')}</Button>
            </DialogFooter>
          </form>
        </div>
      </div>
    </DialogContent>
  </Dialog>
}

export function StudioNewVersionRoute() {
  const { workId } = studioNewVersionRoute.useParams()
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <LoginRequired title={t('studio.upload.loginTitle')} detail={t('studio.upload.loginDetail')} />
  return <NewVersionContent workId={workId} user={user} />
}

function NewVersionContent({ workId, user }: { workId: string; user: User }) {
  const { t } = useI18n()
  const navigate = studioNewVersionRoute.useNavigate()
  const workQuery = useApiQuery(['studio-work', workId, user.id], () => api.getWork(workId))
  const versionsQuery = useApiQuery(['studio-versions', workId], () => api.listWorkVersions(workId))
  const [step, setStep] = useState(1)
  const [files, setFiles] = useState<File[]>([])
  const [dragging, setDragging] = useState(false)
  const [storedUploads, setStoredUploads] = useState<StoredUpload[]>([])
  const fileInputRef = useRef<HTMLInputElement>(null)
  const folderInputRef = useRef<HTMLInputElement>(null)
  const [semver, setSemver] = useState('')
  const [semverTouched, setSemverTouched] = useState(false)
  const [notes, setNotes] = useState('')
  const [previewEntry, setPreviewEntry] = useState('')
  const [prerelease, setPrerelease] = useState(false)
  const [sourceMode, setSourceMode] = useState<'upload' | 'git'>('upload')
  const [gitUrl, setGitUrl] = useState('')
  const [gitRef, setGitRef] = useState('')
  const [gitSubdir, setGitSubdir] = useState('')
  const [sourceProvider, setSourceProvider] = useState('')
  const [sourceUrl, setSourceUrl] = useState('')
  const [sourceRef, setSourceRef] = useState('')
  const [sourceCommit, setSourceCommit] = useState('')
  const [sourcePath, setSourcePath] = useState('')
  const [sourceAuthor, setSourceAuthor] = useState('')
  const [sourceVisibility, setSourceVisibility] = useState<'public' | 'private'>('public')
  const [progress, setProgress] = useState<UploadProgress | null>(null)
  const [fieldError, setFieldError] = useState('')
  const action = useAction()

  const stepLabel = (value: number) => t(value === 1 ? 'studio.newVersion.step.1' : value === 2 ? 'studio.newVersion.step.2' : 'studio.newVersion.step.3')
  const nextSemver = versionsQuery.data?.nextSemver ?? null
  useEffect(() => {
    if (semverTouched) return
    if (nextSemver) {
      setSemver(`v${nextSemver.replace(/^v/i, '')}`)
    } else if (!versionsQuery.loading) {
      setSemver('v1.0.0')
    }
  }, [nextSemver, versionsQuery.loading, semverTouched])
  useEffect(() => {
    if (isPrereleaseSemver(semver)) setPrerelease(true)
  }, [semver])
  useEffect(() => { setStoredUploads(listStoredUploads(workId)) }, [workId])

  if (workQuery.loading && !workQuery.data) return <LoadingBlock label={t('studio.upload.loadingWork')} />
  if (workQuery.error && !workQuery.data) return <div className="grid gap-4"><ErrorBlock error={workQuery.error} title={t('detail.loadFailed')} onRetry={workQuery.reload} /></div>
  const work = workQuery.data?.work
  if (!work) return <LoadingBlock />
  const currentWork = work
  if (!work.capabilities.canEdit) return <div className="grid gap-4"><NoResults title={t('studio.upload.noPermissionTitle')} detail={t('studio.upload.noPermissionDetail')} /><Button asChild variant="outline" className="justify-self-start"><Link to="/studio/works/$workId" params={{ workId }} search={{}}>{t('studio.upload.back')}</Link></Button></div>

  const totalSize = files.reduce((sum, file) => sum + file.size, 0)
  const semverValid = /^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(semver.trim())
  const reviewReady = sourceMode === 'git' ? !!(gitUrl.trim() && semverValid) : !!(files.length && semverValid)
  const fromFolder = files.some(file => !!file.webkitRelativePath)
  const single = files.length === 1 && !fromFolder ? files[0] : null

  async function submit(mode: 'draft' | 'publish') {
    if (!/^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(semver.trim())) { setFieldError(t('studio.upload.semverInvalid')); setStep(2); return }
    if (sourceMode === 'git') {
      if (!gitUrl.trim()) { setFieldError(t('studio.newVersion.gitUrlRequired')); setStep(1); return }
      setFieldError('')
      const imported = await action.run(() => api.gitImport(currentWork.id, {
        url: gitUrl.trim(), ref: gitRef.trim() || undefined, subdir: gitSubdir.trim() || undefined,
        semver: semver.trim(), notes: notes.trim(), previewEntry: previewEntry.trim() || undefined,
      }), result => t('studio.upload.created', { semver: result.semver }))
      if (!imported) return
      if (mode === 'publish') {
        try { await api.publishVersion(currentWork.id, imported.id) } catch { /* 版本详情页显示真实失败原因 */ }
      }
      void navigate({ to: '/studio/works/$workId/versions/$versionId', params: { workId: currentWork.id, versionId: imported.id }, search: {} })
      return
    }
    if (!files.length) { setFieldError(t('studio.upload.fileRequired')); setStep(1); return }
    setFieldError('')
    const source = sourceProvider ? {
      sourceProvider, sourceUrl: sourceUrl.trim() || undefined, sourceRef: sourceRef.trim() || undefined,
      sourceCommit: sourceCommit.trim() || undefined, sourcePath: sourcePath.trim() || undefined,
      sourceAuthor: sourceAuthor.trim() || undefined, sourceVisibility,
    } : {}
    const plan = planUpload({ kind: single ? 'file' : 'folder', size: totalSize })
    const result = await action.run(async () => {
      if (plan.mode === 'artifact' && single) {
        return api.createVersion(currentWork.id, { semver: semver.trim(), notes: notes.trim(), artifact: single, prerelease, previewEntry: previewEntry.trim() || undefined, ...source })
      }
      setProgress({ phase: 'hashing', partNo: 0, partCount: 0, uploadedParts: 0, resumed: false })
      const singleZip = single !== null && /\.zip$/i.test(single.name)
      const zipBlob = singleZip ? single : await createStoreZip(filesToZipEntries(files, { stripRootFolder: fromFolder }))
      const slug = packageSlug(currentWork.packageName) ?? 'work'
      const filename = single ? single.name : `${slug}-${semver.trim().replace(/^v/i, '')}.zip`
      const completed = await uploadZipMultipart({
        workId: currentWork.id, blob: zipBlob, filename, api,
        partSize: plan.mode === 'multipart' ? plan.partSize : MULTIPART_PART_SIZE,
        onProgress: value => setProgress(value),
      })
      setProgress({ phase: 'completing', partNo: 0, partCount: 0, uploadedParts: 0, resumed: false })
      return api.createVersion(currentWork.id, { semver: semver.trim(), notes: notes.trim(), uploadId: completed.uploadId, prerelease, previewEntry: previewEntry.trim() || undefined, ...source })
    }, result => t('studio.upload.created', { semver: result.semver }))
    setProgress(null)
    if (!result) return
    if (mode === 'publish') {
      try { await api.publishVersion(currentWork.id, result.id) } catch { /* 版本详情页会显示真实失败原因；不在此伪造成功 */ }
    }
    void navigate({ to: '/studio/works/$workId/versions/$versionId', params: { workId: currentWork.id, versionId: result.id }, search: {} })
  }

  return <div className="mx-auto grid max-w-3xl gap-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <Button asChild variant="ghost" size="sm"><Link to="/studio/works/$workId" params={{ workId }} search={{}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('studio.upload.back')}</Link></Button>
      <Button asChild variant="ghost" size="sm"><Link to="/studio/works/$workId" params={{ workId }} search={{}}>{t('common.cancel')}</Link></Button>
    </div>
    <header className="flex items-center gap-3">
      <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} className="w-12 shrink-0 rounded-md border" />
      <div className="min-w-0"><p className="truncate text-xs text-muted-foreground">{work.title}</p><h1 className="text-2xl font-semibold tracking-tight">{t('studio.newVersion.title')}</h1></div>
    </header>
    <ol className="grid grid-cols-3 overflow-hidden rounded-lg border" aria-label={t('studio.newVersion.steps')}>
      {[1, 2, 3].map(value => <li key={value} aria-current={step === value ? 'step' : undefined} className={cn('flex items-center gap-2 border-r px-3 py-2.5 text-sm last:border-r-0', step === value ? 'bg-card font-medium' : step > value ? 'bg-muted/30 text-foreground' : 'text-muted-foreground')}>
        <span className={cn('grid size-6 shrink-0 place-items-center rounded-full border text-xs', step === value ? 'border-primary bg-primary text-primary-foreground' : step > value ? 'border-foreground bg-foreground text-background' : '')}>{step > value ? <Check className="size-3" aria-hidden="true" /> : value}</span>
        <span className="truncate"><span className="sm:hidden">{t(value === 1 ? 'studio.newVersion.stepShort.1' : value === 2 ? 'studio.newVersion.stepShort.2' : 'studio.newVersion.stepShort.3')}</span><span className="hidden sm:inline">{stepLabel(value)}</span></span>
      </li>)}
    </ol>
    <Card>
      <CardContent className="grid gap-4 p-5">
        {step === 1 ? <div className="grid gap-3">
          <div className="grid grid-cols-2 gap-1 rounded-lg border bg-muted/30 p-1">
            <Button type="button" size="sm" variant={sourceMode === 'upload' ? 'secondary' : 'ghost'} onClick={() => setSourceMode('upload')}><Upload data-icon="inline-start" aria-hidden="true" />{t('studio.newVersion.source.upload')}</Button>
            <Button type="button" size="sm" variant={sourceMode === 'git' ? 'secondary' : 'ghost'} onClick={() => setSourceMode('git')}><GitBranch data-icon="inline-start" aria-hidden="true" />{t('studio.newVersion.source.git')}</Button>
          </div>
          {sourceMode === 'upload' && storedUploads.length ? <div className="rounded-lg border bg-muted/10 p-3">
            <div className="flex flex-wrap items-center gap-2"><p className="text-xs font-medium">{t('studio.upload.pendingTitle')}</p><Badge variant="secondary">{storedUploads.length}</Badge></div>
            <ul className="mt-2 grid gap-2">
              {storedUploads.map(upload => <li key={upload.uploadId} className="flex min-w-0 items-center gap-2 rounded-md border bg-card px-2 py-1.5">
                <FileText className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                <div className="min-w-0 flex-1"><p className="truncate text-xs font-medium">{upload.filename}</p><p className="text-[11px] text-muted-foreground">{t('studio.upload.pendingDetail', { done: upload.receivedParts.length, total: upload.partCount, size: formatFileSize(upload.size) })}</p></div>
                <Button type="button" size="xs" variant="ghost" onClick={() => { localStorageUploadStore.clear(uploadStoreKey(workId, upload.sha256)); setStoredUploads(listStoredUploads(workId)) }}>{t('studio.upload.pendingRemove')}</Button>
              </li>)}
            </ul>
            <p className="mt-2 text-[11px] text-muted-foreground">{t('studio.upload.pendingHint')}</p>
          </div> : null}
          {sourceMode === 'upload' ? <>
            <div
              onDragOver={event => { event.preventDefault(); setDragging(true) }}
              onDragLeave={() => setDragging(false)}
              onDrop={event => { event.preventDefault(); setDragging(false); const dropped = Array.from(event.dataTransfer.files); if (dropped.length) setFiles(dropped) }}
              className={cn('grid justify-items-center gap-3 rounded-xl border border-dashed p-6 text-center transition', dragging ? 'border-foreground bg-muted' : 'border-border bg-muted/20')}
            >
              <span className="grid size-12 place-items-center rounded-full border bg-background shadow-xs"><Upload className="size-5" aria-hidden="true" /></span>
              <div className="grid gap-1"><p className="font-medium">{t('studio.newVersion.dropTitle')}</p><p className="text-xs text-muted-foreground">{t('studio.newVersion.dropHint')}</p></div>
              <div className="flex flex-wrap justify-center gap-2">
                <Button type="button" size="sm" variant="outline" onClick={() => fileInputRef.current?.click()}><FileText data-icon="inline-start" aria-hidden="true" />{t('studio.newVersion.chooseFiles')}</Button>
                <Button type="button" size="sm" variant="outline" onClick={() => folderInputRef.current?.click()}><FolderUp data-icon="inline-start" aria-hidden="true" />{t('studio.newVersion.chooseFolder')}</Button>
              </div>
            </div>
            <input ref={fileInputRef} type="file" multiple className="hidden" onChange={event => setFiles(Array.from(event.target.files ?? []))} />
            <input ref={node => { folderInputRef.current = node; if (node) { node.setAttribute('webkitdirectory', ''); node.setAttribute('directory', '') } }} type="file" multiple className="hidden" onChange={event => setFiles(Array.from(event.target.files ?? []))} />
            {files.length ? <div className="overflow-hidden rounded-lg border">
              <div className="flex flex-wrap items-center gap-2 border-b bg-muted/30 px-3 py-2">
                <Badge variant="secondary">{t('studio.newVersion.fileCount', { count: files.length })}</Badge>
                <span className="text-xs text-muted-foreground">{formatFileSize(totalSize)}</span>
                {fromFolder ? <Badge variant="outline">{t('studio.upload.folderBadge')}</Badge> : null}
                <Button type="button" size="xs" variant="ghost" className="ml-auto" onClick={() => setFiles([])}><X data-icon="inline-start" aria-hidden="true" />{t('studio.newVersion.clearFiles')}</Button>
              </div>
              <ul className="max-h-44 divide-y overflow-y-auto">
                {files.slice(0, 8).map((file, index) => <li key={`${file.name}-${index}`} className="flex items-center gap-2 px-3 py-2 text-sm">
                  <FileText className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <span className="min-w-0 flex-1 truncate">{file.webkitRelativePath || file.name}</span>
                  <span className="shrink-0 text-xs text-muted-foreground">{formatFileSize(file.size)}</span>
                </li>)}
              </ul>
              {files.length > 8 ? <p className="border-t px-3 py-2 text-xs text-muted-foreground">+{files.length - 8}</p> : null}
            </div> : null}
          </> : <div className="grid gap-3 rounded-lg border bg-muted/10 p-4">
            <Field><FieldLabel htmlFor="version-git-url">{t('studio.newVersion.gitUrl')}</FieldLabel><Input id="version-git-url" value={gitUrl} maxLength={2048} placeholder={t('studio.newVersion.gitUrlPlaceholder')} onChange={event => setGitUrl(event.target.value)} /></Field>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field><FieldLabel htmlFor="version-git-ref">{t('studio.newVersion.gitRef')}</FieldLabel><Input id="version-git-ref" value={gitRef} maxLength={200} onChange={event => setGitRef(event.target.value)} /></Field>
              <Field><FieldLabel htmlFor="version-git-subdir">{t('studio.newVersion.gitSubdir')}</FieldLabel><Input id="version-git-subdir" value={gitSubdir} maxLength={400} onChange={event => setGitSubdir(event.target.value)} /></Field>
            </div>
          </div>}
        </div> : null}
        {step === 2 ? <div className="grid gap-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <Field><FieldLabel htmlFor="version-semver">{t('studio.upload.semverLabel')}</FieldLabel><Input id="version-semver" value={semver} maxLength={40} onChange={event => { setSemver(event.target.value); setSemverTouched(true) }} /><FieldDescription>{nextSemver ? t('studio.newVersion.suggested', { semver: `v${nextSemver.replace(/^v/i, '')}` }) : t('studio.newVersion.firstVersion')}</FieldDescription></Field>
            <Field><FieldLabel htmlFor="version-entry">{t('studio.upload.entryLabel')}</FieldLabel><Input id="version-entry" value={previewEntry} maxLength={200} placeholder={t('studio.upload.entryPlaceholder')} onChange={event => setPreviewEntry(event.target.value)} /></Field>
          </div>
          <Field><FieldLabel htmlFor="version-notes">{t('studio.upload.notesLabel')}</FieldLabel><Textarea id="version-notes" value={notes} maxLength={4000} rows={3} placeholder={t('studio.upload.notesPlaceholder')} onChange={event => setNotes(event.target.value)} /><FieldDescription>{t('studio.newVersion.notesOptional')}</FieldDescription></Field>
          <label className="flex items-start gap-2 text-sm"><input type="checkbox" className="mt-0.5 size-4 accent-foreground" checked={prerelease} onChange={event => setPrerelease(event.target.checked)} /><span>{t('studio.prerelease.label')}<span className="mt-0.5 block text-xs text-muted-foreground">{t('studio.prerelease.hint')}</span></span></label>
          {sourceMode === 'upload' ? <details className="rounded-lg border p-3"><summary className="cursor-pointer text-sm font-medium">{t('studio.upload.sourceTitle')}</summary><div className="mt-3 grid gap-3"><Field><FieldLabel htmlFor="version-source-provider">{t('studio.upload.sourceProviderLabel')}</FieldLabel><Input id="version-source-provider" value={sourceProvider} maxLength={40} onChange={event => setSourceProvider(event.target.value)} placeholder="github / gitea / git / npm…" /></Field>{sourceProvider ? <><Field><FieldLabel htmlFor="version-source-url">{t('studio.upload.sourceUrlLabel')}</FieldLabel><Input id="version-source-url" value={sourceUrl} maxLength={2048} onChange={event => setSourceUrl(event.target.value)} /></Field><Field><FieldLabel htmlFor="version-source-author">{t('studio.upload.sourceAuthorLabel')}</FieldLabel><Input id="version-source-author" value={sourceAuthor} maxLength={200} onChange={event => setSourceAuthor(event.target.value)} /></Field><Field><FieldLabel htmlFor="version-source-ref">{t('studio.upload.sourceRefLabel')}</FieldLabel><Input id="version-source-ref" value={sourceRef} maxLength={200} onChange={event => setSourceRef(event.target.value)} /></Field><Field><FieldLabel htmlFor="version-source-commit">{t('studio.upload.sourceCommitLabel')}</FieldLabel><Input id="version-source-commit" value={sourceCommit} maxLength={64} onChange={event => setSourceCommit(event.target.value)} /></Field><Field><FieldLabel htmlFor="version-source-path">{t('studio.upload.sourcePathLabel')}</FieldLabel><Input id="version-source-path" value={sourcePath} maxLength={400} onChange={event => setSourcePath(event.target.value)} /></Field><Field><FieldLabel htmlFor="version-source-visibility">{t('studio.upload.sourceVisibilityLabel')}</FieldLabel><Select value={sourceVisibility} onValueChange={value => { if (value === 'public' || value === 'private') setSourceVisibility(value) }}><SelectTrigger id="version-source-visibility" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="public">{t('studio.upload.sourceVisibilityPublic')}</SelectItem><SelectItem value="private">{t('studio.upload.sourceVisibilityPrivate')}</SelectItem></SelectGroup></SelectContent></Select></Field></> : null}</div></details> : null}
        </div> : null}
        {step === 3 ? <div className="grid gap-4">
          <div className="flex items-center gap-3 rounded-lg border bg-muted/30 p-3">
            <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} className="w-20 shrink-0 rounded-md" />
            <div className="min-w-0 flex-1"><p className="truncate font-medium">{work.title}</p><code className="text-xs text-muted-foreground wrap-anywhere">{work.packageName}</code></div>
            <Badge variant="secondary"><Lock className="size-3" aria-hidden="true" />{t('studio.create.privateBadge')}</Badge>
          </div>
          <dl className="grid gap-3 text-sm sm:grid-cols-2">
            <div className="grid gap-1 rounded-lg border bg-card p-3"><dt className="text-xs text-muted-foreground">{t('studio.newVersion.reviewVersion')}</dt><dd className="font-medium tabular-nums">{semver ? displaySemver(semver) : '—'}</dd></div>
            <div className="grid gap-1 rounded-lg border bg-card p-3"><dt className="text-xs text-muted-foreground">{t('studio.newVersion.reviewFiles')}</dt><dd className="font-medium">{sourceMode === 'git' ? t('studio.newVersion.gitFilesAfterImport') : `${t('studio.newVersion.fileCount', { count: files.length })} · ${formatFileSize(totalSize)}`}</dd></div>
            <div className="grid gap-1 rounded-lg border bg-card p-3"><dt className="text-xs text-muted-foreground">{t('studio.newVersion.reviewSource')}</dt><dd className="min-w-0 truncate font-medium">{sourceMode === 'git' ? t('studio.newVersion.gitSource') : t('studio.newVersion.reviewSourceLocal')}</dd></div>
            <div className="grid gap-1 rounded-lg border bg-card p-3"><dt className="text-xs text-muted-foreground">{t('studio.newVersion.reviewWork')}</dt><dd className="min-w-0 truncate font-medium">{work.packageName}</dd></div>
          </dl>
          {sourceMode === 'git' ? <div className="grid gap-1 rounded-lg border bg-card p-3"><dt className="text-xs text-muted-foreground">{t('studio.newVersion.gitSource')}</dt><dd className="text-xs font-medium wrap-anywhere">{gitUrl}{gitRef ? ` · ${gitRef}` : ''}{gitSubdir ? ` · ${gitSubdir}` : ''}</dd></div> : null}
          <div className="flex items-center gap-2 rounded-lg border bg-muted/20 px-3 py-2">
            <span className={cn('grid size-6 place-items-center rounded-full', reviewReady ? 'bg-foreground text-background' : 'bg-muted text-muted-foreground')}>{reviewReady ? <Check className="size-3" aria-hidden="true" /> : <X className="size-3" aria-hidden="true" />}</span>
            <p className="text-sm font-medium">{reviewReady ? t('studio.newVersion.reviewReady') : t('studio.newVersion.reviewBlocked')}</p>
          </div>
        </div> : null}
        {progress ? <div className="grid gap-1" role="status" aria-live="polite"><div className="h-2 overflow-hidden rounded-full bg-muted"><div className="h-full bg-foreground transition-[width]" style={{ width: `${progress.partCount ? Math.round((progress.uploadedParts / progress.partCount) * 100) : 0}%` }} /></div><p className="text-xs text-muted-foreground">{uploadPhaseText(t, progress)}</p></div> : null}
        <FormError message={fieldError} />
        <ActionStatus message={action.message} error={action.error} />
        <div className="flex flex-wrap items-center justify-between gap-2 border-t pt-4">
          <Button type="button" variant="outline" disabled={step === 1 || action.pending} onClick={() => setStep(value => Math.max(1, value - 1))}>{t('common.back')}</Button>
          <div className="flex flex-wrap gap-2">
            {step < 3 ? <Button type="button" disabled={(step === 1 && (sourceMode === 'git' ? !gitUrl.trim() : !files.length)) || (step === 2 && !semverValid)} onClick={() => setStep(value => Math.min(3, value + 1))}>{t('studio.newVersion.next')}</Button> : <>
              <Button type="button" variant="outline" disabled={action.pending || !reviewReady} onClick={() => void submit('draft')}>{sourceMode === 'git' ? t('studio.newVersion.gitSave') : t('studio.newVersion.saveDraft')}</Button>
              <Button type="button" disabled={action.pending || !reviewReady} onClick={() => void submit('publish')}>{action.pending ? (sourceMode === 'git' ? t('studio.newVersion.gitPending') : t('studio.upload.pending')) : (sourceMode === 'git' ? t('studio.newVersion.gitPublish') : t('studio.newVersion.createAndPublish'))}</Button>
            </>}
          </div>
        </div>
      </CardContent>
    </Card>
  </div>
}

export function StudioVersionRoute() {
  const { workId, versionId } = studioVersionRoute.useParams()
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <LoginRequired title={t('studio.upload.loginTitle')} detail={t('studio.upload.loginDetail')} />
  return <VersionDetailContent workId={workId} versionId={versionId} user={user} />
}

function VersionDetailContent({ workId, versionId, user }: { workId: string; versionId: string; user: User }) {
  const { t, language } = useI18n()
  const navigate = studioVersionRoute.useNavigate()
  const query = useApiQuery(['studio-version', workId, versionId, user.id], () => api.getWork(workId, versionId))
  const [confirmReason, setConfirmReason] = useState('')
  const [editOpen, setEditOpen] = useState(false)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [semver, setSemver] = useState('')
  const [semverTouched, setSemverTouched] = useState(false)
  const [notes, setNotes] = useState('')
  const [previewEntry, setPreviewEntry] = useState('')
  const [editPrerelease, setEditPrerelease] = useState(false)
  const [withdrawOpen, setWithdrawOpen] = useState(false)
  const [withdrawReason, setWithdrawReason] = useState('')
  const [reissueOpen, setReissueOpen] = useState(false)
  const [reissueSemver, setReissueSemver] = useState('')
  const [reissueNotes, setReissueNotes] = useState('')
  const [reissueReason, setReissueReason] = useState('')
  const [copiedRef, setCopiedRef] = useState(false)
  const confirmAction = useAction()
  const publishAction = useAction()
  const deleteAction = useAction()
  const editAction = useAction()
  const withdrawAction = useAction()
  const reissueAction = useAction()

  const versionForEffect = query.data?.version
  useEffect(() => {
    if (!versionForEffect) return
    setSemver(versionForEffect.semver)
    setNotes(versionForEffect.notes)
    setPreviewEntry(versionForEffect.preview?.entryPath ?? '')
    setEditPrerelease(versionForEffect.prerelease)
  }, [versionForEffect?.id, versionForEffect?.semver, versionForEffect?.notes, versionForEffect?.preview?.entryPath, versionForEffect?.prerelease])

  if (query.loading && !query.data) return <LoadingBlock label={t('studio.versions.loading')} />
  if (query.error && !query.data) return <div className="grid gap-4"><ErrorBlock error={query.error} title={t('detail.loadFailed')} onRetry={query.reload} /></div>
  const work = query.data?.work
  const version = query.data?.version
  if (!work || !version) return <NoResults title={t('detail.versionMissing.title')} detail={t('detail.versionMissing.detail')} />
  const currentWork = work
  const currentVersion = version
  const refText = work.packageName ? `${work.packageName}@${version.semver.replace(/^v/i, '')}` : version.id

  const isDraft = version.status === 'ready'
  const isPublished = version.status === 'published'
  const confirmationRequired = Boolean(version.licenseConfirmationRequired) || (version.licenseConflict && !version.licenseConfirmation)
  const confirmed = Boolean(version.licenseConfirmation) || !confirmationRequired
  const summary: VersionSummary = {
    id: version.id, workId: version.workId, semver: version.semver, notes: version.notes, status: version.status,
    prerelease: version.prerelease, isDefault: work.defaultVersionId === version.id, isLatest: work.latestVersion?.id === version.id,
    digest: version.digest, dist: version.dist, license: version.license, copyright: version.copyright,
    licenseConflict: version.licenseConflict, licenseSource: version.licenseSource, formatCheck: version.formatCheck,
    createdAt: version.createdAt, publishedAt: version.publishedAt, withdrawnAt: version.withdrawnAt,
  }



  async function confirmLicense() {
    const reason = confirmReason.trim()
    if (reason.length < 2) return
    const result = await confirmAction.run(() => api.confirmVersionLicense(currentWork.id, currentVersion.id, reason), t('studio.licenseConfirm.success'))
    if (result) query.reload()
  }
  async function publish() {
    const result = await publishAction.run(() => api.publishVersion(currentWork.id, currentVersion.id), t('studio.published', { semver: currentVersion.semver }))
    if (result) { query.reload(); setConfirmReason('') }
  }
  async function removeDraft() {
    const result = await deleteAction.run(() => api.deleteVersion(currentWork.id, currentVersion.id), t('studio.versionDelete.success'))
    if (result) void navigate({ to: '/studio/works/$workId', params: { workId: currentWork.id }, search: {} })
  }
  async function saveDraft(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const result = await editAction.run(() => api.updateVersion(currentWork.id, currentVersion.id, { semver, notes, previewEntry, prerelease: editPrerelease }), t('studio.versionEdit.success'))
    if (result) { setEditOpen(false); query.reload() }
  }
  async function withdraw() {
    if (withdrawReason.trim().length < 2) return
    const result = await withdrawAction.run(() => api.withdrawVersion(currentWork.id, currentVersion.id, withdrawReason.trim()), t('studio.withdraw.success', { semver: currentVersion.semver }))
    if (result) { setWithdrawOpen(false); setWithdrawReason(''); query.reload() }
  }
  async function reissue() {
    const result = await reissueAction.run(() => api.reissueVersion(currentWork.id, currentVersion.id, { semver: reissueSemver.trim() || undefined, notes: reissueNotes.trim() || undefined, licenseReason: reissueReason.trim() || undefined, publish: true }), t('studio.reissue.success'))
    if (result) { setReissueOpen(false); query.reload() }
  }

  return <div className="mx-auto grid max-w-5xl gap-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <Button asChild variant="ghost" size="sm"><Link to="/studio/works/$workId" params={{ workId: work.id }} search={{}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('studio.upload.back')}</Link></Button>
      <div className="flex flex-wrap gap-2">
        <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: work.id }} search={{ version: version.status === 'published' ? version.id : undefined }}><ExternalLink data-icon="inline-start" aria-hidden="true" />{t('studio.viewFixed')}</Link></Button>
        {isDraft ? <Button variant="ghost" size="sm" onClick={() => setDeleteOpen(true)}><TrashIcon />{t('studio.versionDelete.action')}</Button> : isPublished ? <>
          <Button variant="outline" size="sm" onClick={() => { setWithdrawReason(''); setWithdrawOpen(true) }}>{t('studio.withdrawThis')}</Button>
          <Button variant="outline" size="sm" onClick={() => { setReissueSemver(''); setReissueNotes(''); setReissueReason(''); setReissueOpen(true) }}>{t('studio.reissue.action')}</Button>
        </> : null}
      </div>
    </div>
    <section className="overflow-hidden rounded-xl border bg-card">
      <div className="flex items-center gap-4 p-4">
        <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} className="hidden w-24 shrink-0 rounded-lg border sm:block" />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            {version.prerelease ? <Badge variant="secondary">{t('studio.version.badgePrerelease')}</Badge> : null}
            {summary.isDefault ? <Badge variant="secondary">{t('studio.version.badgeDefault')}</Badge> : null}
            {summary.isLatest ? <Badge variant="outline">{t('studio.version.badgeLatest')}</Badge> : null}
          </div>
          <h1 aria-label={`${displaySemver(version.semver)} ${work.title}`} className="mt-1 flex flex-wrap items-baseline gap-x-2 text-2xl font-semibold tracking-tight"><span className="tabular-nums">{displaySemver(version.semver)}</span><span className="text-sm font-normal text-muted-foreground">{work.title}</span></h1>
          {work.packageName ? <code className="mt-1 block text-xs text-muted-foreground wrap-anywhere">{work.packageName}@{version.semver.replace(/^v/i, '')}</code> : null}
          <p className="mt-2 line-clamp-2 text-sm text-muted-foreground">{version.notes || t('detail.notesEmpty')}</p>
        </div>
      </div>
      <div className={cn('flex flex-wrap items-center gap-2 border-t px-4 py-2 text-xs', isDraft ? 'bg-amber-500/10 text-amber-700 dark:text-amber-300' : isPublished ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300' : 'bg-muted/40 text-muted-foreground')}>
        {isDraft ? <PencilIcon /> : isPublished ? <Check className="size-3.5" aria-hidden="true" /> : null}
        <span className="font-medium">{versionStatusText(t, version.status)}</span>
        <span className="text-muted-foreground">{displayDateTime(t, language, version.publishedAt ?? version.createdAt)}</span>
        {version.formatCheck ? <Badge variant="outline" className="ml-auto font-normal">{version.formatCheck}</Badge> : null}
      </div>
    </section>
    <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_18rem]">
      <div className="grid gap-4">
        {isDraft ? <Card>
          <CardHeader className="pb-3"><CardTitle className="flex flex-wrap items-center gap-2 text-base">{t('studio.publishCheck.title')}<Badge variant={confirmed ? 'secondary' : 'outline'}>{confirmed ? t('studio.publishCheck.ready') : t('studio.publishCheck.blocked')}</Badge></CardTitle></CardHeader>
          <CardContent className="grid gap-3">
            <ul className="grid gap-2 sm:grid-cols-2">
              {[
                { key: 'type', ok: work.kindStatus === 'resolved', label: t('studio.publishCheck.type'), value: workTypeLabel(t, work.kind, work.docSubtype) },
                { key: 'files', ok: version.files.length > 0, label: t('studio.publishCheck.files'), value: String(version.files.length) },
                { key: 'legal', ok: confirmed, label: t('studio.publishCheck.legal'), value: confirmed ? t('studio.publishCheck.legalDone') : t('studio.publishCheck.legalRequired') },
                { key: 'entry', ok: true, label: t('studio.publishCheck.entry'), value: version.preview?.entryPath ?? t('studio.publishCheck.entryAuto') },
              ].map(item => <li key={item.key} className={cn('flex items-center gap-2 rounded-lg border p-2.5', item.ok ? 'bg-card' : 'border-amber-500/30 bg-amber-500/5')}>
                <span className={cn('grid size-6 shrink-0 place-items-center rounded-full', item.ok ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400' : 'bg-amber-500/15 text-amber-600 dark:text-amber-400')}>{item.ok ? <Check className="size-3.5" aria-hidden="true" /> : <X className="size-3.5" aria-hidden="true" />}</span>
                <div className="min-w-0"><p className="text-xs text-muted-foreground">{item.label}</p><p className="truncate text-sm font-medium">{item.value}</p></div>
              </li>)}
            </ul>
            <div className="flex flex-wrap items-center gap-2 border-t pt-3">
              <Button type="button" disabled={!confirmed || publishAction.pending} onClick={() => void publish()}>{publishAction.pending ? t('studio.publishPending') : t('studio.publish')}</Button>
              {!confirmed ? <span className="text-xs text-muted-foreground">{t('studio.publishCheck.confirmFirst')}</span> : null}
            </div>
            <ActionStatus message={publishAction.message} error={publishAction.error} />
          </CardContent>
        </Card> : null}

        {isDraft ? <LegalCard work={work} version={summary} detection={version.legalDetection} confirmedOverride={confirmed} onChanged={() => query.reload()} /> : null}

        {isDraft && confirmationRequired && !version.licenseConfirmation ? <Card>
          <CardHeader className="pb-3"><CardTitle className="text-base">{t('studio.licenseConfirm.title')}</CardTitle></CardHeader>
          <CardContent className="grid gap-3">
            <Field><FieldLabel htmlFor="license-confirm-reason">{t('studio.licenseConfirm.reason')}</FieldLabel><Textarea id="license-confirm-reason" value={confirmReason} maxLength={500} rows={3} onChange={event => setConfirmReason(event.target.value)} placeholder={t('studio.licenseConfirm.reasonPlaceholder')} /></Field>
            <div className="flex items-center justify-between gap-2"><span className="text-xs text-muted-foreground tabular-nums">{confirmReason.length}/500</span><Button type="button" size="sm" disabled={confirmAction.pending || confirmReason.trim().length < 2} onClick={() => void confirmLicense()}>{confirmAction.pending ? t('common.saving') : t('studio.licenseConfirm.submit')}</Button></div>
            <ActionStatus message={confirmAction.message} error={confirmAction.error} />
          </CardContent>
        </Card> : null}

        {isDraft ? <Card>
          <CardHeader className="flex flex-row items-center justify-between gap-2 pb-3"><CardTitle className="text-base">{t('studio.versionInfo.title')}</CardTitle><Button variant="outline" size="sm" onClick={() => setEditOpen(true)}>{t('studio.versionInfo.edit')}</Button></CardHeader>
          <CardContent><dl className="grid gap-3 text-sm sm:grid-cols-2">
            <div className="grid gap-0.5"><dt className="text-xs text-muted-foreground">{t('studio.upload.semverLabel')}</dt><dd className="font-medium tabular-nums">{version.semver}</dd></div>
            <div className="grid gap-0.5"><dt className="text-xs text-muted-foreground">{t('studio.prerelease.label')}</dt><dd className="font-medium">{version.prerelease ? t('common.yes') : t('common.no')}</dd></div>
            <div className="grid gap-0.5 sm:col-span-2"><dt className="text-xs text-muted-foreground">{t('studio.upload.notesLabel')}</dt><dd className="line-clamp-3">{version.notes || t('detail.notesEmpty')}</dd></div>
            <div className="grid gap-0.5 sm:col-span-2"><dt className="text-xs text-muted-foreground">{t('studio.upload.entryLabel')}</dt><dd><code className="wrap-anywhere">{version.preview?.entryPath ?? t('common.notSet')}</code></dd></div>
          </dl></CardContent>
        </Card> : null}

        <Card>
          <CardHeader className="pb-3"><CardTitle className="flex items-center gap-2 text-base">{t('studio.evidence.title')}<Badge variant="secondary" className="tabular-nums">{version.evidence.length}</Badge></CardTitle></CardHeader>
          <CardContent>
            {version.evidence.length ? <ul className="grid gap-2">
              {version.evidence.map((entry, index) => {
                const harness = evidenceText(entry, 'harness')
                const task = evidenceText(entry, 'task')
                const outcome = evidenceText(entry, 'outcome')
                const dateRaw = evidenceText(entry, 'date')
                const date = dateRaw ? displayDateTime(t, language, dateRaw) : ''
                return <li key={typeof entry.id === 'string' ? entry.id : index} className="grid gap-1 rounded-lg border p-3 text-sm">
                  <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{harness || t('evidence.field.harness')}</span>{outcome ? <Badge variant={outcome === 'passed' ? 'secondary' : 'destructive'}>{outcome === 'passed' ? t('evidence.outcome.passed') : outcome === 'failed' ? t('evidence.outcome.failed') : outcome}</Badge> : null}{date ? <span className="ml-auto text-xs text-muted-foreground">{date}</span> : null}</div>
                  {task ? <p className="wrap-anywhere text-muted-foreground">{task}</p> : null}
                </li>
              })}
            </ul> : <p className="text-sm text-muted-foreground">{t('studio.evidence.empty')}</p>}
          </CardContent>
        </Card>

        {isPublished ? <Card>
          <CardHeader className="pb-3"><CardTitle className="text-base">{t('detail.preview.title')}</CardTitle></CardHeader>
          <CardContent className="p-0"><WorkPreview work={work} version={version} /></CardContent>
        </Card> : null}

        <Card>
          <CardHeader className="pb-3"><CardTitle className="flex items-center gap-2 text-base"><FileText className="size-4 text-muted-foreground" aria-hidden="true" />{t('detail.filesCard')}<Badge variant="secondary" className="tabular-nums">{version.files.length}</Badge></CardTitle></CardHeader>
          <CardContent><WorkFiles work={work} version={version} /></CardContent>
        </Card>
      </div>
      <aside className="grid content-start gap-4 text-sm">
        <Card>
          <CardHeader className="pb-3"><CardTitle className="text-base">{t('studio.versionSummary.title')}</CardTitle></CardHeader>
          <CardContent className="grid gap-3">
            <div className="flex items-center gap-3">
              <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} className="w-14 shrink-0 rounded-md border" />
              <div className="min-w-0"><p className="truncate font-medium">{work.title}</p>{work.packageName ? <code className="block text-xs text-muted-foreground wrap-anywhere">{work.packageName}</code> : null}</div>
            </div>
            <dl className="grid gap-2">
              <div className="flex items-center justify-between gap-3"><dt className="text-muted-foreground">{t('studio.versionSummary.status')}</dt><dd><Badge variant={isDraft ? 'secondary' : 'outline'}>{versionStatusText(t, version.status)}</Badge></dd></div>
              <div className="flex items-center justify-between gap-3"><dt className="text-muted-foreground">{t('studio.versionSummary.created')}</dt><dd className="text-xs">{displayDateTime(t, language, version.createdAt)}</dd></div>
              <div className="flex items-center justify-between gap-3"><dt className="text-muted-foreground">{t('studio.versionSummary.format')}</dt><dd><Badge variant="outline">{version.formatCheck}</Badge></dd></div>
              {version.digest ? <div className="grid gap-0.5"><dt className="text-muted-foreground">digest</dt><dd><code className="text-xs wrap-anywhere">{version.digest.slice(0, 26)}…</code></dd></div> : null}
            </dl>
          </CardContent>
        </Card>
        <Card>
          <CardHeader className="pb-3"><CardTitle className="text-base">{t('studio.versionSummary.ref')}</CardTitle></CardHeader>
          <CardContent>
            <div className="flex items-center gap-1 rounded-md border bg-muted/30 px-2 py-1.5">
              <code className="min-w-0 flex-1 truncate text-xs">{refText}</code>
              <Button type="button" size="icon-xs" variant="ghost" aria-label={t('studio.slug.copyRef')} onClick={() => { void navigator.clipboard?.writeText(refText).then(() => setCopiedRef(true)).catch(() => setCopiedRef(false)) }}>{copiedRef ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}</Button>
            </div>
          </CardContent>
        </Card>
      </aside>
    </div>

    <Dialog open={editOpen} onOpenChange={setEditOpen}>
      <DialogContent><DialogHeader><DialogTitle>{t('studio.versionInfo.editTitle')}</DialogTitle><DialogDescription>{t('studio.versionInfo.editDescription')}</DialogDescription></DialogHeader>
        <form className="grid gap-3" onSubmit={saveDraft}>
          <Field><FieldLabel htmlFor="edit-version-semver">{t('studio.upload.semverLabel')}</FieldLabel><Input id="edit-version-semver" value={semver} maxLength={40} onChange={event => setSemver(event.target.value)} /></Field>
          <Field><FieldLabel htmlFor="edit-version-notes">{t('studio.upload.notesLabel')}</FieldLabel><Textarea id="edit-version-notes" value={notes} maxLength={4000} onChange={event => setNotes(event.target.value)} /></Field>
          <Field><FieldLabel htmlFor="edit-version-entry">{t('studio.upload.entryLabel')}</FieldLabel><Input id="edit-version-entry" value={previewEntry} maxLength={200} onChange={event => setPreviewEntry(event.target.value)} /></Field>
          <label className="flex items-center gap-2 text-sm"><input type="checkbox" className="size-4 accent-foreground" checked={editPrerelease} onChange={event => setEditPrerelease(event.target.checked)} />{t('studio.prerelease.label')}</label>
          <ActionStatus message={editAction.message} error={editAction.error} />
          <DialogFooter><Button type="button" variant="outline" onClick={() => setEditOpen(false)}>{t('common.cancel')}</Button><Button type="submit" disabled={editAction.pending}>{editAction.pending ? t('common.saving') : t('common.save')}</Button></DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}><DialogContent><DialogHeader><DialogTitle>{t('studio.versionDelete.title', { semver: version.semver })}</DialogTitle><DialogDescription>{t('studio.versionDelete.description')}</DialogDescription></DialogHeader><ActionStatus error={deleteAction.error} /><DialogFooter><Button variant="outline" onClick={() => setDeleteOpen(false)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={deleteAction.pending} onClick={() => void removeDraft()}>{deleteAction.pending ? t('common.deleting') : t('studio.versionDelete.confirm')}</Button></DialogFooter></DialogContent></Dialog>

    <Dialog open={withdrawOpen} onOpenChange={setWithdrawOpen}><DialogContent><DialogHeader><DialogTitle>{t('studio.withdraw.title', { semver: version.semver })}</DialogTitle><DialogDescription>{t('studio.withdraw.description')}</DialogDescription></DialogHeader><Field><FieldLabel htmlFor="version-withdraw-reason">{t('studio.withdraw.reason')}</FieldLabel><Textarea id="version-withdraw-reason" value={withdrawReason} maxLength={400} onChange={event => setWithdrawReason(event.target.value)} /></Field><ActionStatus error={withdrawAction.error} /><DialogFooter><Button variant="outline" onClick={() => setWithdrawOpen(false)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={withdrawAction.pending || withdrawReason.trim().length < 2} onClick={() => void withdraw()}>{withdrawAction.pending ? t('studio.withdraw.pending') : t('studio.withdraw.confirm')}</Button></DialogFooter></DialogContent></Dialog>

    <Dialog open={reissueOpen} onOpenChange={setReissueOpen}><DialogContent><DialogHeader><DialogTitle>{t('studio.reissue.title', { semver: version.semver })}</DialogTitle><DialogDescription>{t('studio.reissue.description')}</DialogDescription></DialogHeader><div className="grid gap-3"><Field><FieldLabel htmlFor="version-reissue-semver">{t('studio.reissue.semverLabel')}</FieldLabel><Input id="version-reissue-semver" value={reissueSemver} maxLength={40} placeholder={t('studio.reissue.semverPlaceholder')} onChange={event => setReissueSemver(event.target.value)} /></Field><Field><FieldLabel htmlFor="version-reissue-notes">{t('studio.reissue.notesLabel')}</FieldLabel><Textarea id="version-reissue-notes" value={reissueNotes} maxLength={4000} onChange={event => setReissueNotes(event.target.value)} /></Field><Field><FieldLabel htmlFor="version-reissue-reason">{t('studio.reissue.reasonLabel')}</FieldLabel><Textarea id="version-reissue-reason" value={reissueReason} maxLength={500} onChange={event => setReissueReason(event.target.value)} /></Field><ActionStatus error={reissueAction.error} /></div><DialogFooter><Button variant="outline" onClick={() => setReissueOpen(false)}>{t('common.cancel')}</Button><Button disabled={reissueAction.pending} onClick={() => void reissue()}>{reissueAction.pending ? t('studio.reissue.pending') : t('studio.reissue.submit')}</Button></DialogFooter></DialogContent></Dialog>
  </div>
}

function TrashIcon() {
  return <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M3 6h18"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/><path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/></svg>
}

function evidenceText(entry: Record<string, unknown>, key: string): string {
  const value = entry[key]
  return typeof value === 'string' && value ? value : typeof value === 'number' ? String(value) : ''
}

function displaySemver(value?: string | null): string {
  if (!value) return ''
  return /^v/i.test(value) ? value : `v${value}`
}

function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function uploadPhaseText(t: Translate, progress: UploadProgress): string {
  if (progress.phase === 'hashing') return t('studio.upload.phase.hashing')
  if (progress.phase === 'creating') return t('studio.upload.phase.creating')
  if (progress.phase === 'completing') return t('studio.upload.phase.completing')
  if (progress.resumed) return `${t('studio.upload.phase.resumed', { part: progress.partNo, count: progress.partCount, done: progress.uploadedParts })} · ${t('studio.upload.partProgress', { done: progress.uploadedParts, count: progress.partCount })}`
  return `${t('studio.upload.phase.uploading', { part: progress.partNo, count: progress.partCount })} · ${t('studio.upload.partProgress', { done: progress.uploadedParts, count: progress.partCount })}`
}

function ReleaseFlow({ work, versions, readyVersion }: { work: WorkCard; versions: VersionSummary[]; readyVersion: VersionSummary | VersionUploadResult | undefined }) {
  const { t } = useI18n()
  const hasVersion = versions.length > 0
  const hasPublished = versions.some(version => version.status === 'published')
  const typeResolved = work.kindStatus === 'resolved'
  const legalConfirmed = versions.some(version => version.licenseSource === 'user') || readyVersion?.licenseSource === 'user'
  const isPublic = work.visibility === 'public'
  const steps = [
    { key: 'upload', label: t('studio.flow.upload'), done: hasVersion, active: !hasVersion, state: hasVersion ? t('studio.flow.hasVersion') : t('studio.flow.needUpload') },
    { key: 'legal', label: t('studio.flow.legal'), done: typeResolved && legalConfirmed, active: hasVersion && (!typeResolved || !legalConfirmed), state: typeResolved && legalConfirmed ? t('studio.flow.legalDone') : hasVersion ? t('studio.flow.needLegal') : t('studio.flow.waitUpload') },
    { key: 'publish', label: t('studio.flow.publish'), done: hasPublished, active: hasVersion && !hasPublished, state: hasPublished ? t('studio.flow.published') : hasVersion ? t('studio.flow.needPublish') : t('studio.flow.waitVersion') },
    { key: 'public', label: t('studio.flow.public'), done: isPublic, active: !isPublic && hasPublished, state: isPublic ? t('studio.flow.publicDone') : hasPublished ? t('studio.flow.needPublic') : t('studio.flow.waitPublish') },
  ]
  return <section aria-label={t('studio.flow.title')} className="rounded-xl border bg-card px-3 py-3">
    <p className="mb-2 text-xs font-medium text-muted-foreground">{t('studio.flow.title')}</p>
    <ol className="grid grid-cols-2 gap-3 sm:grid-cols-4">
      {steps.map((step, index) => <li key={step.key} className="flex min-w-0 items-center gap-2">
        <span className={cn('grid size-7 shrink-0 place-items-center rounded-full border text-xs font-medium', step.done ? 'border-primary bg-primary text-primary-foreground' : step.active ? 'border-foreground text-foreground' : 'border-border text-muted-foreground')}>
          {step.done ? <Check className="size-3.5" aria-hidden="true" /> : index + 1}
        </span>
        <div className="min-w-0">
          <p className="truncate text-xs font-medium">{step.label}</p>
          <p className={cn('truncate text-[11px]', step.active ? 'text-foreground' : 'text-muted-foreground')}>{step.state}</p>
        </div>
      </li>)}
    </ol>
  </section>
}

/** 上传后识别卡：类型、文档形态、置信度与「修改」入口（§6.3）。 */
function RecognitionCard({ work, upload, onChanged }: { work: WorkCard; upload: VersionUploadResult | null; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [open, setOpen] = useState(false)
  const kind: WorkKind | null = upload?.kind ?? work.kind
  const docSubtype: DocSubtype | null = upload?.docSubtype ?? work.docSubtype
  const kindStatus = upload?.kindStatus ?? work.kindStatus
  const fileCount = upload?.files.length ?? null
  const confidence = upload?.kindConfidence ?? work.kindConfidence
  const [draftKind, setDraftKind] = useState<WorkKind | 'pending'>(kind ?? 'pending')
  const [draftSubtype, setDraftSubtype] = useState<DocSubtype | 'none'>(docSubtype ?? 'none')

  async function save() {
    const patch: { kind?: WorkKind; docSubtype?: DocSubtype | null } = {}
    if (draftKind !== 'pending' && draftKind !== kind) patch.kind = draftKind
    if (draftSubtype === 'none') { if (docSubtype !== null) patch.docSubtype = null }
    else if (draftSubtype !== docSubtype) patch.docSubtype = draftSubtype
    if (!Object.keys(patch).length) { setOpen(false); return }
    const result = await action.run(() => api.updateWork(work.id, patch), t('studio.recognition.saved'))
    if (result) { setOpen(false); onChanged() }
  }

  return <Card>
    <CardHeader>
      <CardTitle className="flex flex-wrap items-center gap-2">{t('studio.recognition.title')}
        <Badge variant={kindStatus === 'resolved' ? 'secondary' : 'outline'}>{kindStatusText(t, kindStatus)}</Badge>
      </CardTitle>
      <CardDescription>{kindStatus === 'resolved' ? t('studio.recognition.detected', { kind: workTypeLabel(t, kind, docSubtype) }) : t('studio.recognition.pending')}</CardDescription>
    </CardHeader>
    <CardContent className="grid gap-2 text-sm">
      {kindStatus === 'resolved'
        ? <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span className="font-medium">{workTypeLabel(t, kind, docSubtype)}</span>
          {fileCount !== null ? <span className="text-muted-foreground">{t('studio.recognition.fileCount', { count: fileCount })}</span> : null}
          <span className="text-muted-foreground">{kindSourceText(t, upload?.kindSource ?? work.kindSource)}</span>
          {confidence ? <span className="text-muted-foreground">{t('studio.recognition.confidence', { confidence: confidenceText(t, confidence) })}</span> : null}
          {confidence === 'low' ? <Badge variant="outline">{t('studio.recognition.ambiguous')}</Badge> : null}
        </div>
        : <p className="text-muted-foreground">{t('studio.recognition.pending')}</p>}
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" variant="outline" onClick={() => { setDraftKind(kind ?? 'pending'); setDraftSubtype(docSubtype ?? 'none'); action.reset(); setOpen(true) }}>{t('studio.recognition.edit')}</Button>
        {kindStatus === 'pending' && kind ? <Badge variant="secondary">{t('studio.recognition.confirm')}</Badge> : null}
      </div>
    </CardContent>
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('studio.recognition.editTitle')}</DialogTitle><DialogDescription>{t('studio.recognition.editDescription')}</DialogDescription></DialogHeader>
        <FieldGroup>
          <Field><FieldLabel htmlFor="recognition-kind">{t('studio.recognition.kind')}</FieldLabel>
            <Select value={draftKind} onValueChange={value => { if (value === 'pending') setDraftKind('pending'); else if ((creatableWorkKinds as readonly string[]).includes(value)) setDraftKind(value as WorkKind) }}>
              <SelectTrigger id="recognition-kind" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup><SelectItem value="pending">{t('kind.pending')}</SelectItem>{kindEntries.map(value => <SelectItem key={value} value={value}>{workTypeLabel(t, value, null)}</SelectItem>)}</SelectGroup></SelectContent>
            </Select>
          </Field>
          {draftKind === 'doc' ? <Field><FieldLabel htmlFor="recognition-subtype">{t('studio.recognition.docSubtype')}</FieldLabel>
            <Select value={draftSubtype} onValueChange={value => { if (value === 'single' || value === 'collection' || value === 'none') setDraftSubtype(value) }}>
              <SelectTrigger id="recognition-subtype" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup><SelectItem value="none">{t('common.notSet')}</SelectItem><SelectItem value="single">{t('kind.doc.single')}</SelectItem><SelectItem value="collection">{t('kind.doc.collection')}</SelectItem></SelectGroup></SelectContent>
            </Select>
          </Field> : null}
        </FieldGroup>
        <ActionStatus error={action.error} />
        <DialogFooter><Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button><Button onClick={() => void save()} disabled={action.pending}>{action.pending ? t('common.saving') : t('studio.recognition.save')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>
}

/** 版权协议卡：检测结果、证据、冲突与「使用检测结果 / 修改 / 未声明」。 */
function LegalCard({ work, version, detection, confirmedOverride, onChanged }: {
  work: WorkCard
  version: Pick<VersionSummary, 'id' | 'semver' | 'license' | 'copyright' | 'licenseConflict' | 'licenseSource'>
  detection?: LegalDetection | null
  confirmedOverride?: boolean
  onChanged: () => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const detectedCopyright = sanitizeCopyright(version.copyright)
  const [editing, setEditing] = useState(false)
  const [kind, setKind] = useState<LicenseDeclaration['kind']>(version.license?.kind ?? 'unspecified')
  const [spdxId, setSpdxId] = useState(version.license?.id ?? '')
  const [customName, setCustomName] = useState(version.license?.name ?? '')
  const [customText, setCustomText] = useState(version.license?.text ?? '')
  const [holder, setHolder] = useState(detectedCopyright?.holder ?? '')
  const [years, setYears] = useState(detectedCopyright?.years ?? '')
  const [notice, setNotice] = useState(detectedCopyright?.notice ?? '')
  const licenses = useApiQuery(['licenses'], () => api.licenses())
  const conflict = version.licenseConflict || detection?.license?.conflict === true
  const evidence = detection?.license?.evidence ?? []
  const copyrightFiles = detection?.copyright?.files ?? []
  const evidenceFiles = [...new Set([...evidence, ...copyrightFiles])]
  const licenseCandidates = detection?.license?.candidates ?? []
  const copyrightNotices = visibleCopyrightNotices(detection?.copyright?.notices ?? [])
  const confirmed = confirmedOverride ?? version.licenseSource === 'user'

  async function save(patch: { license: LicenseDeclaration; copyright: CopyrightDeclaration | null }) {
    const result = await action.run(() => api.updateVersionLegal(work.id, version.id, patch), t('studio.legal.saved'))
    if (result) { setEditing(false); onChanged() }
  }

  function buildLicense(): LicenseDeclaration {
    if (kind === 'spdx') return { kind, id: spdxId.trim() || null, name: spdxId.trim(), url: null, file: null, text: null }
    if (kind === 'custom') return { kind, id: null, name: customName.trim(), url: null, file: null, text: customText.trim() || null }
    if (kind === 'all-rights-reserved') return { kind, id: null, name: '', url: null, file: null, text: null }
    return { kind: 'unspecified', id: null, name: '', url: null, file: null, text: null }
  }

  function buildCopyright(): CopyrightDeclaration | null {
    if (!holder.trim() && !years.trim() && !notice.trim()) return null
    return { holder: holder.trim(), years: years.trim(), notice: notice.trim(), files: copyrightFiles }
  }

  async function useDetected() {
    await save({ license: version.license ?? { kind: 'unspecified', id: null, name: '', url: null, file: null, text: null }, copyright: detectedCopyright })
  }

  async function markUnspecified() {
    await save({ license: { kind: 'unspecified', id: null, name: '', url: null, file: null, text: null }, copyright: null })
  }

  async function saveEdited() {
    if (kind === 'spdx' && !spdxId.trim()) return
    if (kind === 'custom' && !customName.trim()) return
    await save({ license: buildLicense(), copyright: buildCopyright() })
  }

  return <Card id="legal-card">
    <CardHeader className="pb-3">
      <CardTitle className="flex flex-wrap items-center gap-2 text-base">{t('studio.legal.title')}
        <Badge variant={confirmed ? 'secondary' : 'outline'}>{confirmed ? t('studio.legal.confirmed') : t('studio.legal.pendingTitle')}</Badge>
        {conflict ? <Badge variant="destructive" className="h-auto max-w-full whitespace-normal text-left">{t('studio.legal.conflict')}</Badge> : null}
      </CardTitle>
    </CardHeader>
    <CardContent className="grid gap-3 text-sm">
      <dl className="grid gap-2 sm:grid-cols-2">
        <div className="grid gap-1 rounded-lg border bg-muted/20 p-3"><dt className="text-xs text-muted-foreground">{t('studio.legal.license')}</dt><dd className="font-medium">{licenseSummary(t, version.license)}</dd><dd className="text-xs text-muted-foreground">{licenseSourceText(t, version.licenseSource)}</dd></div>
        <div className="grid gap-1 rounded-lg border bg-muted/20 p-3"><dt className="text-xs text-muted-foreground">{t('studio.legal.copyright')}</dt><dd className="font-medium">{copyrightSummary(t, version.copyright)}</dd></div>
      </dl>
      {evidenceFiles.length ? <p className="text-xs text-muted-foreground wrap-anywhere">{t('studio.legal.evidence', { files: evidenceFiles.join('、') })}</p> : null}
      {detection ? <details className="rounded-lg border bg-muted/20">
        <summary className="flex cursor-pointer list-none items-center justify-between gap-2 px-3 py-2 text-xs font-medium"><span>{t('studio.legal.detection')}</span>{detection.license ? <Badge variant="outline" className="font-normal">{confidenceText(t, detection.license.confidence)}</Badge> : null}</summary>
        <div className="grid gap-1 border-t px-3 py-2 text-xs" aria-label={t('studio.legal.detection')}>
          {detection.license ? <p>{t('studio.legal.detectedLicense', { spdx: detection.license.spdxId || t('common.notDeclared'), confidence: confidenceText(t, detection.license.confidence), source: detection.license.source || t('common.notDeclared') })}</p> : null}
          {licenseCandidates.length ? <p className="wrap-anywhere">{t('studio.legal.licenseCandidates', { names: licenseCandidates.map(candidate => `${candidate.name}${candidate.file ? `（${candidate.file}）` : ''}`).join('、') })}</p> : null}
          {copyrightNotices.length ? <p className="wrap-anywhere">{t('studio.legal.copyrightCandidates', { notices: copyrightNotices.join('、') })}</p> : null}
          {detection.warnings.length ? <ul className="ml-4 list-disc text-muted-foreground">{detection.warnings.map(warning => <li key={warning}>{localizeLegalWarning(t, warning)}</li>)}</ul> : null}
        </div>
      </details> : null}
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" variant="outline" disabled={action.pending} onClick={() => void useDetected()}>{t('studio.legal.useDetected')}</Button>
        <Button type="button" size="sm" variant="ghost" onClick={() => { setKind(version.license?.kind ?? 'unspecified'); setSpdxId(version.license?.id ?? ''); setCustomName(version.license?.name ?? ''); setCustomText(version.license?.text ?? ''); setHolder(detectedCopyright?.holder ?? ''); setYears(detectedCopyright?.years ?? ''); setNotice(detectedCopyright?.notice ?? ''); action.reset(); setEditing(true) }}>{t('studio.legal.edit')}</Button>
        <Button type="button" size="sm" variant="ghost" disabled={action.pending} onClick={() => void markUnspecified()}>{t('studio.legal.undeclared')}</Button>
      </div>
      <ActionStatus message={action.message} error={action.error} />
    </CardContent>
    <Dialog open={editing} onOpenChange={setEditing}>
      <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
        <DialogHeader><DialogTitle>{t('studio.legal.title')}</DialogTitle></DialogHeader>
        <FieldGroup>
          <Field><FieldLabel htmlFor="legal-kind">{t('studio.legal.licenseKind')}</FieldLabel>
            <Select value={kind} onValueChange={value => { if (value === 'spdx' || value === 'custom' || value === 'all-rights-reserved' || value === 'unspecified') setKind(value) }}>
              <SelectTrigger id="legal-kind" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup>
                <SelectItem value="spdx">{t('studio.legal.spdx')}</SelectItem>
                <SelectItem value="custom">{t('studio.legal.custom')}</SelectItem>
                <SelectItem value="all-rights-reserved">{t('studio.legal.allRightsReserved')}</SelectItem>
                <SelectItem value="unspecified">{t('studio.legal.unspecified')}</SelectItem>
              </SelectGroup></SelectContent>
            </Select>
          </Field>
          {kind === 'spdx' ? <Field><FieldLabel htmlFor="legal-spdx">{t('studio.legal.spdxId')}</FieldLabel><Input id="legal-spdx" list="legal-spdx-options" value={spdxId} maxLength={80} placeholder={t('studio.legal.spdxPlaceholder')} onChange={event => setSpdxId(event.target.value)} />
            <datalist id="legal-spdx-options">{licenses.data?.map(option => <option key={option.id} value={option.id}>{option.name}</option>)}</datalist>
            {licenses.error ? <FieldDescription>{t('common.loadFailed')}</FieldDescription> : null}
          </Field> : null}
          {kind === 'custom' ? <>
            <Field><FieldLabel htmlFor="legal-name">{t('studio.legal.customName')}</FieldLabel><Input id="legal-name" value={customName} maxLength={200} onChange={event => setCustomName(event.target.value)} /></Field>
            <Field><FieldLabel htmlFor="legal-text">{t('studio.legal.customText')}</FieldLabel><Textarea id="legal-text" value={customText} maxLength={16384} onChange={event => setCustomText(event.target.value)} /></Field>
          </> : null}
          <Field><FieldLabel htmlFor="legal-holder">{t('studio.legal.holder')}</FieldLabel><Input id="legal-holder" value={holder} maxLength={200} onChange={event => setHolder(event.target.value)} /></Field>
          <Field><FieldLabel htmlFor="legal-years">{t('studio.legal.years')}</FieldLabel><Input id="legal-years" value={years} maxLength={40} onChange={event => setYears(event.target.value)} /></Field>
          <Field><FieldLabel htmlFor="legal-notice">{t('studio.legal.notice')}</FieldLabel><Input id="legal-notice" value={notice} maxLength={400} onChange={event => setNotice(event.target.value)} /></Field>
        </FieldGroup>
        <ActionStatus error={action.error} />
        <DialogFooter><Button variant="outline" onClick={() => setEditing(false)}>{t('common.cancel')}</Button><Button onClick={() => void saveEdited()} disabled={action.pending}>{action.pending ? t('studio.legal.saving') : t('studio.legal.save')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>
}

/** Package identifier, availability, and fixed-reference copy. */
function PackageNameCard({ work, versions, onChanged }: { work: WorkCard; versions: VersionSummary[]; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const check = useAction()
  const currentSlug = packageSlug(work.packageName) ?? ''
  const [slug, setSlug] = useState(currentSlug)
  const [availability, setAvailability] = useState<{ available: boolean; suggestions: string[] } | null>(null)
  const [copied, setCopied] = useState('')
  useEffect(() => { setSlug(currentSlug); setAvailability(null) }, [currentSlug])
  const locked = work.defaultVersionId !== null || work.latestVersion !== null || versions.some(version => version.status === 'published')
  const stable = versions.find(version => version.id === work.defaultVersionId) ?? versions.find(version => version.status === 'published' && !version.prerelease)
  const ref = stable && work.packageName ? fixedPackageRef(work.packageName, stable) : ''
  const slugError = validateSlugInput(slug)
  const slugErrorText = slugError === 'empty' ? t('studio.slug.empty') : slugError === 'invalid' ? t('studio.slug.invalid') : ''

  async function checkSlug() {
    if (slugError) return
    const result = await check.run(() => api.checkPackageAvailability(slug), value => value.available ? t('studio.slug.available') : t('studio.slug.taken', { suggestions: value.suggestions.length ? value.suggestions.join(', ') : t('studio.slug.noSuggestions') }))
    if (result) setAvailability({ available: result.available, suggestions: result.suggestions })
  }

  async function saveSlug() {
    if (slugError || !availability?.available) return
    const result = await action.run(() => api.updateWork(work.id, { slug: slug.trim() }), t('studio.slug.saved'))
    if (result) onChanged()
  }

  async function copy(value: string, key: string) {
    if (!value) return
    try { await navigator.clipboard.writeText(value); setCopied(key) } catch { setCopied('') }
  }

  return <Card>
    <CardHeader className="pb-3">
      <CardTitle className="flex items-center gap-2 text-base"><Package className="size-4 text-muted-foreground" aria-hidden="true" />{t('studio.slug.title')}<Badge variant="outline" className="ml-auto font-normal">{locked ? t('studio.slug.lockedShort') : t('studio.slug.editable')}</Badge></CardTitle>
    </CardHeader>
    <CardContent className="grid gap-2 text-sm">
      <div className="flex items-center gap-1 rounded-md border bg-muted/30 px-2 py-1">
        <code className="min-w-0 flex-1 truncate text-xs">{work.packageName ?? t('studio.slug.pending')}</code>
        {work.packageName ? <Button type="button" size="icon-xs" variant="ghost" aria-label={t('studio.workInfo.copyPackage')} onClick={() => void copy(work.packageName ?? '', 'pkg')}>{copied === 'pkg' ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}</Button> : null}
      </div>
      {ref ? <div className="flex items-center gap-1 text-xs text-muted-foreground">
        <code className="min-w-0 flex-1 truncate">{ref}</code>
        <Button type="button" size="icon-xs" variant="ghost" aria-label={t('studio.slug.copyRef')} onClick={() => void copy(ref, 'ref')}>{copied === 'ref' ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}</Button>
      </div> : null}
      {!locked ? <div className="grid gap-2 pt-1">
        <Field><FieldLabel htmlFor="work-slug">slug</FieldLabel><Input id="work-slug" value={slug} maxLength={64} onChange={event => { setSlug(event.target.value); setAvailability(null) }} />
          {slugErrorText ? <FieldDescription className="text-destructive">{slugErrorText}</FieldDescription> : null}
        </Field>
        <div className="flex gap-2">
          <Button type="button" size="xs" variant="outline" disabled={check.pending || !!slugError} onClick={() => void checkSlug()}>{check.pending ? t('common.loading') : t('studio.slug.check')}</Button>
          <Button type="button" size="xs" disabled={action.pending || !availability?.available || slug.trim() === currentSlug} onClick={() => void saveSlug()}>{action.pending ? t('studio.slug.saving') : t('studio.slug.save')}</Button>
        </div>
        <ActionStatus message={check.message} error={check.error} />
        <ActionStatus message={action.message} error={action.error} />
      </div> : null}
    </CardContent>
  </Card>
}

function WorkSettingsCard({ work, onChanged }: { work: WorkCard; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const licenses = useApiQuery(['licenses'], () => api.licenses())
  const [allowFork, setAllowFork] = useState(work.allowFork)
  const [showInstallCount, setShowInstallCount] = useState(work.showInstallCount)
  const [legalForm, setLegalForm] = useState<LegalDefaultsForm>(() => legalDefaultsForm(work))
  const [legalDirty, setLegalDirty] = useState(false)
  const updateLegal = (patch: Partial<LegalDefaultsForm>) => { setLegalDirty(true); setLegalForm(current => ({ ...current, ...patch })) }
  useEffect(() => {
    setAllowFork(work.allowFork)
    setShowInstallCount(work.showInstallCount)
  }, [work.allowFork, work.showInstallCount])
  useEffect(() => { setLegalForm(legalDefaultsForm(work)); setLegalDirty(false) }, [work.id])

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const result = await action.run(() => api.updateWork(work.id, {
      ...(work.visibility === 'public' && allowFork !== work.allowFork ? { allowFork } : {}),
      ...(showInstallCount !== work.showInstallCount ? { showInstallCount } : {}),
      ...(legalDirty ? { legalDefaults: buildLegalDefaults(legalForm) } : {}),
    }), t('studio.settings.saved'))
    if (result) { setLegalDirty(false); onChanged() }
  }

  return <Card>
    <CardHeader className="pb-3"><CardTitle className="text-base">{t('studio.settings.publishing')}</CardTitle></CardHeader>
    <CardContent>
      <form onSubmit={save} className="grid gap-3">
        <div className="flex items-center justify-between gap-3">
          <label htmlFor="work-fork" className="text-sm">{t('studio.settings.allowFork')}</label>
          <Select value={allowFork ? 'yes' : 'no'} onValueChange={value => setAllowFork(value === 'yes')} disabled={work.visibility !== 'public'}><SelectTrigger id="work-fork" className="h-8 w-36"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="no">{t('studio.settings.allowForkNo')}</SelectItem><SelectItem value="yes">{t('studio.settings.allowForkYes')}</SelectItem></SelectGroup></SelectContent></Select>
        </div>
        <div className="flex items-center justify-between gap-3">
          <label htmlFor="work-show-installs" className="text-sm">{t('studio.settings.showInstallCount')}</label>
          <Select value={showInstallCount ? 'yes' : 'no'} onValueChange={value => setShowInstallCount(value === 'yes')}><SelectTrigger id="work-show-installs" className="h-8 w-36"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="no">{t('studio.settings.showInstallCountNo')}</SelectItem><SelectItem value="yes">{t('studio.settings.showInstallCountYes')}</SelectItem></SelectGroup></SelectContent></Select>
        </div>
        <details className="group rounded-lg border">
          <summary className="flex cursor-pointer list-none items-center justify-between gap-2 px-3 py-2 text-sm font-medium">
            <span className="flex items-center gap-2"><FileText className="size-4 text-muted-foreground" aria-hidden="true" />{t('studio.legalDefaults.title')}</span>
            <ChevronRight className="size-4 text-muted-foreground transition group-open:rotate-90" aria-hidden="true" />
          </summary>
          <div className="grid gap-3 border-t p-3">
            <Field><FieldLabel htmlFor="defaults-license-kind">{t('studio.legal.licenseKind')}</FieldLabel>
              <Select value={legalForm.licenseKind} onValueChange={value => { if (value === 'spdx' || value === 'all-rights-reserved' || value === 'unspecified') updateLegal({ licenseKind: value }) }}>
                <SelectTrigger id="defaults-license-kind" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent><SelectGroup>
                  <SelectItem value="spdx">{t('studio.legal.spdx')}</SelectItem>
                  <SelectItem value="all-rights-reserved">{t('studio.legal.allRightsReserved')}</SelectItem>
                  <SelectItem value="unspecified">{t('studio.legal.unspecified')}</SelectItem>
                </SelectGroup></SelectContent>
              </Select>
            </Field>
            {legalForm.licenseKind === 'spdx' ? <Field><FieldLabel htmlFor="defaults-spdx">{t('studio.legal.spdxId')}</FieldLabel>
              <Input id="defaults-spdx" list="defaults-spdx-options" value={legalForm.spdxId} maxLength={80} placeholder={t('studio.legal.spdxPlaceholder')} onChange={event => {
                const id = event.target.value
                const option = licenses.data?.find(item => item.id === id)
                updateLegal({ spdxId: id, spdxName: option?.name ?? legalForm.spdxName })
              }} />
              <datalist id="defaults-spdx-options">{licenses.data?.map(option => <option key={option.id} value={option.id}>{option.name}</option>)}</datalist>
              {licenses.error ? <FieldDescription>{t('common.loadFailed')}</FieldDescription> : null}
            </Field> : null}
            <Field><FieldLabel htmlFor="defaults-holder">{t('studio.legal.holder')}</FieldLabel><Input id="defaults-holder" value={legalForm.copyrightHolder} maxLength={200} onChange={event => updateLegal({ copyrightHolder: event.target.value })} /></Field>
            <Field><FieldLabel htmlFor="defaults-years">{t('studio.legal.years')}</FieldLabel><Input id="defaults-years" value={legalForm.copyrightYears} maxLength={40} onChange={event => updateLegal({ copyrightYears: event.target.value })} /></Field>
            <Field><FieldLabel htmlFor="defaults-notice">{t('studio.legal.notice')}</FieldLabel><Input id="defaults-notice" value={legalForm.copyrightNotice} maxLength={400} onChange={event => updateLegal({ copyrightNotice: event.target.value })} /></Field>
          </div>
        </details>
        <ActionStatus message={action.message} error={action.error} />
        <Button type="submit" className="justify-self-start" variant="outline" size="sm" disabled={action.pending}>{action.pending ? t('studio.settings.pending') : t('studio.settings.save')}</Button>
      </form>
    </CardContent>
  </Card>
}

function StudioIssueRow({ issue, mode }: { issue: Issue; mode: 'todo' | 'submitted' }) {
  const { t, language } = useI18n()
  // /api/me/issues 只返回 Issue 本身；缺作品标题时按 workId 懒取一次，失败就显示 ID。
  const knownTitle = issue.work?.title ?? null
  const workTitleQuery = useApiQuery(
    ['studio-issue-work', issue.workId, knownTitle ? 'known' : 'load'],
    async () => knownTitle ?? (await api.getWork(issue.workId)).work.title,
  )
  const workTitle = knownTitle ?? workTitleQuery.data ?? issue.workId
  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader className="gap-1">
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <Badge variant={issue.state === 'open' ? 'secondary' : 'outline'}>{issueStateText(t, issue.state)}</Badge>
        <span>#{issue.number}</span>
        {issue.stateReason ? <span>{issueStateReasonText(t, issue.stateReason)}</span> : null}
        {issue.labels.map(label => <span key={label.id} className="inline-flex items-center gap-1 rounded-full border px-2 py-0.5"><span aria-hidden="true" className="size-2 rounded-full" style={{ backgroundColor: `#${label.color}` }} />{label.name}</span>)}
        <span className="ml-auto">{displayDateTime(t, language, issue.updatedAt)}</span>
      </div>
      <CardTitle className="text-base">{issue.title}</CardTitle>
      <CardDescription>{t('studio.submitted.issueMeta', { work: workTitle, number: issue.number })}</CardDescription>
    </CardHeader>
    <CardFooter className="flex flex-wrap gap-2 pt-0">
      <Button asChild size="sm" variant="outline"><Link to="/works/$workId/issues/$number" params={{ workId: issue.workId, number: String(issue.number) }}>{t('studio.submitted.viewIssue')}</Link></Button>
      <Button asChild size="sm" variant="ghost"><Link to="/works/$workId" params={{ workId: issue.workId }}>{mode === 'todo' ? t('studio.todo.viewWork') : t('studio.submitted.viewWork')}</Link></Button>
    </CardFooter>
  </Card>
}

function SubmittedReportCard({ report }: { report: Report }) {
  const { t, language } = useI18n()
  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader className="gap-1">
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <Badge variant={report.status === 'open' ? 'secondary' : 'outline'}>{reportStatusText(t, report.status)}</Badge>
        <span>{reportCategoryText(t, report.category)}</span>
        <span className="ml-auto">{displayDateTime(t, language, report.createdAt)}</span>
      </div>
      <CardTitle className="text-base">{report.work.title}</CardTitle>
      <CardDescription>{report.versionId ? t('studio.submitted.reportWithVersion', { id: report.versionId }) : t('studio.submitted.reportWorkLevel')}</CardDescription>
    </CardHeader>
    <CardContent className="grid gap-2 text-sm">
      <p className="text-muted-foreground">{report.detail}</p>
      {report.resolution ? <p><strong>{t('studio.submitted.reportResolution')}{t('common.colon')}</strong>{report.resolution}</p> : null}
      <p className="text-xs text-muted-foreground">{t('studio.submitted.reportNote')}</p>
    </CardContent>
    <CardFooter className="flex flex-wrap gap-2">
      <Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{ workId: report.work.id }} search={report.versionId ? { version: report.versionId } : {}}>{t('studio.submitted.viewVersion')}</Link></Button>
    </CardFooter>
  </Card>
}
