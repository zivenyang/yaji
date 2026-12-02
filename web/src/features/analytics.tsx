import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, CalendarClock, ChartNoAxesColumn, ExternalLink, FileDown } from 'lucide-react'
import type { ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { NoResults, Note } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { accountAnalyticsExportUrl, api, workAnalyticsExportUrl } from '@/lib/api'
import {
  analyticsDayShort, analyticsRangeLabel, analyticsRanges, conversionRate, formatAnalyticsNumber,
  formatAnalyticsPercent, hasAnalyticsTraffic, isAnalyticsRange, recentAnalyticsRows, referrerLabel,
  workAnalyticsConversion,
} from '@/lib/analytics'
import type {
  AccountAnalytics, AnalyticsDay, AnalyticsRange, AnalyticsTotals, WorkAnalytics, WorkAnalyticsVersion,
} from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { formatDateTime, type Language } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { versionStatusText } from '@/lib/labels'
import { useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'

const accountRoute = getRouteApi('/studio/analytics')
const workAnalyticsRoute = getRouteApi('/studio/works/$workId/analytics')

const DEFAULT_RANGE: AnalyticsRange = '30d'

// ---- pages -----------------------------------------------------------------

export function StudioAnalyticsPage() {
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) {
    return <div className="grid gap-4">
      <AnalyticsPageHeader category={t('studio.category')} title={t('analytics.account.title')} description={t('analytics.account.description')} />
      <LoginRequired title={t('analytics.account.loginTitle')} detail={t('analytics.account.loginDetail')} />
    </div>
  }
  return <AccountAnalyticsContent userId={user.id} />
}

function AccountAnalyticsContent({ userId }: { userId: string }) {
  const { t } = useI18n()
  const search = accountRoute.useSearch()
  const navigate = accountRoute.useNavigate()
  const range = search.range ?? DEFAULT_RANGE
  const query = useApiQuery(['account-analytics', userId, range], () => api.accountAnalytics(range))
  const changeRange = (next: AnalyticsRange) => { void navigate({ search: { range: next }, replace: true, resetScroll: false }) }

  return <div className="grid min-w-0 grid-cols-1 gap-4">
    <div className="flex flex-wrap items-center gap-2">
      <Button asChild variant="ghost" size="sm"><Link to="/studio" search={{}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('analytics.work.back')}</Link></Button>
    </div>
    <AnalyticsPageHeader
      category={t('studio.category')}
      title={t('analytics.account.title')}
      description={t('analytics.account.description')}
      actions={<>
        <AnalyticsRangeControl range={range} onChange={changeRange} />
        <Button asChild variant="outline" size="sm">
          <a href={accountAnalyticsExportUrl(range)} download title={t('analytics.export.accountHint')}>
            <FileDown data-icon="inline-start" aria-hidden="true" />{t('analytics.export.csv')}
          </a>
        </Button>
      </>}
    />
    {query.loading && !query.data
      ? <LoadingBlock label={t('analytics.account.loading')} />
      : query.error
        ? <ErrorBlock error={query.error} title={t('analytics.account.failed')} onRetry={query.reload} />
        : query.data
          ? <AccountAnalyticsBody data={query.data} />
          : <LoadingBlock label={t('analytics.account.loading')} />}
  </div>
}

function AccountAnalyticsBody({ data }: { data: AccountAnalytics }) {
  const { t, language } = useI18n()
  const noWorks = data.works.length === 0
  const noTraffic = !hasAnalyticsTraffic(data.totals)
  return <div className="grid min-w-0 grid-cols-1 gap-4">
    <AnalyticsFreshness data={data} />
    {noWorks
      ? <div className="grid gap-3">
        <NoResults title={t('analytics.works.emptyTitle')} detail={t('analytics.works.empty')} />
        <Button asChild variant="outline" className="justify-self-start"><Link to="/studio" search={{}}>{t('analytics.works.create')}</Link></Button>
      </div>
      : <>
        {noTraffic ? <Note title={t('analytics.empty.noTrafficTitle')}>{data.dataThrough ? t('analytics.empty.noTraffic', { date: data.dataThrough }) : t('analytics.empty.noTrafficPending')}</Note> : null}
        <MetricGrid cards={[
          metric(t('analytics.metric.views'), formatAnalyticsNumber(language, data.totals.views)),
          metric(t('analytics.metric.installs'), formatAnalyticsNumber(language, data.totals.installs), t('analytics.metric.installsHint')),
          metric(t('analytics.metric.conversion'), formatAnalyticsPercent(language, data.conversion.installsPerView), t('analytics.metric.conversionHint')),
          metric(t('analytics.metric.viewers'), formatAnalyticsNumber(language, data.totals.viewers), t('analytics.metric.installersPerViewer', { value: formatAnalyticsPercent(language, data.conversion.installersPerViewer) })),
          metric(t('analytics.metric.bookmarks'), formatAnalyticsNumber(language, data.totals.bookmarks)),
          metric(t('analytics.metric.forks'), formatAnalyticsNumber(language, data.totals.forks)),
          metric(t('analytics.metric.issuesOpened'), formatAnalyticsNumber(language, data.totals.issuesOpened)),
        ]} />
        <TrendCard series={data.series} totals={data.totals} />
        <AccountWorksTable data={data} />
      </>}
  </div>
}

export function StudioWorkAnalyticsPage() {
  const { workId } = workAnalyticsRoute.useParams()
  const { status, user } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) {
    return <div className="grid gap-4">
      <AnalyticsPageHeader category={t('studio.category')} title={t('analytics.work.title')} description={t('analytics.work.description')} />
      <LoginRequired title={t('analytics.work.loginTitle')} detail={t('analytics.work.loginDetail')} />
    </div>
  }
  return <WorkAnalyticsContent workId={workId} />
}

function WorkAnalyticsContent({ workId }: { workId: string }) {
  const { t } = useI18n()
  const search = workAnalyticsRoute.useSearch()
  const navigate = workAnalyticsRoute.useNavigate()
  const range = search.range ?? DEFAULT_RANGE
  const query = useApiQuery(['work-analytics', workId, range], () => api.workAnalytics(workId, range))
  const changeRange = (next: AnalyticsRange) => { void navigate({ search: { range: next }, replace: true, resetScroll: false }) }

  const rangeControl = <AnalyticsRangeControl range={range} onChange={changeRange} />
  const headerActions = <>
    {rangeControl}
    <Button asChild variant="outline" size="sm">
      <a href={workAnalyticsExportUrl(workId, range)} download title={t('analytics.export.workHint')}>
        <FileDown data-icon="inline-start" aria-hidden="true" />{t('analytics.export.csv')}
      </a>
    </Button>
  </>

  if (query.error) {
    const error = query.error
    const insufficient = error.code === 'insufficient_scope'
    const invalidRange = error.code === 'invalid_range'
    const forbidden = error.code === 'forbidden' || (error.status === 403 && !insufficient)
    const notFound = error.code === 'not_found' || (error.status === 404 && !insufficient)
    const nextStep = insufficient
      ? { title: t('analytics.work.insufficientTitle'), detail: t('analytics.work.insufficientDetail') }
      : invalidRange
        ? { title: t('analytics.work.invalidRangeTitle'), detail: t('analytics.work.invalidRangeDetail') }
        : forbidden
          ? { title: t('analytics.work.forbiddenTitle'), detail: t('analytics.work.forbiddenDetail') }
          : notFound
            ? { title: t('analytics.work.notFoundTitle'), detail: t('analytics.work.notFoundDetail') }
            : null
    return <div className="grid min-w-0 grid-cols-1 gap-4">
      <AnalyticsPageHeader category={t('studio.category')} title={t('analytics.work.title')} description={t('analytics.work.description')} actions={rangeControl} />
      <ErrorBlock error={error} title={t('analytics.work.failed')} onRetry={query.reload} />
      {nextStep ? <Note destructive={forbidden} title={nextStep.title}>{nextStep.detail}</Note> : null}
      <div className="flex flex-wrap gap-2">
        <Button asChild variant="outline" size="sm"><Link to="/studio" search={{}}>{t('analytics.work.back')}</Link></Button>
        <Button asChild variant="outline" size="sm"><Link to="/studio/works/$workId" params={{ workId }}>{t('analytics.work.manage')}</Link></Button>
        <Button asChild variant="ghost" size="sm"><Link to="/works/$workId" params={{ workId }}>{t('analytics.work.viewWork')}</Link></Button>
      </div>
    </div>
  }

  const data = query.data
  if (!data) return <div className="grid min-w-0 grid-cols-1 gap-4"><AnalyticsBackLinks workId={workId} /><LoadingBlock label={t('analytics.work.loading')} /></div>
  return <WorkAnalyticsBody workId={workId} data={data} actions={headerActions} />
}

function WorkAnalyticsBody({ workId, data, actions }: { workId: string; data: WorkAnalytics; actions: ReactNode }) {
  const { t, language } = useI18n()
  const work = data.work
  const title = work.title || workId
  const noTraffic = !hasAnalyticsTraffic(data.totals)
  const installVisibility = work.showInstallCount ? t('analytics.work.installVisibilityOn') : t('analytics.work.installVisibilityOff')
  const conversion = conversionRate(data.totals.installs, data.totals.views)
  const installersPerViewer = conversionRate(data.totals.installers, data.totals.viewers)
  return <div className="grid min-w-0 grid-cols-1 gap-4">
    <AnalyticsBackLinks workId={workId} />
    <AnalyticsPageHeader
      category={t('studio.category')}
      title={title}
      description={t('analytics.work.description')}
      actions={actions}
      meta={<div className="grid gap-1.5">{work.packageName ? <p className="text-xs text-muted-foreground"><code className="wrap-anywhere">{work.packageName}</code></p> : null}<div className="flex flex-wrap items-center gap-1.5">
        <Badge variant={work.visibility === 'public' ? 'secondary' : 'outline'}>{work.visibility === 'public' ? t('visibility.public') : t('visibility.private')}</Badge>
        {work.archived ? <Badge variant="secondary">{t('studio.archived')}</Badge> : null}
        {work.moderation === 'taken_down' ? <Badge variant="destructive">{t('common.takenDown')}</Badge> : null}
        <Badge variant="outline" title={installVisibility}>{installVisibility}</Badge>
        <Button asChild variant="ghost" size="xs"><Link to="/works/$workId" params={{ workId }}><ExternalLink data-icon="inline-start" aria-hidden="true" />{t('analytics.work.viewWork')}</Link></Button>
      </div></div>}
    />
    <AnalyticsFreshness data={data} />
    {work.archived ? <Note title={t('analytics.work.archiveNoticeTitle')}>{t('analytics.work.archiveNoticeDetail')}</Note> : null}
    {work.moderation === 'taken_down' ? <Note title={t('analytics.work.takedownNoticeTitle')} destructive>{t('analytics.work.takedownNoticeDetail')}</Note> : null}
    {noTraffic ? <Note title={t('analytics.empty.noTrafficTitle')}>{data.dataThrough ? t('analytics.empty.noTraffic', { date: data.dataThrough }) : t('analytics.empty.noTrafficPending')}</Note> : null}
    <MetricGrid cards={[
      metric(t('analytics.metric.views'), formatAnalyticsNumber(language, data.totals.views)),
      metric(t('analytics.metric.installs'), formatAnalyticsNumber(language, data.totals.installs), t('analytics.metric.installsHint')),
      metric(t('analytics.metric.conversion'), formatAnalyticsPercent(language, conversion), t('analytics.metric.conversionHint')),
      metric(t('analytics.metric.viewers'), formatAnalyticsNumber(language, data.totals.viewers), t('analytics.metric.installersPerViewer', { value: formatAnalyticsPercent(language, installersPerViewer) })),
      metric(t('analytics.metric.installers'), formatAnalyticsNumber(language, data.totals.installers), t('analytics.metric.installersHint')),
      metric(t('analytics.metric.bookmarks'), formatAnalyticsNumber(language, data.totals.bookmarks)),
      metric(t('analytics.metric.forks'), formatAnalyticsNumber(language, data.totals.forks)),
      metric(t('analytics.metric.issuesOpened'), formatAnalyticsNumber(language, data.totals.issuesOpened)),
    ]} />
    <TrendCard series={data.series} totals={data.totals} />
    <div className="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2">
      <WorkVersionsCard versions={data.versions} />
      <ReferrersCard referrers={data.referrers} />
    </div>
    <RecentTable data={data} />
  </div>
}

function AnalyticsBackLinks({ workId }: { workId: string }) {
  const { t } = useI18n()
  return <div className="flex flex-wrap items-center justify-between gap-2">
    <Button asChild variant="ghost" size="sm"><Link to="/studio/works/$workId" params={{ workId }}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('analytics.work.manage')}</Link></Button>
    <Button asChild variant="ghost" size="sm"><Link to="/studio/analytics" search={{}}><ChartNoAxesColumn data-icon="inline-start" aria-hidden="true" />{t('analytics.backToAccount')}</Link></Button>
  </div>
}

// ---- shared building blocks -----------------------------------------------

function AnalyticsPageHeader({ category, title, description, actions, meta }: {
  category: string
  title: string
  description: string
  actions?: ReactNode
  meta?: ReactNode
}) {
  return <header className="flex min-w-0 flex-col gap-3 lg:flex-row lg:items-end lg:justify-between">
    <div className="min-w-0">
      <p className="mb-1 text-sm text-muted-foreground">{category}</p>
      <h1 className="wrap-break-word text-2xl font-semibold tracking-tight sm:text-3xl">{title}</h1>
      <p className="mt-1.5 max-w-3xl text-sm leading-relaxed text-muted-foreground wrap-break-word">{description}</p>
      {meta ? <div className="mt-2">{meta}</div> : null}
    </div>
    {actions ? <div className="flex min-w-0 flex-wrap items-center gap-2">{actions}</div> : null}
  </header>
}

function AnalyticsRangeControl({ range, onChange }: { range: AnalyticsRange; onChange: (range: AnalyticsRange) => void }) {
  const { t } = useI18n()
  return <ToggleGroup
    type="single"
    variant="outline"
    size="sm"
    value={range}
    onValueChange={value => { if (isAnalyticsRange(value)) onChange(value) }}
    aria-label={t('analytics.range.label')}
  >
    {analyticsRanges.map(value => <ToggleGroupItem key={value} value={value} className="tabular-nums">{analyticsRangeLabel(t, value)}</ToggleGroupItem>)}
  </ToggleGroup>
}

function AnalyticsFreshness({ data }: { data: Pick<AccountAnalytics, 'dataThrough' | 'lastAggregatedAt'> }) {
  const { t, language } = useI18n()
  const aggregated = data.lastAggregatedAt
    ? formatDateTime(data.lastAggregatedAt, language, { timeZone: 'UTC', dateStyle: 'medium', timeStyle: 'short' }) ?? data.lastAggregatedAt
    : null
  return <div className="grid gap-1 rounded-lg border bg-muted/20 px-3 py-2">
    <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
      <CalendarClock className="size-3.5 shrink-0" aria-hidden="true" />
      {data.dataThrough
        ? <span className="font-medium text-foreground">{t('analytics.dataThrough', { date: data.dataThrough })}</span>
        : <span className="font-medium text-foreground">{t('analytics.dataThroughPending')}</span>}
      <span aria-hidden="true">·</span>
      <span>{aggregated ? t('analytics.lastAggregated', { time: aggregated }) : t('analytics.lastAggregatedPending')}</span>
    </p>
    <p className="text-[11px] leading-relaxed text-muted-foreground">{t('analytics.aggregationHint')}</p>
  </div>
}

type MetricCardData = { label: string; value: string; hint?: string }

function metric(label: string, value: string, hint?: string): MetricCardData {
  return { label, value, hint }
}

function MetricGrid({ cards }: { cards: MetricCardData[] }) {
  return <dl className="grid min-w-0 grid-cols-2 gap-2 max-[22rem]:grid-cols-1 sm:grid-cols-3 xl:grid-cols-4">
    {cards.map(card => <div key={card.label} className="min-w-0 rounded-xl border bg-card px-3 py-2.5">
      <dt className="text-xs text-muted-foreground wrap-break-word">{card.label}</dt>
      <dd className="mt-0.5 text-xl font-semibold tracking-tight tabular-nums wrap-break-word">{card.value}</dd>
      {card.hint ? <p className="mt-0.5 text-[11px] leading-snug text-muted-foreground wrap-break-word">{card.hint}</p> : null}
    </div>)}
  </dl>
}

function TrendCard({ series, totals }: { series: AnalyticsDay[]; totals: AnalyticsTotals }) {
  const { t } = useI18n()
  return <Card>
    <CardHeader>
      <CardTitle>{t('analytics.trend.title')}</CardTitle>
      <CardDescription>{t('analytics.trend.description')}</CardDescription>
    </CardHeader>
    <CardContent><AnalyticsTrendChart series={series} totals={totals} /></CardContent>
  </Card>
}

function AnalyticsTrendChart({ series, totals }: { series: AnalyticsDay[]; totals: AnalyticsTotals }) {
  const { t, language } = useI18n()
  const hasData = series.some(point => point.views > 0 || point.installs > 0)
  if (!series.length || !hasData) {
    return <div className="grid min-h-36 place-items-center rounded-md border border-dashed px-3 py-8 text-center text-sm text-muted-foreground">
      {t('analytics.trend.empty')}
    </div>
  }
  const width = 800
  const height = 260
  const padding = { top: 16, right: 14, bottom: 22, left: 14 }
  const plotWidth = width - padding.left - padding.right
  const plotHeight = height - padding.top - padding.bottom
  const viewPeak = Math.max(0, ...series.map(point => point.views))
  const installPeak = Math.max(0, ...series.map(point => point.installs))
  const viewScale = Math.max(1, viewPeak)
  const installScale = Math.max(1, installPeak)
  const x = (index: number) => series.length <= 1
    ? padding.left + plotWidth / 2
    : padding.left + (index / (series.length - 1)) * plotWidth
  const y = (value: number, max: number) => padding.top + plotHeight - (Math.min(value, max) / max) * plotHeight
  const pointTitle = (point: AnalyticsDay) => t('analytics.trend.point', {
    day: point.day,
    views: formatAnalyticsNumber(language, point.views),
    installs: formatAnalyticsNumber(language, point.installs),
  })
  const barWidth = Math.max(2, Math.min(16, (plotWidth / series.length) * 0.55))
  const middle = series[Math.floor((series.length - 1) / 2)]
  return <figure className="grid min-w-0 gap-2">
    <figcaption className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
      <span className="inline-flex items-center gap-1.5"><span aria-hidden="true" className="h-0.5 w-4 rounded bg-foreground" />{t('analytics.chart.viewsMax', { max: formatAnalyticsNumber(language, viewPeak) })}</span>
      <span className="inline-flex items-center gap-1.5"><span aria-hidden="true" className="size-2.5 rounded-sm bg-muted-foreground/40" />{t('analytics.chart.installsMax', { max: formatAnalyticsNumber(language, installPeak) })}</span>
    </figcaption>
    <div className="min-w-0 rounded-md border bg-background p-2">
      <svg viewBox={`0 0 ${width} ${height}`} className="h-auto w-full" role="img" aria-label={t('analytics.trend.aria', {
        views: formatAnalyticsNumber(language, totals.views),
        installs: formatAnalyticsNumber(language, totals.installs),
      })}>
        <g className="text-border" stroke="currentColor" strokeWidth={1}>
          {[0, 0.5, 1].map(ratio => <line key={ratio} x1={padding.left} x2={width - padding.right} y1={padding.top + plotHeight * (1 - ratio)} y2={padding.top + plotHeight * (1 - ratio)} />)}
        </g>
        <g className="text-muted-foreground/40" fill="currentColor">
          {series.map((point, index) => {
            const top = y(point.installs, installScale)
            return <rect key={point.day} x={x(index) - barWidth / 2} y={top} width={barWidth} height={Math.max(0, padding.top + plotHeight - top)} rx={1}>
              <title>{pointTitle(point)}</title>
            </rect>
          })}
        </g>
        <polyline
          points={series.map((point, index) => `${x(index)},${y(point.views, viewScale)}`).join(' ')}
          fill="none"
          stroke="currentColor"
          strokeWidth={2}
          strokeLinecap="round"
          strokeLinejoin="round"
          className="text-foreground"
        />
        <g className="text-foreground" fill="currentColor">
          {series.map((point, index) => <circle key={point.day} cx={x(index)} cy={y(point.views, viewScale)} r={series.length > 45 ? 1.7 : 2.6}>
            <title>{pointTitle(point)}</title>
          </circle>)}
        </g>
      </svg>
    </div>
    <div className="flex justify-between gap-2 text-[11px] text-muted-foreground tabular-nums">
      <span>{analyticsDayShort(series[0].day)}</span>
      {series.length > 2 && middle ? <span>{analyticsDayShort(middle.day)}</span> : null}
      <span>{analyticsDayShort(series[series.length - 1].day)}</span>
    </div>
  </figure>
}

function AccountWorksTable({ data }: { data: AccountAnalytics }) {
  const { t, language } = useI18n()
  const header = (label: string) => <TableHead className="text-right">{label}</TableHead>
  return <Card className="min-w-0">
    <CardHeader>
      <CardTitle>{t('analytics.works.title')}</CardTitle>
      <CardDescription>{t('analytics.works.description')}</CardDescription>
    </CardHeader>
    <CardContent>
      <Table>
        <TableCaption className="sr-only">{t('analytics.works.caption', { range: analyticsRangeLabel(t, data.range) })}</TableCaption>
        <TableHeader>
          <TableRow>
            <TableHead className="min-w-52">{t('analytics.works.column.work')}</TableHead>
            {header(t('analytics.works.column.views'))}
            {header(t('analytics.works.column.installs'))}
            {header(t('analytics.works.column.conversion'))}
            {header(t('analytics.works.column.viewers'))}
            {header(t('analytics.works.column.bookmarks'))}
            {header(t('analytics.works.column.forks'))}
            {header(t('analytics.works.column.issues'))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {data.works.map(work => <TableRow key={work.workId}>
            <TableCell className="max-w-72 min-w-52 whitespace-normal">
              <Link to="/studio/works/$workId/analytics" params={{ workId: work.workId }} className="font-medium underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-ring" title={t('analytics.works.open', { title: work.title || work.workId })}>
                {work.title || work.workId}
              </Link>
              {work.packageName ? <p className="mt-0.5 text-xs text-muted-foreground"><code className="wrap-anywhere">{work.packageName}</code></p> : null}
              <div className="mt-1 flex flex-wrap items-center gap-1">
                <Badge variant="outline">{work.visibility === 'public' ? t('visibility.public') : t('visibility.private')}</Badge>
                {work.archived ? <Badge variant="secondary">{t('studio.archived')}</Badge> : null}
                {work.moderation === 'taken_down' ? <Badge variant="destructive">{t('common.takenDown')}</Badge> : null}
                {!work.showInstallCount ? <Badge variant="outline" title={t('analytics.works.publicHidden')}>{t('analytics.works.publicHidden')}</Badge> : null}
              </div>
            </TableCell>
            {numberCell(work.views, language)}
            {numberCell(work.installs, language)}
            <TableCell className="text-right tabular-nums">{formatAnalyticsPercent(language, workAnalyticsConversion(work))}</TableCell>
            {numberCell(work.viewers, language)}
            {numberCell(work.bookmarks, language)}
            {numberCell(work.forks, language)}
            {numberCell(work.issuesOpened, language)}
          </TableRow>)}
        </TableBody>
      </Table>
    </CardContent>
  </Card>
}

function numberCell(value: number, language: Language) {
  return <TableCell className="text-right tabular-nums">{formatAnalyticsNumber(language, value)}</TableCell>
}

function WorkVersionsCard({ versions }: { versions: WorkAnalyticsVersion[] }) {
  const { t, language } = useI18n()
  const installMax = Math.max(1, ...versions.map(version => version.installs))
  const viewMax = Math.max(1, ...versions.map(version => version.views))
  return <Card className="min-w-0">
    <CardHeader>
      <CardTitle>{t('analytics.versions.title')}</CardTitle>
      <CardDescription>{t('analytics.versions.description')}</CardDescription>
    </CardHeader>
    <CardContent>
      {versions.length
        ? <ul className="grid gap-3">
          {versions.map(version => <li key={version.versionId} className="grid min-w-0 gap-1.5">
            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
              <span className="font-medium wrap-anywhere">{version.semver}</span>
              <Badge variant={version.status === 'quarantined' ? 'destructive' : 'outline'}>{versionStatusText(t, version.status)}</Badge>
              {version.prerelease ? <Badge variant="secondary">{t('detail.versionBadge.prerelease')}</Badge> : null}
            </div>
            <VersionBar label={t('analytics.metric.installsShort')} value={version.installs} max={installMax} language={language} strong />
            <VersionBar label={t('analytics.metric.viewsShort')} value={version.views} max={viewMax} language={language} />
            <p className="text-xs text-muted-foreground tabular-nums">{t('analytics.versions.installers', { count: formatAnalyticsNumber(language, version.installers) })}</p>
          </li>)}
        </ul>
        : <p className="text-sm text-muted-foreground">{t('analytics.versions.empty')}</p>}
    </CardContent>
  </Card>
}

function VersionBar({ label, value, max, language, strong = false }: { label: string; value: number; max: number; language: Language; strong?: boolean }) {
  const percent = Math.max(0, Math.min(100, (value / max) * 100))
  return <div className="flex min-w-0 items-center gap-2 text-xs">
    <span className="w-8 shrink-0 text-muted-foreground">{label}</span>
    <div className="h-2 min-w-0 flex-1 overflow-hidden rounded-full bg-muted" aria-hidden="true">
      <div className={cn('h-full rounded-full', strong ? 'bg-foreground' : 'bg-foreground/35')} style={{ width: `${percent}%` }} />
    </div>
    <span className="w-14 shrink-0 text-right tabular-nums">{formatAnalyticsNumber(language, value)}</span>
  </div>
}

function ReferrersCard({ referrers }: { referrers: WorkAnalytics['referrers'] }) {
  const { t, language } = useI18n()
  const max = Math.max(1, ...referrers.map(referrer => referrer.views))
  return <Card className="min-w-0">
    <CardHeader>
      <CardTitle>{t('analytics.referrers.title')}</CardTitle>
      <CardDescription>{t('analytics.referrers.description')}</CardDescription>
    </CardHeader>
    <CardContent>
      {referrers.length
        ? <ul className="grid gap-2.5">
          {referrers.map((referrer, index) => <li key={`${referrer.source}:${index}`} className="grid min-w-0 gap-1">
            <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5">
              <span className="min-w-0 font-medium wrap-anywhere">{referrerLabel(t, referrer.source)}</span>
              <span className="text-xs text-muted-foreground tabular-nums">{t('analytics.referrers.views', { count: formatAnalyticsNumber(language, referrer.views) })} · {t('analytics.referrers.viewers', { count: formatAnalyticsNumber(language, referrer.viewers) })}</span>
            </div>
            <div className="h-2 overflow-hidden rounded-full bg-muted" aria-hidden="true">
              <div className="h-full rounded-full bg-foreground/70" style={{ width: `${Math.max(0, Math.min(100, (referrer.views / max) * 100))}%` }} />
            </div>
          </li>)}
        </ul>
        : <p className="text-sm text-muted-foreground">{t('analytics.referrers.empty')}</p>}
    </CardContent>
  </Card>
}

function RecentTable({ data }: { data: WorkAnalytics }) {
  const { t, language } = useI18n()
  const rows = recentAnalyticsRows(data.recent)
  return <Card className="min-w-0">
    <CardHeader>
      <CardTitle>{t('analytics.recent.title')}</CardTitle>
      <CardDescription>{t('analytics.recent.description')}</CardDescription>
    </CardHeader>
    <CardContent>
      {rows.length
        ? <Table className="min-w-[60rem]">
          <TableCaption className="sr-only">{t('analytics.recent.caption')}</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead className="min-w-28">{t('analytics.recent.day')}</TableHead>
              {[t('analytics.metric.views'), t('analytics.metric.installs'), t('analytics.metric.installers'), t('analytics.metric.viewers'), t('analytics.metric.bookmarks'), t('analytics.metric.forks'), t('analytics.metric.issuesOpened'), t('analytics.metric.comments'), t('analytics.metric.likes'), t('analytics.metric.previews')].map(label => <TableHead key={label} className="text-right">{label}</TableHead>)}
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map(row => <TableRow key={row.day}>
              <TableCell className="tabular-nums">{row.day}</TableCell>
              {numberCell(row.views, language)}
              {numberCell(row.installs, language)}
              {numberCell(row.installers, language)}
              {numberCell(row.viewers, language)}
              {numberCell(row.bookmarks, language)}
              {numberCell(row.forks, language)}
              {numberCell(row.issuesOpened, language)}
              {numberCell(row.comments, language)}
              {numberCell(row.likes, language)}
              {numberCell(row.previews, language)}
            </TableRow>)}
          </TableBody>
        </Table>
        : <p className="text-sm text-muted-foreground">{t('analytics.recent.empty')}</p>}
    </CardContent>
  </Card>
}
