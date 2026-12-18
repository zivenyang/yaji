import { getRouteApi, Link } from '@tanstack/react-router'
import { useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { ConfirmReason, NoResults, Note, type Confirmation } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { api, ApiError } from '@/lib/api'
import { canDecideApproval, showsApprovalQueue } from '@/lib/approval-visibility'
import type {
  AdminAppeal, AdminReport, Approval, DecideReportInput, MemberSummary, ModerationCategory,
  ReportCategory, ReportStatus, VersionSummary, WorkCard,
} from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import {
  appealStatusText, approvalActionText, approvalStatusText, displayDateTime,
  moderationCategoryText, reportCategoryText, reportStatusText, scanStateText, versionStatusText,
  workStateText, workTypeLabel,
} from '@/lib/labels'
import { useAction, useApiQuery } from '@/lib/use-api'

const contentRoute = getRouteApi('/admin/content')
const moderationRoute = getRouteApi('/admin/moderation')

const categories: readonly ModerationCategory[] = [
  'illegal', 'malware', 'security', 'privacy', 'harassment', 'hate', 'spam', 'copyright', 'impersonation', 'other',
]

export function AdminOverview() {
  const { instance } = useAuth()
  const { t, language } = useI18n()
  const overview = useApiQuery(['admin-overview', 'overview'], () => api.adminOverview())
  if (overview.loading) return <LoadingBlock label={t('admin.overview.loading')} />
  if (overview.error) return <ErrorBlock error={overview.error} title={t('admin.overview.failed')} onRetry={overview.reload} />
  const data = overview.data
  const funnel = data?.funnel
  const stats = [
    { id: 'reports', title: t('admin.overview.openReports'), count: data?.openReports ?? 0, to: '/admin/reports' as const, detail: t('admin.overview.openReportsDetail') },
    { id: 'issues', title: t('admin.overview.openIssues'), count: data?.openIssues ?? 0, detail: t('admin.overview.openIssuesDetail') },
    { id: 'notifications', title: t('admin.overview.unreadNotifications'), count: data?.unreadNotifications ?? 0, to: '/notifications' as const, detail: t('admin.overview.unreadNotificationsDetail') },
    { id: 'appeals', title: t('admin.overview.openAppeals'), count: data?.openAppeals ?? 0, to: '/admin/moderation' as const, search: { tab: 'appeals' as const }, detail: t('admin.overview.openAppealsDetail') },
    { id: 'quarantine', title: t('admin.overview.quarantinedVersions'), count: data?.quarantinedVersions ?? 0, to: '/admin/moderation' as const, search: { tab: 'quarantine' as const }, detail: t('admin.overview.quarantinedVersionsDetail') },
    { id: 'jobs', title: t('admin.overview.failedJobs'), count: data?.failedJobs ?? 0, to: '/admin/jobs' as const, detail: t('admin.overview.failedJobsDetail') },
    { id: 'members', title: t('admin.overview.activeMembers'), count: data?.activeMembers ?? 0, to: '/admin/members' as const, detail: t('admin.overview.activeMembersDetail') },
    ...(showsApprovalQueue(instance.publishReview) ? [{ id: 'approvals', title: t('admin.overview.approvals'), count: data?.pendingApprovals ?? 0, to: '/admin/approvals' as const, detail: t('admin.overview.approvalsDetail') }] : []),
  ]
  return <section aria-label={t('admin.overview.aria')} className="grid gap-4">
    <h2 className="text-xl font-semibold">{t('admin.overview.title')}</h2>
    {funnel ? <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{t('admin.overview.funnelTitle')}</CardTitle><CardDescription>{t('admin.overview.funnelDetail', { days: funnel.days })}</CardDescription></CardHeader>
      <CardContent><div className="grid overflow-hidden rounded-lg border sm:grid-cols-4">
        {[
          { key: 'works', label: t('admin.overview.funnelWorks'), value: funnel.worksCreated },
          { key: 'version', label: t('admin.overview.funnelVersion'), value: funnel.withVersion },
          { key: 'published', label: t('admin.overview.funnelPublished'), value: funnel.published },
          { key: 'public', label: t('admin.overview.funnelPublic'), value: funnel.public },
        ].map((stage, index) => <div key={stage.key} className={`p-3 ${index > 0 ? 'border-t sm:border-t-0 sm:border-l' : ''}`}>
          <p className="text-xs text-muted-foreground">{stage.label}</p>
          <p className="mt-1 text-2xl font-semibold tabular-nums">{stage.value}</p>
          {index > 0 && funnel.worksCreated > 0 ? <p className="text-xs text-muted-foreground tabular-nums">{Math.round((stage.value / funnel.worksCreated) * 100)}%</p> : null}
        </div>)}
      </div></CardContent>
    </Card> : null}
    <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">{stats.map(entry => <Card key={entry.id}><CardHeader><CardTitle>{entry.title}</CardTitle><CardDescription>{entry.detail}</CardDescription></CardHeader><CardContent><p className="text-3xl font-semibold tabular-nums">{entry.count}</p></CardContent>{'to' in entry && entry.to ? <CardFooter><Button asChild variant="outline" size="sm"><Link to={entry.to} search={'search' in entry && entry.search ? entry.search : {}}>{t('admin.overview.viewRecords')}<span className="sr-only">{t('common.colon')}{entry.title}</span></Link></Button></CardFooter> : null}</Card>)}</div>
    <Note title={t('admin.overview.noteTitle')}>{t('admin.overview.note')}</Note>
    <div className="grid gap-4 lg:grid-cols-2">
      <RegistryCard />
      <MirrorCard />
    </div>
  </section>
}

function RegistryCard() {
  const { t, language } = useI18n()
  const registry = useApiQuery(['admin-registry', 'overview'], () => api.adminRegistry())
  return <Card>
    <CardHeader><CardTitle>{t('admin.registry.title')}</CardTitle><CardDescription>{t('admin.registry.description')}</CardDescription></CardHeader>
    <CardContent>
      {registry.loading ? <LoadingBlock label={t('admin.registry.loading')} />
        : registry.error ? <div className="grid gap-2"><ErrorBlock error={registry.error} title={t('admin.registry.failed')} onRetry={registry.reload} /><Button type="button" size="sm" variant="outline" className="justify-self-start" onClick={registry.reload}>{t('common.retry')}</Button></div>
          : registry.data ? <dl className="grid grid-cols-2 gap-3 text-sm">
            <div><dt className="text-xs text-muted-foreground">{t('admin.registry.available')}</dt><dd className="mt-0.5"><Badge variant={registry.data.available ? 'secondary' : 'destructive'}>{registry.data.available ? t('admin.registry.available') : t('admin.registry.unavailable')}</Badge></dd></div>
            <div><dt className="text-xs text-muted-foreground">{t('admin.registry.distCount')}</dt><dd className="mt-0.5 font-semibold tabular-nums">{registry.data.distCount}</dd></div>
            <div><dt className="text-xs text-muted-foreground">{t('admin.registry.missingDist')}</dt><dd className="mt-0.5 font-semibold tabular-nums">{registry.data.missingDist}</dd></div>
            <div><dt className="text-xs text-muted-foreground">{t('admin.registry.pendingPurges')}</dt><dd className="mt-0.5 font-semibold tabular-nums">{registry.data.pendingPurges}</dd></div>
            <div className="col-span-2"><dt className="text-xs text-muted-foreground">{t('admin.registry.checkedAt')}</dt><dd className="mt-0.5 text-muted-foreground">{displayDateTime(t, language, registry.data.checkedAt)}</dd></div>
          </dl> : null}
    </CardContent>
  </Card>
}

/** `GET /api/admin/mirror`：未配置时只显示「未配置」，不伪造健康值。 */
function MirrorCard() {
  const { t, language } = useI18n()
  const mirror = useApiQuery(['admin-mirror'], () => api.adminMirror())
  return <Card>
    <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
      <div className="min-w-0"><CardTitle>{t('admin.mirror.title')}</CardTitle><CardDescription>{t('admin.mirror.description')}</CardDescription></div>
      <Button type="button" size="xs" variant="outline" onClick={mirror.reload} disabled={mirror.loading}>{t('common.retry')}</Button>
    </CardHeader>
    <CardContent>
      {mirror.loading ? <LoadingBlock label={t('admin.mirror.loading')} />
        : mirror.error ? <ErrorBlock error={mirror.error} title={t('admin.mirror.failed')} onRetry={mirror.reload} />
          : mirror.data
            ? !mirror.data.configured
              ? <MirrorNotConfigured />
              : <dl className="grid gap-2 text-sm">
                <div className="flex flex-wrap items-center gap-2"><dt className="text-xs text-muted-foreground">{t('admin.mirror.healthy')}</dt><dd><Badge variant={mirror.data.healthy ? 'secondary' : 'destructive'}>{mirror.data.healthy ? t('admin.mirror.healthyYes') : t('admin.mirror.healthyNo')}</Badge></dd></div>
                <div><dt className="text-xs text-muted-foreground">{t('admin.mirror.mode')}</dt><dd className="font-medium">{mirror.data.mode ?? t('common.notProvided')}</dd></div>
                <div><dt className="text-xs text-muted-foreground">{t('admin.mirror.staleItems')}</dt><dd className="tabular-nums">{mirror.data.staleItems ?? t('common.notProvided')}</dd></div>
                <div><dt className="text-xs text-muted-foreground">{t('admin.mirror.lastSyncAt')}</dt><dd>{displayDateTime(t, language, mirror.data.lastSyncAt)}</dd></div>
                <div><dt className="text-xs text-muted-foreground">{t('admin.mirror.checkedAt')}</dt><dd>{displayDateTime(t, language, mirror.data.checkedAt)}</dd></div>
                {mirror.data.lastError ? <div><dt className="text-xs text-destructive">{t('admin.mirror.lastError')}</dt><dd className="text-destructive wrap-anywhere">{mirror.data.lastError}</dd></div> : null}
              </dl>
            : null}
    </CardContent>
  </Card>
}

function MirrorNotConfigured() {
  const { t } = useI18n()
  return <p className="text-sm text-muted-foreground">{t('admin.mirror.notConfigured')}</p>
}

/** 仅 manual 模式出现；auto 模式后台不显示审批入口（§6.4）。 */
function ManualApprovalPanel() {
  const { t } = useI18n()
  const query = useApiQuery(['admin-approvals', 'overview'], () => api.approvals('pending'))
  return <Card>
    <CardHeader><CardTitle>{t('admin.overview.approvals')}</CardTitle><CardDescription>{t('admin.overview.approvalsDetail')}</CardDescription></CardHeader>
    <CardContent className="grid gap-2">
      {query.loading ? <LoadingBlock /> : query.error ? <ErrorBlock error={query.error} title={t('admin.overview.approvalsFailed')} onRetry={query.reload} />
        : <p className="text-sm"><Badge variant="secondary">{query.data?.items.length ?? 0}</Badge> <Button asChild variant="link" size="sm" className="px-1"><Link to="/admin/approvals">{t('admin.overview.viewRecords')}</Link></Button></p>}
    </CardContent>
  </Card>
}

function TakedownDialog({ open, title, description, onClose, onConfirm }: {
  open: boolean
  title: string
  description: string
  onClose: () => void
  onConfirm: (input: { category: ModerationCategory; internalReason: string; publicNotice?: string }) => void
}) {
  const { t } = useI18n()
  const [category, setCategory] = useState<ModerationCategory>('other')
  const [reason, setReason] = useState('')
  const [notice, setNotice] = useState('')
  const valid = reason.trim().length >= 10
  if (!open) return null
  return <Dialog open onOpenChange={value => { if (!value) onClose() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader><DialogTitle>{title}</DialogTitle><DialogDescription>{description}</DialogDescription></DialogHeader>
      <FieldGroup>
        <Field><FieldLabel htmlFor="takedown-category">{t('admin.content.category')}</FieldLabel>
          <Select value={category} onValueChange={value => { if (categories.includes(value as ModerationCategory)) setCategory(value as ModerationCategory) }}>
            <SelectTrigger id="takedown-category" className="w-full"><SelectValue /></SelectTrigger>
            <SelectContent><SelectGroup>{categories.map(item => <SelectItem key={item} value={item}>{moderationCategoryText(t, item)}</SelectItem>)}</SelectGroup></SelectContent>
          </Select>
        </Field>
        <Field><FieldLabel htmlFor="takedown-reason">{t('admin.content.internalReason')}</FieldLabel><Textarea id="takedown-reason" value={reason} maxLength={1000} onChange={event => setReason(event.target.value)} /></Field>
        <Field><FieldLabel htmlFor="takedown-notice">{t('admin.content.publicNotice')}</FieldLabel><Textarea id="takedown-notice" value={notice} maxLength={500} onChange={event => setNotice(event.target.value)} /></Field>
      </FieldGroup>
      <DialogFooter><Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button><Button variant="destructive" disabled={!valid} onClick={() => onConfirm({ category, internalReason: reason.trim(), ...(notice.trim() ? { publicNotice: notice.trim() } : {}) })}>{t('admin.content.takedown')}</Button></DialogFooter>
    </DialogContent>
  </Dialog>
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
  const [takedownTarget, setTakedownTarget] = useState<{ work: WorkCard; version?: VersionSummary } | null>(null)
  const restart = () => { worksQuery.reload(); versionsQuery.reload() }
  const keyword = query.trim().toLowerCase()
  const results = works.filter(item => !keyword || `${item.title} ${item.id} ${item.packageName ?? ''} ${item.owner.displayName}`.toLowerCase().includes(keyword))

  function setFeatured(work: WorkCard) {
    const next = !work.featured
    setConfirmation({
      title: t(next ? 'admin.content.featureTitle.feature' : 'admin.content.featureTitle.unfeature', { title: work.title }),
      description: t('admin.content.featureDescription'),
      action: next ? t('admin.content.feature') : t('admin.content.unfeature'),
      commit: reason => { void action.run(async () => { await api.featureWork(work.id, next, reason); restart(); return true }, next ? t('admin.content.featuredDone') : t('admin.content.unfeaturedDone')) },
    })
  }

  function takedown(work: WorkCard, version?: VersionSummary) {
    setTakedownTarget({ work, version })
  }

  function restoreWork(work: WorkCard) {
    setConfirmation({
      title: t('admin.content.restoreTitle', { title: work.title }),
      description: t('admin.content.restoreDescription'),
      action: t('admin.content.restore'),
      commit: reason => {
        void action.run(async () => {
          const detail = await api.workModeration(work.id)
          if (!detail.action) throw new ApiError(409, 'moderation_action_missing', t('admin.moderation.noAction'))
          await api.adminRestoreWork(work.id, { actionId: detail.action.id, internalReason: reason })
          restart()
          return true
        }, t('admin.content.restoreDone'))
      },
    })
  }

  return <div className="grid gap-4">
    <Card className="min-w-0">
      <CardHeader><CardTitle>{t('admin.content.title')}</CardTitle><CardDescription>{t('admin.content.description')} {t('admin.content.scopeNote')}</CardDescription></CardHeader>
      <CardContent className="grid min-w-0 gap-3">
        <FieldGroup><Field><FieldLabel htmlFor="admin-work-query">{t('admin.content.searchLabel')}</FieldLabel><Input id="admin-work-query" type="search" placeholder={t('admin.content.searchPlaceholder')} value={query} maxLength={100} onChange={event => setQuery(event.target.value)} /></Field></FieldGroup>
        {worksQuery.loading ? <LoadingBlock label={t('admin.content.loading')} /> : worksQuery.error ? <ErrorBlock error={worksQuery.error} title={t('admin.content.failed')} onRetry={worksQuery.reload} />
          : results.length ? <div role="region" aria-label={t('admin.content.region')} tabIndex={0} className="max-h-96 overflow-auto rounded-md border"><Table aria-label={t('admin.content.tableAria')}><TableHeader><TableRow><TableHead>{t('admin.content.colWork')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.colMaintainer')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.colDefaultVersion')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.state')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.colFeatured')}</TableHead><TableHead className="text-right md:text-left">{t('admin.content.colActions')}</TableHead></TableRow></TableHeader><TableBody>
            {results.map(item => <TableRow key={item.id} data-state={selectedWork?.id === item.id ? 'selected' : undefined}>
              <TableCell className="whitespace-normal"><div className="flex flex-wrap items-center gap-x-2 gap-y-1"><span className="max-w-56 wrap-anywhere">{item.title}</span><Badge variant="outline">{workTypeLabel(t, item.kind, item.docSubtype)}</Badge>{item.state === 'archived' ? <Badge variant="outline">{t('common.archived')}</Badge> : null}</div><p className="mt-1 text-xs text-muted-foreground md:hidden">{item.owner.displayName} · {item.defaultVersionId ?? t('admin.content.noRecommendedShort')}</p></TableCell>
              <TableCell className="hidden md:table-cell">{item.owner.displayName}</TableCell>
              <TableCell className="hidden md:table-cell wrap-anywhere">{item.defaultVersionId ?? t('admin.content.notSet')}</TableCell>
              <TableCell className="hidden md:table-cell"><Badge variant={item.state === 'taken_down' ? 'destructive' : 'outline'}>{workStateText(t, item.state)}</Badge></TableCell>
              <TableCell className="hidden md:table-cell">{item.featured ? t('admin.content.featuredYes') : '—'}</TableCell>
              <TableCell className="text-right md:text-left"><div className="flex flex-wrap justify-end gap-1 md:justify-start">
                <Button size="sm" variant="ghost" aria-pressed={selectedWork?.id === item.id} onClick={() => void navigate({ search: { work: item.id }, replace: true, resetScroll: false })}>{t('admin.content.viewVersions')}<span className="sr-only">{t('common.colon')}{item.title}</span></Button>
                {item.state === 'taken_down'
                  ? <Button size="sm" variant="outline" onClick={() => restoreWork(item)}>{t('admin.content.restore')}</Button>
                  : <Button size="sm" variant="ghost" className="text-destructive" onClick={() => takedown(item)}>{t('admin.content.takedown')}</Button>}
              </div></TableCell>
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
                  <TableCell className="whitespace-normal wrap-anywhere">{version.semver}<code className="mt-1 block text-xs text-muted-foreground">{version.id}</code><div className="mt-1 flex flex-wrap gap-1 md:hidden"><Badge variant="outline">{versionStatusText(t, version.status)}</Badge>{version.prerelease ? <Badge variant="secondary">{t('studio.version.badgePrerelease')}</Badge> : null}</div></TableCell>
                  <TableCell className="hidden md:table-cell"><div className="flex flex-wrap gap-1"><Badge variant={version.status === 'quarantined' ? 'destructive' : 'outline'}>{versionStatusText(t, version.status)}</Badge>{version.prerelease ? <Badge variant="secondary">{t('studio.version.badgePrerelease')}</Badge> : null}</div></TableCell>
                  <TableCell className="hidden min-w-28 whitespace-normal wrap-anywhere md:table-cell">{version.notes || t('admin.content.notesEmpty')}</TableCell>
                  <TableCell className="text-right md:text-left"><div className="flex flex-col items-end gap-1 md:flex-row md:flex-wrap md:items-center">
                    {version.status === 'published' ? <Button size="sm" variant="ghost" className="text-destructive" onClick={() => takedown(selectedWork, version)}>{t('admin.content.quarantine')}</Button> : null}
                    {version.status === 'quarantined' ? <Button size="sm" variant="ghost" asChild><Link to="/admin/moderation" search={{ tab: 'quarantine' }}>{t('admin.content.restoreVersion')}</Link></Button> : null}
                    {version.status !== 'published' && version.status !== 'quarantined' ? '—' : null}
                  </div></TableCell>
                </TableRow>)}
              </TableBody></Table> : <p className="text-sm text-muted-foreground">{t('admin.content.noVersions')}</p>}
        </CardContent>
        <CardFooter className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => setFeatured(selectedWork)} disabled={selectedWork.moderation.state === 'taken_down' || (!selectedWork.featured && !selectedWork.defaultVersionId)}>{selectedWork.featured ? t('admin.content.unfeature') : t('admin.content.feature')}</Button>
          <Button size="sm" variant="ghost" asChild><Link to="/works/$workId" params={{ workId: selectedWork.id }} search={{ version: search.version }}>{t('admin.content.viewCommunity')}</Link></Button>
        </CardFooter>
      </Card> : null}
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
    <TakedownDialog
      open={takedownTarget !== null}
      title={takedownTarget?.version ? t('admin.content.quarantineTitle', { version: takedownTarget.version.semver }) : t('admin.content.takedownTitle', { title: takedownTarget?.work.title ?? '' })}
      description={takedownTarget?.version ? t('admin.content.quarantineDescription') : t('admin.content.takedownDescription')}
      onClose={() => setTakedownTarget(null)}
      onConfirm={input => {
        const target = takedownTarget
        setTakedownTarget(null)
        if (!target) return
        void action.run(async () => {
          if (target.version) await api.adminTakedownVersion(target.work.id, target.version.id, input)
          else await api.adminTakedownWork(target.work.id, input)
          restart()
          return true
        }, target.version ? t('admin.content.quarantineDone') : t('admin.content.takedownDone'))
      }}
    />
  </div>
}

export function AdminModerationPage() {
  const { t, language } = useI18n()
  const search = moderationRoute.useSearch()
  const navigate = moderationRoute.useNavigate()
  const moderation = useApiQuery(['admin-moderation'], () => api.adminModeration())
  const appeals = useApiQuery(['admin-appeals', 'open'], () => api.adminAppeals('open'))
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  const [escalate, setEscalate] = useState<{ workId: string; title: string } | null>(null)
  const tab = search.tab ?? 'works'
  const reload = () => { moderation.reload(); appeals.reload() }

  function decide(appeal: AdminAppeal, decision: 'accepted' | 'rejected') {
    setConfirmation({
      title: decision === 'accepted' ? t('admin.moderation.acceptTitle', { title: appeal.work.title }) : t('admin.moderation.rejectTitle', { title: appeal.work.title }),
      description: t('admin.moderation.decideDescription'),
      action: decision === 'accepted' ? t('admin.moderation.accept') : t('admin.moderation.reject'),
      destructive: decision === 'rejected',
      commit: reason => {
        void action.run(async () => {
          await api.decideAppeal(appeal.id, { decision, reason })
          reload()
          return true
        }, decision === 'accepted' ? t('admin.moderation.accepted') : t('admin.moderation.rejected'))
      },
    })
  }

  function restoreWork(workId: string, title: string, actionId: string) {
    setConfirmation({
      title: t('admin.content.restoreTitle', { title }),
      description: t('admin.content.restoreDescription'),
      action: t('admin.content.restore'),
      commit: reason => { void action.run(async () => { await api.adminRestoreWork(workId, { actionId, internalReason: reason }); reload(); return true }, t('admin.content.restoreDone')) },
    })
  }

  function restoreVersion(workId: string, versionId: string, semver: string, actionId: string) {
    setConfirmation({
      title: t('admin.content.restoreVersion', { version: semver }),
      description: t('admin.content.restoreDescription'),
      action: t('admin.content.restoreVersion'),
      commit: reason => { void action.run(async () => { await api.adminRestoreVersion(workId, versionId, { actionId, internalReason: reason }); reload(); return true }, t('admin.content.restoreVersionDone')) },
    })
  }

  return <div className="grid gap-4">
    <div>
      <h2 className="text-xl font-semibold">{t('admin.moderation.title')}</h2>
      <p className="mt-1 max-w-3xl text-sm text-muted-foreground">{t('admin.moderation.description')}</p>
    </div>
    <Tabs value={tab} onValueChange={value => void navigate({ search: value === 'appeals' ? { tab: 'appeals' } : value === 'quarantine' ? { tab: 'quarantine' } : {}, replace: true, resetScroll: false })}>
      <TabsList aria-label={t('admin.moderation.title')}>
        <TabsTrigger value="works">{t('admin.moderation.tab.works')}</TabsTrigger>
        <TabsTrigger value="quarantine">{t('admin.moderation.tab.quarantine')}</TabsTrigger>
        <TabsTrigger value="appeals">{t('admin.moderation.tab.appeals')}</TabsTrigger>
      </TabsList>
      <TabsContent value="works" className="grid gap-3">
        {moderation.loading ? <LoadingBlock label={t('admin.moderation.loading')} /> : moderation.error ? <ErrorBlock error={moderation.error} title={t('admin.moderation.failed')} onRetry={moderation.reload} />
          : moderation.data?.works.length ? <Card><CardContent className="pt-6"><Table aria-label={t('admin.moderation.tab.works')}><TableHeader><TableRow><TableHead>{t('admin.moderation.colWork')}</TableHead><TableHead>{t('admin.moderation.colOwner')}</TableHead><TableHead>{t('admin.moderation.colState')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.moderation.colTakenDownAt')}</TableHead><TableHead>{t('admin.moderation.colActions')}</TableHead></TableRow></TableHeader><TableBody>
            {moderation.data.works.map(item => <TableRow key={item.id}>
              <TableCell className="whitespace-normal wrap-anywhere"><span className="font-medium">{item.title}</span>{item.latestAction ? <p className="text-xs text-muted-foreground">{t('admin.moderation.latestAction')}{t('common.colon')}{moderationCategoryText(t, item.latestAction.category)}</p> : null}</TableCell>
              <TableCell>{item.owner.displayName}</TableCell>
              <TableCell><Badge variant={item.state === 'taken_down' ? 'destructive' : 'outline'}>{workStateText(t, item.state)}</Badge></TableCell>
              <TableCell className="hidden md:table-cell">{displayDateTime(t, language, item.takenDownAt)}</TableCell>
              <TableCell><div className="flex flex-wrap gap-1">
                <Button size="sm" variant="ghost" asChild><Link to="/works/$workId" params={{ workId: item.id }}>{t('admin.content.viewCommunity')}</Link></Button>
                <Button size="sm" variant="ghost" asChild><Link to="/works/$workId/issues" params={{ workId: item.id }}>{t('admin.moderation.viewIssues')}</Link></Button>
                {item.state === 'taken_down' ? <Button size="sm" variant="outline" disabled={!item.latestAction} onClick={() => { if (item.latestAction) restoreWork(item.id, item.title, item.latestAction.id) }}>{t('admin.content.restore')}</Button> : null}
              </div></TableCell>
            </TableRow>)}
          </TableBody></Table></CardContent></Card> : <NoResults title={t('admin.moderation.worksEmptyTitle')} detail={t('admin.moderation.worksEmptyDetail')} />}
      </TabsContent>
      <TabsContent value="quarantine" className="grid gap-3">
        {moderation.loading ? <LoadingBlock label={t('admin.moderation.loading')} /> : moderation.error ? <ErrorBlock error={moderation.error} title={t('admin.moderation.failed')} onRetry={moderation.reload} />
          : moderation.data?.quarantined.length ? <Card><CardContent className="pt-6"><Table aria-label={t('admin.moderation.tab.quarantine')}><TableHeader><TableRow><TableHead>{t('admin.moderation.colWork')}</TableHead><TableHead>{t('admin.moderation.colVersion')}</TableHead><TableHead>{t('admin.moderation.colScan')}</TableHead><TableHead>{t('admin.moderation.colFindings')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.content.category')}</TableHead><TableHead className="hidden md:table-cell">{t('admin.moderation.colTakenDownAt')}</TableHead><TableHead>{t('admin.moderation.colActions')}</TableHead></TableRow></TableHeader><TableBody>
            {moderation.data.quarantined.map(item => <TableRow key={`${item.workId}:${item.versionId}`}>
              <TableCell className="whitespace-normal wrap-anywhere">{item.workTitle}</TableCell>
              <TableCell>{item.semver}<code className="mt-1 block text-xs text-muted-foreground">{item.versionId}</code></TableCell>
              <TableCell><Badge variant={item.scanState === 'quarantined' ? 'destructive' : 'outline'}>{scanStateText(t, item.scanState)}</Badge></TableCell>
              <TableCell className="tabular-nums">{item.findingsCount}</TableCell>
              <TableCell className="hidden md:table-cell">{moderationCategoryText(t, item.category)}</TableCell>
              <TableCell className="hidden md:table-cell">{displayDateTime(t, language, item.quarantinedAt)}</TableCell>
              <TableCell><div className="flex flex-wrap gap-1">
                <Button size="sm" variant="ghost" disabled={!item.actionId} onClick={() => { if (item.actionId) restoreVersion(item.workId, item.versionId, item.semver, item.actionId) }}>{t('admin.content.restoreVersion')}</Button>
                <Button size="sm" variant="ghost" className="text-destructive" onClick={() => setEscalate({ workId: item.workId, title: item.workTitle })}>{t('admin.content.takedown')}</Button>
              </div></TableCell>
            </TableRow>)}
          </TableBody></Table></CardContent></Card> : <NoResults title={t('admin.moderation.quarantineEmptyTitle')} detail={t('admin.moderation.quarantineEmptyDetail')} />}
      </TabsContent>
      <TabsContent value="appeals" className="grid gap-3">
        {appeals.loading ? <LoadingBlock label={t('admin.moderation.loading')} /> : appeals.error ? <ErrorBlock error={appeals.error} title={t('admin.moderation.failed')} onRetry={appeals.reload} />
          : appeals.data?.items.length ? appeals.data.items.map(item => <Card key={item.id} className="min-w-0 wrap-anywhere">
            <CardHeader><CardTitle>{item.work.title}</CardTitle><CardDescription>{item.work.owner.displayName} · {item.work.packageName ?? t('common.notProvided')} · {displayDateTime(t, language, item.createdAt)}</CardDescription></CardHeader>
            <CardContent className="grid gap-2 text-sm">
              <div><Badge variant="outline">{appealStatusText(t, item.status)}</Badge></div>
              <p>{item.message}</p>
            </CardContent>
            <CardFooter className="flex flex-wrap gap-2">
              <Button size="sm" onClick={() => decide(item, 'accepted')}>{t('admin.moderation.accept')}</Button>
              <Button size="sm" variant="destructive" onClick={() => decide(item, 'rejected')}>{t('admin.moderation.reject')}</Button>
            </CardFooter>
          </Card>) : <NoResults title={t('admin.moderation.appealsEmptyTitle')} detail={t('admin.moderation.appealsEmptyDetail')} />}
      </TabsContent>
    </Tabs>
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
    <TakedownDialog
      open={escalate !== null}
      title={t('admin.content.takedownTitle', { title: escalate?.title ?? '' })}
      description={t('admin.content.takedownDescription')}
      onClose={() => setEscalate(null)}
      onConfirm={input => {
        const target = escalate
        setEscalate(null)
        if (!target) return
        void action.run(async () => { await api.adminTakedownWork(target.workId, input); reload(); return true }, t('admin.content.takedownDone'))
      }}
    />
  </div>
}

export function AdminApprovalsPage() {
  const { user, instance } = useAuth()
  const manual = showsApprovalQueue(instance.publishReview)
  const { t, language } = useI18n()
  const query = useApiQuery(['admin-approvals', 'pending', manual ? 'manual' : 'auto'], async () => manual ? api.approvals('pending') : { items: [], nextCursor: null })
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  function decide(approval: Approval, decision: 'approve' | 'deny') {
    const own = !canDecideApproval(approval, user?.id ?? null)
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
        {!manual ? <NoResults title={t('admin.approvals.manualOnlyTitle')} detail={t('admin.approvals.manualOnlyDetail')} /> : query.loading ? <LoadingBlock label={t('admin.approvals.loading')} /> : query.error ? <ErrorBlock error={query.error} title={t('admin.approvals.failed')} onRetry={query.reload} />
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
  const [status, setStatus] = useState<ReportStatus | 'all'>('open')
  const [category, setCategory] = useState<ReportCategory | 'all'>('all')
  const reports = useApiQuery(
    ['admin-reports', status, category],
    () => api.allAdminReports({ status: status === 'all' ? undefined : status, category: category === 'all' ? undefined : category }),
  )
  const [decide, setDecide] = useState<{ report: AdminReport; decision: DecideReportInput['decision'] } | null>(null)
  const items = reports.data?.items ?? []
  return <div className="grid gap-4">
    <div>
      <h2 className="text-xl font-semibold">{t('admin.reports.title')}</h2>
      <p className="mt-1 max-w-3xl text-sm text-muted-foreground">{t('admin.reports.description')}</p>
    </div>
    <Note title={t('admin.reports.noteTitle')}>{t('admin.reports.note')}</Note>
    <IssueAbuseEntry />
    <Card className="min-w-0">
      <CardContent className="grid gap-3 pt-6 sm:grid-cols-2 lg:grid-cols-3">
        <Field>
          <FieldLabel htmlFor="report-status-filter">{t('admin.reports.filter.status')}</FieldLabel>
          <Select value={status} onValueChange={value => setStatus(value === 'all' || ['open', 'reviewing', 'resolved', 'dismissed'].includes(value) ? value as ReportStatus | 'all' : 'open')}>
            <SelectTrigger id="report-status-filter" className="w-full"><SelectValue /></SelectTrigger>
            <SelectContent><SelectGroup>
              <SelectItem value="all">{t('common.all')}</SelectItem>
              <SelectItem value="open">{reportStatusText(t, 'open')}</SelectItem>
              <SelectItem value="reviewing">{reportStatusText(t, 'reviewing')}</SelectItem>
              <SelectItem value="resolved">{reportStatusText(t, 'resolved')}</SelectItem>
              <SelectItem value="dismissed">{reportStatusText(t, 'dismissed')}</SelectItem>
            </SelectGroup></SelectContent>
          </Select>
        </Field>
        <Field>
          <FieldLabel htmlFor="report-category-filter">{t('admin.reports.filter.category')}</FieldLabel>
          <Select value={category} onValueChange={value => setCategory(value === 'all' || reportCategories.includes(value as ReportCategory) ? value as ReportCategory | 'all' : 'all')}>
            <SelectTrigger id="report-category-filter" className="w-full"><SelectValue /></SelectTrigger>
            <SelectContent><SelectGroup>
              <SelectItem value="all">{t('common.all')}</SelectItem>
              {reportCategories.map(item => <SelectItem key={item} value={item}>{reportCategoryText(t, item)}</SelectItem>)}
            </SelectGroup></SelectContent>
          </Select>
        </Field>
        <div className="flex items-end"><Button type="button" variant="outline" onClick={reports.reload} disabled={reports.loading}>{t('common.retry')}</Button></div>
      </CardContent>
    </Card>
    <div className="grid gap-3">
      {reports.loading ? <LoadingBlock label={t('admin.reports.loading')} />
        : reports.error ? <ErrorBlock error={reports.error} title={t('admin.reports.failed')} onRetry={reports.reload} />
          : items.length ? items.map(item => <AdminReportCard key={item.id} report={item} onDecide={decision => setDecide({ report: item, decision })} />)
            : <NoResults title={t('admin.reports.emptyTitle')} detail={t('admin.reports.emptyDetail')} />}
    </div>
    {decide ? <DecideReportDialog
      report={decide.report}
      decision={decide.decision}
      onClose={() => setDecide(null)}
      onDone={() => { setDecide(null); reports.reload() }}
    /> : null}
  </div>
}

const reportCategories: readonly ReportCategory[] = [
  'illegal', 'malware', 'privacy', 'copyright', 'harassment', 'hate', 'spam', 'impersonation', 'other',
]

/** 后台 Issue 违规处置入口：定位到公开 Issue 详情页的管理员治理卡。 */
function IssueAbuseEntry() {
  const { t } = useI18n()
  const [workId, setWorkId] = useState('')
  const [issueNumber, setIssueNumber] = useState('')
  const ready = workId.trim().length > 0 && /^\d+$/.test(issueNumber.trim())
  return <Card className="min-w-0">
    <CardHeader><CardTitle>{t('admin.reports.issueAbuseTitle')}</CardTitle><CardDescription>{t('admin.reports.issueAbuseDescription')}</CardDescription></CardHeader>
    <CardContent className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_10rem_auto] sm:items-end">
      <Field><FieldLabel htmlFor="abuse-work-id">{t('admin.reports.issueAbuseWorkId')}</FieldLabel><Input id="abuse-work-id" value={workId} maxLength={100} placeholder="wk_..." onChange={event => setWorkId(event.target.value)} /></Field>
      <Field><FieldLabel htmlFor="abuse-issue-number">{t('admin.reports.issueAbuseNumber')}</FieldLabel><Input id="abuse-issue-number" value={issueNumber} maxLength={12} inputMode="numeric" placeholder="1" onChange={event => setIssueNumber(event.target.value.replace(/[^0-9]/g, ''))} /></Field>
      <Button asChild={ready} variant="outline" disabled={!ready}>{ready
        ? <Link to="/works/$workId/issues/$number" params={{ workId: workId.trim(), number: issueNumber.trim() }}>{t('admin.reports.issueAbuseOpen')}</Link>
        : <span>{t('admin.reports.issueAbuseOpen')}</span>}</Button>
    </CardContent>
  </Card>
}

function AdminReportCard({ report, onDecide }: { report: AdminReport; onDecide: (decision: DecideReportInput['decision']) => void }) {
  const { t, language } = useI18n()
  const open = report.status === 'open' || report.status === 'reviewing'
  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader className="gap-1">
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <Badge variant={report.status === 'open' ? 'secondary' : 'outline'}>{reportStatusText(t, report.status)}</Badge>
        <Badge variant="outline">{reportCategoryText(t, report.category)}</Badge>
        <span>{t('admin.reports.submittedBy', { name: report.reporter.displayName })}</span>
        <span className="ml-auto">{displayDateTime(t, language, report.createdAt)}</span>
      </div>
      <CardTitle className="text-base">{report.work.title}</CardTitle>
      <CardDescription>
        {report.versionId ? t('admin.reports.versionRef', { id: report.versionId }) : t('admin.reports.workLevel')}
        {report.handledAt ? ` · ${t('admin.reports.handledAt', { time: displayDateTime(t, language, report.handledAt) })}` : ''}
        {report.handledBy ? ` · ${t('admin.reports.handledBy', { name: report.handledBy.displayName })}` : ''}
      </CardDescription>
    </CardHeader>
    <CardContent className="grid gap-2 text-sm">
      <div><strong>{t('admin.reports.detailLabel')}{t('common.colon')}</strong><p className="mt-0.5 whitespace-pre-wrap">{report.detail}</p></div>
      {report.internalReason ? <div><strong>{t('admin.reports.internalReason')}{t('common.colon')}</strong><p className="mt-0.5 text-muted-foreground">{report.internalReason}</p></div> : null}
      {report.resolution ? <div><strong>{t('admin.reports.resolution')}{t('common.colon')}</strong><p className="mt-0.5">{report.resolution}</p></div> : null}
      {report.targetType !== 'work' ? <p className="text-xs text-muted-foreground">{t(report.targetType === 'topic' ? 'admin.reports.topicTarget' : 'admin.reports.topicReplyTarget')}</p> : null}
      <p className="text-xs text-muted-foreground">{t('admin.reports.noAutoAction')}</p>
    </CardContent>
    <CardFooter className="flex flex-wrap gap-2">
      <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: report.work.id }} search={report.targetTopicId ? { topic: report.targetTopicId } : report.versionId ? { version: report.versionId } : {}}>{t('admin.reports.viewContent')}</Link></Button>
      {report.status === 'open' ? <Button size="sm" variant="outline" onClick={() => onDecide('reviewing')}>{t('admin.reports.startReview')}</Button> : null}
      {open ? <Button size="sm" onClick={() => onDecide('resolved')}>{t('admin.reports.resolve')}</Button> : null}
      {open ? <Button size="sm" variant="destructive" onClick={() => onDecide('dismissed')}>{t('admin.reports.dismiss')}</Button> : null}
    </CardFooter>
  </Card>
}

function DecideReportDialog({ report, decision, onClose, onDone }: {
  report: AdminReport
  decision: DecideReportInput['decision']
  onClose: () => void
  onDone: () => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const [internalReason, setInternalReason] = useState(report.internalReason ?? '')
  const [resolution, setResolution] = useState(report.resolution ?? '')
  const [fieldError, setFieldError] = useState('')
  const needsResolution = decision !== 'reviewing'
  const actionLabel = decision === 'reviewing' ? t('admin.reports.startReview') : decision === 'resolved' ? t('admin.reports.resolve') : t('admin.reports.dismiss')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const reason = internalReason.trim()
    const publicResolution = resolution.trim()
    if (!reason || reason.length > 400 || (needsResolution && (!publicResolution || publicResolution.length > 400))) {
      setFieldError(t('admin.reports.decideRequired'))
      return
    }
    setFieldError('')
    const result = await action.run(() => api.decideReport(report.id, {
      decision,
      internalReason: reason,
      ...(needsResolution ? { resolution: publicResolution } : {}),
    }))
    if (result) onDone()
  }

  return <Dialog open onOpenChange={open => { if (!open) onClose() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t('admin.reports.decideTitle', { action: actionLabel, title: report.work.title })}</DialogTitle>
        <DialogDescription>{t('admin.reports.decideDescription')}</DialogDescription>
      </DialogHeader>
      <form onSubmit={submit} className="grid gap-4">
        <FieldGroup>
          <Field><FieldLabel htmlFor="report-internal-reason">{t('admin.reports.internalReason')}</FieldLabel><Textarea id="report-internal-reason" value={internalReason} maxLength={400} rows={3} onChange={event => setInternalReason(event.target.value)} /><FieldDescription>{t('admin.reports.internalReasonHint')}</FieldDescription></Field>
          {needsResolution ? <Field><FieldLabel htmlFor="report-resolution">{t('admin.reports.resolutionLabel')}</FieldLabel><Textarea id="report-resolution" value={resolution} maxLength={400} rows={3} onChange={event => setResolution(event.target.value)} /><FieldDescription>{t('admin.reports.resolutionHint')}</FieldDescription></Field> : null}
        </FieldGroup>
        {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
        <ActionStatus error={action.error} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" variant={decision === 'dismissed' ? 'destructive' : 'default'} disabled={action.pending}>{action.pending ? t('common.saving') : actionLabel}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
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
