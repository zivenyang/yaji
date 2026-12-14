import { GalleryLink } from './gallery'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, ChartNoAxesColumn } from 'lucide-react'
import { useEffect, useState } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from './auth-dialog'
import { NoResults, PageHeading } from '@/components/review-ui'
import { WorkCover } from '@/components/work-cover'
import { WorkTagBadges } from '@/components/work-tags'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { api } from '@/lib/api'
import { ownPendingApprovals, showsApprovalQueue } from '@/lib/approval-visibility'
import type { Issue, Report, User, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import type { Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { approvalStatusText, displayDateTime, issueStateReasonText, issueStateText, reportCategoryText, reportStatusText, workTypeLabel } from '@/lib/labels'
import { useAction, useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'
import { MaintainAction } from './creation'

export function MyWorksPage() {
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <div className="grid gap-4">
    <PageHeading category={t('studio.category')} title={t('studio.title')} description={t('studio.description')} />
    <LoginRequired title={t('studio.loginTitle')} detail={t('studio.loginDetail')} />
  </div>
  return <MyWorks user={user} />
}

function MyWorks({ user }: { user: User }) {
  const { t } = useI18n()
  const { instance } = useAuth()
  const [showArchived, setShowArchived] = useState(false)
  const worksQuery = useApiQuery(['me-works', user.id], () => api.meWorks())
  // 待办 = 我维护作品上的 Issues（role=owner）；我提交的 = 我创建的 Issues + 举报。
  const todoQuery = useApiQuery(['my-issues-owner', user.id], () => api.allMyIssues('owner'))
  const authoredQuery = useApiQuery(['my-issues-author', user.id], () => api.allMyIssues('author'))
  const reportsQuery = useApiQuery(['my-reports', user.id], () => api.allMyReports())

  const works = worksQuery.data?.items ?? []
  const credits = worksQuery.data?.credits ?? []
  const activeWorks = works.filter(work => work.state !== 'archived')
  const archivedWorks = works.filter(work => work.state === 'archived')
  const displayedWorks = showArchived ? archivedWorks : activeWorks
  const todoItems = (todoQuery.data?.items ?? []).filter(issue => issue.state === 'open')
  const authoredItems = authoredQuery.data?.items ?? []
  const reportItems = reportsQuery.data?.items ?? []
  const submittedCount = authoredItems.length + reportItems.length
  useEffect(() => { if (showArchived && archivedWorks.length === 0) setShowArchived(false) }, [showArchived, archivedWorks.length])

  return <div className="grid gap-5">
    <header className="flex flex-wrap items-end justify-between gap-3">
      <h1 className="text-2xl font-semibold tracking-tight">{t('studio.title')}</h1>
      <div className="flex flex-wrap items-center gap-2">
        <Button asChild variant="ghost"><Link to="/users/$userId" params={{ userId: user.id }}>{t('creation.profile')}<ArrowUpRight aria-hidden="true" /></Link></Button>
        <Button asChild variant="outline"><Link to="/studio/analytics" search={{}}><ChartNoAxesColumn data-icon="inline-start" aria-hidden="true" />{t('analytics.enter')}</Link></Button>
      </div>
    </header>

    {worksQuery.data?.pick && <section className="grid gap-2"><h2 className="text-lg font-semibold">{t('gallery.representative')}</h2><GalleryLink item={worksQuery.data.pick} /></section>}
    {!!worksQuery.data?.thanks && <p className="text-sm font-medium text-[var(--yaji-signature)]">{t('gallery.received', { count: worksQuery.data.thanks })}</p>}
    {!!credits.length && <section aria-label={t('creation.examples')} className="grid gap-3 rounded-xl border bg-[var(--yaji-signature)]/5 p-4 sm:p-5">
      <h2 className="font-semibold text-[var(--yaji-signature)]">{t('creation.recent')}</h2>
      {credits.map(({source, result}) => <div key={result.workId} className="flex flex-wrap items-center gap-x-1.5 gap-y-2 text-sm wrap-anywhere">
        <span>{t('creation.credit', { author: result.author })}</span>
        <Link className="font-medium hover:underline" to="/works/$workId" params={{ workId: source.workId }} search={{ version: source.versionId }}>{source.title}</Link>
        <ArrowUpRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <Link className="font-semibold text-[var(--yaji-signature)] underline decoration-current/40 underline-offset-4" to="/works/$workId" params={{ workId: result.workId }} search={{ version: result.versionId }}>{result.title}</Link>
      </div>)}
    </section>}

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
              {displayedWorks.map(work => <li key={work.id} className="flex min-w-0 flex-col gap-1">
                <MyWorkCard work={work} />
                <div className="flex flex-wrap items-center gap-1">
                  <MaintainAction work={work} />
                  {work.visibility === 'public' && work.capabilities.canEdit && <PrivateAction work={work} onChanged={worksQuery.reload} />}
                </div>
              </li>)}
            </ul>
              : <NoResults title={showArchived ? t('studio.works.emptyArchivedTitle') : archivedWorks.length ? t('studio.works.emptyActiveTitle') : t('studio.works.emptyTitle')} detail={showArchived ? t('studio.works.emptyArchivedDetail') : archivedWorks.length ? t('studio.works.emptyActiveDetail') : t('studio.works.emptyDetail')} />}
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

function MyWorkCard({ work }: { work: WorkCard }) {
  const { t } = useI18n()
  const visibility = work.visibility === 'public' ? t('visibility.public') : t('visibility.private')
  return <Link to="/works/$workId" params={{ workId: work.id }} className="group block h-full min-w-0 overflow-hidden rounded-xl border bg-card transition-colors hover:border-foreground/25 focus-visible:outline-2 focus-visible:outline-ring">
    <div className="relative">
      <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} />
      <Badge variant={work.visibility === 'public' ? 'secondary' : 'outline'} className="absolute top-2 left-2 bg-background/90 shadow-sm">{visibility}</Badge>
      {work.state !== 'active' ? <Badge variant={work.state === 'taken_down' ? 'destructive' : 'outline'} className={cn('absolute top-2 right-2 shadow-sm', work.state === 'taken_down' ? 'bg-destructive text-white' : 'bg-background/90')}>{work.state === 'taken_down' ? t('common.takenDown') : t('studio.archived')}</Badge> : null}
      {work.draftVersionCount > 0 ? <Badge variant="outline" className="absolute bottom-2 left-2 border-amber-500/40 bg-background/90 text-amber-700 shadow-sm dark:text-amber-300">{t('studio.work.draftCount', { count: work.draftVersionCount })}</Badge> : null}
    </div>
    <div className="flex min-w-0 flex-col gap-2 p-3">
      <h2 className="line-clamp-2 text-[15px] leading-5 font-semibold tracking-tight wrap-break-word">{work.showcase?.headline || work.title}</h2>
      <p className="text-xs text-muted-foreground">{workTypeLabel(t, work.kind, work.docSubtype)} · {channelLabel(t, work)}</p>
      {work.tags.length ? <WorkTagBadges tags={work.tags} limit={2} variant="secondary" compact /> : null}
      <div className="mt-auto flex items-center justify-between gap-2 pt-1 text-xs text-muted-foreground">
        <span>{t('creation.permalink')}</span><ArrowUpRight className="size-4 transition-transform group-hover:-translate-y-0.5 group-hover:translate-x-0.5" aria-hidden="true" />
      </div>
    </div>
  </Link>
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
