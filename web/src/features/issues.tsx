// P2 Issues：列表 + 详情。
//
// 公开 Issue 匿名只读；内部 Issue 非参与者由服务端返回 404，前端显示空状态。
// 所有写操作按服务端 capabilities 展示，并用 issueWriteBlockCode 预判归档/下架/
// 锁定/未登录等硬门槛；失败时显示真实错误码，不做假成功。
import { getRouteApi, Link, useRouterState } from '@tanstack/react-router'
import {
  ArrowLeft, Eye, EyeOff, Flag, Lock, LockOpen, MessageSquare, Pencil, Plus, ShieldAlert, Tag, Trash2, UserPlus, X,
} from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults, Note, ConfirmReason, type Confirmation } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Textarea } from '@/components/ui/textarea'
import { api, ApiError, toApiError } from '@/lib/api'
import { issueWriteBlockCode } from '@/lib/api-mapping'
import type {
  Issue, IssueComment, IssueDetail, IssueLabel, IssueStateReason, IssueVisibility,
  VersionSummary, WorkCard,
} from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import {
  displayDateTime, issueEventText, issueStateReasonText, issueStateText, issueVisibilityText, verificationKindText,
} from '@/lib/labels'
import { useAction, useApiQuery } from '@/lib/use-api'
import { PreviewBlockers } from './release-review'
import { IssueFix } from './issue-fix'
import { ReportDialog } from './report-dialog'

const listRoute = getRouteApi('/works/$workId/issues')
const detailRoute = getRouteApi('/works/$workId/issues/$number')

const ISSUE_TITLE_MIN = 2
const ISSUE_TITLE_MAX = 120
const ISSUE_BODY_MAX = 8000
const COMMENT_MAX = 4000
const LABEL_NAME_MAX = 30
const ASSIGNEE_MAX = 64
const stateReasons: readonly IssueStateReason[] = ['completed', 'not_planned', 'duplicate', 'invalid']

type IssueSearch = { state?: 'open' | 'closed'; label?: string; author?: string }

// ---- list -----------------------------------------------------------------

export function IssueListRoute() {
  const { workId } = listRoute.useParams()
  const search = listRoute.useSearch()
  const navigate = listRoute.useNavigate()
  return <IssueListPage workId={workId} search={search} onSearch={value => { void navigate({ search: value, replace: true, resetScroll: false }) }} />
}

function IssueListPage({ workId, search, onSearch }: {
  workId: string
  search: IssueSearch
  onSearch: (value: IssueSearch) => void
}) {
  const { user, openLogin } = useAuth()
  const { t } = useI18n()
  const navigate = listRoute.useNavigate()
  const viewer = user?.id ?? 'guest'
  const workQuery = useApiQuery(['issue-work', workId, viewer], () => api.getWork(workId))
  const work = workQuery.data?.work ?? null
  const issuesQuery = useApiQuery(
    ['work-issues', workId, search.state ?? 'all', search.label ?? '', search.author ?? '', viewer],
    () => api.listWorkIssues(workId, { state: search.state, label: search.label, author: search.author, limit: 50 }),
  )
  const labelsQuery = useApiQuery(
    ['work-labels', workId, issuesQuery.data ? 'read' : 'idle'],
    async () => issuesQuery.data ? api.workLabels(workId) : [],
  )
  // 列表响应直接带完整 openCount/closedCount（服务端按查看者可见性聚合），
  // 不再用 limit=100 的当前页 items 推导总数。
  const [createOpen, setCreateOpen] = useState(false)
  const [extra, setExtra] = useState<Issue[]>([])
  const [cursor, setCursor] = useState<string | null>(null)
  const [loadingMore, setLoadingMore] = useState(false)
  const [moreError, setMoreError] = useState<ApiError | null>(null)
  const [authorDraft, setAuthorDraft] = useState(search.author ?? '')

  useEffect(() => {
    setExtra([])
    setCursor(issuesQuery.data?.nextCursor ?? null)
    setMoreError(null)
  }, [issuesQuery.data])
  useEffect(() => { setAuthorDraft(search.author ?? '') }, [search.author])

  const issues = [...(issuesQuery.data?.items ?? []), ...extra]
  const counts = issuesQuery.data
    ? { open: issuesQuery.data.openCount, closed: issuesQuery.data.closedCount }
    : { open: work?.issues.openCount ?? 0, closed: 0 }
  const createBlock = work ? issueWriteBlockCode(work, null, user, 'create') : null

  async function loadMore() {
    if (!cursor || loadingMore) return
    setLoadingMore(true)
    setMoreError(null)
    try {
      const page = await api.listWorkIssues(workId, { state: search.state, label: search.label, author: search.author, limit: 50, cursor })
      setExtra(current => [...current, ...page.items])
      setCursor(page.nextCursor)
    } catch (cause) {
      setMoreError(toApiError(cause))
    } finally {
      setLoadingMore(false)
    }
  }

  if (workQuery.loading && !work) return <div className="grid gap-4"><BackToWork workId={workId} /><LoadingBlock label={t('issues.loading')} /></div>
  if (workQuery.error) {
    if (workQuery.error.status === 410 || workQuery.error.code === 'work_taken_down') return <div className="grid gap-4"><BackToFeed /><NoResults title={t('detail.takenDown.title')} detail={t('detail.takenDown.detail')} /></div>
    if (workQuery.error.status === 404) return <div className="grid gap-4"><BackToFeed /><NoResults title={t('detail.invisible.title')} detail={t('detail.invisible.detail')} /></div>
    return <div className="grid gap-4"><BackToFeed /><ErrorBlock error={workQuery.error} title={t('issues.failed')} onRetry={workQuery.reload} /></div>
  }
  if (!work) return <LoadingBlock label={t('issues.loading')} />

  const writeBlocked = createBlock !== null && createBlock !== 'unauthorized'
  function openCreate() {
    if (!user) { openLogin(); return }
    if (writeBlocked) return
    setCreateOpen(true)
  }

  return <div className="grid min-w-0 gap-5">
    <BackToWork workId={workId} workTitle={work.title} />
    <header className="flex flex-wrap items-end justify-between gap-3">
      <div className="min-w-0">
        <p className="text-sm text-muted-foreground">{work.title}{work.packageName ? ` · ${work.packageName}` : ''}</p>
        <h1 className="mt-1 text-2xl font-semibold tracking-tight">{t('issues.title')}</h1>
        <p className="mt-1 max-w-3xl text-sm text-muted-foreground">{t('issues.description')}</p>
      </div>
      <div className="flex flex-col items-end gap-1">
        <Button type="button" onClick={openCreate} disabled={writeBlocked} title={writeBlocked ? issueWriteBlockText(t, createBlock) : undefined}>
          <Plus data-icon="inline-start" aria-hidden="true" />{t('issues.new')}
        </Button>
      </div>
    </header>

    {work.state === 'archived' ? <Note title={t('issues.archivedTitle')}>{t('issues.archivedDetail')}</Note> : null}
    {work.state === 'taken_down' ? <Note title={t('detail.takenDown.title')} destructive>{t('issues.takenDownDetail')}</Note> : null}
    {!work.issues.enabled ? <NoResults title={t('issues.disabledTitle')} detail={t('issues.disabledDetail')} /> : null}
    {work.issues.enabled && work.issues.visibility === 'internal' && !work.capabilities.canManageIssues ? <Note title={t('issues.internalTitle')}>{t('issues.internalDetail')}</Note> : null}

    {work.issues.enabled ? <>
      <FilterBar
        search={search}
        onSearch={onSearch}
        labels={labelsQuery.data ?? []}
        counts={counts}
        authorDraft={authorDraft}
        onAuthorDraft={setAuthorDraft}
      />
      {issuesQuery.loading ? <LoadingBlock label={t('issues.loading')} />
        : issuesQuery.error
          ? issuesQuery.error.status === 404 || issuesQuery.error.code === 'issue_not_found'
            ? <NoResults title={t('issues.emptyHiddenTitle')} detail={t('issues.emptyHiddenDetail')} />
            : issuesQuery.error.code === 'issues_disabled'
              ? <NoResults title={t('issues.disabledTitle')} detail={t('issues.disabledDetail')} />
              : <ErrorBlock error={issuesQuery.error} title={t('issues.failed')} onRetry={issuesQuery.reload} />
          : issues.length
            ? <ul className="grid gap-2" aria-label={t('issues.listAria')}>
              {issues.map(item => <li key={item.id}><IssueRow workId={workId} issue={item} /></li>)}
            </ul>
            : <NoResults title={t('issues.emptyTitle')} detail={t('issues.emptyDetail')} />}
      {cursor ? <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="outline" size="sm" disabled={loadingMore} onClick={() => void loadMore()}>{loadingMore ? t('issues.loadingMore') : t('issues.loadMore')}</Button>
        {moreError ? <p role="alert" className="text-sm text-destructive">{t('issues.loadMoreFailed', { code: moreError.code })}</p> : null}
      </div> : null}
    </> : null}

    {createOpen ? <CreateIssueDialog
      work={work}
      onClose={() => setCreateOpen(false)}
      onCreated={issue => {
        setCreateOpen(false)
        issuesQuery.reload()
        void navigate({ to: '/works/$workId/issues/$number', params: { workId, number: String(issue.number) } })
      }}
    /> : null}
  </div>
}

function issueWriteBlockText(t: import('@/lib/i18n').Translate, code: string): string {
  switch (code) {
    case 'unauthorized': return t('issues.writeBlocked.unauthorized')
    case 'not_found': return t('issues.writeBlocked.not_found')
    case 'forbidden': return t('issues.writeBlocked.forbidden')
    case 'issues_disabled': return t('issues.writeBlocked.issues_disabled')
    case 'work_archived': return t('issues.writeBlocked.work_archived')
    case 'work_taken_down': return t('issues.writeBlocked.work_taken_down')
    case 'issue_locked': return t('issues.writeBlocked.issue_locked')
    default: return t('issues.writeBlocked.unknown')
  }
}

function BackToWork({ workId, workTitle }: { workId: string; workTitle?: string }) {
  const { t } = useI18n()
  return <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/works/$workId" params={{ workId }}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{workTitle ? t('issues.backWorkNamed', { title: workTitle }) : t('issues.backWork')}</Link></Button>
}

function BackToFeed() {
  const { t } = useI18n()
  return <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/" search={{}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('detail.backToFeed')}</Link></Button>
}

function FilterBar({ search, onSearch, labels, counts, authorDraft, onAuthorDraft }: {
  search: IssueSearch
  onSearch: (value: IssueSearch) => void
  labels: IssueLabel[]
  counts: { open: number; closed: number }
  authorDraft: string
  onAuthorDraft: (value: string) => void
}) {
  const { t } = useI18n()
  const state = search.state ?? 'all'
  function setState(value: 'all' | 'open' | 'closed') {
    onSearch({ ...search, state: value === 'all' ? undefined : value })
  }
  function submitAuthor(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    onSearch({ ...search, author: authorDraft.trim() || undefined })
  }
  return <Card className="min-w-0">
    <CardContent className="grid gap-3 pt-6 text-sm">
      <div className="flex flex-wrap items-center gap-2" role="group" aria-label={t('issues.filter.state')}>
        <Button type="button" size="sm" variant={state === 'all' ? 'secondary' : 'ghost'} aria-pressed={state === 'all'} onClick={() => setState('all')}>{t('issues.filter.all')} <span className="tabular-nums">{counts.open + counts.closed}</span></Button>
        <Button type="button" size="sm" variant={state === 'open' ? 'secondary' : 'ghost'} aria-pressed={state === 'open'} onClick={() => setState('open')}>{t('issueState.open')} <span className="tabular-nums">{counts.open}</span></Button>
        <Button type="button" size="sm" variant={state === 'closed' ? 'secondary' : 'ghost'} aria-pressed={state === 'closed'} onClick={() => setState('closed')}>{t('issueState.closed')} <span className="tabular-nums">{counts.closed}</span></Button>
      </div>
      <div className="grid gap-3 sm:grid-cols-[minmax(0,14rem)_minmax(0,20rem)_auto] sm:items-end">
        <Field>
          <FieldLabel htmlFor="issue-filter-label">{t('issues.filter.label')}</FieldLabel>
          <Select value={search.label ?? 'all'} onValueChange={value => onSearch({ ...search, label: value === 'all' ? undefined : value })}>
            <SelectTrigger id="issue-filter-label" className="w-full"><SelectValue /></SelectTrigger>
            <SelectContent><SelectGroup>
              <SelectItem value="all">{t('issues.filter.allLabels')}</SelectItem>
              {labels.map(label => <SelectItem key={label.id} value={label.id}>{label.name}</SelectItem>)}
            </SelectGroup></SelectContent>
          </Select>
        </Field>
        <form onSubmit={submitAuthor} className="grid gap-1">
          <FieldLabel htmlFor="issue-filter-author">{t('issues.filter.author')}</FieldLabel>
          <div className="flex gap-2">
            <Input id="issue-filter-author" value={authorDraft} maxLength={80} placeholder={t('issues.filter.authorPlaceholder')} onChange={event => onAuthorDraft(event.target.value)} />
            <Button type="submit" variant="outline">{t('issues.filter.apply')}</Button>
          </div>
        </form>
        <Button type="button" variant="ghost" onClick={() => onSearch({})}>{t('issues.filter.clear')}</Button>
      </div>
    </CardContent>
  </Card>
}

function LabelChip({ label }: { label: IssueLabel }) {
  return <span className="inline-flex min-w-0 items-center gap-1 rounded-full border px-2 py-0.5 text-xs">
    <span aria-hidden="true" className="size-2 shrink-0 rounded-full" style={{ backgroundColor: `#${label.color}` }} />
    <span className="truncate">{label.name}</span>
  </span>
}

function IssueRow({ workId, issue }: { workId: string; issue: Issue }) {
  const { t, language } = useI18n()
  return <Link
    to="/works/$workId/issues/$number"
    params={{ workId, number: String(issue.number) }}
    className="grid min-w-0 gap-2 rounded-xl border bg-card p-4 transition-colors hover:border-foreground/25 focus-visible:outline-2 focus-visible:outline-ring"
  >
    <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
      <span className="font-medium text-foreground">#{issue.number}</span>
      <Badge variant={issue.state === 'open' ? 'secondary' : 'outline'}>{issueStateText(t, issue.state)}</Badge>
      {issue.locked ? <Badge variant="outline"><Lock aria-hidden="true" className="size-3" />{t('issues.item.locked')}</Badge> : null}
      {issue.hidden ? <Badge variant="destructive">{t('issues.item.hidden')}</Badge> : null}
      {issue.visibility === 'internal' ? <Badge variant="outline">{issueVisibilityText(t, issue.visibility)}</Badge> : null}
      {issue.labels.map(label => <LabelChip key={label.id} label={label} />)}
      <span className="ml-auto">{t('issues.item.updated', { time: displayDateTime(t, language, issue.updatedAt) })}</span>
    </div>
    <h2 className="text-base font-semibold wrap-break-word">{issue.title}</h2>
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
      <span>{t('issues.item.author', { name: issue.author.displayName })}</span>
      <span className="inline-flex items-center gap-1"><MessageSquare aria-hidden="true" className="size-3.5" />{t('issues.item.comments', { count: issue.commentCount })}</span>
      {issue.state === 'closed' && issue.stateReason ? <span>{t('issues.item.closedReason', { reason: issueStateReasonText(t, issue.stateReason) })}</span> : null}
      {issue.assignees.length ? <span>{t('issues.item.assignees', { names: issue.assignees.map(item => item.displayName).join('、') })}</span> : null}
    </div>
  </Link>
}

export function CreateIssueDialog({ work, onClose, onCreated, fromVersion }: {
  work: WorkCard
  fromVersion?: string
  onClose: () => void
  onCreated: (issue: Issue) => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const versionsQuery = useApiQuery(['create-issue-versions', work.id], () => api.listWorkVersions(work.id))
  const [title, setTitle] = useState('')
  const [body, setBody] = useState('')
  const [visibility, setVisibility] = useState<IssueVisibility>(work.issues.visibility)
  const [chosenVersion, setChosenVersion] = useState<string>()
  const [fieldError, setFieldError] = useState('')
  const versions = (versionsQuery.data?.items ?? []).filter(version => version.status === 'published')
  const versionContext = chosenVersion ?? versions.find(item => item.id === fromVersion)?.id ?? 'none'

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const cleanTitle = title.trim()
    if (cleanTitle.length < ISSUE_TITLE_MIN || cleanTitle.length > ISSUE_TITLE_MAX || body.length > ISSUE_BODY_MAX) {
      setFieldError(t('issues.createRequired', { min: ISSUE_TITLE_MIN, max: ISSUE_TITLE_MAX, bodyMax: ISSUE_BODY_MAX }))
      return
    }
    setFieldError('')
    const issue = await action.run(() => api.createIssue(work.id, {
      title: cleanTitle,
      body,
      ...(work.visibility === 'public' ? { visibility } : {}),
      ...(versionContext === 'none' ? {} : { versionContextId: versionContext }),
    }))
    if (issue) onCreated(issue)
  }

  return <Dialog open onOpenChange={open => { if (!open) onClose() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t(fromVersion ? 'work.startFeedback' : 'issues.newTitle', { work: work.title })}</DialogTitle>
        <DialogDescription>{t(fromVersion && work.visibility === 'public' ? 'work.feedbackHint' : 'issues.newDescription')}</DialogDescription>
      </DialogHeader>
      <form onSubmit={submit} className="grid gap-4">
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="issue-title">{t(fromVersion ? 'work.feedbackTitle' : 'issues.titleLabel')}</FieldLabel>
            <Input id="issue-title" value={title} maxLength={ISSUE_TITLE_MAX} onChange={event => setTitle(event.target.value)} required />
            <FieldDescription>{t('issues.titleHint', { min: ISSUE_TITLE_MIN, max: ISSUE_TITLE_MAX })}</FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="issue-body">{t(fromVersion ? 'work.feedbackNote' : 'issues.bodyLabel')}</FieldLabel>
            <Textarea id="issue-body" value={body} maxLength={ISSUE_BODY_MAX} rows={fromVersion ? 4 : 8} onChange={event => setBody(event.target.value)} />
            <FieldDescription>{t('issues.bodyHint', { max: ISSUE_BODY_MAX })}</FieldDescription>
          </Field>
          {work.visibility === 'public' ? <Field>
            <FieldLabel htmlFor="issue-visibility">{t('issues.visibility')}</FieldLabel>
            <Select value={visibility} onValueChange={value => { if (value === 'public' || value === 'internal') setVisibility(value) }}>
              <SelectTrigger id="issue-visibility" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup>
                <SelectItem value="public">{t('issueVisibility.public')}</SelectItem>
                <SelectItem value="internal">{t('issueVisibility.internal')}</SelectItem>
              </SelectGroup></SelectContent>
            </Select>
            {!fromVersion && <FieldDescription>{t('issues.visibilityHint')}</FieldDescription>}
          </Field> : null}
          <Field>
            <FieldLabel htmlFor="issue-version-context">{t(fromVersion ? 'work.feedbackVersion' : 'issues.versionContext')}</FieldLabel>
            <Select value={versionContext} onValueChange={setChosenVersion}>
              <SelectTrigger id="issue-version-context" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup>
                <SelectItem value="none">{t('issues.versionContext.none')}</SelectItem>
                {versions.map(version => <SelectItem key={version.id} value={version.id}>{version.semver}{!fromVersion && ` · ${version.id}`}</SelectItem>)}
              </SelectGroup></SelectContent>
            </Select>
            {versionsQuery.error ? <FieldDescription>{t('issues.versionContext.loadFailed')}</FieldDescription> : null}
          </Field>
        </FieldGroup>
        {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
        <ActionStatus error={action.error} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" disabled={action.pending || (!!fromVersion && versionsQuery.loading)}>{action.pending ? t('issues.pending') : t(fromVersion ? 'work.sendFeedback' : 'issues.submit')}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

// ---- detail ---------------------------------------------------------------

export function IssueDetailRoute() {
  const { workId, number } = detailRoute.useParams()
  return <IssueDetailPage workId={workId} number={number} />
}

function IssueDetailPage({ workId, number }: { workId: string; number: string }) {
  const { user, openLogin } = useAuth()
  const { t, language } = useI18n()
  const navigate = detailRoute.useNavigate()
  const sourceTopic = useRouterState({
    select: ({ location }) => 'yajiSourceTopic' in location.state && typeof location.state.yajiSourceTopic === 'string'
      ? location.state.yajiSourceTopic : '',
  })
  const viewer = user?.id ?? 'guest'
  const workQuery = useApiQuery(['issue-work', workId, viewer], () => api.getWork(workId))
  const detailQuery = useApiQuery(['issue-detail', workId, number, viewer], () => api.getWorkIssue(workId, number))
  const issue = detailQuery.data?.issue ?? null
  const labelsQuery = useApiQuery(
    ['work-labels', workId, issue?.capabilities.canManage ? 'manage' : 'idle'],
    async () => issue?.capabilities.canManage ? api.workLabels(workId) : [],
  )
  const versionsQuery = useApiQuery(['issue-versions', workId, viewer], signal => api.listWorkVersions(workId, signal))
  const action = useAction()
  const [closeOpen, setCloseOpen] = useState(false)
  const [editOpen, setEditOpen] = useState(false)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [reportOpen, setReportOpen] = useState(false)
  const [moderateOpen, setModerateOpen] = useState(false)
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  const [notice, setNotice] = useState<string | null>(null)

  function reload() { detailQuery.reload(); workQuery.reload(); versionsQuery.reload() }

  async function reopen() {
    if (!issue) return
    const next = await action.run(() => api.updateIssue(workId, issue.number, { state: 'open' }), t('issues.reopenDone'))
    if (next) reload()
  }

  async function toggleLock() {
    if (!issue) return
    const next = await action.run(
      () => api.updateIssue(workId, issue.number, { locked: !issue.locked }),
      issue.locked ? t('issues.unlockedDone') : t('issues.lockedDone'),
    )
    if (next) reload()
  }

  if (workQuery.loading && !workQuery.data) return <div className="grid gap-4"><BackToFeed /><LoadingBlock label={t('issues.detailLoading')} /></div>
  if (workQuery.error) {
    if (workQuery.error.status === 410 || workQuery.error.code === 'work_taken_down') return <div className="grid gap-4"><BackToFeed /><NoResults title={t('detail.takenDown.title')} detail={t('detail.takenDown.detail')} /></div>
    if (workQuery.error.status === 404) return <div className="grid gap-4"><BackToFeed /><NoResults title={t('detail.invisible.title')} detail={t('detail.invisible.detail')} /></div>
    return <div className="grid gap-4"><BackToFeed /><ErrorBlock error={workQuery.error} title={t('issues.failed')} onRetry={workQuery.reload} /></div>
  }
  const work = workQuery.data?.work
  if (!work) return <LoadingBlock label={t('issues.detailLoading')} />

  if (detailQuery.loading && !issue) return <div className="grid gap-4"><BackToWork workId={workId} workTitle={work.title} /><LoadingBlock label={t('issues.detailLoading')} /></div>
  if (detailQuery.error) {
    const error = detailQuery.error
    const missing = error.status === 404 || error.code === 'issue_not_found'
    const disabled = error.code === 'issues_disabled'
    return <div className="grid gap-4">
      <BackToWork workId={workId} workTitle={work.title} />
      {missing ? <NoResults title={t('issues.detailMissingTitle')} detail={t('issues.detailMissingDetail')} />
        : disabled ? <NoResults title={t('issues.disabledTitle')} detail={t('issues.disabledDetail')} />
          : <ErrorBlock error={error} title={t('issues.detailFailed')} onRetry={detailQuery.reload} />}
      {user ? <Button asChild variant="outline" className="justify-self-start"><Link to="/works/$workId/issues" params={{ workId }}>{t('issues.backList')}</Link></Button> : null}
    </div>
  }
  if (!issue || !detailQuery.data) return <LoadingBlock label={t('issues.detailLoading')} />

  const detail: IssueDetail = detailQuery.data
  const commentBlock = issueWriteBlockCode(work, issue, user, 'comment')
  const versions = versionsQuery.data?.items ?? []
  const versionLabel = (id: string | null) => {
    if (!id) return ''
    const version = versions.find(item => item.id === id)
    return version ? `${version.semver} (${id})` : id
  }
  const archived = work.state === 'archived'
  const admin = user?.role === 'admin'
  const canReport = work.visibility === 'public' && work.state !== 'taken_down'

  return <div className="grid min-w-0 gap-5">
    <BackToWork workId={workId} workTitle={work.title} />
    {archived ? <Note title={t('issues.archivedTitle')}>{t('issues.archivedDetail')}</Note> : null}
    {work.state === 'taken_down' ? <Note title={t('detail.takenDown.title')} destructive>{t('issues.takenDownDetail')}</Note> : null}
    {issue.hidden ? <Note title={t('issues.hiddenNoteTitle')} destructive>{t('issues.hiddenNoteDetail')}{admin && issue.hiddenReason ? ` ${t('issues.hiddenReason', { reason: issue.hiddenReason })}` : ''}</Note> : null}
    {issue.visibility === 'internal' ? <Note title={t('issues.internalTitle')}>{t('issues.internalDetail')}</Note> : null}

    <header className="grid min-w-0 gap-3">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
        <Link to="/works/$workId" params={{ workId }} className="font-medium text-foreground underline-offset-2 hover:underline">{work.title}</Link>
        <span aria-hidden="true">·</span>
        <span className="font-medium text-foreground">#{issue.number}</span>
        <Badge variant={issue.state === 'open' ? 'secondary' : 'outline'}>{issueStateText(t, issue.state)}</Badge>
        {issue.stateReason ? <span>{issueStateReasonText(t, issue.stateReason)}</span> : null}
        {issue.locked ? <Badge variant="outline"><Lock aria-hidden="true" className="size-3" />{t('issues.item.locked')}</Badge> : null}
        {issue.hidden ? <Badge variant="destructive">{t('issues.item.hidden')}</Badge> : null}
        <Badge variant="outline">{issueVisibilityText(t, issue.visibility)}</Badge>
        {issue.labels.map(label => <LabelChip key={label.id} label={label} />)}
      </div>
      <h1 className="max-w-4xl wrap-break-word text-2xl font-semibold tracking-tight">{issue.title}</h1>
      {detail.sourceTopics.length > 0 && <div className="flex flex-wrap gap-3 text-sm">
        {detail.sourceTopics.map(({ id }, index) => <Link key={id} to="/works/$workId" params={{ workId }} search={{ topic: id }} className="inline-flex items-center gap-1 underline-offset-4 hover:underline">
          <MessageSquare className="size-4" aria-hidden="true" />
          {detail.sourceTopics.length === 1 || sourceTopic === id ? t('fix.sourceTopic') : t('fix.relatedTopic', { number: index + 1 })}
        </Link>)}
      </div>}
      <p className="text-xs text-muted-foreground">
        {t('issues.item.author', { name: issue.author.displayName })} · {t('issues.item.created', { time: displayDateTime(t, language, issue.createdAt) })}
        {issue.updatedAt ? ` · ${t('issues.item.updated', { time: displayDateTime(t, language, issue.updatedAt) })}` : ''}
        {issue.editedAt ? ` · ${t('issues.item.edited', { time: displayDateTime(t, language, issue.editedAt) })}` : ''}
      </p>
    </header>

    <div className="grid min-w-0 items-start gap-5 lg:grid-cols-[minmax(0,1fr)_20rem]">
      <div className="grid min-w-0 gap-4">
        <Card>
          <CardHeader><CardTitle>{t('issues.body')}</CardTitle></CardHeader>
          <CardContent><div className="text-sm leading-relaxed whitespace-pre-wrap wrap-anywhere">{issue.body || t('issues.bodyEmpty')}</div></CardContent>
        </Card>

        <IssueFix key={JSON.stringify([viewer, issue.id, issue.versionContextId, issue.fixedVersionId])} detail={detail}
          versions={versionsQuery.loading ? undefined : versionsQuery.error ? [] : versions} />

        <Card>
          <CardHeader>
            <CardTitle className="flex flex-wrap items-center gap-2">{t('issues.comments')}<Badge variant="outline">{detail.comments.length}</Badge></CardTitle>
            {issue.locked ? <CardDescription>{t('issues.lockedCommentDetail')}</CardDescription> : null}
          </CardHeader>
          <CardContent className="grid gap-3">
            {detail.comments.length
              ? detail.comments.map(comment => <CommentRow
                key={comment.id}
                work={work}
                issue={issue}
                comment={comment}
                onChanged={reload}
                onAdminDelete={() => setConfirmation({
                  title: t('issues.comment.adminDeleteTitle'),
                  description: t('issues.comment.adminDeleteDescription'),
                  action: t('issues.comment.delete'),
                  destructive: true,
                  commit: reason => { void action.run(async () => { await api.adminDeleteIssueComment(issue.id, comment.id, reason); reload(); return true }, t('issues.comment.deleted')) },
                })}
              />)
              : <p className="text-sm text-muted-foreground">{t('issues.commentsEmpty')}</p>}
            <Separator />
            <CommentForm work={work} issue={issue} block={commentBlock} onLogin={openLogin} onCreated={() => { detailQuery.reload() }} />
          </CardContent>
        </Card>

        <Card>
          <CardHeader><CardTitle>{t('issues.timeline')}</CardTitle><CardDescription>{t('issues.timelineDescription')}</CardDescription></CardHeader>
          <CardContent>
            {detail.timeline.length
              ? <ol className="grid gap-2" aria-label={t('issues.timeline')}>{detail.timeline.map(entry => <li key={entry.id} className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1 text-sm">
                <span className="font-medium">{issueEventText(t, entry)}</span>
                {entry.actor ? <span className="text-xs text-muted-foreground">{entry.actor.displayName}</span> : null}
                <span className="ml-auto text-xs text-muted-foreground">{displayDateTime(t, language, entry.createdAt)}</span>
              </li>)}</ol>
              : <p className="text-sm text-muted-foreground">{t('issues.timelineEmpty')}</p>}
          </CardContent>
        </Card>
      </div>

      <aside className="grid min-w-0 gap-4 self-start">
        <Card>
          <CardHeader><CardTitle>{t('issues.actionsTitle')}</CardTitle></CardHeader>
          <CardContent className="grid gap-2">
            {issue.state === 'open' && issue.capabilities.canClose
              ? <Button type="button" variant="outline" disabled={action.pending} onClick={() => { action.reset(); setCloseOpen(true) }}>{t('issues.close')}</Button>
              : null}
            {issue.state === 'closed' && issue.capabilities.canReopen
              ? <Button type="button" variant="outline" disabled={action.pending} onClick={() => void reopen()}>{t('issues.reopen')}</Button>
              : null}
            {issue.capabilities.canEdit ? <Button type="button" variant="ghost" onClick={() => setEditOpen(true)}><Pencil data-icon="inline-start" aria-hidden="true" />{t('issues.edit')}</Button> : null}
            {issue.capabilities.canLock
              ? <Button type="button" variant="ghost" onClick={() => void toggleLock()} disabled={action.pending}>
                {issue.locked ? <LockOpen data-icon="inline-start" aria-hidden="true" /> : <Lock data-icon="inline-start" aria-hidden="true" />}
                {issue.locked ? t('issues.unlock') : t('issues.lock')}
              </Button> : null}
            {canReport ? <Button type="button" variant="ghost" onClick={() => { if (!user) { openLogin(); return } action.reset(); setReportOpen(true) }}><Flag data-icon="inline-start" aria-hidden="true" />{t('issues.report')}</Button> : null}
            {issue.capabilities.canDelete ? <Button type="button" variant="ghost" className="text-destructive" onClick={() => setDeleteOpen(true)}><Trash2 data-icon="inline-start" aria-hidden="true" />{t('issues.delete')}</Button> : null}
            <ActionStatus message={notice ?? action.message} error={action.error} />
            {commentBlock && commentBlock !== 'unauthorized' ? <p className="text-xs text-muted-foreground">{t('issues.writeBlockedNotice')}</p> : null}
          </CardContent>
        </Card>

        <IssueLabelsCard work={work} issue={issue} labels={labelsQuery.data ?? []} onChanged={() => { labelsQuery.reload(); reload() }} />
        <IssueAssigneesCard work={work} issue={issue} onChanged={reload} />
        <IssueVisibilityCard work={work} issue={issue} onChanged={reload} />
        <IssueMetaCard workId={workId} detail={detail} versionLabel={versionLabel} />
        {admin && work.visibility === 'public' && issue.visibility === 'public'
          ? <Card>
            <CardHeader><CardTitle className="flex items-center gap-2"><ShieldAlert aria-hidden="true" className="size-4" />{t('issues.admin.title')}</CardTitle><CardDescription>{t('issues.admin.description')}</CardDescription></CardHeader>
            <CardContent className="grid gap-2">
              <Button type="button" size="sm" variant={issue.hidden ? 'outline' : 'destructive'} onClick={() => { action.reset(); setModerateOpen(true) }}>
                {issue.hidden ? <Eye data-icon="inline-start" aria-hidden="true" /> : <EyeOff data-icon="inline-start" aria-hidden="true" />}
                {issue.hidden ? t('issues.admin.unhide') : t('issues.admin.hide')}
              </Button>
              <ActionStatus error={action.error} />
            </CardContent>
          </Card> : null}
      </aside>
    </div>

    {closeOpen ? <CloseIssueDialog
      workId={workId}
      issue={issue}
      versions={versions}
      canManage={issue.capabilities.canManage}
      onClose={() => setCloseOpen(false)}
      onDone={() => { setCloseOpen(false); setNotice(t('issues.closeDone')); reload() }}
    /> : null}
    {editOpen ? <EditIssueDialog workId={workId} issue={issue} onClose={() => setEditOpen(false)} onDone={() => { setEditOpen(false); setNotice(t('issues.editDone')); reload() }} /> : null}
    {deleteOpen ? <Dialog open onOpenChange={open => { if (!open) setDeleteOpen(false) }}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('issues.deleteConfirmTitle', { number: issue.number })}</DialogTitle><DialogDescription>{t('issues.deleteConfirmDetail')}</DialogDescription></DialogHeader>
        <ActionStatus error={action.error} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => setDeleteOpen(false)}>{t('common.cancel')}</Button>
          <Button type="button" variant="destructive" disabled={action.pending} onClick={() => {
            void action.run(async () => { await api.deleteIssue(workId, issue.number); return true }, t('issues.deletedDone')).then(result => {
              if (result) void navigate({ to: '/works/$workId/issues', params: { workId } })
            })
          }}>{action.pending ? t('common.saving') : t('issues.delete')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog> : null}
    {reportOpen && canReport ? <ReportDialog
      workId={workId}
      workTitle={work.title}
      versionId={issue.versionContextId}
      versions={versions}
      onClose={() => setReportOpen(false)}
      onSubmitted={() => setNotice(t('issues.reportSent'))}
    /> : null}
    {moderateOpen ? <ModerateIssueDialog workId={workId} issue={issue} onClose={() => setModerateOpen(false)} onDone={() => { setModerateOpen(false); setNotice(t('issues.admin.done')); reload() }} /> : null}
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

function CommentForm({ work, issue, block, onLogin, onCreated }: {
  work: WorkCard
  issue: Issue
  block: ReturnType<typeof issueWriteBlockCode>
  onLogin: () => void
  onCreated: () => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const [body, setBody] = useState('')
  const [fieldError, setFieldError] = useState('')

  if (block === 'unauthorized') return <div className="grid gap-2">
    <p className="text-sm text-muted-foreground">{t('issues.comment.loginDetail')}</p>
    <Button type="button" variant="outline" className="justify-self-start" onClick={onLogin}>{t('common.login')}</Button>
  </div>
  if (block) return <p className="text-sm text-muted-foreground">{issueWriteBlockText(t, block)}</p>

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const clean = body.trim()
    if (!clean || clean.length > COMMENT_MAX) { setFieldError(t('issues.comment.required', { max: COMMENT_MAX })); return }
    setFieldError('')
    const comment = await action.run(() => api.addIssueComment(issue.id, clean))
    if (comment) {
      setBody('')
      onCreated()
    }
  }

  return <form onSubmit={submit} className="grid gap-2">
    <Field><FieldLabel htmlFor="issue-comment">{t('issues.comment.label')}</FieldLabel><Textarea id="issue-comment" value={body} maxLength={COMMENT_MAX} rows={3} placeholder={t('issues.comment.placeholder')} onChange={event => setBody(event.target.value)} /></Field>
    {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
    <ActionStatus error={action.error} />
    <Button type="submit" className="justify-self-start" disabled={action.pending}>{action.pending ? t('issues.comment.pending') : t('issues.comment.submit')}</Button>
  </form>
}

function CommentRow({ work, issue, comment, onChanged, onAdminDelete }: {
  work: WorkCard
  issue: Issue
  comment: IssueComment
  onChanged: () => void
  onAdminDelete: () => void
}) {
  const { user } = useAuth()
  const { t, language } = useI18n()
  const action = useAction()
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(comment.body)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const own = !!user && user.id === comment.author.id
  const owner = issue.capabilities.canManage
  const admin = user?.role === 'admin' && work.visibility === 'public' && issue.visibility === 'public'
  const canAdminDelete = admin && !own && !owner

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const clean = draft.trim()
    if (!clean || clean.length > COMMENT_MAX) return
    const updated = await action.run(() => api.updateIssueComment(issue.id, comment.id, clean))
    if (updated) { setEditing(false); onChanged() }
  }

  return <div className="grid gap-2 rounded-lg border p-3">
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
      <span className="font-medium text-foreground">{comment.author.displayName}</span>
      <span>{displayDateTime(t, language, comment.createdAt)}</span>
      {comment.editedAt ? <Badge variant="outline">{t('issues.comment.edited', { time: displayDateTime(t, language, comment.editedAt) })}</Badge> : null}
      <span className="ml-auto flex flex-wrap gap-1">
        {own ? <Button type="button" size="xs" variant="ghost" onClick={() => { setDraft(comment.body); setEditing(value => !value); action.reset() }}><Pencil aria-hidden="true" className="size-3.5" />{t('issues.comment.edit')}</Button> : null}
        {own || owner || canAdminDelete
          ? <Button type="button" size="xs" variant="ghost" className="text-destructive" onClick={() => { action.reset(); if (canAdminDelete) onAdminDelete(); else setDeleteOpen(true) }}><Trash2 aria-hidden="true" className="size-3.5" />{t('issues.comment.delete')}</Button>
          : null}
      </span>
    </div>
    {editing
      ? <form onSubmit={save} className="grid gap-2">
        <Field><FieldLabel htmlFor={`comment-edit-${comment.id}`}>{t('issues.comment.editLabel')}</FieldLabel><Textarea id={`comment-edit-${comment.id}`} value={draft} maxLength={COMMENT_MAX} rows={3} onChange={event => setDraft(event.target.value)} /></Field>
        <ActionStatus error={action.error} />
        <div className="flex flex-wrap gap-2">
          <Button type="submit" size="sm" disabled={action.pending}>{action.pending ? t('common.saving') : t('issues.comment.save')}</Button>
          <Button type="button" size="sm" variant="ghost" onClick={() => setEditing(false)}>{t('common.cancel')}</Button>
        </div>
      </form>
      : <div className="text-sm leading-relaxed whitespace-pre-wrap wrap-anywhere">{comment.body}</div>}
    <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('issues.comment.deleteTitle')}</DialogTitle><DialogDescription>{t('issues.comment.deleteDetail')}</DialogDescription></DialogHeader>
        <ActionStatus error={action.error} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => setDeleteOpen(false)}>{t('common.cancel')}</Button>
          <Button type="button" variant="destructive" disabled={action.pending} onClick={() => {
            void action.run(async () => { await api.deleteIssueComment(issue.id, comment.id); return true }, t('issues.comment.deleted')).then(result => { if (result) { setDeleteOpen(false); onChanged() } })
          }}>{action.pending ? t('common.saving') : t('issues.comment.delete')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
}

function CloseIssueDialog({ workId, issue, versions, canManage, onClose, onDone }: {
  workId: string
  issue: Issue
  versions: VersionSummary[]
  canManage: boolean
  onClose: () => void
  onDone: () => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const [reason, setReason] = useState<IssueStateReason>('completed')
  const [fixedVersion, setFixedVersion] = useState('none')
  const published = versions.filter(version => version.status === 'published')

  const linking = canManage && reason === 'completed' && fixedVersion !== 'none'
  const preview = useApiQuery(['resolve-preview', workId, issue.id, linking, fixedVersion], signal =>
    linking ? api.previewAction(workId, fixedVersion, 'resolve', issue.number, signal) : Promise.resolve(null))
  const proof = preview.data?.authorVerification
  const changed = action.error?.code === 'target_changed' || (preview.data &&
    (preview.data.issueId !== issue.id || preview.data.issueUpdatedAt !== issue.updatedAt))
  const snapshot = linking && !preview.loading && !preview.error && preview.data?.allowed && !changed
    ? preview.data.snapshot : undefined

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (action.pending || (linking && !snapshot)) return
    const next = await action.run(() => api.updateIssue(workId, issue.number, {
      state: 'closed',
      stateReason: reason,
      ...(canManage ? { fixedVersionId: linking ? fixedVersion : null, expectedSnapshot: snapshot } : {}),
    }))
    if (next) onDone()
  }

  return <Dialog open onOpenChange={open => { if (!open) onClose() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader><DialogTitle>{t('issues.closeTitle', { number: issue.number })}</DialogTitle><DialogDescription>{t('issues.closeDescription')}</DialogDescription></DialogHeader>
      <form onSubmit={submit} className="grid gap-4">
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="close-reason">{t('issues.closeReason')}</FieldLabel>
            <Select value={reason} onValueChange={value => { if ((stateReasons as readonly string[]).includes(value)) setReason(value as IssueStateReason) }}>
              <SelectTrigger id="close-reason" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup>{stateReasons.map(item => <SelectItem key={item} value={item}>{issueStateReasonText(t, item)}</SelectItem>)}</SelectGroup></SelectContent>
            </Select>
          </Field>
          {canManage && reason === 'completed' ? <Field>
            <FieldLabel htmlFor="close-fixed-version">{t('issues.fixedVersion')}</FieldLabel>
            <Select value={fixedVersion} onValueChange={setFixedVersion}>
              <SelectTrigger id="close-fixed-version" className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup>
                <SelectItem value="none">{t('issues.fixedVersion.none')}</SelectItem>
                {published.map(version => <SelectItem key={version.id} value={version.id}>{version.semver} · {version.id}</SelectItem>)}
              </SelectGroup></SelectContent>
            </Select>
            <FieldDescription>{t('issues.fixedVersionHint')}</FieldDescription>
          </Field> : null}
        </FieldGroup>
        {linking && (preview.loading ? <LoadingBlock /> : preview.error ? <ErrorBlock error={preview.error} onRetry={preview.reload} />
          : preview.data && (!preview.data.allowed ? <PreviewBlockers preview={preview.data} /> : <div className="grid gap-1 text-sm" aria-live="polite">
            <strong>{t('review.resolve', { number: issue.number, version: preview.data.semver })}</strong>
            {preview.data.sourceTopics?.length ? <span>{t('review.resolveTopics', { count: preview.data.sourceTopics.length })}</span> : null}
            <span>{t('issues.authorVerification')} · {proof ? <>{verificationKindText(t, proof.verificationKind)} · {t(proof.outcome === 'passed' ? 'evidence.outcome.passed' : 'evidence.outcome.failed')}</> : t('issues.noVerification')}</span>
          </div>))}
        <ActionStatus error={action.error} />
        {linking && changed && <Button type="button" variant="outline" onClick={onDone}>{t('review.refreshIssue')}</Button>}
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" disabled={action.pending || (linking && !snapshot)}>{action.pending ? t('common.saving') : t('issues.closeSubmit')}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function EditIssueDialog({ workId, issue, onClose, onDone }: { workId: string; issue: Issue; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [title, setTitle] = useState(issue.title)
  const [body, setBody] = useState(issue.body)
  const [fieldError, setFieldError] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const clean = title.trim()
    if (clean.length < ISSUE_TITLE_MIN || clean.length > ISSUE_TITLE_MAX || body.length > ISSUE_BODY_MAX) { setFieldError(t('issues.createRequired', { min: ISSUE_TITLE_MIN, max: ISSUE_TITLE_MAX, bodyMax: ISSUE_BODY_MAX })); return }
    setFieldError('')
    const next = await action.run(() => api.updateIssue(workId, issue.number, { title: clean, body }))
    if (next) onDone()
  }

  return <Dialog open onOpenChange={open => { if (!open) onClose() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader><DialogTitle>{t('issues.editTitle')}</DialogTitle><DialogDescription>{t('issues.editDescription')}</DialogDescription></DialogHeader>
      <form onSubmit={submit} className="grid gap-4">
        <FieldGroup>
          <Field><FieldLabel htmlFor="issue-edit-title">{t('issues.titleLabel')}</FieldLabel><Input id="issue-edit-title" value={title} maxLength={ISSUE_TITLE_MAX} onChange={event => setTitle(event.target.value)} /></Field>
          <Field><FieldLabel htmlFor="issue-edit-body">{t('issues.bodyLabel')}</FieldLabel><Textarea id="issue-edit-body" value={body} maxLength={ISSUE_BODY_MAX} rows={8} onChange={event => setBody(event.target.value)} /></Field>
        </FieldGroup>
        {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
        <ActionStatus error={action.error} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" disabled={action.pending}>{action.pending ? t('common.saving') : t('issues.saveEdit')}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function ModerateIssueDialog({ workId, issue, onClose, onDone }: { workId: string; issue: Issue; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [reason, setReason] = useState('')
  const [fieldError, setFieldError] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const clean = reason.trim()
    if (clean.length < 1 || clean.length > 400) { setFieldError(t('issues.admin.reasonRequired')); return }
    setFieldError('')
    const next = await action.run(() => api.adminModerateIssue(issue.id, { action: issue.hidden ? 'unhide' : 'hide', reason: clean }))
    if (next) onDone()
  }

  return <Dialog open onOpenChange={open => { if (!open) onClose() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{issue.hidden ? t('issues.admin.unhideTitle') : t('issues.admin.hideTitle')}</DialogTitle>
        <DialogDescription>{t('issues.admin.description')}</DialogDescription>
      </DialogHeader>
      <form onSubmit={submit} className="grid gap-4">
        <Field><FieldLabel htmlFor="moderate-reason">{t('issues.admin.reason')}</FieldLabel><Textarea id="moderate-reason" value={reason} maxLength={400} onChange={event => setReason(event.target.value)} /></Field>
        {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
        <ActionStatus error={action.error} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" variant={issue.hidden ? 'default' : 'destructive'} disabled={action.pending}>{action.pending ? t('common.saving') : issue.hidden ? t('issues.admin.unhide') : t('issues.admin.hide')}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function IssueLabelsCard({ work, issue, labels, onChanged }: {
  work: WorkCard
  issue: Issue
  labels: IssueLabel[]
  onChanged: () => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const [manageOpen, setManageOpen] = useState(false)
  const selected = issue.labels.map(label => label.id)
  const canManage = issue.capabilities.canManage

  async function toggle(label: IssueLabel) {
    if (!canManage) return
    const next = selected.includes(label.id) ? selected.filter(id => id !== label.id) : [...selected, label.id]
    const updated = await action.run(() => api.updateIssue(work.id, issue.number, { labels: next }), t('issues.labels.saved'))
    if (updated) onChanged()
  }

  if (!issue.labels.length && !canManage) return null
  return <Card>
    <CardHeader><CardTitle className="flex items-center gap-2"><Tag aria-hidden="true" className="size-4" />{t('issues.labels')}</CardTitle></CardHeader>
    <CardContent className="grid gap-2">
      {issue.labels.length ? <div className="flex flex-wrap gap-1">{issue.labels.map(label => <LabelChip key={label.id} label={label} />)}</div> : <p className="text-sm text-muted-foreground">{t('issues.labels.empty')}</p>}
      {canManage ? <div className="grid gap-1">
        <p className="text-xs text-muted-foreground">{t('issues.labels.toggleHint')}</p>
        <div className="flex flex-wrap gap-1">{labels.map(label => <Button key={label.id} type="button" size="xs" variant={selected.includes(label.id) ? 'secondary' : 'outline'} aria-pressed={selected.includes(label.id)} disabled={action.pending} onClick={() => void toggle(label)}>{label.name}</Button>)}</div>
      </div> : null}
      <ActionStatus message={action.message} error={action.error} />
      {canManage ? <Button type="button" size="sm" variant="ghost" onClick={() => setManageOpen(true)}>{t('issues.labels.manage')}</Button> : null}
    </CardContent>
    {manageOpen ? <ManageLabelsDialog workId={work.id} labels={labels} onClose={() => setManageOpen(false)} onChanged={onChanged} /> : null}
  </Card>
}

function ManageLabelsDialog({ workId, labels, onClose, onChanged }: {
  workId: string
  labels: IssueLabel[]
  onClose: () => void
  onChanged: () => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const [editing, setEditing] = useState<{ id?: string; name: string; color: string; description: string } | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<IssueLabel | null>(null)
  const [fieldError, setFieldError] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!editing) return
    const name = editing.name.trim()
    if (name.length < 1 || name.length > LABEL_NAME_MAX) { setFieldError(t('issues.labels.nameRequired', { max: LABEL_NAME_MAX })); return }
    if (!/^[0-9a-fA-F]{6}$/.test(editing.color)) { setFieldError(t('issues.labels.colorInvalid')); return }
    setFieldError('')
    const result = await action.run(() => editing.id
      ? api.updateWorkLabel(workId, editing.id, { name, color: editing.color, description: editing.description.trim() })
      : api.createWorkLabel(workId, { name, color: editing.color, description: editing.description.trim() }), t('issues.labels.saved'))
    if (result) { setEditing(null); onChanged() }
  }

  return <Dialog open onOpenChange={open => { if (!open) onClose() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader><DialogTitle>{t('issues.labels.manageTitle')}</DialogTitle><DialogDescription>{t('issues.labels.manageDescription')}</DialogDescription></DialogHeader>
      <div className="grid gap-2">
        {labels.length ? labels.map(label => <div key={label.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm">
          <LabelChip label={label} />
          <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{label.description}</span>
          {deleteTarget?.id === label.id
            ? <>
              <span className="text-xs text-destructive">{t('issues.labels.deleteDetail', { name: label.name })}</span>
              <Button type="button" size="xs" variant="destructive" disabled={action.pending} onClick={() => {
                void action.run(async () => { await api.deleteWorkLabel(workId, label.id); return true }, t('issues.labels.deleted')).then(result => { if (result) { setDeleteTarget(null); onChanged() } })
              }}>{t('issues.labels.delete')}</Button>
              <Button type="button" size="xs" variant="ghost" onClick={() => setDeleteTarget(null)}>{t('common.cancel')}</Button>
            </>
            : <>
              <Button type="button" size="xs" variant="ghost" onClick={() => { setFieldError(''); setEditing({ id: label.id, name: label.name, color: label.color, description: label.description }) }}>{t('issues.labels.edit')}</Button>
              <Button type="button" size="xs" variant="ghost" className="text-destructive" onClick={() => setDeleteTarget(label)}>{t('issues.labels.delete')}</Button>
            </>}
        </div>) : <p className="text-sm text-muted-foreground">{t('issues.labels.empty')}</p>}
      </div>
      {editing
        ? <form onSubmit={submit} className="grid gap-3 rounded-md border p-3">
          <FieldGroup>
            <Field><FieldLabel htmlFor="label-name">{t('issues.labels.name')}</FieldLabel><Input id="label-name" value={editing.name} maxLength={LABEL_NAME_MAX} onChange={event => setEditing({ ...editing, name: event.target.value })} /></Field>
            <Field><FieldLabel htmlFor="label-color">{t('issues.labels.color')}</FieldLabel><Input id="label-color" type="color" value={`#${editing.color}`} onChange={event => setEditing({ ...editing, color: event.target.value.replace(/^#/, '') })} /></Field>
            <Field><FieldLabel htmlFor="label-description">{t('issues.labels.description')}</FieldLabel><Textarea id="label-description" value={editing.description} maxLength={200} rows={2} onChange={event => setEditing({ ...editing, description: event.target.value })} /></Field>
          </FieldGroup>
          {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
          <ActionStatus message={action.message} error={action.error} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" size="sm" disabled={action.pending}>{action.pending ? t('common.saving') : t('issues.labels.save')}</Button>
            <Button type="button" size="sm" variant="ghost" onClick={() => setEditing(null)}>{t('common.cancel')}</Button>
          </div>
        </form>
        : <Button type="button" size="sm" variant="outline" className="justify-self-start" onClick={() => { setFieldError(''); setEditing({ name: '', color: 'ededed', description: '' }) }}><Plus data-icon="inline-start" aria-hidden="true" />{t('issues.labels.create')}</Button>}
      <ActionStatus message={action.message} error={action.error} />
      <DialogFooter><Button type="button" variant="outline" onClick={onClose}>{t('common.close')}</Button></DialogFooter>
    </DialogContent>
  </Dialog>
}

function IssueAssigneesCard({ work, issue, onChanged }: { work: WorkCard; issue: Issue; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [input, setInput] = useState('')
  const canManage = issue.capabilities.canManage
  const ids = issue.assignees.map(assignee => assignee.id)

  async function add(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const userId = input.trim()
    if (!userId || userId.length > ASSIGNEE_MAX || ids.includes(userId)) return
    const updated = await action.run(() => api.updateIssue(work.id, issue.number, { assignees: [...ids, userId] }), t('issues.assignees.added'))
    if (updated) { setInput(''); onChanged() }
  }

  async function remove(userId: string) {
    const updated = await action.run(() => api.updateIssue(work.id, issue.number, { assignees: ids.filter(id => id !== userId) }), t('issues.assignees.removed'))
    if (updated) onChanged()
  }

  if (!issue.assignees.length && !canManage) return null
  return <Card>
    <CardHeader><CardTitle className="flex items-center gap-2"><UserPlus aria-hidden="true" className="size-4" />{t('issues.assignees')}</CardTitle></CardHeader>
    <CardContent className="grid gap-2">
      {issue.assignees.length
        ? <div className="flex flex-wrap gap-1">{issue.assignees.map(assignee => <span key={assignee.id} className="inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs">
          {assignee.displayName}
          {canManage ? <button type="button" aria-label={t('issues.assignees.removeNamed', { name: assignee.displayName })} disabled={action.pending} onClick={() => void remove(assignee.id)} className="rounded-full p-0.5 hover:bg-accent"><X aria-hidden="true" className="size-3" /></button> : null}
        </span>)}</div>
        : <p className="text-sm text-muted-foreground">{t('issues.assignees.empty')}</p>}
      {canManage ? <form onSubmit={add} className="grid gap-2">
        <Field><FieldLabel htmlFor="assignee-input">{t('issues.assignees.add')}</FieldLabel><Input id="assignee-input" value={input} maxLength={ASSIGNEE_MAX} placeholder={t('issues.assignees.placeholder')} onChange={event => setInput(event.target.value)} /></Field>
        <FieldDescription>{t('issues.assignees.hint')}</FieldDescription>
        <Button type="submit" size="sm" variant="outline" className="justify-self-start" disabled={action.pending || !input.trim()}>{t('issues.assignees.addAction')}</Button>
      </form> : null}
      <ActionStatus message={action.message} error={action.error} />
    </CardContent>
  </Card>
}

function IssueVisibilityCard({ work, issue, onChanged }: { work: WorkCard; issue: Issue; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  if (!issue.capabilities.canSetVisibility || work.visibility !== 'public') return null

  async function change(visibility: IssueVisibility) {
    const updated = await action.run(
      () => api.updateIssue(work.id, issue.number, { visibility }),
      visibility === 'public' ? t('issues.visibility.setPublicDone') : t('issues.visibility.setInternalDone'),
    )
    if (updated) onChanged()
  }

  return <Card>
    <CardHeader><CardTitle>{t('issues.visibility.manage')}</CardTitle><CardDescription>{t('issues.visibility.manageDescription')}</CardDescription></CardHeader>
    <CardContent className="grid gap-2">
      <Badge variant="outline">{issueVisibilityText(t, issue.visibility)}</Badge>
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" variant={issue.visibility === 'public' ? 'secondary' : 'outline'} disabled={action.pending} onClick={() => void change('public')}>{t('issueVisibility.public')}</Button>
        <Button type="button" size="sm" variant={issue.visibility === 'internal' ? 'secondary' : 'outline'} disabled={action.pending} onClick={() => void change('internal')}>{t('issueVisibility.internal')}</Button>
      </div>
      <ActionStatus message={action.message} error={action.error} />
    </CardContent>
  </Card>
}

function IssueMetaCard({ workId, detail, versionLabel }: { workId: string; detail: IssueDetail; versionLabel: (id: string | null) => string }) {
  const { t, language } = useI18n()
  const { issue } = detail
  return <Card>
    <CardHeader><CardTitle>{t('issues.meta.title')}</CardTitle></CardHeader>
    <CardContent className="grid gap-2 text-xs text-muted-foreground">
      <p className="wrap-anywhere"><span className="font-medium text-foreground">{t('issues.meta.id')}{t('common.colon')}</span><code>{issue.id}</code></p>
      {issue.versionContextId && !detail.fix ? <p className="wrap-anywhere"><span className="font-medium text-foreground">{t('issues.versionContext.label')}{t('common.colon')}</span><Link to="/works/$workId" params={{ workId }} search={{ version: issue.versionContextId }} className="underline underline-offset-2">{versionLabel(issue.versionContextId)}</Link></p> : null}
      {issue.closedAt ? <p>{t('issues.meta.closed', { time: displayDateTime(t, language, issue.closedAt), by: issue.closedBy?.displayName ?? t('common.notProvided') })}</p> : null}
    </CardContent>
  </Card>
}
