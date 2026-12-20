import { ImpactPreview } from './impact-preview'
import { GalleryLink } from './gallery'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, Award, ChartNoAxesColumn, Ellipsis } from 'lucide-react'
import { useEffect, useState } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from './auth-dialog'
import { NoResults, PageHeading } from '@/components/review-ui'
import { WorkCover } from '@/components/work-cover'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { api } from '@/lib/api'
import { ownPendingApprovals, showsApprovalQueue } from '@/lib/approval-visibility'
import type { Issue, Report, User, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import type { Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { approvalStatusText, displayDateTime, issueStateReasonText, issueStateText, reportCategoryText, reportStatusText, workTypeLabel } from '@/lib/labels'
import { useAction, useApiQuery } from '@/lib/use-api'
import { ReleaseReview } from './release-review'
import { MaintainAction } from './creation'

export function MyWorksPage() {
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <div className="grid gap-4">
    <PageHeading category={t('studio.category')} title={t('studio.title')} description={t('studio.description')} />
    <LoginRequired title={t('studio.loginTitle')} detail={t('studio.loginDetail')} />
  </div>
  return <MyWorks key={user.id} user={user} />
}

function MyWorks({ user }: { user: User }) {
  const { t } = useI18n()
  const { instance } = useAuth()
  const [showArchived, setShowArchived] = useState(false)
  const [reviewMessage, setReviewMessage] = useState('')
  const [revision, setRevision] = useState(0)
  const more = useAction()
  const worksQuery = useApiQuery(['me-works', user.id], () => api.meWorks())
  // 待办 = 我维护作品上的 Issues（role=owner）；我提交的 = 我创建的 Issues + 举报。
  const todoQuery = useApiQuery(['my-issues-owner', user.id], () => api.allMyIssues('owner'))
  const authoredQuery = useApiQuery(['my-issues-author', user.id], () => api.allMyIssues('author'))
  const reportsQuery = useApiQuery(['my-reports', user.id], () => api.allMyReports())

  const works = worksQuery.data?.items ?? []
  const credits = worksQuery.data?.credits ?? []
  async function loadMore() {
    const cursor = worksQuery.data?.nextCursor
    if (!cursor || more.pending) return
    const next = await more.run(() => api.meWorks(cursor))
    if (next) worksQuery.setData(current => {
      if (current.nextCursor !== cursor) return current
      const ids = new Set(current.items.map(v => v.id))
      return { ...current, nextCursor: next.nextCursor, items: [...current.items, ...next.items.filter(v => !ids.has(v.id))] }
    })
  }
  function refreshWorks(message = '') {
    setReviewMessage(message)
    setRevision(value => value + 1)
    worksQuery.reload()
  }
  const activeWorks = works.filter(work => work.state !== 'archived')
  const archivedWorks = works.filter(work => work.state === 'archived')
  const displayedWorks = showArchived ? archivedWorks : activeWorks
  const todoItems = (todoQuery.data?.items ?? []).filter(issue => issue.state === 'open')
  const authoredItems = authoredQuery.data?.items ?? []
  const reportItems = reportsQuery.data?.items ?? []
  const submittedCount = authoredItems.length + reportItems.length
  useEffect(() => { if (showArchived && archivedWorks.length === 0) setShowArchived(false) }, [showArchived, archivedWorks.length])

  return <div className="mx-auto grid max-w-[95rem] gap-6">
    <header className="flex flex-wrap items-end justify-between gap-3">
      <h1 className="text-2xl font-semibold tracking-tight">{t('studio.title')}</h1>
      <div className="flex flex-wrap items-center gap-2">
        <Button asChild variant="ghost"><Link to="/users/$userId" params={{ userId: user.id }}>{t('creation.profile')}<ArrowUpRight aria-hidden="true" /></Link></Button>
        <Button asChild variant="ghost"><Link to="/users/$userId" params={{ userId: user.id }} search={{ section: 'milestones' }}><Award aria-hidden="true" />{t('exhibit.milestones')}</Link></Button>
        <Button asChild variant="secondary" className="rounded-full"><Link to="/studio/analytics" search={{}}><ChartNoAxesColumn data-icon="inline-start" aria-hidden="true" />{t('analytics.enter')}</Link></Button>
      </div>
    </header>

    {worksQuery.data && <ImpactPreview summary={worksQuery.data.impact} credits={credits} />}
    {worksQuery.data?.pick && <section className="grid max-w-md min-w-0 gap-3"><h2 className="text-base font-semibold">{t('gallery.representative')}</h2><GalleryLink item={worksQuery.data.pick} /></section>}

    <ActionStatus message={reviewMessage} />
    {showsApprovalQueue(instance.publishReview) ? <OwnPendingApprovals key={revision} userId={user.id} /> : null}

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
            : displayedWorks.length ? <ul className="art-grid">
              {displayedWorks.map(work => <li key={work.id}><MyWorkCard work={work} onChanged={refreshWorks} /></li>)}
            </ul>
              : <NoResults title={showArchived ? t('studio.works.emptyArchivedTitle') : archivedWorks.length ? t('studio.works.emptyActiveTitle') : t('studio.works.emptyTitle')} detail={showArchived ? t('studio.works.emptyArchivedDetail') : archivedWorks.length ? t('studio.works.emptyActiveDetail') : t('studio.works.emptyDetail')} />}
        {worksQuery.data?.nextCursor && !worksQuery.loading && <Button variant="outline" className="justify-self-center" disabled={more.pending} onClick={() => void loadMore()}>{t('review.more')}</Button>}
        <ActionStatus error={more.error} />
      </TabsContent>
      <TabsContent value="todo" className="grid gap-3">
        {todoQuery.loading ? <LoadingBlock label={t('studio.todo.loading')} />
          : todoQuery.error ? <ErrorBlock error={todoQuery.error} title={t('studio.todo.failed')} onRetry={todoQuery.reload} />
            : todoItems.length ? <div className="grid gap-3"><p className="text-xs text-muted-foreground">{t('studio.todo.description')}</p>{todoItems.map(issue => <IssueRow key={issue.id} issue={issue} mode="todo" />)}</div>
              : <NoResults title={t('studio.todo.emptyTitle')} detail={t('studio.todo.emptyDetail')} />}
      </TabsContent>
      <TabsContent value="submitted" className="grid gap-4">
        <section className="grid gap-2">
          <h2 className="text-base font-semibold">{t('studio.submitted.issuesTitle')} <span className="text-sm font-normal text-muted-foreground tabular-nums">{authoredItems.length}</span></h2>
          {authoredQuery.loading ? <LoadingBlock label={t('studio.submitted.issuesLoading')} />
            : authoredQuery.error ? <ErrorBlock error={authoredQuery.error} title={t('studio.submitted.issuesFailed')} onRetry={authoredQuery.reload} />
              : authoredItems.length ? authoredItems.map(issue => <IssueRow key={issue.id} issue={issue} mode="submitted" />)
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

function channelLabel(t: Translate, work: WorkCard): string {
  if (work.defaultVersionId) return t('studio.work.channel.stable')
  if (work.latestVersion?.prerelease) return t('studio.work.channel.prereleaseOnly')
  if (work.latestVersion) return t('studio.work.channel.stable')
  return t('studio.work.channel.none')
}

function MyWorkCard({ work, onChanged }: { work: WorkCard; onChanged: (message?: string) => void }) {
  const { t } = useI18n()
  return <article className="art-tile">
    <WorkCover work={work} className="tile-media" />
    <Link to="/works/$workId" params={{ workId: work.id }} className="tile-open" state={state => ({ ...state, yajiFromFeed: true })}>
      <div className="tile-badges">
        {work.visibility === 'private' && <Badge>{t('visibility.private')}</Badge>}
        {work.state !== 'active' && <Badge>{work.state === 'taken_down' ? t('common.takenDown') : t('studio.archived')}</Badge>}
        {work.draftVersionCount > 0 && <Badge>{t('studio.work.draftCount', { count: work.draftVersionCount })}</Badge>}
      </div>
      <h3>{work.title}</h3>
    </Link>
    <div className="tile-meta"><span>{workTypeLabel(t, work.kind, work.docSubtype)} · {channelLabel(t, work)}</span></div>
    <Dialog>
      <DialogTrigger asChild><button type="button" className="work-manage" aria-label={`${t('detail.action.more')} · ${work.title}`}><Ellipsis className="size-4" /></button></DialogTrigger>
      <DialogContent className="grid-cols-1 sm:max-w-sm">
        <DialogHeader><DialogTitle className="wrap-anywhere">{work.title}</DialogTitle><DialogDescription>{t(work.visibility === 'public' ? 'visibility.public' : 'visibility.private')}</DialogDescription></DialogHeader>
        {work.visibility === 'public' && work.latestVersion && <Button asChild variant="secondary"><Link to="/studio/impact" search={{ workId: work.id }}>{t('impact.workButton')}</Link></Button>}
        <MaintainAction work={work} />
        {work.capabilities.canPublish && (work.draftVersionCount > 0 || (work.visibility === 'private' && work.latestVersion)) && <ReleaseReview work={work} onChanged={onChanged} />}
        {work.visibility === 'public' && work.capabilities.canEdit && <PrivateAction work={work} onChanged={onChanged} />}
      </DialogContent>
    </Dialog>
  </article>
}

function PrivateAction({ work, onChanged }: { work: WorkCard; onChanged: () => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [confirm, setConfirm] = useState(false)
  async function hide() {
    const result = await action.run(() => api.setVisibility(work.id, 'private'))
    if (result) { setConfirm(false); onChanged() }
  }
  return <>
    <Button type="button" size="sm" variant="ghost" onClick={() => setConfirm(true)}>{t('studio.visibility.makePrivate')}</Button>
    <Dialog open={confirm} onOpenChange={setConfirm}>
      <DialogContent>
        <DialogHeader><DialogTitle>{t('studio.visibility.confirmTitle')}</DialogTitle><DialogDescription>{t('studio.visibility.confirmDetail')}</DialogDescription></DialogHeader>
        <ActionStatus error={action.error} />
        <DialogFooter><Button variant="outline" onClick={() => setConfirm(false)}>{t('common.cancel')}</Button><Button variant="destructive" disabled={action.pending} onClick={() => void hide()}>{t('studio.visibility.makePrivate')}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </>
}

function IssueRow({ issue, mode }: { issue: Issue; mode: 'todo' | 'submitted' }) {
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
