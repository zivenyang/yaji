import { getRouteApi, Link } from '@tanstack/react-router'
import { useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { ConfirmReason, NoResults, Note, type Confirmation } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { api, type ApiError } from '@/lib/api'
import type { Approval, Feedback, MemberSummary, VersionSummary, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import {
  approvalActionText, approvalStatusText, displayDateTime, feedbackStatusText,
  workKindLabel, versionStatusText,
} from '@/lib/labels'
import { useAction, useApiQuery } from '@/lib/use-api'

const contentRoute = getRouteApi('/admin/content')
const reportsRoute = getRouteApi('/admin/reports')

export function AdminOverview() {
  const { t } = useI18n()
  const overview = useApiQuery(['admin-overview', 'overview'], () => api.adminOverview())
  const approvals = useApiQuery(['admin-approvals', 'overview'], () => api.approvals('pending'))
  if (overview.loading) return <LoadingBlock label={t('admin.overview.loading')} />
  if (overview.error) return <ErrorBlock error={overview.error} title={t('admin.overview.failed')} onRetry={overview.reload} />
  const data = overview.data
  const stats = [
    { id: 'reports', title: t('admin.overview.pendingReports'), count: data?.pendingReports ?? 0, to: '/admin/reports' as const, queue: undefined, detail: t('admin.overview.pendingReportsDetail') },
    { id: 'quality', title: t('admin.overview.quality'), count: data?.openQuality ?? 0, to: '/admin/reports' as const, queue: 'quality' as const, detail: t('admin.overview.qualityDetail') },
    { id: 'jobs', title: t('admin.overview.failedJobs'), count: data?.failedJobs ?? 0, to: '/admin/jobs' as const, queue: undefined, detail: t('admin.overview.failedJobsDetail') },
    { id: 'members', title: t('admin.overview.activeMembers'), count: data?.activeMembers ?? 0, to: '/admin/members' as const, queue: undefined, detail: t('admin.overview.activeMembersDetail') },
    { id: 'approvals', title: t('admin.overview.approvals'), count: approvals.data?.items.length ?? 0, to: '/admin/approvals' as const, queue: undefined, detail: t('admin.overview.approvalsDetail') },
  ]
  return <section aria-label={t('admin.overview.aria')} className="grid gap-4">
    <h2 className="text-xl font-semibold">{t('admin.overview.title')}</h2>
    <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">{stats.map(entry => <Card key={entry.id}><CardHeader><CardTitle>{entry.title}</CardTitle><CardDescription>{entry.detail}</CardDescription></CardHeader><CardContent><p className="text-3xl font-semibold tabular-nums">{entry.count}</p></CardContent><CardFooter><Button asChild variant="outline" size="sm"><Link to={entry.to} search={entry.queue ? { queue: entry.queue } : {}}>{t('admin.overview.viewRecords')}<span className="sr-only">{t('common.colon')}{entry.title}</span></Link></Button></CardFooter></Card>)}</div>
    {approvals.error ? <ErrorBlock error={approvals.error} title={t('admin.overview.approvalsFailed')} onRetry={approvals.reload} /> : null}
    <Note title={t('admin.overview.noteTitle')}>{t('admin.overview.note')}</Note>
  </section>
}

export function AdminContentPage() {
  const { t, language } = useI18n()
  const search = contentRoute.useSearch()
  const navigate = contentRoute.useNavigate()
  const [query, setQuery] = useState('')
  const worksQuery = useApiQuery(['admin-works'], () => api.adminWorks())
  const works = worksQuery.data?.items ?? []
  const selectedWork = search.work === undefined
    ? (search.version === undefined ? works[0] : undefined)
    : works.find(work => work.id === search.work)
  const versionsQuery = useApiQuery(['admin-versions', selectedWork?.id ?? 'none'], async () => selectedWork ? api.listWorkVersions(selectedWork.id) : { items: [], nextCursor: null })
  const versionMissing = search.version !== undefined && !!versionsQuery.data && !versionsQuery.data.items.some(version => version.id === search.version)
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  const keyword = query.trim().toLowerCase()
  const results = works.filter(item => !keyword || `${item.title} ${item.id} ${item.owner.displayName}`.toLowerCase().includes(keyword))

  function requireReason(config: Omit<Confirmation, 'commit'>, operation: (reason: string) => Promise<unknown>, success: string) {
    setConfirmation({ ...config, commit: reason => { void action.run(async () => { const result = await operation(reason); worksQuery.reload(); versionsQuery.reload(); return result }, success) } })
  }

  function setFeatured(work: WorkCard) {
    const next = !work.featured
    requireReason({
      title: t(next ? 'admin.content.featureTitle.feature' : 'admin.content.featureTitle.unfeature', { title: work.title }),
      description: t('admin.content.featureDescription'),
      action: next ? t('admin.content.feature') : t('admin.content.unfeature'),
    }, reason => api.featureWork(work.id, next, reason), next ? t('admin.content.featuredDone') : t('admin.content.unfeaturedDone'))
  }

  function withdraw(work: WorkCard, version: VersionSummary) {
    setConfirmation({
      title: t('admin.content.withdrawTitle', { title: work.title, version: version.semver }),
      description: t('admin.content.withdrawDescription'),
      action: t('admin.content.withdrawAction'),
      destructive: true,
      commit: reason => {
        void action.run(async () => {
          const outcome = await api.adminWithdrawVersion(work.id, version.id, reason)
          worksQuery.reload()
          versionsQuery.reload()
          return outcome
        }, outcome => outcome.approvalRequired
          ? t('admin.content.withdrawApproval', { id: outcome.approvalId ?? t('studio.visibility.approvalIdFallback') })
          : t('admin.content.withdrawDone', { version: version.semver }))
      },
    })
  }

  return <div className="grid gap-4">
    <Card className="min-w-0">
      <CardHeader><CardTitle>{t('admin.content.title')}</CardTitle><CardDescription>{t('admin.content.description')}</CardDescription></CardHeader>
      <CardContent className="grid min-w-0 gap-3">
        <FieldGroup><Field><FieldLabel htmlFor="admin-work-query">{t('admin.content.searchLabel')}</FieldLabel><Input id="admin-work-query" type="search" placeholder={t('admin.content.searchPlaceholder')} value={query} maxLength={100} onChange={event => setQuery(event.target.value)} /></Field></FieldGroup>
        {worksQuery.loading ? <LoadingBlock label={t('admin.content.loading')} /> : worksQuery.error ? <ErrorBlock error={worksQuery.error} title={t('admin.content.failed')} onRetry={worksQuery.reload} />
          : results.length ? <div role="region" aria-label={t('admin.content.region')} tabIndex={0} className="max-h-80 overflow-auto rounded-md border"><Table aria-label={t('admin.content.tableAria')}><TableHeader><TableRow><TableHead>{t('admin.content.colWork')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.colMaintainer')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.colRecommended')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.colFeatured')}</TableHead><TableHead className="text-right md:text-left">{t('admin.content.colActions')}</TableHead></TableRow></TableHeader><TableBody>
            {results.map(item => <TableRow key={item.id} data-state={selectedWork?.id === item.id ? 'selected' : undefined}>
              <TableCell className="whitespace-normal"><div className="flex flex-wrap items-center gap-x-2 gap-y-1"><span className="max-w-56 wrap-anywhere">{item.title}</span><Badge variant="outline">{workKindLabel(t, item.kind)}</Badge></div><p className="mt-1 text-xs text-muted-foreground md:hidden">{item.owner.displayName} · {item.recommendedVersionId ?? t('admin.content.noRecommendedShort')}</p></TableCell>
              <TableCell className="hidden md:table-cell">{item.owner.displayName}</TableCell><TableCell className="hidden md:table-cell wrap-anywhere">{item.recommendedVersionId ?? t('admin.content.notSet')}</TableCell><TableCell className="hidden md:table-cell">{item.featured ? t('admin.content.featuredYes') : '—'}</TableCell>
              <TableCell className="text-right md:text-left"><Button size="sm" variant="ghost" aria-pressed={selectedWork?.id === item.id} onClick={() => void navigate({ search: { work: item.id }, replace: true, resetScroll: false })}>{t('admin.content.viewVersions')}<span className="sr-only">{t('common.colon')}{item.title}</span></Button></TableCell>
            </TableRow>)}
          </TableBody></Table></div> : <NoResults title={t('admin.content.noMatchTitle')} detail={t('admin.content.noMatchDetail')} />}
      </CardContent>
    </Card>
    {(search.work !== undefined || search.version !== undefined) && !selectedWork ? <NoResults title={t('admin.content.selectionMissingTitle')} detail={t('admin.content.selectionMissingDetail')} />
      : selectedWork ? <Card className="min-w-0">
        <CardHeader><CardTitle>{t('admin.content.workVersions', { title: selectedWork.title })}</CardTitle><CardDescription>{selectedWork.featured ? t('admin.content.currentFeatured') : t('admin.content.notFeatured')}{search.version !== undefined ? t('admin.content.specifiedVersion', { version: search.version }) : ''}</CardDescription></CardHeader>
        <CardContent>
          {versionsQuery.loading ? <LoadingBlock label={t('admin.content.versionsLoading')} /> : versionsQuery.error ? <ErrorBlock error={versionsQuery.error} title={t('admin.content.versionsFailed')} onRetry={versionsQuery.reload} />
            : versionMissing ? <NoResults title={t('admin.content.versionMissingTitle')} detail={t('admin.content.versionMissingDetail')} />
              : versionsQuery.data?.items.length ? <Table aria-label={t('admin.content.versionsAria', { title: selectedWork.title })}><TableHeader><TableRow><TableHead>{t('admin.content.colVersion')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.colStatus')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.colNotes')}</TableHead><TableHead className="text-right md:text-left">{t('admin.content.colActions')}</TableHead></TableRow></TableHeader><TableBody>
                {versionsQuery.data.items.map(version => <TableRow key={version.id} data-state={search.version === version.id ? 'selected' : undefined}>
                  <TableCell className="whitespace-normal wrap-anywhere">{version.semver}<code className="mt-1 block text-xs text-muted-foreground">{version.id}</code><div className="mt-1 grid justify-items-start gap-1 md:hidden"><Badge variant="outline">{versionStatusText(t, version.status)}</Badge><p className="text-xs text-muted-foreground">{version.notes}</p></div></TableCell>
                  <TableCell className="hidden md:table-cell"><Badge variant="outline">{versionStatusText(t, version.status)}</Badge></TableCell>
                  <TableCell className="hidden min-w-28 whitespace-normal wrap-anywhere md:table-cell">{version.notes || t('admin.content.notesEmpty')}</TableCell>
                  <TableCell className="text-right md:text-left">{version.status === 'published' ? <div className="flex flex-col items-end gap-1 md:flex-row md:flex-wrap md:items-center"><Button size="sm" variant="ghost" onClick={() => withdraw(selectedWork, version)}>{t('admin.content.withdraw')}<span className="sr-only">{t('common.colon')}{version.id}</span></Button></div> : '—'}</TableCell>
                </TableRow>)}
              </TableBody></Table> : <p className="text-sm text-muted-foreground">{t('admin.content.noVersions')}</p>}
        </CardContent>
        <CardFooter className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => setFeatured(selectedWork)} disabled={!selectedWork.featured && !selectedWork.recommendedVersionId}>{selectedWork.featured ? t('admin.content.unfeature') : t('admin.content.feature')}</Button>
          <Button size="sm" variant="ghost" asChild><Link to="/works/$workId" params={{ workId: selectedWork.id }} search={{ version: search.version }}>{t('admin.content.viewCommunity')}</Link></Button>
        </CardFooter>
      </Card> : null}
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

export function AdminApprovalsPage() {
  const { user } = useAuth()
  const { t, language } = useI18n()
  const query = useApiQuery(['admin-approvals', 'pending'], () => api.approvals('pending'))
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  function decide(approval: Approval, decision: 'approve' | 'deny') {
    const own = approval.requester.id === user?.id
    if (own) return
    setConfirmation({
      title: t(decision === 'approve' ? 'admin.approvals.confirmTitle.approve' : 'admin.approvals.confirmTitle.deny', { action: approvalActionText(t, approval.action) }),
      description: decision === 'approve' ? t('admin.approvals.confirmDescription.approve') : t('admin.approvals.confirmDescription.deny'),
      action: decision === 'approve' ? t('admin.approvals.approve') : t('admin.approvals.deny'),
      destructive: decision === 'deny',
      commit: reason => {
        void action.run(async () => {
          if (decision === 'approve') await api.approve(approval.id, reason)
          else await api.deny(approval.id, reason)
          query.reload()
          return true
        }, decision === 'approve' ? t('admin.approvals.approved') : t('admin.approvals.denied'))
      },
    })
  }
  return <div className="grid gap-4">
    <Card>
      <CardHeader><CardTitle>{t('admin.approvals.title')}</CardTitle><CardDescription>{t('admin.approvals.description')}</CardDescription></CardHeader>
      <CardContent className="grid gap-3">
        {query.loading ? <LoadingBlock label={t('admin.approvals.loading')} /> : query.error ? <ErrorBlock error={query.error} title={t('admin.approvals.failed')} onRetry={query.reload} />
          : query.data?.items.length ? query.data.items.map(approval => {
            const own = approval.requester.id === user?.id
            return <Card key={approval.id} className="min-w-0">
              <CardHeader><CardTitle>{approvalActionText(t, approval.action)}</CardTitle><CardDescription>{t('admin.approvals.meta', { id: approval.id, requester: approval.requester.displayName || approval.requester.id, target: approval.targetId })}</CardDescription></CardHeader>
              <CardContent className="grid gap-2 text-sm">
                <div className="flex flex-wrap items-center gap-2"><Badge variant="outline">{approvalStatusText(t, approval.status)}</Badge><span className="text-xs text-muted-foreground">{t('admin.approvals.created', { time: displayDateTime(t, language, approval.createdAt), expires: displayDateTime(t, language, approval.expiresAt) })}</span></div>
                {own ? <p className="text-destructive">{t('admin.approvals.self')}</p> : null}
                {Object.keys(approval.payload).length ? <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">{t('admin.approvals.payload')}</summary><pre className="mt-1 overflow-auto rounded bg-muted p-2 whitespace-pre-wrap wrap-anywhere">{JSON.stringify(approval.payload, null, 2)}</pre></details> : null}
              </CardContent>
              <CardFooter className="flex flex-wrap gap-2">
                <Button size="sm" disabled={own || action.pending} onClick={() => decide(approval, 'approve')}>{t('admin.approvals.approve')}</Button>
                <Button size="sm" variant="outline" disabled={own || action.pending} onClick={() => decide(approval, 'deny')}>{t('admin.approvals.deny')}</Button>
              </CardFooter>
            </Card>
          }) : <NoResults title={t('admin.approvals.emptyTitle')} detail={t('admin.approvals.emptyDetail')} />}
      </CardContent>
    </Card>
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

export function AdminReportsPage() {
  const { t, language } = useI18n()
  const { queue } = reportsRoute.useSearch()
  const navigate = reportsRoute.useNavigate()
  const reports = useApiQuery(['admin-reports'], () => api.adminReports())
  const quality = useApiQuery(['admin-quality'], () => api.adminQuality())
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  function dismiss(item: Feedback) {
    setConfirmation({
      title: t('admin.reports.dismissTitle', { title: item.title }),
      description: t('admin.reports.dismissDescription'),
      action: t('admin.reports.dismiss'),
      commit: reason => { void action.run(async () => { await api.dismissFeedback(item.id, reason); reports.reload(); return true }, t('admin.reports.dismissDone')) },
    })
  }
  function list(loading: boolean, error: ApiError | null, retry: () => void, items: Feedback[], kind: Feedback['kind']) {
    if (loading) return <LoadingBlock label={t('admin.reports.loading')} />
    if (error) return <ErrorBlock error={error} title={t('admin.reports.failed')} onRetry={retry} />
    if (!items.length) return <NoResults title={t('admin.reports.emptyTitle')} detail={kind === 'report' ? t('admin.reports.emptyReport') : t('admin.reports.emptyQuality')} />
    return items.map(item => <Card key={item.id} className="min-w-0 wrap-anywhere">
      <CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{item.work.title} · {item.versionId} · {t('admin.reports.submittedBy', { name: item.reporter.displayName })} · {displayDateTime(t, language, item.createdAt)}</CardDescription></CardHeader>
      <CardContent className="grid gap-2 text-sm">
        <div><Badge variant="outline">{feedbackStatusText(t, item.status)}</Badge></div>
        {item.expected ? <p><strong>{t('admin.reports.expected')}</strong>{item.expected}</p> : null}
        <p><strong>{kind === 'report' ? t('admin.reports.actual.report') : t('admin.reports.actual.quality')}{t('common.colon')}</strong>{item.actual}</p>
        {item.resolution ? <p><strong>{t('admin.reports.resolution')}</strong>{item.resolution.explanation}</p> : null}
        <p className="text-xs text-muted-foreground">{kind === 'report' ? t('admin.reports.note.report') : t('admin.reports.note.quality')}</p>
      </CardContent>
      <CardFooter className="flex flex-wrap gap-2">
        <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: item.work.id }} search={{ version: item.versionId }}>{t('admin.reports.viewVersion')}</Link></Button>
        {kind === 'report' && (item.status === 'open' || item.status === 'tracking') ? <Button size="sm" onClick={() => dismiss(item)}>{t('admin.reports.dismiss')}</Button> : null}
      </CardFooter>
    </Card>)
  }
  return <div className="grid gap-4">
    <h2 className="text-xl font-semibold">{t('admin.reports.title')}</h2>
    <Tabs value={queue ?? 'report'} onValueChange={value => void navigate({ search: { queue: value === 'quality' ? 'quality' : undefined }, replace: true, resetScroll: false })}>
      <TabsList aria-label={t('admin.reports.tabsLabel')}><TabsTrigger value="report">{t('admin.reports.tab.report')}</TabsTrigger><TabsTrigger value="quality">{t('admin.reports.tab.quality')}</TabsTrigger></TabsList>
      <TabsContent value="report" className="grid gap-3">{list(reports.loading, reports.error, reports.reload, reports.data?.items ?? [], 'report')}</TabsContent>
      <TabsContent value="quality" className="grid gap-3">{list(quality.loading, quality.error, quality.reload, quality.data?.items ?? [], 'quality')}</TabsContent>
    </Tabs>
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

export function AdminMembersPage() {
  const { t } = useI18n()
  const query = useApiQuery(['admin-members'], () => api.members())
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  function toggle(member: MemberSummary) {
    if (member.emergencyAdmin) return
    const active = member.status === 'active'
    setConfirmation({
      title: t(active ? 'admin.members.disableTitle' : 'admin.members.enableTitle', { name: member.displayName }),
      description: active ? t('admin.members.disableDescription') : t('admin.members.enableDescription'),
      action: active ? t('admin.members.disableAction') : t('admin.members.enableAction'),
      destructive: active,
      commit: reason => {
        void action.run(async () => {
          if (active) await api.disableMember(member.id, reason)
          else await api.enableMember(member.id, reason)
          query.reload()
          return true
        }, active ? t('admin.members.disabledDone') : t('admin.members.enabledDone'))
      },
    })
  }
  return <div className="grid gap-4">
    <Card className="min-w-0">
      <CardHeader><CardTitle>{t('admin.members.title')}</CardTitle><CardDescription>{t('admin.members.description')}</CardDescription></CardHeader>
      <CardContent>
        {query.loading ? <LoadingBlock label={t('admin.members.loading')} /> : query.error ? <ErrorBlock error={query.error} title={t('admin.members.failed')} onRetry={query.reload} />
          : query.data?.items.length ? <Table aria-label={t('admin.members.tableAria')}><TableHeader><TableRow><TableHead>{t('admin.members.colMember')}</TableHead><TableHead>{t('admin.members.colRole')}</TableHead><TableHead>{t('admin.members.colStatus')}</TableHead><TableHead>{t('admin.members.colActions')}</TableHead></TableRow></TableHeader><TableBody>
            {query.data.items.map(member => <TableRow key={member.id}>
              <TableCell><div className="wrap-anywhere">{member.displayName}{member.emergencyAdmin ? <Badge variant="secondary" className="ml-2">{t('admin.members.emergency')}</Badge> : null}</div><code className="text-xs text-muted-foreground">{member.username}</code>{member.emergencyAdmin ? <p className="text-xs text-muted-foreground">{t('admin.members.emergencyNote')}</p> : null}</TableCell>
              <TableCell>{member.role === 'admin' ? t('account.role.admin') : t('account.role.member')}</TableCell>
              <TableCell><Badge variant="outline">{member.status === 'active' ? t('admin.members.active') : t('admin.members.disabled')}</Badge></TableCell>
              <TableCell><Button variant="outline" size="sm" disabled={member.emergencyAdmin} title={member.emergencyAdmin ? t('admin.members.emergencyNote') : undefined} onClick={() => toggle(member)}>{member.emergencyAdmin ? t('admin.members.protected') : member.status === 'active' ? t('admin.members.disable') : t('admin.members.enable')}<span className="sr-only">{t('common.colon')}{member.displayName}</span></Button></TableCell>
            </TableRow>)}
          </TableBody></Table> : <NoResults title={t('admin.members.emptyTitle')} detail={t('admin.members.emptyDetail')} />}
      </CardContent>
    </Card>
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

export function AdminJobsPage() {
  const { t, language } = useI18n()
  const query = useApiQuery(['admin-jobs'], () => api.jobs())
  return <div className="grid gap-4">
    <Note title={t('admin.jobs.noteTitle')}>{t('admin.jobs.note')}</Note>
    <Card className="min-w-0">
      <CardHeader><CardTitle>{t('admin.jobs.title')}</CardTitle><CardDescription>{t('admin.jobs.description')}</CardDescription></CardHeader>
      <CardContent>
        {query.loading ? <LoadingBlock label={t('admin.jobs.loading')} /> : query.error ? <div className="grid gap-2"><ErrorBlock error={query.error} title={t('admin.jobs.failed')} onRetry={query.reload} /><p className="text-sm text-muted-foreground">{t('admin.jobs.failedHint')}</p></div>
          : query.data?.items.length ? <Table aria-label={t('admin.jobs.tableAria')}><TableHeader><TableRow><TableHead>{t('admin.jobs.colTarget')}</TableHead><TableHead>{t('admin.jobs.colStatus')}</TableHead><TableHead>{t('admin.jobs.colTime')}</TableHead><TableHead>{t('admin.jobs.colMessage')}</TableHead></TableRow></TableHeader><TableBody>{query.data.items.map(job => <TableRow key={job.id}><TableCell>{job.target || t('admin.jobs.targetMissing')}<br /><span className="text-muted-foreground">{job.type}{job.commit ? ` · ${job.commit}` : ''}</span></TableCell><TableCell><Badge variant="outline">{job.status}</Badge></TableCell><TableCell className="whitespace-nowrap">{displayDateTime(t, language, job.startedAt)}{job.finishedAt ? <><br /><span className="text-muted-foreground">{t('admin.jobs.started', { time: displayDateTime(t, language, job.finishedAt) })}</span></> : null}</TableCell><TableCell className="wrap-anywhere">{job.message || '—'}</TableCell></TableRow>)}</TableBody></Table> : <NoResults title={t('admin.jobs.emptyTitle')} detail={t('admin.jobs.emptyDetail')} />}
      </CardContent>
    </Card>
  </div>
}

export function AdminSettingsPage() {
  const { instance, user } = useAuth()
  const { t } = useI18n()
  const rows: readonly [string, string][] = [
    [t('admin.settings.instanceId'), instance.id || t('admin.settings.unknown')],
    [t('admin.settings.mode'), instance.mode === 'public' ? t('admin.settings.mode.public') : t('admin.settings.mode.intranet')],
    [t('admin.settings.registration'), instance.registrationEnabled ? t('admin.settings.enabled') : t('admin.settings.disabled')],
    [t('admin.settings.preview'), instance.previewEnabled ? t('admin.settings.enabled') : t('admin.settings.disabled')],
    [t('admin.settings.ldap'), instance.ldapEnabled ? t('admin.settings.configured') : t('admin.settings.notEnabled')],
    [t('admin.settings.oidc'), instance.oidcEnabled ? t('admin.settings.configured') : t('admin.settings.notEnabled')],
  ]
  return <div className="grid gap-4">
    <Note title={t('admin.settings.noteTitle')}>{t('admin.settings.note')}</Note>
    <Card><CardHeader><CardTitle>{t('admin.settings.title')}</CardTitle><CardDescription>{t('admin.settings.description', { name: user?.displayName ?? t('admin.settings.unknown') })}</CardDescription></CardHeader>
      <CardContent><dl className="grid gap-2 text-sm">{rows.map(([label, value]) => <div key={label} className="grid grid-cols-[8rem_minmax(0,1fr)] gap-2"><dt className="font-medium">{label}</dt><dd className="wrap-anywhere">{value}</dd></div>)}</dl>
        <ul className="mt-4 grid gap-2 text-sm text-muted-foreground">
          <li>{t('admin.settings.ldapUnavailable')}</li>
          <li>{t('admin.settings.policyUnavailable')}</li>
          <li>{t('admin.settings.previewUnavailable')}</li>
        </ul>
      </CardContent>
    </Card>
    <div className="grid gap-4 md:grid-cols-2">
      <Card><CardHeader><CardTitle>{t('admin.settings.ldapCardTitle')}</CardTitle><CardDescription>{t('admin.settings.ldapCardBadge')}</CardDescription></CardHeader><CardContent className="text-sm text-muted-foreground">{t('admin.settings.ldapCardDetail')}</CardContent></Card>
      <Card><CardHeader><CardTitle>{t('admin.settings.oidcCardTitle')}</CardTitle><CardDescription>{t('admin.settings.oidcCardBadge')}</CardDescription></CardHeader><CardContent className="text-sm text-muted-foreground">{t('admin.settings.oidcCardDetail')}</CardContent></Card>
    </div>
  </div>
}

export function AdminAuditPage() {
  const { t, language } = useI18n()
  const [input, setInput] = useState('')
  const [submitted, setSubmitted] = useState('')
  const query = useApiQuery(['admin-audit', submitted], () => api.audit(submitted, 50))
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setSubmitted(input.trim())
  }
  return <Card className="min-w-0">
    <CardHeader><CardTitle>{t('admin.audit.title')}</CardTitle><CardDescription>{t('admin.audit.description')}</CardDescription></CardHeader>
    <CardContent className="grid min-w-0 gap-4">
      <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
        <FieldGroup className="min-w-0 flex-1"><Field><FieldLabel htmlFor="audit-query">{t('admin.audit.searchLabel')}</FieldLabel><Input id="audit-query" type="search" placeholder={t('admin.audit.searchPlaceholder')} value={input} maxLength={120} onChange={event => setInput(event.target.value)} /></Field></FieldGroup>
        <Button type="submit" variant="outline">{t('admin.audit.submit')}</Button>
      </form>
      {query.loading ? <LoadingBlock label={t('admin.audit.loading')} /> : query.error ? <ErrorBlock error={query.error} title={t('admin.audit.failed')} onRetry={query.reload} />
        : query.data?.items.length ? <Table aria-label={t('admin.audit.tableAria')}><TableHeader><TableRow><TableHead>{t('admin.audit.colTime')}</TableHead><TableHead>{t('admin.audit.colActor')}</TableHead><TableHead>{t('admin.audit.colAction')}</TableHead><TableHead>{t('admin.audit.colTarget')}</TableHead><TableHead>{t('admin.audit.colReason')}</TableHead></TableRow></TableHeader><TableBody>{query.data.items.map(record => <TableRow key={record.id}><TableCell className="whitespace-nowrap">{displayDateTime(t, language, record.at)}</TableCell><TableCell>{record.actor}</TableCell><TableCell className="min-w-24 whitespace-normal">{record.action}<code className="mt-1 block max-w-42 text-xs text-muted-foreground wrap-anywhere">{record.id}</code></TableCell><TableCell className="min-w-28 whitespace-normal wrap-anywhere">{record.target}</TableCell><TableCell className="min-w-32 whitespace-normal wrap-anywhere">{record.reason || '—'}</TableCell></TableRow>)}</TableBody></Table> : <NoResults title={t('admin.audit.emptyTitle')} detail={t('admin.audit.emptyDetail')} />}
    </CardContent>
  </Card>
}
