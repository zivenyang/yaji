import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, ArrowUpRight, Check, Ellipsis, ExternalLink, Plus, RefreshCw, Upload } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, ErrorDetails, FormError, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { NoResults, PageHeading } from '@/components/review-ui'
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
import { api } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { Approval, Feedback, User, VersionSummary, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { parseWorkTags, workKinds, type WorkKind } from '@/lib/domain'
import { useI18n } from '@/lib/i18n-context'
import {
  approvalActionText, approvalStatusText, describeVersionTimeText, displayDateTime,
  feedbackStatusText, validateWorkTagsText, versionStatusText, workKindLabel,
} from '@/lib/labels'
import { useAction, useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'

const studioRoute = getRouteApi('/studio')
const studioWorkRoute = getRouteApi('/studio/works/$workId')
const kindEntries = Object.entries(workKinds) as [WorkKind, string][]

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
  const { t, language } = useI18n()
  const search = studioRoute.useSearch()
  const navigate = studioRoute.useNavigate()
  const [createOpen, setCreateOpen] = useState(search.create === '1')
  const [showArchived, setShowArchived] = useState(false)
  useEffect(() => { if (search.create === '1') setCreateOpen(true) }, [search.create])
  const worksQuery = useApiQuery(['me-works', user.id], () => api.meWorks())
  const approvalsQuery = useApiQuery(['my-approvals', user.id], () => api.approvals('pending'))
  const qualityQuery = useApiQuery(['me-feedback-todo', user.id], () => api.meFeedbackTodo())
  const submittedQuery = useApiQuery(['me-feedback', user.id], () => api.meFeedback())
  const ownApprovals = approvalsQuery.data?.items.filter(approval => approval.requester.id === user.id) ?? []

  function closeCreate() {
    setCreateOpen(false)
    if (search.create === '1') void navigate({ search: {}, replace: true })
  }

  const works = worksQuery.data?.items ?? []
  const activeWorks = works.filter(work => !work.archived)
  const archivedWorks = works.filter(work => work.archived)
  const displayedWorks = showArchived ? archivedWorks : activeWorks
  const qualityCount = qualityQuery.data?.items.length ?? 0
  const submittedCount = submittedQuery.data?.items.length ?? 0
  const publicCount = activeWorks.filter(work => work.visibility === 'public').length
  const todoCount = ownApprovals.length + qualityCount
  useEffect(() => { if (showArchived && archivedWorks.length === 0) setShowArchived(false) }, [showArchived, archivedWorks.length])

  return <div className="grid gap-5">
    <header className="flex flex-wrap items-end justify-between gap-3">
      <h1 className="text-2xl font-semibold tracking-tight">{t('studio.title')}</h1>
      <Button type="button" onClick={() => setCreateOpen(true)}><Plus data-icon="inline-start" aria-hidden="true" />{t('studio.newWork')}</Button>
    </header>

    <dl className="grid grid-cols-2 gap-2 sm:grid-cols-4">
      <StudioStat label={t('studio.stats.works')} value={works.length} />
      <StudioStat label={t('studio.stats.public')} value={publicCount} />
      <StudioStat label={t('studio.stats.private')} value={activeWorks.length - publicCount} />
      <StudioStat label={t('studio.stats.todo')} value={todoCount} />
    </dl>

    {ownApprovals.length ? <Card>
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
        <CardTitle className="text-base">{t('studio.approvals.title')} <Badge variant="secondary">{ownApprovals.length}</Badge></CardTitle>
        <Button type="button" size="xs" variant="outline" onClick={() => { approvalsQuery.reload(); worksQuery.reload() }}><RefreshCw data-icon="inline-start" aria-hidden="true" />{t('studio.approvals.refresh')}</Button>
      </CardHeader>
      <CardContent className="grid gap-2">
        {ownApprovals.map(approval => {
          const work = works.find(item => item.id === approval.targetId)
          return <div key={approval.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm">
            <span className="font-medium">{approvalActionText(t, approval.action)}</span>
            <Badge variant="outline">{approvalStatusText(t, approval.status)}</Badge>
            {work ? <span className="min-w-0 truncate text-muted-foreground">{work.title}</span> : null}
            <span className="ml-auto text-xs text-muted-foreground">{displayDateTime(t, language, approval.createdAt)}</span>
          </div>
        })}
      </CardContent>
    </Card> : null}

    <Tabs defaultValue="works">
      <TabsList aria-label={t('studio.tabsLabel')} className="h-auto max-w-full flex-wrap justify-start">
        <TabsTrigger value="works" className="gap-1.5">{t('studio.tab.works')}<span className="text-xs text-muted-foreground tabular-nums">{works.length}</span></TabsTrigger>
        <TabsTrigger value="quality" className="gap-1.5">{t('studio.tab.quality')}<span className="text-xs text-muted-foreground tabular-nums">{qualityCount}</span></TabsTrigger>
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
      <TabsContent value="quality" className="grid gap-3">
        {qualityQuery.loading ? <LoadingBlock label={t('studio.quality.loading')} />
          : qualityQuery.error ? <ErrorBlock error={qualityQuery.error} title={t('studio.quality.failed')} onRetry={qualityQuery.reload} />
            : qualityCount ? qualityQuery.data!.items.map(item => <QualityTodoCard key={item.id} item={item} onChanged={qualityQuery.reload} />)
              : <NoResults title={t('studio.quality.emptyTitle')} detail={t('studio.quality.emptyDetail')} />}
      </TabsContent>
      <TabsContent value="submitted" className="grid gap-3">
        {submittedQuery.loading ? <LoadingBlock label={t('studio.submitted.loading')} />
          : submittedQuery.error ? <ErrorBlock error={submittedQuery.error} title={t('studio.submitted.failed')} onRetry={submittedQuery.reload} />
            : submittedCount ? submittedQuery.data!.items.map(item => <SubmissionCard key={item.id} item={item} />)
              : <NoResults title={t('studio.submitted.emptyTitle')} detail={t('studio.submitted.emptyDetail')} />}
      </TabsContent>
    </Tabs>
    <CreateWorkDialog open={createOpen} onClose={closeCreate} />
  </div>
}

function StudioStat({ label, value }: { label: string; value: number }) {
  return <div className="rounded-lg border bg-card px-3 py-2">
    <dt className="text-xs text-muted-foreground">{label}</dt>
    <dd className="mt-0.5 text-lg font-semibold tabular-nums">{value}</dd>
  </div>
}

function StudioWorkCard({ work }: { work: WorkCard }) {
  const { t } = useI18n()
  const visibility = work.visibility === 'public' ? t('visibility.public') : t('visibility.private')
  return <Link to="/studio/works/$workId" params={{ workId: work.id }} className="group block h-full min-w-0 overflow-hidden rounded-xl border bg-card transition-colors hover:border-foreground/25 focus-visible:outline-2 focus-visible:outline-ring">
    <div className="relative">
      <WorkCover kind={work.kind} cover={work.cover} />
      <Badge variant={work.visibility === 'public' ? 'secondary' : 'outline'} className="absolute top-2 left-2 bg-background/90 shadow-sm">{visibility}</Badge>
      {work.archived ? <Badge variant="outline" className="absolute top-2 right-2 bg-background/90 shadow-sm">{t('studio.archived')}</Badge> : null}
    </div>
    <div className="flex min-w-0 flex-col gap-2 p-3">
      <h2 className="line-clamp-2 text-[15px] leading-5 font-semibold tracking-tight wrap-break-word">{work.title}</h2>
      <p className="text-xs text-muted-foreground">{workKindLabel(t, work.kind)} · {work.recommendedVersionId ? t('studio.work.published') : t('studio.work.noVersion')}</p>
      {work.tags.length ? <WorkTagBadges tags={work.tags} limit={2} variant="secondary" compact /> : null}
      <div className="mt-auto flex items-center justify-between gap-2 pt-1 text-xs text-muted-foreground">
        <span>{t('studio.work.maintain')}</span><ArrowUpRight className="size-4 transition-transform group-hover:-translate-y-0.5 group-hover:translate-x-0.5" aria-hidden="true" />
      </div>
    </div>
  </Link>
}

function VisibilityActions({ work, onChanged, onApprovalChanged }: { work: WorkCard; onChanged: () => void; onApprovalChanged: () => void }) {
  const { t, language } = useI18n()
  const action = useAction()
  const [approval, setApproval] = useState<{ id: string | null; status: Approval['status'] } | null>(null)
  const [checking, setChecking] = useState(false)
  const [confirmPrivate, setConfirmPrivate] = useState(false)

  async function change(visibility: 'public' | 'private') {
    const result = await action.run(() => api.setVisibility(work.id, visibility))
    if (!result) return
    if (result.approvalRequired) {
      setApproval({ id: result.approvalId, status: result.approval?.status ?? 'pending' })
      onApprovalChanged()
      action.setMessage(t('studio.visibility.approvalRequired', { id: result.approvalId ?? t('studio.visibility.approvalIdFallback') }))
      return
    }
    setApproval(null)
    action.setMessage(visibility === 'public' ? t('studio.visibility.publicDone') : t('studio.visibility.privateDone'))
    onChanged()
  }

  async function checkApproval() {
    if (!approval?.id) return
    setChecking(true)
    try {
      const current = await api.approval(approval.id)
      setApproval({ id: current.id, status: current.status })
      if (current.status === 'approved' || current.status === 'consumed') { onChanged(); onApprovalChanged() }
    } catch (cause) {
      action.setMessage(localizeApiErrorMessage(cause, language) || t('studio.visibility.checkFailed'))
    } finally {
      setChecking(false)
    }
  }

  return <div className="grid gap-2">
    <div className="flex flex-wrap items-center gap-2">
      <Badge variant="outline">{work.visibility === 'public' ? t('studio.visibility.public') : t('studio.visibility.private')}</Badge>
      {work.visibility === 'private'
        ? <Button type="button" size="sm" variant="outline" disabled={action.pending || work.recommendedVersionId === null} onClick={() => void change('public')}>{t('studio.visibility.requestPublic')}{work.recommendedVersionId === null ? t('studio.visibility.needVersion') : ''}</Button>
        : <Button type="button" size="sm" variant="ghost" disabled={action.pending} onClick={() => setConfirmPrivate(true)}>{t('studio.visibility.makePrivate')}</Button>}
    </div>
    {approval ? <div className="grid gap-2 rounded-md border p-3">
      <p className="text-sm">{t('studio.visibility.approvalTitle')}<Badge variant="outline">{approvalStatusText(t, approval.status)}</Badge>{approval.id ? <span className="ml-2 text-xs text-muted-foreground wrap-anywhere">approvalId: {approval.id}</span> : null}</p>
      {approval.id ? <Button type="button" size="xs" variant="outline" className="justify-self-start" disabled={checking} onClick={() => void checkApproval()}><RefreshCw data-icon="inline-start" aria-hidden="true" />{checking ? t('studio.visibility.checking') : t('studio.visibility.check')}</Button> : null}
    </div> : null}
    <ActionStatus message={action.message} error={action.error} />
    <Dialog open={confirmPrivate} onOpenChange={setConfirmPrivate}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('studio.visibility.confirmTitle')}</DialogTitle><DialogDescription>{t('studio.visibility.confirmDetail')}</DialogDescription></DialogHeader>
        <DialogFooter><Button variant="outline" onClick={() => setConfirmPrivate(false)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={action.pending} onClick={() => { setConfirmPrivate(false); void change('private') }}>{t('studio.visibility.makePrivate')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
}

function CreateWorkDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const navigate = useNavigateSafe()
  const action = useAction()
  const [tagInput, setTagInput] = useState('')
  const [fieldError, setFieldError] = useState('')
  const tags = parseWorkTags(tagInput)
  const tagError = validateWorkTagsText(t, tags)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const title = String(form.get('title') ?? '').trim()
    const kind = String(form.get('kind') ?? 'skill')
    const summary = String(form.get('summary') ?? '').trim()
    if (!title) { setFieldError(t('studio.create.titleRequired')); return }
    if (!Object.hasOwn(workKinds, kind)) return
    const work = await action.run(() => api.createWork({ title, kind: kind as WorkKind, summary, tags, allowFork: false }))
    if (!work) return
    setTagInput('')
    setFieldError('')
    onClose()
    navigate({ to: '/studio/works/$workId', params: { workId: work.id } })
  }
  return <Dialog open={open} onOpenChange={value => { if (!value) { setTagInput(''); setFieldError(''); action.reset(); onClose() } }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader><DialogTitle>{t('studio.create.title')}</DialogTitle><DialogDescription>{t('studio.create.description')}</DialogDescription></DialogHeader>
      <form onSubmit={submit} className="grid gap-4">
        <FieldGroup>
          <FieldGroup className="grid gap-4 sm:grid-cols-2">
            <Field><FieldLabel htmlFor="new-title">{t('studio.create.titleLabel')}</FieldLabel><Input id="new-title" name="title" maxLength={80} required /></Field>
            <Field><FieldLabel htmlFor="new-kind">{t('studio.create.kindLabel')}</FieldLabel><Select name="kind" defaultValue="skill"><SelectTrigger id="new-kind" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup>{kindEntries.map(([value]) => <SelectItem key={value} value={value}>{workKindLabel(t, value)}</SelectItem>)}</SelectGroup></SelectContent></Select></Field>
          </FieldGroup>
          <Field><FieldLabel htmlFor="new-summary">{t('studio.create.summaryLabel')}</FieldLabel><Textarea id="new-summary" name="summary" maxLength={400} /></Field>
          <WorkTagInput value={tagInput} count={tags.length} error={tagError} onChange={setTagInput} />
        </FieldGroup>
        <ActionStatus message={action.message} error={action.error} />
        <FormError message={fieldError} />
        <DialogFooter><Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button><Button type="submit" disabled={action.pending || !!tagError}>{action.pending ? t('studio.create.creating') : t('studio.create.submit')}</Button></DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function useNavigateSafe() {
  // Route API hook keeps the typed destination without importing the router.
  return studioRoute.useNavigate()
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
  const approvalsQuery = useApiQuery(['studio-approvals', workId, user.id], () => api.approvals('pending'))
  const [file, setFile] = useState<File | null>(null)
  const [semver, setSemver] = useState('v1.0.0')
  const [notes, setNotes] = useState('')
  const [previewEntry, setPreviewEntry] = useState('')
  const [fieldError, setFieldError] = useState('')
  const [uploadKey, setUploadKey] = useState(0)
  const uploadAction = useAction()
  const [withdrawTarget, setWithdrawTarget] = useState<VersionSummary | null>(null)
  const [withdrawReason, setWithdrawReason] = useState('')
  const [archiveConfirm, setArchiveConfirm] = useState(false)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [deleteTitle, setDeleteTitle] = useState('')
  const withdrawAction = useAction()
  const lifecycle = useAction()

  if (workQuery.loading) return <div className="grid gap-4"><LoadingBlock label={t('studio.upload.loadingWork')} /></div>
  if (workQuery.error) {
    if (workQuery.error.status === 404) return <NoResults title={t('studio.upload.notFoundTitle')} detail={t('studio.upload.notFoundDetail')} />
    return <div className="grid gap-4"><ErrorBlock error={workQuery.error} title={t('detail.loadFailed')} onRetry={workQuery.reload} /></div>
  }
  const work = workQuery.data?.work
  if (!work) return <LoadingBlock />
  const currentWork = work
  if (!work.capabilities.canEdit) return <div className="grid gap-4"><NoResults title={t('studio.upload.noPermissionTitle')} detail={t('studio.upload.noPermissionDetail')} /><Button asChild variant="outline" className="justify-self-start"><Link to="/studio" search={{}}>{t('studio.upload.back')}</Link></Button></div>

  async function upload(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!file) { setFieldError(t('studio.upload.fileRequired')); return }
    if (!/^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(semver.trim())) { setFieldError(t('studio.upload.semverInvalid')); return }
    if (file.size > 10 * 1024 * 1024) { setFieldError(t('studio.upload.tooLarge')); return }
    if (!notes.trim()) { setFieldError(t('studio.upload.notesRequired')); return }
    setFieldError('')
    const version = await uploadAction.run(() => api.createVersion(currentWork.id, {
      semver: semver.trim(), notes: notes.trim(), artifact: file,
      previewEntry: previewEntry.trim() || undefined,
    }), result => t('studio.upload.success', { semver: result.semver, id: result.id, status: versionStatusText(t, result.status) }))
    if (version) {
      setFile(null)
      setNotes('')
      setPreviewEntry('')
      setUploadKey(value => value + 1)
      versionsQuery.reload()
      workQuery.reload()
    }
  }

  async function publish(version: VersionSummary) {
    const result = await uploadAction.run(() => api.publishVersion(currentWork.id, version.id), t('studio.published', { semver: version.semver }))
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
      approvalsQuery.reload()
      workQuery.reload()
      versionsQuery.reload()
    }
  }

  async function unarchiveWork() {
    const result = await lifecycle.run(() => api.unarchiveWork(currentWork.id), t('studio.unarchive.success'))
    if (result) {
      workQuery.reload()
      approvalsQuery.reload()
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
  const pendingApproval = approvalsQuery.data?.items.find(approval => approval.targetId === work.id && approval.requester.id === user.id)
  const versions = versionsQuery.data?.items ?? []

  return <div className="grid gap-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/studio" search={{}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('studio.upload.back')}</Link></Button>
      <div className="flex items-center gap-1">
        <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: work.id }}><ExternalLink data-icon="inline-start" aria-hidden="true" />{t('studio.viewWork')}</Link></Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild><Button type="button" size="icon" variant="ghost" aria-label={t('studio.lifecycle.more')}><Ellipsis aria-hidden="true" /></Button></DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            {work.archived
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
          <span className="font-medium text-foreground">{workKindLabel(t, work.kind)}</span>
          <span aria-hidden="true">·</span>
          <Badge variant="outline">{visibility}</Badge>
          <span aria-hidden="true">·</span>
          <span>{work.recommendedVersionId ? t('studio.work.published') : t('studio.work.noVersion')}</span>
          {work.archived ? <Badge variant="secondary">{t('studio.archived')}</Badge> : null}
        </div>
        <h1 className="mt-2 wrap-break-word text-2xl font-semibold tracking-tight sm:text-3xl">{work.title}</h1>
        {work.tags.length ? <div className="mt-2"><WorkTagBadges tags={work.tags} /></div> : null}
      </div>
    </header>

    <ReleaseFlow work={work} versions={versions} pendingApproval={pendingApproval} />

    <div className="grid min-w-0 items-start gap-5 lg:grid-cols-[minmax(0,1fr)_18rem]">
      <div className="grid min-w-0 gap-4">
        <Card>
          <CardHeader><CardTitle>{t('studio.upload.formTitle')}</CardTitle></CardHeader>
          <CardContent className="grid gap-3">
            <p className="text-xs text-muted-foreground">{t('studio.upload.constraints')}</p>
            <form onSubmit={upload} className="grid gap-4" noValidate>
              <FieldGroup>
                <Field><FieldLabel htmlFor="artifact-file">{t('studio.upload.fileLabel')}</FieldLabel><Input key={uploadKey} id="artifact-file" type="file" onChange={event => setFile(event.target.files?.[0] ?? null)} />{file ? <FieldDescription>{t('studio.upload.fileSize', { name: file.name, size: (file.size / 1024).toFixed(1) })}</FieldDescription> : null}</Field>
                <FieldGroup className="grid gap-4 sm:grid-cols-2">
                  <Field><FieldLabel htmlFor="artifact-semver">{t('studio.upload.semverLabel')}</FieldLabel><Input id="artifact-semver" value={semver} maxLength={40} onChange={event => setSemver(event.target.value)} /></Field>
                  <Field><FieldLabel htmlFor="artifact-entry">{t('studio.upload.entryLabel')}</FieldLabel><Input id="artifact-entry" value={previewEntry} maxLength={200} placeholder={t('studio.upload.entryPlaceholder')} onChange={event => setPreviewEntry(event.target.value)} /></Field>
                </FieldGroup>
                <Field><FieldLabel htmlFor="artifact-notes">{t('studio.upload.notesLabel')}</FieldLabel><Textarea id="artifact-notes" value={notes} maxLength={400} onChange={event => setNotes(event.target.value)} /></Field>
              </FieldGroup>
              {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
              <ActionStatus message={uploadAction.message} error={uploadAction.error} />
              <ErrorDetails error={uploadAction.error} />
              <Button type="submit" className="justify-self-start" disabled={uploadAction.pending}><Upload data-icon="inline-start" aria-hidden="true" />{uploadAction.pending ? t('studio.upload.pending') : t('studio.upload.submit')}</Button>
            </form>
          </CardContent>
        </Card>

        <Card>
          <CardHeader><CardTitle>{t('studio.versionsCard.title')}</CardTitle></CardHeader>
          <CardContent className="grid gap-3">
            {versionsQuery.loading ? <LoadingBlock label={t('studio.versions.loading')} />
              : versionsQuery.error ? <ErrorBlock error={versionsQuery.error} title={t('studio.versions.failedTitle')} onRetry={versionsQuery.reload} />
                : versions.length ? <ol className="relative ml-2 grid gap-4 border-l pl-4">
                  {versions.map(version => <li key={version.id} className="relative grid min-w-0 gap-2">
                    <span aria-hidden="true" className={cn('absolute -left-[1.32rem] top-1.5 size-2.5 rounded-full border-2 border-background', version.status === 'published' ? 'bg-foreground' : version.status === 'ready' ? 'bg-muted-foreground' : version.status === 'withdrawn' ? 'bg-destructive' : 'bg-border')} />
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <span className="font-medium wrap-anywhere">{version.semver}</span>
                      <code className="text-xs text-muted-foreground wrap-anywhere">{version.id}</code>
                      <Badge variant="outline">{versionStatusText(t, version.status)}</Badge>
                      {work.recommendedVersionId === version.id ? <Badge variant="secondary">{t('common.recommended')}</Badge> : null}
                    </div>
                    <p className="text-sm text-muted-foreground wrap-anywhere">{version.notes || t('detail.notesEmpty')}</p>
                    <p className="text-xs text-muted-foreground wrap-anywhere">{describeVersionTimeText(t, language, version)}{version.digest ? ` · ${version.digest.slice(0, 23)}…` : ''}</p>
                    <div className="flex flex-wrap gap-2">
                      {version.status === 'ready' ? <Button type="button" size="sm" disabled={uploadAction.pending} onClick={() => void publish(version)}>{t('studio.publish')}</Button> : null}
                      {version.status === 'published' ? <Button type="button" size="sm" variant="ghost" onClick={() => { setWithdrawTarget(version); setWithdrawReason('') }}>{t('studio.withdrawThis')}</Button> : null}
                      <Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{ workId: work.id }} search={{ version: version.id }}>{t('studio.viewFixed')}</Link></Button>
                    </div>
                  </li>)}
                </ol>
                  : <p className="text-sm text-muted-foreground">{t('studio.noVersions')}</p>}
            <ActionStatus message={uploadAction.message} error={uploadAction.error} />
          </CardContent>
        </Card>
      </div>

      <aside className="grid min-w-0 gap-4 self-start lg:sticky lg:top-[calc(var(--yaji-header-height)+1rem)]">
        <WorkSettingsCard work={work} versions={versions} onChanged={() => { workQuery.reload(); versionsQuery.reload() }} />
        <Card>
          <CardHeader><CardTitle><h2>{t('studio.visibilityCard.title')}</h2></CardTitle></CardHeader>
          <CardContent className="grid gap-2">
            <VisibilityActions work={work} onChanged={workQuery.reload} onApprovalChanged={() => { workQuery.reload(); approvalsQuery.reload() }} />
            {pendingApproval ? <p className="text-xs text-muted-foreground">{t('studio.visibilityCard.pendingTitle')} · <Badge variant="outline">{approvalStatusText(t, pendingApproval.status)}</Badge><span className="mt-1 block wrap-anywhere">{t('studio.visibilityCard.pendingMeta', { id: pendingApproval.id, expiresAt: displayDateTime(t, language, pendingApproval.expiresAt) })}</span></p> : null}
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle><h2>{t('studio.lifecycle.title')}</h2></CardTitle></CardHeader>
          <CardContent className="grid gap-2">
            {work.archived
              ? <Button type="button" variant="outline" disabled={lifecycle.pending} onClick={() => void unarchiveWork()}>{t('studio.lifecycle.unarchive')}</Button>
              : <Button type="button" variant="outline" disabled={lifecycle.pending} onClick={() => { lifecycle.reset(); setArchiveConfirm(true) }}>{t('studio.lifecycle.archive')}</Button>}
            <Button type="button" variant="destructive" disabled={lifecycle.pending} onClick={() => { lifecycle.reset(); setDeleteTitle(''); setDeleteOpen(true) }}>{t('studio.lifecycle.delete')}</Button>
            <ActionStatus message={lifecycle.message} error={lifecycle.error} />
          </CardContent>
        </Card>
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

function ReleaseFlow({ work, versions, pendingApproval }: { work: WorkCard; versions: VersionSummary[]; pendingApproval: Approval | undefined }) {
  const { t } = useI18n()
  const hasVersion = versions.length > 0
  const hasPublished = versions.some(version => version.status === 'published')
  const hasRecommended = Boolean(work.recommendedVersionId)
  const isPublic = work.visibility === 'public'
  const steps = [
    { key: 'upload', label: t('studio.flow.upload'), done: hasVersion, active: !hasVersion, state: hasVersion ? t('studio.flow.hasVersion') : t('studio.flow.needUpload') },
    { key: 'publish', label: t('studio.flow.publish'), done: hasPublished, active: hasVersion && !hasPublished, state: hasPublished ? t('studio.flow.published') : hasVersion ? t('studio.flow.needPublish') : t('studio.flow.waitVersion') },
    { key: 'recommend', label: t('studio.flow.recommend'), done: hasRecommended, active: hasPublished && !hasRecommended, state: hasRecommended ? t('studio.flow.recommended') : hasPublished ? t('studio.flow.needRecommend') : t('studio.flow.waitPublish') },
    { key: 'public', label: t('studio.flow.public'), done: isPublic, active: !isPublic && hasRecommended, state: isPublic ? t('studio.flow.publicDone') : pendingApproval ? t('studio.flow.pendingApproval') : hasRecommended ? t('studio.flow.needPublic') : t('studio.flow.waitFlow') },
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

function WorkSettingsCard({ work, versions, onChanged }: { work: WorkCard; versions: VersionSummary[]; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [summary, setSummary] = useState(work.summary)
  const [allowFork, setAllowFork] = useState(work.allowFork)
  const [recommended, setRecommended] = useState(work.recommendedVersionId ?? 'none')
  useEffect(() => {
    setSummary(work.summary)
    setAllowFork(work.allowFork)
    setRecommended(work.recommendedVersionId ?? 'none')
  }, [work.summary, work.allowFork, work.recommendedVersionId])
  const published = versions.filter(version => version.status === 'published')

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const nextRecommended = recommended === 'none' ? null : recommended
    const result = await action.run(() => api.updateWork(work.id, {
      summary: summary.trim(),
      ...(work.visibility === 'public' && allowFork !== work.allowFork ? { allowFork } : {}),
      ...(nextRecommended !== work.recommendedVersionId ? { recommendedVersionId: nextRecommended } : {}),
    }), t('studio.settings.saved'))
    if (result) onChanged()
  }

  return <Card>
    <CardHeader><CardTitle>{t('studio.settings.title')}</CardTitle></CardHeader>
    <CardContent>
      <form onSubmit={save} className="grid gap-4">
        <FieldGroup>
          <Field><FieldLabel htmlFor="work-summary">{t('studio.settings.summary')}</FieldLabel><Textarea id="work-summary" value={summary} maxLength={400} onChange={event => setSummary(event.target.value)} /></Field>
          <Field><FieldLabel htmlFor="work-fork">{t('studio.settings.allowFork')}</FieldLabel><Select value={allowFork ? 'yes' : 'no'} onValueChange={value => setAllowFork(value === 'yes')} disabled={work.visibility !== 'public'}><SelectTrigger id="work-fork" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="no">{t('studio.settings.allowForkNo')}</SelectItem><SelectItem value="yes">{t('studio.settings.allowForkYes')}</SelectItem></SelectGroup></SelectContent></Select></Field>
          <Field><FieldLabel htmlFor="work-recommended">{t('studio.settings.recommended')}</FieldLabel><Select value={recommended} onValueChange={setRecommended}><SelectTrigger id="work-recommended" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="none">{t('studio.settings.recommendedNone')}</SelectItem>{published.map(version => <SelectItem key={version.id} value={version.id}>{version.semver}</SelectItem>)}</SelectGroup></SelectContent></Select></Field>
        </FieldGroup>
        <ActionStatus message={action.message} error={action.error} />
        <Button type="submit" className="justify-self-start" variant="outline" disabled={action.pending}>{action.pending ? t('studio.settings.pending') : t('studio.settings.save')}</Button>
      </form>
    </CardContent>
  </Card>
}

function QualityTodoCard({ item, onChanged }: { item: Feedback; onChanged: () => void }) {
  const { t, language } = useI18n()
  const track = useAction()
  const versionQuery = useApiQuery(['quality-versions', item.work.id], () => api.listWorkVersions(item.work.id))
  const [explanation, setExplanation] = useState('')
  const [fixedVersionId, setFixedVersionId] = useState('')
  const [fieldError, setFieldError] = useState('')
  const resolve = useAction()
  const versions = versionQuery.data?.items ?? []
  const reported = versions.find(version => version.id === item.versionId)
  // 与服务端规则一致：只允许关联同作品、已发布、未撤回且发布时间晚于被反馈版本的修复版。
  const fixes = versions.filter(version => version.status === 'published' && version.id !== item.versionId &&
    (!reported?.publishedAt || (version.publishedAt != null && version.publishedAt > reported.publishedAt)))

  async function startTracking() {
    const result = await track.run(() => api.trackFeedback(item.id), t('studio.quality.tracked'))
    if (result !== undefined) onChanged()
  }

  async function resolveItem() {
    const clean = explanation.trim()
    if (!clean) { setFieldError(t('studio.quality.explanationRequired')); return }
    if (fixes.length && fixedVersionId && !fixes.some(version => version.id === fixedVersionId)) { setFieldError(t('studio.quality.fixUnavailable')); return }
    setFieldError('')
    const result = await resolve.run(() => api.resolveFeedback(item.id, { explanation: clean, fixedVersionId: fixedVersionId || undefined }), t('studio.quality.resolved'))
    if (result !== undefined) onChanged()
  }

  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{item.work.title} · {item.versionId} · {item.reporter.displayName} · {displayDateTime(t, language, item.createdAt)}</CardDescription></CardHeader>
    <CardContent className="grid gap-3 text-sm">
      <div><Badge variant="outline">{feedbackStatusText(t, item.status)}</Badge></div>
      <p><strong>{t('studio.quality.expected')}</strong>{item.expected || t('detail.requirements.empty')}</p>
      <p><strong>{t('studio.quality.actual')}</strong>{item.actual}</p>
      {item.environment ? <p className="text-muted-foreground">{t('studio.quality.environment', { environment: item.environment })}</p> : null}
      {item.resolution ? <p><strong>{t('studio.quality.resolution')}</strong>{item.resolution.explanation}{item.resolution.fixedVersion ? t('studio.quality.fixedVersion', { version: item.resolution.fixedVersion }) : ''}</p> : null}
      {item.status === 'tracking' ? <div className="grid gap-3">
        <FieldGroup>
          <Field><FieldLabel htmlFor={`${item.id}-fix`}>{t('studio.quality.fixLabel')}</FieldLabel>
            <Select value={fixedVersionId || 'none'} onValueChange={value => setFixedVersionId(value === 'none' ? '' : value)}><SelectTrigger id={`${item.id}-fix`}><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="none">{t('studio.quality.fixNone')}</SelectItem>{fixes.map(version => <SelectItem key={version.id} value={version.id}>{version.semver} · {versionStatusText(t, version.status)}{item.resolution?.fixedVersionId === version.id ? t('studio.quality.alreadyLinked') : ''}</SelectItem>)}</SelectGroup></SelectContent></Select>
            <FieldDescription>{t('studio.quality.fixHint')}</FieldDescription>
          </Field>
          <Field><FieldLabel htmlFor={`${item.id}-explanation`}>{t('studio.quality.explanationLabel')}</FieldLabel><Textarea id={`${item.id}-explanation`} value={explanation} maxLength={400} onChange={event => setExplanation(event.target.value)} /></Field>
        </FieldGroup>
        {versionQuery.error ? <p className="text-xs text-muted-foreground">{t('studio.quality.versionFailed', { message: localizeApiErrorMessage(versionQuery.error, language) })}</p> : null}
        {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
        <ActionStatus error={resolve.error} />
      </div> : null}
    </CardContent>
    {item.status === 'open' || item.status === 'tracking' ? <CardFooter className="flex-wrap gap-2">
      {item.status === 'open' ? <Button type="button" size="sm" variant="outline" disabled={track.pending} onClick={() => void startTracking()}>{track.pending ? t('studio.quality.tracking') : t('studio.quality.track')}</Button> : null}
      {item.status === 'tracking' ? <Button type="button" size="sm" disabled={resolve.pending} onClick={() => void resolveItem()}>{resolve.pending ? t('studio.quality.resolving') : t('studio.quality.resolve')}</Button> : null}
    </CardFooter> : null}
  </Card>
}

function SubmissionCard({ item }: { item: Feedback }) {
  const { t, language } = useI18n()
  const fixed = item.resolution?.fixedVersionId
  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{t('studio.quality.submissionMeta', { kind: item.kind === 'report' ? t('studio.quality.report') : t('studio.quality.quality'), work: item.work.title, version: item.versionId, createdAt: displayDateTime(t, language, item.createdAt) })}</CardDescription></CardHeader>
    <CardContent className="grid gap-2 text-sm">
      <div><Badge variant="outline">{item.kind === 'report' && item.status === 'resolved' ? t('studio.quality.handled') : feedbackStatusText(t, item.status)}</Badge></div>
      <p>{item.actual}</p>
      {item.resolution ? <p><strong>{t('studio.quality.reporterReply')}</strong>{item.resolution.explanation}</p> : null}
      {item.resolution?.fixedVersion ? <p className="text-muted-foreground">{t('studio.quality.fixedLink', { version: item.resolution.fixedVersion })}</p> : null}
      <p className="text-xs text-muted-foreground">{item.kind === 'report' ? t('studio.quality.submissionNote.report') : t('studio.quality.submissionNote.quality')}</p>
    </CardContent>
    <CardFooter className="flex flex-wrap gap-2">
      <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: item.work.id }} search={{ version: item.versionId }}>{t('studio.quality.viewVersion')}</Link></Button>
      {fixed ? <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: item.work.id }} search={{ version: fixed }}>{t('studio.quality.viewFix')}</Link></Button> : null}
    </CardFooter>
  </Card>
}
