import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, ArrowUpRight, ChartNoAxesColumn, Check, Copy, Ellipsis, ExternalLink, Plus, Upload } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, ErrorDetails, FormError, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { NoResults, Note, PageHeading } from '@/components/review-ui'
import { WorkCover } from '@/components/work-cover'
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
  VersionUploadResult, WorkCard, WorkKind,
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
import { listStoredUploads, MULTIPART_PART_SIZE, planUpload, uploadZipMultipart, type StoredUpload, type UploadProgress } from '@/lib/multipart-upload'
import { useAction, useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'

const studioRoute = getRouteApi('/studio')
const studioWorkRoute = getRouteApi('/studio/works/$workId')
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
      <WorkCover kind={work.kind} cover={work.cover} />
      <Badge variant={work.visibility === 'public' ? 'secondary' : 'outline'} className="absolute top-2 left-2 bg-background/90 shadow-sm">{visibility}</Badge>
      {work.state !== 'active' ? <Badge variant={work.state === 'taken_down' ? 'destructive' : 'outline'} className={cn('absolute top-2 right-2 shadow-sm', work.state === 'taken_down' ? 'bg-destructive text-white' : 'bg-background/90')}>{work.state === 'taken_down' ? t('common.takenDown') : t('studio.archived')}</Badge> : null}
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

/** 创建页不再出现类型下拉；类型由首个上传版本自动识别。 */
function CreateWorkDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const navigate = studioRoute.useNavigate()
  const action = useAction()
  const [tagInput, setTagInput] = useState('')
  const [fieldError, setFieldError] = useState('')
  const tags = parseWorkTags(tagInput)
  const tagError = validateWorkTagsText(t, tags)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const title = String(form.get('title') ?? '').trim()
    const summary = String(form.get('summary') ?? '').trim()
    if (!title) { setFieldError(t('studio.create.titleRequired')); return }
    const work = await action.run(() => api.createWork({ title, summary, tags, allowFork: false }))
    if (!work) return
    setTagInput('')
    setFieldError('')
    onClose()
    void navigate({ to: '/studio/works/$workId', params: { workId: work.id } })
  }
  return <Dialog open={open} onOpenChange={value => { if (!value) { setTagInput(''); setFieldError(''); action.reset(); onClose() } }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader><DialogTitle>{t('studio.create.title')}</DialogTitle><DialogDescription>{t('studio.create.description')}</DialogDescription></DialogHeader>
      <form onSubmit={submit} className="grid gap-4">
        <FieldGroup>
          <Field><FieldLabel htmlFor="new-title">{t('studio.create.titleLabel')}</FieldLabel><Input id="new-title" name="title" maxLength={80} required /></Field>
          <Field><FieldLabel htmlFor="new-summary">{t('studio.create.summaryLabel')}</FieldLabel><Textarea id="new-summary" name="summary" maxLength={400} /></Field>
          <WorkTagInput value={tagInput} count={tags.length} error={tagError} onChange={setTagInput} />
          <p className="text-xs text-muted-foreground">{t('studio.upload.recognizeNote')}</p>
        </FieldGroup>
        <ActionStatus message={action.message} error={action.error} />
        <FormError message={fieldError} />
        <DialogFooter><Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button><Button type="submit" disabled={action.pending || !!tagError}>{action.pending ? t('studio.create.creating') : t('studio.create.submit')}</Button></DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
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
  const [legalTargetId, setLegalTargetId] = useState<string | null>(null)
  const earlyReadyIds = (versionsQuery.data?.items ?? []).filter(version => version.status === 'ready').map(version => version.id)
  const earlyLegalTargetId = legalTargetId ?? selectLegalTargetId(earlyReadyIds, null)
  // 版本列表只带摘要；重新打开页面后要单独读所选版本详情，才能恢复 legalDetection 的候选/证据。
  // W-02：目标必须绑定明确 versionId；新的临时上传只能由 legalTargetId 指定，不能回填到首个 ready。
  const legalDetailQuery = useApiQuery(
    ['studio-legal-detail', workId, earlyLegalTargetId ?? 'none'],
    async () => earlyLegalTargetId ? (await api.getWork(workId, earlyLegalTargetId)).version : null,
  )
  const [selectedFiles, setSelectedFiles] = useState<File[]>([])
  const [uploadProgress, setUploadProgress] = useState<UploadProgress | null>(null)
  const [resumable, setResumable] = useState<StoredUpload[]>([])
  const [semver, setSemver] = useState('v1.0.0')
  const [notes, setNotes] = useState('')
  const [previewEntry, setPreviewEntry] = useState('')
  const [prerelease, setPrerelease] = useState(false)
  const [lastUpload, setLastUpload] = useState<VersionUploadResult | null>(null)
  const [fieldError, setFieldError] = useState('')
  const [uploadKey, setUploadKey] = useState(0)
  const uploadAction = useAction()
  const publishAction = useAction()
  const [withdrawTarget, setWithdrawTarget] = useState<VersionSummary | null>(null)
  const [withdrawReason, setWithdrawReason] = useState('')
  const [archiveConfirm, setArchiveConfirm] = useState(false)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [deleteTitle, setDeleteTitle] = useState('')
  const withdrawAction = useAction()
  const lifecycle = useAction()

  // 带预发布后缀时默认勾选；作者仍可手动取消。
  useEffect(() => { if (isPrereleaseSemver(semver)) setPrerelease(true) }, [semver])
  // 刷新后列出未完成分片会话；重新选择同一文件夹/文件即可续传。
  useEffect(() => { setResumable(listStoredUploads(workId)) }, [workId])

  if (workQuery.loading && !workQuery.data) return <div className="grid gap-4"><LoadingBlock label={t('studio.upload.loadingWork')} /></div>
  if (workQuery.error && !workQuery.data) {
    if (workQuery.error.status === 404) return <NoResults title={t('studio.upload.notFoundTitle')} detail={t('studio.upload.notFoundDetail')} />
    return <div className="grid gap-4"><ErrorBlock error={workQuery.error} title={t('detail.loadFailed')} onRetry={workQuery.reload} /></div>
  }
  const work = workQuery.data?.work
  if (!work) return <LoadingBlock />
  const currentWork = work
  // 真实 API 对归档作品的 capabilities.canEdit=false；owner 仍应进入只读维护页
  // 解档/删除，而不是被误判成「没有维护权限」。
  const archivedWork = work.state === 'archived'
  if (!work.capabilities.canEdit && !(archivedWork && isWorkOwner(work, user))) return <div className="grid gap-4"><NoResults title={t('studio.upload.noPermissionTitle')} detail={t('studio.upload.noPermissionDetail')} /><Button asChild variant="outline" className="justify-self-start"><Link to="/studio" search={{}}>{t('studio.upload.back')}</Link></Button></div>

  async function performUpload() {
    if (currentWork.archived) { setFieldError(t('studio.archivedReadOnlyDetail')); return }
    if (!selectedFiles.length) { setFieldError(t('studio.upload.fileRequired')); return }
    if (!/^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(semver.trim())) { setFieldError(t('studio.upload.semverInvalid')); return }
    if (!notes.trim()) { setFieldError(t('studio.upload.notesRequired')); return }
    setFieldError('')
    // 来自文件夹选择（webkitRelativePath 非空）时即使只有 1 个文件也按文件夹打包，
    // 保留相对路径语义；普通多选文件同样先打包 ZIP。
    const fromFolder = selectedFiles.some(entry => !!entry.webkitRelativePath)
    const single = selectedFiles.length === 1 && !fromFolder ? selectedFiles[0] : null
    const totalSize = selectedFiles.reduce((sum, entry) => sum + entry.size, 0)
    const plan = planUpload({ kind: single ? 'file' : 'folder', size: totalSize })
    const success = (result: VersionUploadResult) => t('studio.upload.success', { semver: result.semver, id: result.id, status: versionStatusText(t, result.status) })
    try {
      const version = await uploadAction.run(async () => {
        try {
          if (plan.mode === 'artifact' && single) {
            return await api.createVersion(currentWork.id, {
              semver: semver.trim(), notes: notes.trim(), artifact: single, prerelease,
              previewEntry: previewEntry.trim() || undefined,
            })
          }
          setUploadProgress({ phase: 'hashing', partNo: 0, partCount: 0, uploadedParts: 0, resumed: false })
          const singleZip = single !== null && /\.zip$/i.test(single.name)
          const zipBlob = singleZip ? single : await createStoreZip(filesToZipEntries(selectedFiles, { stripRootFolder: fromFolder }))
          const slug = packageSlug(currentWork.packageName) ?? 'work'
          const filename = single ? single.name : `${slug}-${semver.trim().replace(/^v/i, '')}.zip`
          const completed = await uploadZipMultipart({
            workId: currentWork.id, blob: zipBlob, filename, api,
            partSize: plan.mode === 'multipart' ? plan.partSize : MULTIPART_PART_SIZE,
            onProgress: value => setUploadProgress(value),
          })
          setUploadProgress({ phase: 'completing', partNo: 0, partCount: 0, uploadedParts: 0, resumed: false })
          return await api.createVersion(currentWork.id, {
            semver: semver.trim(), notes: notes.trim(), uploadId: completed.uploadId, prerelease,
            previewEntry: previewEntry.trim() || undefined,
          })
        } catch (cause) {
          // UploadError 的 code 用于中英文错误文案；保留原始 message。
          if (cause instanceof Error && !(cause instanceof ApiError) && 'code' in cause && typeof (cause as { code?: unknown }).code === 'string') {
            throw new ApiError(0, (cause as { code: string }).code, cause.message)
          }
          throw cause
        }
      }, success)
      if (version) {
        setSelectedFiles([])
        setNotes('')
        setPreviewEntry('')
        setPrerelease(false)
        setUploadKey(value => value + 1)
        setLastUpload(version)
        setLegalTargetId(version.id)
        versionsQuery.reload()
        workQuery.reload()
      }
    } finally {
      setUploadProgress(null)
      setResumable(listStoredUploads(currentWork.id))
    }
  }

  function upload(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    void performUpload()
  }

  async function publish(version: VersionSummary) {
    // W-02：法务 409 必须回到本次点击的目标版本，而不是首个 ready。
    const result = await publishAction.run(async () => {
      try {
        return await api.publishVersion(currentWork.id, version.id)
      } catch (cause) {
        if (cause instanceof ApiError && cause.status === 409) {
          setLegalTargetId(version.id)
          window.setTimeout(() => document.getElementById('legal-card')?.scrollIntoView({ behavior: 'smooth', block: 'center' }), 50)
        }
        throw cause
      }
    }, outcome => publishSuccessMessage(t, version, outcome, versions, currentWork.packageName))
    if (result !== undefined) {
      versionsQuery.reload()
      workQuery.reload()
    }
  }

  async function withdraw() {
    const target = withdrawTarget
    if (!target) return
    const reason = withdrawReason.trim()
    if (reason.length < 2) return
    const result = await withdrawAction.run(() => api.withdrawVersion(currentWork.id, target.id, reason), t('studio.withdraw.success', { semver: target.semver }))
    if (result !== undefined) {
      setWithdrawTarget(null)
      setWithdrawReason('')
      versionsQuery.reload()
      workQuery.reload()
    }
  }

  async function archiveWork() {
    const result = await lifecycle.run(() => api.archiveWork(currentWork.id), t('studio.archive.success'))
    if (result) {
      setArchiveConfirm(false)
      workQuery.reload()
      versionsQuery.reload()
    }
  }

  async function unarchiveWork() {
    const result = await lifecycle.run(() => api.unarchiveWork(currentWork.id), t('studio.unarchive.success'))
    if (result) {
      workQuery.reload()
      versionsQuery.reload()
    }
  }

  async function deleteWork() {
    if (deleteTitle.trim() !== currentWork.title) return
    const result = await lifecycle.run(() => api.deleteWork(currentWork.id), t('studio.delete.success'))
    if (result) {
      setDeleteOpen(false)
      void navigate({ to: '/studio', search: {} })
    }
  }

  const visibility = work.visibility === 'public' ? t('visibility.public') : t('visibility.private')
  const versions = versionsQuery.data?.items ?? []
  const archived = work.state === 'archived'
  const defaultVersion = versions.find(version => version.id === work.defaultVersionId)
  const readyVersions = versions.filter(version => version.status === 'ready')
  const readyVersion = readyVersions[0] ?? (lastUpload && lastUpload.status === 'ready' ? lastUpload : undefined)
  const readyIds = [...new Set([...readyVersions.map(version => version.id), ...(lastUpload?.status === 'ready' ? [lastUpload.id] : [])])]
  const legalTarget = selectLegalTargetId(readyIds, legalTargetId)
  const reloadedLegalVersion = legalDetailQuery.data && legalDetailQuery.data.id === legalTarget ? legalDetailQuery.data : null
  const legalTargetVersion = versions.find(version => version.id === legalTarget) ?? (lastUpload?.id === legalTarget ? lastUpload : undefined)
  const legalDetection = legalDetectionForTarget(legalTarget, lastUpload, legalDetailQuery.data)

  const versionList = <Card>
    <CardHeader><CardTitle>{t('studio.versionsCard.title')}</CardTitle><CardDescription>{t('studio.versionsCard.description')}</CardDescription></CardHeader>
    <CardContent className="grid gap-3">
      {versionsQuery.loading ? <LoadingBlock label={t('studio.versions.loading')} />
        : versionsQuery.error ? <ErrorBlock error={versionsQuery.error} title={t('studio.versions.failedTitle')} onRetry={versionsQuery.reload} />
          : versions.length ? <ol className="relative ml-2 grid gap-4 border-l pl-4">
            {versions.map(version => <li key={version.id} className="relative grid min-w-0 gap-2">
              <span aria-hidden="true" className={cn('absolute -left-[1.32rem] top-1.5 size-2.5 rounded-full border-2 border-background', version.status === 'published' ? 'bg-foreground' : version.status === 'ready' ? 'bg-muted-foreground' : version.status === 'withdrawn' || version.status === 'quarantined' ? 'bg-destructive' : 'bg-border')} />
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="font-medium wrap-anywhere">{version.semver}</span>
                <code className="text-xs text-muted-foreground wrap-anywhere">{version.id}</code>
                <Badge variant={version.status === 'quarantined' ? 'destructive' : 'outline'}>{versionStatusText(t, version.status)}</Badge>
                {version.prerelease ? <Badge variant="secondary">{t('studio.version.badgePrerelease')}</Badge> : null}
                {version.isDefault || version.id === work.defaultVersionId ? <Badge variant="secondary">{t('studio.version.badgeDefault')}</Badge> : null}
                {version.isLatest || version.id === work.latestVersion?.id ? <Badge variant="outline">{t('studio.version.badgeLatest')}</Badge> : null}
              </div>
              <p className="text-sm text-muted-foreground wrap-anywhere">{version.notes || t('detail.notesEmpty')}</p>
              <p className="text-xs text-muted-foreground wrap-anywhere">{describeVersionTimeText(t, language, version)}{version.digest ? ` · ${version.digest.slice(0, 23)}…` : ''}</p>
              <p className="text-xs text-muted-foreground wrap-anywhere">{licenseSummary(t, version.license)} · {copyrightSummary(t, version.copyright)}</p>
              <div className="flex flex-wrap gap-2">
                {version.status === 'ready' && !archived ? <Button type="button" size="sm" variant={legalTarget === version.id ? 'secondary' : 'outline'} onClick={() => { setLegalTargetId(version.id); window.setTimeout(() => document.getElementById('legal-card')?.scrollIntoView({ behavior: 'smooth', block: 'center' }), 30) }}>{t('studio.legal.selectVersion')}</Button> : null}
                {version.status === 'ready' && !archived ? <Button type="button" size="sm" disabled={uploadAction.pending || publishAction.pending} onClick={() => { setLegalTargetId(version.id); void publish(version) }}>{t('studio.publish')}</Button> : null}
                {version.status === 'published' && !archived ? <Button type="button" size="sm" variant="ghost" onClick={() => { setWithdrawTarget(version); setWithdrawReason('') }}>{t('studio.withdrawThis')}</Button> : null}
                <Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{ workId: work.id }} search={{ version: version.id }}>{t('studio.viewFixed')}</Link></Button>
              </div>
            </li>)}
          </ol>
            : <p className="text-sm text-muted-foreground">{t('studio.noVersions')}</p>}
      <ActionStatus message={publishAction.message} error={publishAction.error} />
    </CardContent>
  </Card>

  const lifecycleCard = <Card>
    <CardHeader><CardTitle><h2>{t('studio.lifecycle.title')}</h2></CardTitle></CardHeader>
    <CardContent className="grid gap-2">
      {archived
        ? <Button type="button" variant="outline" disabled={lifecycle.pending} onClick={() => void unarchiveWork()}>{t('studio.lifecycle.unarchive')}</Button>
        : <Button type="button" variant="outline" disabled={lifecycle.pending} onClick={() => { lifecycle.reset(); setArchiveConfirm(true) }}>{t('studio.lifecycle.archive')}</Button>}
      <Button type="button" variant="destructive" disabled={lifecycle.pending} onClick={() => { lifecycle.reset(); setDeleteTitle(''); setDeleteOpen(true) }}>{t('studio.lifecycle.delete')}</Button>
      <ActionStatus message={lifecycle.message} error={lifecycle.error} />
    </CardContent>
  </Card>

  return <div className="grid gap-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/studio" search={{}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('studio.upload.back')}</Link></Button>
      <div className="flex flex-wrap items-center gap-1">
        <Button asChild variant="outline" size="sm"><Link to="/studio/works/$workId/analytics" params={{ workId: work.id }}><ChartNoAxesColumn data-icon="inline-start" aria-hidden="true" />{t('analytics.enterWork')}</Link></Button>
        <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: work.id }}><ExternalLink data-icon="inline-start" aria-hidden="true" />{t('studio.viewWork')}</Link></Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild><Button type="button" size="icon" variant="ghost" aria-label={t('studio.lifecycle.more')}><Ellipsis aria-hidden="true" /></Button></DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            {archived
              ? <DropdownMenuItem onSelect={() => void unarchiveWork()}>{t('studio.lifecycle.unarchive')}</DropdownMenuItem>
              : <DropdownMenuItem onSelect={() => { lifecycle.reset(); setArchiveConfirm(true) }}>{t('studio.lifecycle.archive')}</DropdownMenuItem>}
            <DropdownMenuSeparator />
            <DropdownMenuItem className="text-destructive" onSelect={() => { lifecycle.reset(); setDeleteTitle(''); setDeleteOpen(true) }}>{t('studio.lifecycle.delete')}</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>

    <header className="flex min-w-0 items-start gap-4">
      <WorkCover kind={work.kind} cover={work.cover} eager className="hidden w-36 shrink-0 rounded-lg border md:block lg:w-40" />
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
          <span className="font-medium text-foreground">{workTypeLabel(t, work.kind, work.docSubtype)}</span>
          <span aria-hidden="true">·</span>
          <Badge variant="outline">{visibility}</Badge>
          <span aria-hidden="true">·</span>
          <span>{channelLabel(t, work)}</span>
          {work.state === 'archived' ? <Badge variant="secondary">{t('studio.archived')}</Badge> : null}
          {work.state === 'taken_down' ? <Badge variant="destructive">{t('common.takenDown')}</Badge> : null}
        </div>
        <h1 className="mt-2 wrap-break-word text-2xl font-semibold tracking-tight sm:text-3xl">{work.title}</h1>
        {work.packageName ? <p className="mt-1 text-xs text-muted-foreground"><code className="wrap-anywhere">{work.packageName}</code></p> : null}
        {work.tags.length ? <div className="mt-2"><WorkTagBadges tags={work.tags} /></div> : null}
      </div>
    </header>

    {archived ? <Note title={t('studio.archivedReadOnlyTitle')}>{t('studio.archivedReadOnlyDetail')}</Note> : null}
    {work.state === 'taken_down' ? <Note title={t('detail.takenDown.ownerNote')} destructive><Link to="/works/$workId" params={{ workId: work.id }} className="underline underline-offset-2">{t('studio.viewWork')}</Link></Note> : null}

    <ReleaseFlow work={work} versions={versions} readyVersion={readyVersion} />

    <div className="grid min-w-0 items-start gap-5 lg:grid-cols-[minmax(0,1fr)_18rem]">
      <div className="grid min-w-0 gap-4">
        {!archived ? <Card>
          <CardHeader><CardTitle>{t('studio.upload.formTitle')}</CardTitle></CardHeader>
          <CardContent className="grid gap-3">
            <p className="text-xs text-muted-foreground">{t('studio.upload.constraints')}</p>
            <form onSubmit={upload} className="grid gap-4" noValidate>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="artifact-file">{t('studio.upload.fileLabel')}</FieldLabel>
                  <Input key={uploadKey} id="artifact-file" type="file" multiple onChange={event => setSelectedFiles(Array.from(event.target.files ?? []))} />
                  {selectedFiles.length ? <FieldDescription>{t('studio.upload.selection', { count: selectedFiles.length, size: (selectedFiles.reduce((sum, entry) => sum + entry.size, 0) / 1024).toFixed(1) })}</FieldDescription> : null}
                </Field>
                <Field>
                  <FieldLabel htmlFor="artifact-folder">{t('studio.upload.folderLabel')}</FieldLabel>
                  <Input
                    key={`folder-${uploadKey}`}
                    id="artifact-folder"
                    type="file"
                    multiple
                    ref={node => { if (node) { node.setAttribute('webkitdirectory', ''); node.setAttribute('directory', '') } }}
                    onChange={event => setSelectedFiles(Array.from(event.target.files ?? []))}
                  />
                  <FieldDescription>{t('studio.upload.folderHint')}</FieldDescription>
                </Field>
                <FieldGroup className="grid gap-4 sm:grid-cols-2">
                  <Field><FieldLabel htmlFor="artifact-semver">{t('studio.upload.semverLabel')}</FieldLabel><Input id="artifact-semver" value={semver} maxLength={40} onChange={event => setSemver(event.target.value)} /></Field>
                  <Field><FieldLabel htmlFor="artifact-entry">{t('studio.upload.entryLabel')}</FieldLabel><Input id="artifact-entry" value={previewEntry} maxLength={200} placeholder={t('studio.upload.entryPlaceholder')} onChange={event => setPreviewEntry(event.target.value)} /></Field>
                </FieldGroup>
                <Field>
                  <label className="flex items-start gap-2 text-sm">
                    <input type="checkbox" className="mt-0.5 size-4 accent-foreground" checked={prerelease} onChange={event => setPrerelease(event.target.checked)} />
                    <span><span className="font-medium">{t('studio.prerelease.label')}</span><span className="mt-0.5 block text-xs text-muted-foreground">{t('studio.prerelease.hint')}</span></span>
                  </label>
                  {!prerelease && isPrereleaseSemver(semver) ? <FieldDescription>{t('studio.prerelease.suggest')}</FieldDescription> : null}
                </Field>
                <Field><FieldLabel htmlFor="artifact-notes">{t('studio.upload.notesLabel')}</FieldLabel><Textarea id="artifact-notes" value={notes} maxLength={400} onChange={event => setNotes(event.target.value)} /></Field>
              </FieldGroup>
              {uploadProgress ? <div className="grid gap-1" role="status" aria-live="polite">
                <div className="h-2 overflow-hidden rounded-full bg-muted">
                  <div className="h-full bg-foreground transition-[width]" style={{ width: `${uploadProgress.partCount ? Math.round((uploadProgress.uploadedParts / uploadProgress.partCount) * 100) : 0}%` }} />
                </div>
                <p className="text-xs text-muted-foreground">{uploadPhaseText(t, uploadProgress)}</p>
              </div> : null}
              {resumable.length && !uploadProgress ? <Note title={t('studio.upload.resumeTitle')}>{t('studio.upload.resumeHint', { count: resumable.length })}</Note> : null}
              {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
              <ActionStatus message={uploadAction.message} error={uploadAction.error} />
              <ErrorDetails error={uploadAction.error} />
              <div className="flex flex-wrap gap-2">
                <Button type="submit" className="justify-self-start" disabled={uploadAction.pending}><Upload data-icon="inline-start" aria-hidden="true" />{uploadAction.pending ? t('studio.upload.pending') : t('studio.upload.submit')}</Button>
                {resumable.length ? <Button type="button" variant="outline" disabled={uploadAction.pending || !selectedFiles.length} onClick={() => void performUpload()}>{t('studio.upload.retry')}</Button> : null}
              </div>
            </form>
          </CardContent>
        </Card> : null}

        {!archived ? <RecognitionCard work={work} upload={lastUpload} onChanged={() => { workQuery.reload(); versionsQuery.reload() }} /> : null}
        {!archived && legalTargetVersion ? <LegalCard work={work} version={reloadedLegalVersion ?? legalTargetVersion} detection={legalDetection} onChanged={() => { versionsQuery.reload(); workQuery.reload(); legalDetailQuery.reload() }} /> : null}

        {versionList}
      </div>

      <aside className="grid min-w-0 gap-4 self-start lg:sticky lg:top-[calc(var(--yaji-header-height)+1rem)]">
        {!archived ? <PackageNameCard work={work} versions={versions} onChanged={() => { workQuery.reload(); versionsQuery.reload() }} /> : null}
        {!archived ? <WorkSettingsCard work={work} versions={versions} onChanged={() => { workQuery.reload(); versionsQuery.reload() }} /> : null}
        {!archived ? <Card>
          <CardHeader><CardTitle><h2>{t('studio.visibilityCard.title')}</h2></CardTitle></CardHeader>
          <CardContent className="grid gap-2">
            <VisibilityActions work={work} onChanged={workQuery.reload} />
          </CardContent>
        </Card> : null}
        {lifecycleCard}
        {!archived ? <Card>
          <CardHeader><CardTitle><h2>{t('studio.defaults.title')}</h2></CardTitle><CardDescription>{t('studio.settings.description')}</CardDescription></CardHeader>
          <CardContent className="grid gap-2 text-sm">
            <p>{t('studio.settings.defaultVersion')}{t('common.colon')}{defaultVersion?.semver ?? t('studio.settings.noStable')}</p>
            <p>{t('studio.settings.latestVersion')}{t('common.colon')}{work.latestVersion?.semver ?? t('common.notSet')}</p>
          </CardContent>
        </Card> : null}
        <p className="text-xs text-muted-foreground">{t('studio.git.short')}</p>
      </aside>
    </div>

    <Dialog open={withdrawTarget !== null} onOpenChange={open => { if (!open) setWithdrawTarget(null) }}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('studio.withdraw.title', { semver: withdrawTarget?.semver ?? '' })}</DialogTitle><DialogDescription>{t('studio.withdraw.description')}</DialogDescription></DialogHeader>
        <FieldGroup><Field><FieldLabel htmlFor="withdraw-reason">{t('studio.withdraw.reason')}</FieldLabel><Textarea id="withdraw-reason" value={withdrawReason} maxLength={400} onChange={event => setWithdrawReason(event.target.value)} /></Field></FieldGroup>
        <ActionStatus error={withdrawAction.error} />
        <DialogFooter><Button variant="outline" onClick={() => setWithdrawTarget(null)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={withdrawAction.pending || withdrawReason.trim().length < 2} onClick={() => void withdraw()}>{withdrawAction.pending ? t('studio.withdraw.pending') : t('studio.withdraw.confirm')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>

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
        <DialogFooter><Button variant="outline" onClick={() => setDeleteOpen(false)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={lifecycle.pending || deleteTitle.trim() !== currentWork.title} onClick={() => void deleteWork()}>{lifecycle.pending ? t('studio.delete.pending') : t('studio.delete.confirm')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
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
function LegalCard({ work, version, detection, onChanged }: {
  work: WorkCard
  version: Pick<VersionSummary, 'id' | 'semver' | 'license' | 'copyright' | 'licenseConflict' | 'licenseSource'>
  detection?: LegalDetection | null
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
  const confirmed = version.licenseSource === 'user'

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
    <CardHeader>
      <CardTitle className="flex flex-wrap items-center gap-2">{t('studio.legal.title')}
        <Badge variant={confirmed ? 'secondary' : 'outline'}>{confirmed ? t('studio.legal.confirmed') : t('studio.legal.pendingTitle')}</Badge>
        {conflict ? <Badge variant="destructive" className="h-auto max-w-full whitespace-normal text-left">{t('studio.legal.conflict')}</Badge> : null}
      </CardTitle>
      <CardDescription>{t('studio.legal.description')} <span className="text-foreground">· {t('studio.legal.versionLabel', { semver: version.semver, id: version.id })}</span></CardDescription>
    </CardHeader>
    <CardContent className="grid gap-3 text-sm">
      <dl className="grid gap-2">
        <div><dt className="font-medium">{t('studio.legal.license')}</dt><dd>{licenseSummary(t, version.license)} <span className="text-muted-foreground">· {licenseSourceText(t, version.licenseSource)}</span></dd></div>
        <div><dt className="font-medium">{t('studio.legal.copyright')}</dt><dd>{copyrightSummary(t, version.copyright)}</dd></div>
        {evidenceFiles.length ? <div><dt className="font-medium">{t('studio.legal.evidence', { files: evidenceFiles.join('、') })}</dt></div> : null}
      </dl>
      {detection ? <div className="grid gap-1 rounded-md border bg-muted/20 p-3 text-xs" aria-label={t('studio.legal.detection')}>
        <p className="font-medium">{t('studio.legal.detection')}</p>
        {detection.license ? <p>{t('studio.legal.detectedLicense', { spdx: detection.license.spdxId || t('common.notDeclared'), confidence: confidenceText(t, detection.license.confidence), source: detection.license.source || t('common.notDeclared') })}</p> : null}
        {licenseCandidates.length ? <p className="wrap-anywhere">{t('studio.legal.licenseCandidates', { names: licenseCandidates.map(candidate => `${candidate.name}${candidate.file ? `（${candidate.file}）` : ''}`).join('、') })}</p> : null}
        {copyrightNotices.length ? <p className="wrap-anywhere">{t('studio.legal.copyrightCandidates', { notices: copyrightNotices.join('、') })}</p> : null}
        {detection.warnings.length ? <ul className="ml-4 list-disc text-muted-foreground">{detection.warnings.map(warning => <li key={warning}>{localizeLegalWarning(t, warning)}</li>)}</ul> : null}
      </div> : null}
      {conflict ? <p className="text-sm text-destructive">{t('studio.legal.conflict')}</p> : null}
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" variant="outline" disabled={action.pending} onClick={() => void useDetected()}>{t('studio.legal.useDetected')}</Button>
        <Button type="button" size="sm" variant="ghost" onClick={() => { setKind(version.license?.kind ?? 'unspecified'); setSpdxId(version.license?.id ?? ''); setCustomName(version.license?.name ?? ''); setCustomText(version.license?.text ?? ''); setHolder(detectedCopyright?.holder ?? ''); setYears(detectedCopyright?.years ?? ''); setNotice(detectedCopyright?.notice ?? ''); action.reset(); setEditing(true) }}>{t('studio.legal.edit')}</Button>
        <Button type="button" size="sm" variant="ghost" disabled={action.pending} onClick={() => void markUnspecified()}>{t('studio.legal.undeclared')}</Button>
      </div>
      <ActionStatus message={action.message} error={action.error} />
    </CardContent>
    <Dialog open={editing} onOpenChange={setEditing}>
      <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
        <DialogHeader><DialogTitle>{t('studio.legal.title')}</DialogTitle><DialogDescription>{t('studio.legal.description')}</DialogDescription></DialogHeader>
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

/** 包名展示、可用性检查与首次发布前修改（§6.3）。 */
function PackageNameCard({ work, versions, onChanged }: { work: WorkCard; versions: VersionSummary[]; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const check = useAction()
  const currentSlug = packageSlug(work.packageName) ?? ''
  const [slug, setSlug] = useState(currentSlug)
  const [availability, setAvailability] = useState<{ available: boolean; suggestions: string[] } | null>(null)
  const [copied, setCopied] = useState(false)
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

  async function copyRef() {
    if (!ref) return
    try { await navigator.clipboard.writeText(ref); setCopied(true) } catch { setCopied(false) }
  }

  return <Card>
    <CardHeader><CardTitle><h2>{t('studio.slug.title')}</h2></CardTitle><CardDescription>{locked ? t('studio.slug.locked') : t('studio.slug.description')}</CardDescription></CardHeader>
    <CardContent className="grid gap-3 text-sm">
      <p className="wrap-anywhere"><code>{work.packageName ?? t('studio.slug.pending')}</code></p>
      {ref ? <div className="grid gap-1">
        <p className="text-xs text-muted-foreground wrap-anywhere">{t('studio.slug.ref', { ref })}</p>
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" size="xs" variant="outline" onClick={() => void copyRef()}><Copy data-icon="inline-start" aria-hidden="true" />{t('studio.slug.copyRef')}</Button>
          {copied ? <span className="text-xs text-muted-foreground">{t('common.copied')}</span> : null}
        </div>
        <p className="text-xs text-muted-foreground">{t('studio.slug.copyHint')}</p>
      </div> : null}
      {!locked ? <>
        <Field><FieldLabel htmlFor="work-slug">slug</FieldLabel><Input id="work-slug" value={slug} maxLength={64} onChange={event => { setSlug(event.target.value); setAvailability(null) }} />
          {slugErrorText ? <FieldDescription className="text-destructive">{slugErrorText}</FieldDescription> : null}
        </Field>
        <div className="flex flex-wrap gap-2">
          <Button type="button" size="sm" variant="outline" disabled={check.pending || !!slugError} onClick={() => void checkSlug()}>{check.pending ? t('common.loading') : t('studio.slug.check')}</Button>
          <Button type="button" size="sm" disabled={action.pending || !availability?.available || slug.trim() === currentSlug} onClick={() => void saveSlug()}>{action.pending ? t('studio.slug.saving') : t('studio.slug.save')}</Button>
        </div>
        <ActionStatus message={check.message} error={check.error} />
        <ActionStatus message={action.message} error={action.error} />
        <p className="text-xs text-muted-foreground">{t('studio.slug.lockHint')}</p>
      </> : null}
    </CardContent>
  </Card>
}

function WorkSettingsCard({ work, versions, onChanged }: { work: WorkCard; versions: VersionSummary[]; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const licenses = useApiQuery(['licenses'], () => api.licenses())
  const [summary, setSummary] = useState(work.summary)
  const [allowFork, setAllowFork] = useState(work.allowFork)
  const [showInstallCount, setShowInstallCount] = useState(work.showInstallCount)
  const [legalForm, setLegalForm] = useState<LegalDefaultsForm>(() => legalDefaultsForm(work))
  const [legalDirty, setLegalDirty] = useState(false)
  const updateLegal = (patch: Partial<LegalDefaultsForm>) => { setLegalDirty(true); setLegalForm(current => ({ ...current, ...patch })) }
  useEffect(() => {
    setSummary(work.summary)
    setAllowFork(work.allowFork)
    setShowInstallCount(work.showInstallCount)
  }, [work.summary, work.allowFork, work.showInstallCount])
  // 只在切换作品时重置；保存后 work 查询刷新不应把用户刚填的默认值清空。
  useEffect(() => { setLegalForm(legalDefaultsForm(work)); setLegalDirty(false) }, [work.id])

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const result = await action.run(() => api.updateWork(work.id, {
      summary: summary.trim(),
      ...(work.visibility === 'public' && allowFork !== work.allowFork ? { allowFork } : {}),
      ...(showInstallCount !== work.showInstallCount ? { showInstallCount } : {}),
      ...(legalDirty ? { legalDefaults: buildLegalDefaults(legalForm) } : {}),
    }), t('studio.settings.saved'))
    if (result) { setLegalDirty(false); onChanged() }
  }

  return <Card>
    <CardHeader><CardTitle>{t('studio.settings.title')}</CardTitle><CardDescription>{t('studio.settings.description')}</CardDescription></CardHeader>
    <CardContent>
      <form onSubmit={save} className="grid gap-4">
        <FieldGroup>
          <Field><FieldLabel htmlFor="work-summary">{t('studio.settings.summary')}</FieldLabel><Textarea id="work-summary" value={summary} maxLength={400} onChange={event => setSummary(event.target.value)} /></Field>
          <Field><FieldLabel htmlFor="work-fork">{t('studio.settings.allowFork')}</FieldLabel><Select value={allowFork ? 'yes' : 'no'} onValueChange={value => setAllowFork(value === 'yes')} disabled={work.visibility !== 'public'}><SelectTrigger id="work-fork" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="no">{t('studio.settings.allowForkNo')}</SelectItem><SelectItem value="yes">{t('studio.settings.allowForkYes')}</SelectItem></SelectGroup></SelectContent></Select></Field>
          <Field><FieldLabel htmlFor="work-show-installs">{t('studio.settings.showInstallCount')}</FieldLabel><Select value={showInstallCount ? 'yes' : 'no'} onValueChange={value => setShowInstallCount(value === 'yes')}><SelectTrigger id="work-show-installs" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="no">{t('studio.settings.showInstallCountNo')}</SelectItem><SelectItem value="yes">{t('studio.settings.showInstallCountYes')}</SelectItem></SelectGroup></SelectContent></Select><FieldDescription>{t('studio.settings.showInstallCountHint')}</FieldDescription></Field>
          <div className="grid gap-1 text-xs text-muted-foreground">
            <p>{t('studio.settings.defaultVersion')}{t('common.colon')}{versions.find(version => version.id === work.defaultVersionId)?.semver ?? t('studio.settings.noStable')}</p>
            <p>{t('studio.settings.latestVersion')}{t('common.colon')}{work.latestVersion?.semver ?? t('common.notSet')}</p>
          </div>
          <div className="grid gap-3 border-t pt-4">
            <div className="grid gap-1">
              <p className="text-sm font-medium">{t('studio.legalDefaults.title')}</p>
              <p className="text-xs text-muted-foreground">{t('studio.legalDefaults.description')}</p>
            </div>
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
        </FieldGroup>
        <ActionStatus message={action.message} error={action.error} />
        <Button type="submit" className="justify-self-start" variant="outline" disabled={action.pending}>{action.pending ? t('studio.settings.pending') : t('studio.settings.save')}</Button>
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
