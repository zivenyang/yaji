import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, ExternalLink, RefreshCw } from 'lucide-react'
import type { ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { api, ApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { selectFixedVersion } from '@/lib/api-mapping'
import type { PreviewTicket, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import type { Language, Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { versionStatusText } from '@/lib/labels'
import { useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'

const previewRoute = getRouteApi('/preview/$workId')

type PreviewActionProps = { work: WorkCard; version: VersionView; className?: string }

/** Detail-page entry to the dedicated ticket page; the version id stays fixed. */
export function ImmersivePreviewAction({ work, version, className }: PreviewActionProps) {
  const { t } = useI18n()
  return <Button asChild className={className}>
    <Link to="/preview/$workId" params={{ workId: work.id }} search={{ version: version.id }} target="_blank" rel="noopener noreferrer">
      <ExternalLink data-icon="inline-start" aria-hidden="true" />{t('preview.openNewWindow')}
    </Link>
  </Button>
}

type TicketProblem = { title: string; detail: string; retry: boolean; login: boolean }

function describeTicketProblem(error: ApiError, t: Translate, language: Language): TicketProblem {
  if (error.status === 401) return { title: t('preview.problem.401.title'), detail: t('preview.problem.401.detail'), retry: true, login: true }
  if (error.status === 403) return { title: t('preview.problem.403.title'), detail: t('preview.problem.403.detail'), retry: false, login: false }
  if (error.code === 'csrf_invalid') return { title: t('preview.problem.csrf.title'), detail: t('preview.problem.csrf.detail'), retry: true, login: true }
  if (error.status === 404) {
    const closed = /预览.*(关闭|不可用|未启用)|preview.*(disabled|unavailable)/i.test(error.message)
    if (closed) return { title: t('preview.problem.closed.title'), detail: language === 'en-US' ? t('preview.problem.closed.detail') : (error.message || t('preview.problem.closed.detail')), retry: true, login: false }
    const message = language === 'en-US' ? t('preview.problem.invisible.fallback') : (error.message || t('preview.problem.invisible.fallback'))
    return { title: t('preview.problem.invisible.title'), detail: t('preview.problem.invisible.detail', { message }), retry: false, login: false }
  }
  if (error.status === 409 || error.status === 415) return { title: t('preview.problem.none.title'), detail: language === 'en-US' ? t('preview.problem.none.fallback') : (error.message || t('preview.problem.none.fallback')), retry: false, login: false }
  if (error.status === 503) return { title: t('preview.problem.unavailable.title'), detail: t('preview.problem.unavailable.detail'), retry: true, login: false }
  if (error.code === 'preview_disabled' || error.code === 'preview_unavailable') return { title: t('preview.problem.unavailable.title'), detail: localizeApiErrorMessage(error, language) || t('preview.problem.unavailable.detail'), retry: true, login: false }
  return { title: t('preview.problem.default.title'), detail: localizeApiErrorMessage(error, language), retry: true, login: false }
}

function TicketFailure({ error, onRetry }: { error: ApiError; onRetry: () => void }) {
  const { openLogin } = useAuth()
  const { t, language } = useI18n()
  const problem = describeTicketProblem(error, t, language)
  return <Card><CardHeader><CardTitle>{problem.title}</CardTitle><CardDescription>{problem.detail}</CardDescription></CardHeader>
    <CardContent className="grid gap-3">
      <p className="text-xs text-muted-foreground">{t('common.errorCode', { code: error.code || 'error' })}{error.operationId ? ` · ${t('common.operationId', { id: error.operationId })}` : ''}</p>
      <div className="flex flex-wrap gap-2">
        {problem.login ? <Button type="button" onClick={openLogin}>{t('common.login')}</Button> : null}
        {problem.retry ? <Button type="button" variant="outline" onClick={onRetry}><RefreshCw data-icon="inline-start" aria-hidden="true" />{t('preview.problem.retry')}</Button> : null}
      </div>
    </CardContent>
  </Card>
}

function usePreviewTicket(work: WorkCard, version: VersionView) {
  const { user } = useAuth()
  return useApiQuery<PreviewTicket>(['preview-ticket', work.id, version.id, user?.id ?? 'guest'], () => api.previewTicket(work.id, version.id))
}

function TicketFrame({ work, version, immersive = false }: { work: WorkCard; version: VersionView; immersive?: boolean }) {
  const { t, formatDateTime } = useI18n()
  const ticket = usePreviewTicket(work, version)
  if (ticket.loading) return <LoadingBlock label={t('preview.ticket.loading')} />
  if (ticket.error) return <TicketFailure error={ticket.error} onRetry={ticket.reload} />
  if (!ticket.data) return null
  const expires = ticket.data.expiresAt ? formatDateTime(ticket.data.expiresAt) ?? ticket.data.expiresAt : null
  return <div className={cn('grid min-w-0 gap-2', immersive && 'min-h-0 flex-1 grid-rows-[minmax(0,1fr)_auto]')}>
    <iframe
      title={t('preview.frameTitle', { title: work.title })}
      className={cn('w-full rounded-lg border bg-muted', immersive ? 'h-full min-h-72' : 'h-64 sm:h-72')}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
      src={ticket.data.url}
    />
    <div className="flex flex-wrap items-center justify-between gap-2">
      <p className="text-xs text-muted-foreground wrap-anywhere">
        {t('preview.siteLabel')}<code>{ticket.data.url}</code>{expires ? t('preview.ticketExpires', { time: expires }) : ''}
      </p>
      <Button asChild size="sm" variant="outline">
        <a href={ticket.data.url} target="_blank" rel="noopener noreferrer"><ExternalLink data-icon="inline-start" aria-hidden="true" />{t('preview.openSite')}</a>
      </Button>
    </div>
  </div>
}

function ImmersiveLink({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  return <div className="flex justify-end">
    <Button asChild size="sm" variant="outline">
      <Link to="/preview/$workId" params={{ workId: work.id }} search={{ version: version.id }} target="_blank" rel="noopener noreferrer"><ExternalLink data-icon="inline-start" aria-hidden="true" />{t('preview.openSite')}</Link>
    </Button>
  </div>
}

function FileEntryPreview({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  const entryPath = version.preview?.entryPath ?? ''
  const query = useApiQuery(['file-preview', work.id, version.id, entryPath], () => api.getFile(work.id, version.id, entryPath))
  if (query.loading) return <LoadingBlock label={t('preview.file.loading')} />
  if (query.error) return <ErrorBlock error={query.error} title={t('preview.file.failed')} onRetry={query.reload} />
  return <div className="grid min-w-0 gap-2">
    <p className="text-xs text-muted-foreground wrap-anywhere">{t('preview.file.hint', { path: entryPath })}</p>
    <pre tabIndex={0} aria-label={t('preview.file.aria')} className="min-h-0 max-h-96 min-w-0 overflow-auto rounded-md bg-muted p-3 text-sm whitespace-pre-wrap wrap-anywhere"><code>{query.data || t('files.emptyFile')}</code></pre>
  </div>
}

function DocumentPreview({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  const entryPath = version.preview?.entryPath ?? ''
  const query = useApiQuery(['document-preview', work.id, version.id, entryPath], () => api.getFile(work.id, version.id, entryPath))
  if (query.loading) return <LoadingBlock label={t('preview.doc.loading')} />
  if (query.error) return <ErrorBlock error={query.error} title={t('preview.doc.failed')} onRetry={query.reload} />
  const text = query.data ?? ''
  if (!text) return <p className="text-sm text-muted-foreground">{t('preview.doc.empty')}</p>
  return <article aria-label={t('preview.doc.aria')} className="grid min-w-0 gap-3 text-sm leading-relaxed wrap-anywhere">
    {text.split(/\n\n+/).map((block, index) => block.startsWith('# ') ? <h2 key={index} className="text-lg font-semibold">{block.slice(2)}</h2>
      : block.startsWith('## ') ? <h3 key={index} className="font-semibold">{block.slice(3)}</h3>
        : <p key={index} className="whitespace-pre-line">{block}</p>)}
  </article>
}

/** Inline preview on the work detail page. Web content only runs in the ticket iframe. */
export function WorkPreview({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  if (version.preview?.kind === 'web') return <TicketFrame work={work} version={version} />
  if (version.preview?.kind === 'document') return <div className="grid gap-3"><DocumentPreview work={work} version={version} /><ImmersiveLink work={work} version={version} /></div>
  if (version.preview?.kind === 'file') return <div className="grid gap-3"><FileEntryPreview work={work} version={version} /><ImmersiveLink work={work} version={version} /></div>
  return <p className="text-sm text-muted-foreground">{t('preview.none')}</p>
}

export function ImmersivePreviewRoute() {
  const { workId } = previewRoute.useParams()
  const { version: requested } = previewRoute.useSearch()
  const { user, openLogin } = useAuth()
  const { t } = useI18n()
  const query = useApiQuery(['preview-work', workId, requested, user?.id ?? 'guest'], async () => {
    if (requested !== undefined && requested.trim() === '') throw new ApiError(400, 'invalid_version_query', t('preview.immersive.invalidQuery'))
    return api.getWork(workId, requested || undefined)
  })
  const view = query.data
  const selected = view ? selectFixedVersion(view, requested) : null

  let content: ReactNode
  if (query.loading) content = <LoadingBlock label={t('preview.immersive.loading')} />
  else if (query.error) {
    if (query.error.code === 'version_not_found' || query.error.code === 'invalid_version_query') content = <NoResults title={t('preview.immersive.versionMissing.title')} detail={t('preview.immersive.versionMissing.detail')} />
    else content = <div className="grid gap-3"><ErrorBlock error={query.error} title={t('preview.immersive.failed')} onRetry={query.reload} />{query.error.status === 401 ? <Button type="button" className="justify-self-start" onClick={openLogin}>{t('common.login')}</Button> : null}</div>
  } else if (!view) content = <LoadingBlock label={t('preview.immersive.loading')} />
  else if (!selected?.version) content = <NoResults title={requested ? t('preview.immersive.versionMissing.title') : t('preview.immersive.noRecommended.title')} detail={t('preview.immersive.noVersionDetail')} />
  else if (selected.version.status !== 'published') content = <NoResults title={t('preview.immersive.unpublished.title')} detail={t('preview.immersive.unpublished.detail', { status: versionStatusText(t, selected.version.status) })} />
  else if (!selected.version.preview) content = <NoResults title={t('preview.immersive.noEntry.title')} detail={t('preview.immersive.noEntry.detail')} />
  else content = <div className="grid min-w-0 flex-1 gap-3"><TicketFrame work={view.work} version={selected.version} immersive /></div>

  return <main className="mx-auto flex min-h-dvh w-full max-w-[100rem] flex-col gap-3 p-4 sm:px-6">
    <header className="flex flex-wrap items-center justify-between gap-2 border-b pb-3">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <h1 className="text-lg font-semibold wrap-anywhere">{view?.work.title ?? t('preview.immersive.heading')}</h1>
        {selected?.version ? <Badge variant="outline">{selected.version.id} · {selected.version.semver}</Badge> : null}
        {view?.work.visibility === 'private' ? <Badge variant="secondary">{t('preview.immersive.privateBadge')}</Badge> : null}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {view
          ? <Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{ workId: view.work.id }} search={selected?.version ? { version: selected.version.id } : {}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />{t('preview.immersive.workDetail')}</Link></Button>
          : <Button asChild size="sm" variant="outline"><Link to="/">{t('preview.immersive.back')}</Link></Button>}
      </div>
    </header>
    <p className="text-xs text-muted-foreground">{t('preview.immersive.notice')}</p>
    {content}
  </main>
}
