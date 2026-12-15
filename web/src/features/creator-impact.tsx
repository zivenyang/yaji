import { Curate } from './curate'
import type { ReactNode } from 'react'
import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, ArrowUpRight, ChevronLeft, ChevronRight, Sparkles, Info, LockKeyhole } from 'lucide-react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { WorkCover } from '@/components/work-cover'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { api } from '@/lib/api'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { impactDay, impactDays, periods, type Credit, type ImpactSearch, type ImpactVersion } from '@/lib/impact'
import { normalizeSemver } from '@/lib/package-ref'
import { useApiQuery } from '@/lib/use-api'
import { LoginRequired } from './auth-dialog'
import { ImpactNumbers } from './impact-preview'

const route = getRouteApi('/studio/impact')

export function CreatorImpactPage() {
  const { user, status } = useAuth()
  const { t } = useI18n()
  if (status === 'loading') return <LoadingBlock label={t('common.loadingSession')} />
  if (!user) return <LoginRequired title={t('impact.title')} detail={t('impact.login')} />
  return <ImpactContent key={user.id} userId={user.id} />
}

function ImpactContent({ userId }: { userId: string }) {
  const { t, language } = useI18n()
  const search = route.useSearch()
  const navigate = route.useNavigate()
  const { workId, page = 1, range = 'all' } = search
  const query = useApiQuery(['creator-impact', userId, workId, range, page], (signal) =>
    api.creatorImpact(search, signal),
  )
  const report = query.data
  function filter(update: ImpactSearch) {
    void navigate({ search: { ...search, page: undefined, ...update }, replace: true })
  }
  const clear = (
    <Button asChild variant="secondary" size="sm" className="rounded-full">
      <Link to="/studio/impact" search={{}}>
        {t('impact.reset')}
      </Link>
    </Button>
  )
  return (
    <div className="impact-page">
      <Link
        to="/studio"
        search={{}}
        className="inline-flex w-fit items-center gap-2 text-sm text-muted-foreground hover:text-foreground"
      >
        <ArrowLeft className="size-4" />
        {t('studio.title')}
      </Link>
      <header className="impact-header">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-3xl font-semibold tracking-tight">{t('impact.title')}</h1>
          <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
            <LockKeyhole className="size-3" aria-hidden="true" />
            {t('impact.owner')}
          </span>
        </div>
        <div className="impact-filters">
          <Select
            value={workId ?? 'all'}
            onValueChange={(value) => filter({ workId: value === 'all' ? undefined : value })}
          >
            <SelectTrigger aria-label={t('impact.filter')} className="min-w-0 max-w-full rounded-full px-4 sm:max-w-64">
              <SelectValue placeholder={t('impact.allWorks')}>
                {workId ? report?.workTitle : t('impact.allWorks')}
              </SelectValue>
            </SelectTrigger>
            <SelectContent position="popper" align="end" className="max-h-80 max-w-[min(24rem,90vw)]">
              <SelectGroup>
                <SelectItem value="all">{t('impact.allWorks')}</SelectItem>
                {report?.sources?.map((source) => (
                  <SelectItem key={source.workId} value={source.workId}>
                    {source.title}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <div
            className="inline-flex items-center gap-1 rounded-full bg-secondary p-1"
            role="group"
            aria-label={t('impact.period')}
          >
            {periods.map((value) => (
              <Button
                key={value}
                size="sm"
                variant={range === value ? 'default' : 'ghost'}
                aria-pressed={range === value}
                className="h-7 rounded-full px-3 text-xs"
                onClick={() => filter({ range: value === 'all' ? undefined : value })}
              >
                {t(`impact.${value}`)}
              </Button>
            ))}
          </div>
        </div>
      </header>
      {query.loading ? (
        <LoadingBlock />
      ) : query.error ? (
        <div className="grid justify-items-start gap-4">
          <ErrorBlock
            error={query.error}
            title={workId && query.error.status === 404 ? t('impact.missing') : t('common.loadFailed')}
            onRetry={query.reload}
          />
          {clear}
        </div>
      ) : (
        report && (
          <>
            <section aria-label={t('impact.title')} className="impact-overview">
              <ImpactNumbers summary={report.summary} />
              <div className="impact-note">
                <details>
                  <summary>
                    <Info aria-hidden="true" />
                    {t('impact.explain')}
                  </summary>
                  <div className="grid gap-2">
                    <p>{t('impact.rules')}</p>
                    <p>{t('impact.timing')}</p>
                    <p>{t('impact.privacy')}</p>
                  </div>
                </details>
              </div>
            </section>
            {report.items.length ? (
              <section className="impact-feed" aria-label={t('impact.feed')}>
                <header className="flex items-center justify-between gap-2">
                  <h2 className="shelf-title">{t('impact.feed')}</h2>
                  <span className="text-xs text-muted-foreground">{t('impact.date')}</span>
                </header>
                {impactDays(report.items).map(({ day, items }) => (
                  <section className="impact-day" key={day}>
                    <h3>
                      <time dateTime={day}>{impactDay(day, language)}</time>
                    </h3>
                    <ul>
                      {items.map((event) => (
                        <li key={`${event.source.versionId}:${event.result.versionId}`}>
                          <EventRow event={event} filtered={!!workId} />
                        </li>
                      ))}
                    </ul>
                  </section>
                ))}
                {report.pages > 1 && (
                  <nav className="flex items-center justify-center gap-4 py-5 text-sm" aria-label={t('impact.feed')}>
                    <Button
                      variant="outline"
                      size="icon-sm"
                      className="rounded-full"
                      disabled={page === 1}
                      aria-label={t('impact.previous')}
                      onClick={() => filter({ page: page - 1 })}
                    >
                      <ChevronLeft />
                    </Button>
                    {t('impact.page', { page, pages: report.pages })}
                    <Button
                      variant="outline"
                      size="icon-sm"
                      className="rounded-full"
                      disabled={page >= report.pages}
                      aria-label={t('impact.next')}
                      onClick={() => filter({ page: page + 1 })}
                    >
                      <ChevronRight />
                    </Button>
                  </nav>
                )}
              </section>
            ) : (
              <div className="grid justify-items-center gap-3 py-14 text-center">
                <Sparkles className="size-7 text-[var(--focus-color)]" aria-hidden="true" />
                <h2 className="text-lg font-semibold">
                  {t(page > 1 ? 'impact.noPage' : range !== 'all' ? 'impact.noPeriod' : 'impact.none')}
                </h2>
                {page > 1 ? (
                  <Button variant="secondary" onClick={() => filter({})}>
                    {t('impact.first')}
                  </Button>
                ) : workId || range !== 'all' ? (
                  clear
                ) : (
                  <p className="max-w-sm text-sm text-muted-foreground">{t('impact.empty')}</p>
                )}
              </div>
            )}
          </>
        )
      )}
    </div>
  )
}

function WorkLink({ work, children, className }: { work: ImpactVersion; children: ReactNode; className?: string }) {
  return (
    <Link
      to="/works/$workId"
      params={{ workId: work.workId }}
      search={{ version: work.versionId }}
      state={(state) => ({ ...state, yajiImpact: true })}
      className={className}
    >
      {children}
    </Link>
  )
}

function EventRow({ event, filtered }: { event: Credit; filtered: boolean }) {
  const { t } = useI18n()
  const { source, result } = event
  const original = (
    <WorkLink work={source} className="impact-source">
      {source.title} <span>v{normalizeSemver(source.semver)}</span>
    </WorkLink>
  )
  return (
    <article className="impact-event">
      <WorkLink work={result} className="impact-thumb">
        <WorkCover work={{ ...result, id: result.workId }} className="size-full" />
        <span className="sr-only">{result.title}</span>
      </WorkLink>
      <div className="grid min-w-0 gap-1.5">
        <p className="text-sm text-muted-foreground">
          <Link
            to="/users/$userId"
            params={{ userId: event.creatorId }}
            className="font-medium text-foreground hover:underline"
          >
            {result.author}
          </Link>{' '}
          {t(`impact.${event.kind}`)}
        </p>
        <WorkLink work={result} className="impact-result">
          {result.title}
          <ArrowUpRight aria-hidden="true" />
        </WorkLink>
        <div className="flex flex-wrap items-baseline gap-2 text-xs text-muted-foreground">
          {t('impact.source')}
          {original}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2 sm:justify-end">
        <Curate version={result.versionId} title={result.title} source={source.versionId} />
        {!filtered && (
          <Link
            to="/studio/impact"
            search={(prev) => ({ range: prev.range, workId: source.workId })}
            className="impact-narrow"
          >
            {t('impact.only')}
          </Link>
        )}
      </div>
    </article>
  )
}
