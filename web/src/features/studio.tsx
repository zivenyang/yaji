import { getRouteApi, Link } from '@tanstack/react-router'
import { ExternalLink, GitBranch, Plus, RefreshCw, Upload } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, ErrorDetails, FormError, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { NoResults, Note, PageHeading } from '@/components/review-ui'
import { WorkTagBadges, WorkTagInput } from '@/components/work-tags'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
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

  return <div className="grid gap-6">
    <PageHeading category={t('studio.category')} title={t('studio.title')} description={t('studio.description')} action={<Button type="button" onClick={() => setCreateOpen(true)}><Plus data-icon="inline-start" aria-hidden="true" />{t('studio.newWork')}</Button>} />
    {ownApprovals.length ? <Card>
      <CardHeader><CardTitle>{t('studio.approvals.title')}</CardTitle><CardDescription>{t('studio.approvals.description')}<Button type="button" size="xs" variant="outline" className="ml-2" onClick={() => { approvalsQuery.reload(); worksQuery.reload() }}>{t('studio.approvals.refresh')}</Button></CardDescription></CardHeader>
      <CardContent className="grid gap-2">
        {ownApprovals.map(approval => {
          const work = worksQuery.data?.items.find(item => item.id === approval.targetId)
          return <div key={approval.id} className="grid gap-1 rounded-md border p-3 text-sm">
            <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{approvalActionText(t, approval.action)}</span><Badge variant="outline">{approvalStatusText(t, approval.status)}</Badge>{work ? <span className="text-muted-foreground">{work.title}</span> : null}</div>
            <p className="text-xs text-muted-foreground wrap-anywhere">{t('studio.approvals.meta', { id: approval.id, createdAt: displayDateTime(t, language, approval.createdAt), expiresAt: displayDateTime(t, language, approval.expiresAt) })}</p>
          </div>
        })}
      </CardContent>
    </Card> : null}
    <Tabs defaultValue="works">
      <TabsList aria-label={t('studio.tabsLabel')} className="h-auto max-w-full flex-wrap justify-start">
        <TabsTrigger value="works">{t('studio.tab.works')}</TabsTrigger>
        <TabsTrigger value="quality">{t('studio.tab.quality')}</TabsTrigger>
        <TabsTrigger value="submitted">{t('studio.tab.submitted')}</TabsTrigger>
      </TabsList>
      <TabsContent value="works" className="grid gap-3">
        {worksQuery.loading ? <LoadingBlock label={t('studio.works.loading')} />
          : worksQuery.error ? <ErrorBlock error={worksQuery.error} title={t('studio.works.failed')} onRetry={worksQuery.reload} />
            : worksQuery.data?.items.length ? worksQuery.data.items.map(work => <MyWorkCard key={work.id} work={work} onChanged={worksQuery.reload} onApprovalChanged={approvalsQuery.reload} />)
              : <NoResults title={t('studio.works.emptyTitle')} detail={t('studio.works.emptyDetail')} />}
      </TabsContent>
      <TabsContent value="quality" className="grid gap-3">
        {qualityQuery.loading ? <LoadingBlock label={t('studio.quality.loading')} />
          : qualityQuery.error ? <ErrorBlock error={qualityQuery.error} title={t('studio.quality.failed')} onRetry={qualityQuery.reload} />
            : qualityQuery.data?.items.length ? qualityQuery.data.items.map(item => <QualityTodoCard key={item.id} item={item} onChanged={qualityQuery.reload} />)
              : <NoResults title={t('studio.quality.emptyTitle')} detail={t('studio.quality.emptyDetail')} />}
      </TabsContent>
      <TabsContent value="submitted" className="grid gap-3">
        {submittedQuery.loading ? <LoadingBlock label={t('studio.submitted.loading')} />
          : submittedQuery.error ? <ErrorBlock error={submittedQuery.error} title={t('studio.submitted.failed')} onRetry={submittedQuery.reload} />
            : submittedQuery.data?.items.length ? submittedQuery.data.items.map(item => <SubmissionCard key={item.id} item={item} />)
              : <NoResults title={t('studio.submitted.emptyTitle')} detail={t('studio.submitted.emptyDetail')} />}
      </TabsContent>
    </Tabs>
    <CreateWorkDialog open={createOpen} onClose={closeCreate} />
  </div>
}

function MyWorkCard({ work, onChanged, onApprovalChanged }: { work: WorkCard; onChanged: () => void; onApprovalChanged: () => void }) {
  const { t } = useI18n()
  const visibility = work.visibility === 'public' ? t('visibility.public') : t('visibility.private')
  return <Card className="min-w-0">
    <CardHeader>
      <CardTitle><Link to="/works/$workId" params={{ workId: work.id }} className="hover:underline">{work.title}</Link></CardTitle>
      <CardDescription>{t('studio.work.meta', { kind: workKindLabel(t, work.kind), visibility, version: work.recommendedVersionId ?? t('studio.work.recommendedNone') })}{work.featured ? ` · ${t('common.featured')}` : ''}</CardDescription>
    </CardHeader>
    <CardContent className="grid gap-2">
      {work.tags.length ? <WorkTagBadges tags={work.tags} /> : null}
      <MyWorkVersions work={work} />
      <VisibilityActions work={work} onChanged={onChanged} onApprovalChanged={onApprovalChanged} />
    </CardContent>
    <CardFooter className="flex flex-wrap gap-2">
      <Button asChild size="sm"><Link to="/studio/works/$workId" params={{ workId: work.id }}><Upload data-icon="inline-start" aria-hidden="true" />{t('studio.uploadAndRelease')}</Link></Button>
      <Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{ workId: work.id }}><ExternalLink data-icon="inline-start" aria-hidden="true" />{t('studio.viewWork')}</Link></Button>
    </CardFooter>
  </Card>
}

function MyWorkVersions({ work }: { work: WorkCard }) {
  const { t, language } = useI18n()
  const query = useApiQuery(['my-work-versions', work.id], () => api.listWorkVersions(work.id))
  if (query.loading) return <p className="text-xs text-muted-foreground">{t('studio.versions.loading')}</p>
  if (query.error) return <p className="text-xs text-muted-foreground">{t('studio.versions.failed', { message: localizeApiErrorMessage(query.error, language) })}</p>
  const versions = query.data?.items ?? []
  if (!versions.length) return <p className="text-xs text-muted-foreground">{t('studio.versions.empty')}</p>
  return <div className="grid gap-1 text-xs text-muted-foreground">
    {versions.slice(0, 4).map(version => <div key={version.id} className="flex flex-wrap items-center gap-2">
      <span className="wrap-anywhere">{version.semver} · {version.notes || t('studio.versions.notesEmpty')}</span>
      <Badge variant="outline">{versionStatusText(t, version.status)}</Badge>
      {work.recommendedVersionId === version.id ? <Badge variant="secondary">{t('common.recommended')}</Badge> : null}
    </div>)}
    {versions.length > 4 ? <p>{t('studio.versions.more', { count: versions.length - 4 })}</p> : null}
  </div>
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
      <p className="text-xs text-muted-foreground">{t('studio.visibility.pendingNote')}</p>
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
  const withdrawAction = useAction()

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

  const visibility = work.visibility === 'public' ? t('visibility.public') : t('visibility.private')
  const pendingApproval = approvalsQuery.data?.items.find(approval => approval.targetId === work.id && approval.requester.id === user.id)
  return <div className="grid gap-5">
    <PageHeading category={t('studio.category.release')} title={work.title} description={t('studio.work.meta', { kind: workKindLabel(t, work.kind), visibility, version: work.recommendedVersionId ?? t('studio.work.recommendedNone') })} action={<Button asChild variant="outline"><Link to="/studio" search={{}}>{t('studio.upload.back')}</Link></Button>} />
    <div className="flex flex-wrap items-center gap-2"><Badge variant="outline">{visibility}</Badge>{work.tags.length ? <WorkTagBadges tags={work.tags} /> : null}</div>

    <Card>
      <CardHeader><CardTitle>{t('studio.upload.formTitle')}</CardTitle><CardDescription>{t('studio.upload.formDescription')}</CardDescription></CardHeader>
      <CardContent>
        <form onSubmit={upload} className="grid gap-4" noValidate>
          <FieldGroup>
            <Field><FieldLabel htmlFor="artifact-file">{t('studio.upload.fileLabel')}</FieldLabel><Input key={uploadKey} id="artifact-file" type="file" onChange={event => setFile(event.target.files?.[0] ?? null)} /><FieldDescription>{file ? t('studio.upload.fileSize', { name: file.name, size: (file.size / 1024).toFixed(1) }) : t('studio.upload.fileHint')}</FieldDescription></Field>
            <FieldGroup className="grid gap-4 sm:grid-cols-2">
              <Field><FieldLabel htmlFor="artifact-semver">{t('studio.upload.semverLabel')}</FieldLabel><Input id="artifact-semver" value={semver} maxLength={40} onChange={event => setSemver(event.target.value)} /></Field>
              <Field><FieldLabel htmlFor="artifact-entry">{t('studio.upload.entryLabel')}</FieldLabel><Input id="artifact-entry" value={previewEntry} maxLength={200} placeholder={t('studio.upload.entryPlaceholder')} onChange={event => setPreviewEntry(event.target.value)} /><FieldDescription>{t('studio.upload.entryHint')}</FieldDescription></Field>
            </FieldGroup>
            <Field><FieldLabel htmlFor="artifact-notes">{t('studio.upload.notesLabel')}</FieldLabel><Textarea id="artifact-notes" value={notes} maxLength={400} onChange={event => setNotes(event.target.value)} /><FieldDescription>{t('studio.upload.notesHint')}</FieldDescription></Field>
          </FieldGroup>
          {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
          <ActionStatus message={uploadAction.message} error={uploadAction.error} />
          <ErrorDetails error={uploadAction.error} />
          <Button type="submit" className="justify-self-start" disabled={uploadAction.pending}><Upload data-icon="inline-start" aria-hidden="true" />{uploadAction.pending ? t('studio.upload.pending') : t('studio.upload.submit')}</Button>
        </form>
      </CardContent>
    </Card>

    <WorkSettingsCard work={work} versions={versionsQuery.data?.items ?? []} onChanged={() => { workQuery.reload(); versionsQuery.reload() }} />

    <Card>
      <CardHeader><CardTitle>{t('studio.versionsCard.title')}</CardTitle><CardDescription>{t('studio.versionsCard.description')}</CardDescription></CardHeader>
      <CardContent className="grid gap-3">
        {versionsQuery.loading ? <LoadingBlock label={t('studio.versions.loading')} />
          : versionsQuery.error ? <ErrorBlock error={versionsQuery.error} title={t('studio.versions.failedTitle')} onRetry={versionsQuery.reload} />
            : versionsQuery.data?.items.length ? <ul className="grid gap-2">{versionsQuery.data.items.map(version => <li key={version.id} className="grid gap-2 rounded-md border p-3">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="font-medium wrap-anywhere">{version.semver}</span><code className="text-xs text-muted-foreground wrap-anywhere">{version.id}</code>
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
            </li>)}</ul>
              : <p className="text-sm text-muted-foreground">{t('studio.noVersions')}</p>}
        <ActionStatus message={uploadAction.message} error={uploadAction.error} />
      </CardContent>
    </Card>

    <div className="grid gap-4 sm:grid-cols-2">
      <Card><CardHeader><CardTitle><h2>{t('studio.git.title')}</h2></CardTitle><CardDescription>{t('studio.git.badge')}</CardDescription></CardHeader><CardContent className="text-sm text-muted-foreground"><Note title={t('studio.git.noteTitle')}>{t('studio.git.note')}</Note></CardContent></Card>
      <Card><CardHeader><CardTitle><h2>{t('studio.visibilityCard.title')}</h2></CardTitle><CardDescription>{t('studio.visibilityCard.description')}</CardDescription></CardHeader><CardContent><VisibilityActions work={work} onChanged={workQuery.reload} onApprovalChanged={() => { workQuery.reload(); approvalsQuery.reload() }} />
        {pendingApproval ? <p className="mt-2 rounded-md border p-3 text-sm">{t('studio.visibilityCard.pendingTitle')} · <Badge variant="outline">{approvalStatusText(t, pendingApproval.status)}</Badge><span className="mt-1 block text-xs text-muted-foreground wrap-anywhere">{t('studio.visibilityCard.pendingMeta', { id: pendingApproval.id, expiresAt: displayDateTime(t, language, pendingApproval.expiresAt) })}</span></p> : null}
        <p className="mt-2 text-sm text-muted-foreground"><GitBranch className="mr-1 inline size-4" aria-hidden="true" />{t('studio.visibilityCard.forkNote')}</p>
      </CardContent></Card>
    </div>

    <Dialog open={withdrawTarget !== null} onOpenChange={open => { if (!open) setWithdrawTarget(null) }}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('studio.withdraw.title', { semver: withdrawTarget?.semver ?? '' })}</DialogTitle><DialogDescription>{t('studio.withdraw.description')}</DialogDescription></DialogHeader>
        <FieldGroup><Field><FieldLabel htmlFor="withdraw-reason">{t('studio.withdraw.reason')}</FieldLabel><Textarea id="withdraw-reason" value={withdrawReason} maxLength={400} onChange={event => setWithdrawReason(event.target.value)} /></Field></FieldGroup>
        <ActionStatus error={withdrawAction.error} />
        <DialogFooter><Button variant="outline" onClick={() => setWithdrawTarget(null)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={withdrawAction.pending || withdrawReason.trim().length < 2} onClick={() => void withdraw()}>{withdrawAction.pending ? t('studio.withdraw.pending') : t('studio.withdraw.confirm')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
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
    <CardHeader><CardTitle>{t('studio.settings.title')}</CardTitle><CardDescription>{t('studio.settings.description')}</CardDescription></CardHeader>
    <CardContent>
      <form onSubmit={save} className="grid gap-4">
        <FieldGroup>
          <Field><FieldLabel htmlFor="work-summary">{t('studio.settings.summary')}</FieldLabel><Textarea id="work-summary" value={summary} maxLength={400} onChange={event => setSummary(event.target.value)} /><FieldDescription>{t('studio.settings.summaryHint')}</FieldDescription></Field>
          <FieldGroup className="grid gap-4 sm:grid-cols-2">
            <Field><FieldLabel htmlFor="work-fork">{t('studio.settings.allowFork')}</FieldLabel><Select value={allowFork ? 'yes' : 'no'} onValueChange={value => setAllowFork(value === 'yes')} disabled={work.visibility !== 'public'}><SelectTrigger id="work-fork" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="no">{t('studio.settings.allowForkNo')}</SelectItem><SelectItem value="yes">{t('studio.settings.allowForkYes')}</SelectItem></SelectGroup></SelectContent></Select><FieldDescription>{work.visibility === 'public' ? t('studio.settings.allowForkHintPublic') : t('studio.settings.allowForkHintPrivate')}</FieldDescription></Field>
            <Field><FieldLabel htmlFor="work-recommended">{t('studio.settings.recommended')}</FieldLabel><Select value={recommended} onValueChange={setRecommended}><SelectTrigger id="work-recommended" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="none">{t('studio.settings.recommendedNone')}</SelectItem>{published.map(version => <SelectItem key={version.id} value={version.id}>{version.semver} · {version.id}</SelectItem>)}</SelectGroup></SelectContent></Select><FieldDescription>{t('studio.settings.recommendedHint')}</FieldDescription></Field></FieldGroup>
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
