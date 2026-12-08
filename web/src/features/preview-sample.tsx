import { getRouteApi, Link } from '@tanstack/react-router'
import { ExternalLink, RefreshCw } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { MarkdownView } from '@/components/markdown-view'
import { CodeFilePreview } from './code-file-preview'
import { NoResults } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { api, ApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { selectFixedVersion } from '@/lib/api-mapping'
import type { PreviewTicket, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import type { Language, Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { versionStatusText, workTypeLabel } from '@/lib/labels'
import { useApiQuery } from '@/lib/use-api'
import { isCodeFilePath } from '@/lib/code-highlight'
import { canOpenImmersivePreview, pickDocumentEntry, pickFileEntry, readVersionFileText } from '@/lib/version-file'
import { cn } from '@/lib/utils'

const previewRoute = getRouteApi('/preview/$workId')

type PreviewActionProps = { work: WorkCard; version: VersionView; className?: string }

/** Detail-page entry to the dedicated ticket page; the version id stays fixed. */
export function ImmersivePreviewAction({ work, version, className }: PreviewActionProps) {
  const { t } = useI18n()
  if (!canOpenImmersivePreview(version)) return null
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

export function TicketFrame({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  const ticket = usePreviewTicket(work, version)
  if (ticket.loading) return <div className="grid size-full place-items-center p-4"><LoadingBlock label={t('preview.ticket.loading')} /></div>
  if (ticket.error) return <div className="size-full overflow-auto p-4"><TicketFailure error={ticket.error} onRetry={ticket.reload} /></div>
  if (!ticket.data) return null
  return <iframe
    title={t('preview.frameTitle', { title: work.title })}
    className="size-full border-0 bg-background"
    sandbox={ticket.data.mode === 'host' ? 'allow-scripts allow-same-origin' : 'allow-scripts'}
    referrerPolicy="no-referrer"
    src={ticket.data.url}
  />
}

export type PdfViewerState = { page: number; pages: number; scale: number; loading: boolean; error: ApiError | null }
export type PdfViewerController = {
  prev: () => void
  next: () => void
  zoomIn: () => void
  zoomOut: () => void
  fit: () => void
}

let pdfjsPromise: Promise<any> | null = null
function loadPdfJs(): Promise<any> {
  if (!pdfjsPromise) {
    const moduleUrl = '/vendor/pdfjs/pdf.mjs'
    pdfjsPromise = import(/* @vite-ignore */ moduleUrl).then((mod: any) => {
      mod.GlobalWorkerOptions.workerSrc = '/vendor/pdfjs/pdf.worker.mjs'
      return mod
    })
  }
  return pdfjsPromise
}

/** PDF.js canvas viewer; page/zoom controls live in PreviewStage's floating dock. */
export function PdfFrame({ work, version, onState, onController }: {
  work: WorkCard
  version: VersionView
  onState?: (state: PdfViewerState) => void
  onController?: (controller: PdfViewerController | null) => void
}) {
  const { t } = useI18n()
  const ticket = usePreviewTicket(work, version)
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const containerRef = useRef<HTMLDivElement | null>(null)
  const pdfRef = useRef<any>(null)
  const [page, setPage] = useState(1)
  const [pages, setPages] = useState(0)
  const [scale, setScale] = useState(1.1)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<ApiError | null>(null)
  const [reloadKey, setReloadKey] = useState(0)

  useEffect(() => {
    if (!ticket.data || ticket.data.viewer !== 'pdf') return
    let cancelled = false
    let renderTask: any = null
    setLoading(true)
    setError(null)
    setPage(1)
    setPages(0)
    ;(async () => {
      try {
        const response = await fetch(ticket.data!.url, { cache: 'no-store' })
        if (!response.ok) throw new ApiError(response.status, 'preview_fetch_failed', t('preview.file.failed'))
        const data = new Uint8Array(await response.arrayBuffer())
        const pdfjs = await loadPdfJs()
        if (cancelled) return
        const doc = await pdfjs.getDocument({
          data,
          cMapUrl: '/vendor/pdfjs/cmaps/',
          cMapPacked: true,
          standardFontDataUrl: '/vendor/pdfjs/standard_fonts/',
        }).promise
        if (cancelled) { await doc.destroy(); return }
        pdfRef.current = doc
        setPages(doc.numPages)
        setLoading(false)
      } catch (cause) {
        if (!cancelled) {
          setError(cause instanceof ApiError ? cause : new ApiError(0, 'preview_pdf_failed', t('preview.file.failed')))
          setLoading(false)
        }
      }
    })()
    return () => {
      cancelled = true
      renderTask?.cancel?.()
      const doc = pdfRef.current
      pdfRef.current = null
      if (doc) void doc.destroy()
    }
  }, [ticket.data?.url, reloadKey])

  useEffect(() => {
    if (loading || error || !pdfRef.current) return
    let cancelled = false
    let task: any = null
    ;(async () => {
      try {
        const pdfPage = await pdfRef.current.getPage(page)
        const viewport = pdfPage.getViewport({ scale })
        const canvas = canvasRef.current
        if (!canvas || cancelled) return
        const ratio = window.devicePixelRatio || 1
        canvas.width = Math.ceil(viewport.width * ratio)
        canvas.height = Math.ceil(viewport.height * ratio)
        canvas.style.width = `${viewport.width}px`
        canvas.style.height = `${viewport.height}px`
        const context = canvas.getContext('2d')
        if (!context) return
        context.setTransform(ratio, 0, 0, ratio, 0, 0)
        task = pdfPage.render({ canvasContext: context, viewport })
        await task.promise
      } catch (cause) {
        if (!cancelled && (cause as { name?: string })?.name !== 'RenderingCancelledException') setError(new ApiError(0, 'preview_pdf_render_failed', t('preview.file.failed')))
      }
    })()
    return () => { cancelled = true; task?.cancel?.() }
  }, [page, scale, loading, error])

  useEffect(() => {
    onState?.({ page, pages, scale, loading, error })
  }, [page, pages, scale, loading, error, onState])

  useEffect(() => {
    const controller: PdfViewerController = {
      prev: () => setPage(value => Math.max(1, value - 1)),
      next: () => setPage(value => Math.min(pages || value, value + 1)),
      zoomIn: () => setScale(value => Math.min(3, Number((value + 0.15).toFixed(2)))),
      zoomOut: () => setScale(value => Math.max(0.4, Number((value - 0.15).toFixed(2)))),
      fit: async () => {
        const doc = pdfRef.current
        if (!doc) return
        const first = await doc.getPage(1)
        const width = Math.max(240, (containerRef.current?.clientWidth ?? 900) - 32)
        setScale(Math.max(0.4, Math.min(2.5, Number((width / first.getViewport({ scale: 1 }).width).toFixed(2)))))
      },
    }
    onController?.(controller)
    return () => onController?.(null)
  }, [pages, onController])

  if (ticket.loading) return <div className="grid size-full place-items-center p-4"><LoadingBlock label={t('preview.ticket.loading')} /></div>
  if (ticket.error) return <div className="size-full overflow-auto p-4"><TicketFailure error={ticket.error} onRetry={ticket.reload} /></div>
  if (!ticket.data) return null
  if (ticket.data.viewer !== 'pdf') return <div className="grid size-full place-items-center p-4"><NoResults title={t('preview.pdf.unavailable')} detail={t('preview.modal.noPreview')} /></div>
  if (loading) return <div className="grid size-full place-items-center p-4"><LoadingBlock label={t('preview.pdf.loading')} /></div>
  if (error) return <div className="size-full overflow-auto p-4"><ErrorBlock error={error} onRetry={() => setReloadKey(value => value + 1)} /></div>
  return <div ref={containerRef} className="size-full overflow-auto bg-muted/30 p-4">
    <canvas ref={canvasRef} className="mx-auto block bg-white shadow-sm" aria-label={t('preview.pdf.canvasAria', { title: work.title })} />
  </div>
}

function FullScreenState({ children }: { children: ReactNode }) {
  return <div className="grid h-dvh w-full place-items-center overflow-auto bg-background p-6">{children}</div>
}

function ImmersiveTicketFrame({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  const ticket = usePreviewTicket(work, version)
  if (ticket.loading) return <FullScreenState><LoadingBlock label={t('preview.ticket.loading')} /></FullScreenState>
  if (ticket.error) return <FullScreenState><div className="grid w-full max-w-md gap-3"><TicketFailure error={ticket.error} onRetry={ticket.reload} /><Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/works/$workId" params={{ workId: work.id }} search={{ version: version.id }}>{t('preview.immersive.workDetail')}</Link></Button></div></FullScreenState>
  if (!ticket.data) return null
  return <iframe
    title={t('preview.frameTitle', { title: work.title })}
    className="fixed inset-0 size-full border-0 bg-background"
    sandbox={ticket.data.mode === 'host' ? 'allow-scripts allow-same-origin' : 'allow-scripts'}
    referrerPolicy="no-referrer"
    src={ticket.data.url}
  />
}

function PreviewToolbar({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  return <div className="flex min-w-0 items-center justify-between gap-3 border-b bg-muted/25 px-3 py-2">
    <div className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
      <span className="font-medium text-foreground">{workTypeLabel(t, work.kind, work.docSubtype)}</span>
      <span aria-hidden="true">·</span>
      <span className="truncate">{version.semver}</span>
    </div>
  </div>
}

function PreviewFrame({ work, version, children }: { work: WorkCard; version: VersionView; children: ReactNode }) {
  return <div className="min-w-0 overflow-hidden rounded-xl border bg-card">
    <PreviewToolbar work={work} version={version} />
    {children}
  </div>
}

export function FileEntryPreview({ work, version, entryPath: selectedPath }: { work: WorkCard; version: VersionView; entryPath?: string }) {
  const { t } = useI18n()
  const entryPath = selectedPath || pickFileEntry(version)
  const query = useApiQuery(['file-preview', work.id, version.id, entryPath], () => readVersionFileText(work, version, entryPath))
  if (!entryPath) return <p className="p-4 text-sm text-muted-foreground">{t('preview.doc.noEntry')}</p>
  if (query.loading) return <div className="grid size-full place-items-center p-4"><LoadingBlock label={t('preview.file.loading')} /></div>
  if (query.error) return <div className="grid size-full place-items-center p-4"><ErrorBlock error={query.error} title={t('preview.file.failed')} onRetry={query.reload} /></div>
  if (isCodeFilePath(entryPath)) return <div className="size-full overflow-auto p-4"><CodeFilePreview work={work} version={version} path={entryPath} /></div>
  return <pre tabIndex={0} aria-label={t('preview.file.aria')} className="size-full overflow-auto bg-muted p-4 text-sm whitespace-pre-wrap wrap-anywhere"><code>{query.data || t('files.emptyFile')}</code></pre>
}

export function DocumentPreview({ work, version, entryPath }: { work: WorkCard; version: VersionView; entryPath: string }) {
  const { t } = useI18n()
  const query = useApiQuery(['document-preview', work.id, version.id, entryPath], () => readVersionFileText(work, version, entryPath))
  if (!entryPath) return <p className="text-sm text-muted-foreground">{t('preview.doc.noEntry')}</p>
  if (query.loading) return <LoadingBlock label={t('preview.doc.loading')} />
  if (query.error) return <ErrorBlock error={query.error} title={t('preview.doc.failed')} onRetry={query.reload} />
  const text = query.data ?? ''
  if (!text) return <p className="text-sm text-muted-foreground">{t('preview.doc.empty')}</p>
  return <article aria-label={t('preview.doc.aria')} className="min-w-0"><MarkdownView text={text} /></article>
}
function previewAspect(work: WorkCard) {
  if (work.kind === 'site') return 'aspect-[4/3] sm:aspect-video'
  if (work.kind === 'doc') return 'aspect-[4/5]'
  if (work.kind === 'prompt') return 'aspect-[4/3]'
  return 'aspect-[4/3] sm:aspect-[16/10]'
}

/** Inline preview on the work detail page. Web content only runs in the ticket iframe. */
export function WorkPreview({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  if (version.preview?.kind === 'web') return <PreviewFrame work={work} version={version}>
    {canOpenImmersivePreview(version)
      ? <div className={cn('bg-muted/30', previewAspect(work))}><TicketFrame work={work} version={version} /></div>
      : <div className={cn('grid place-items-center bg-muted/30 px-6 text-center text-sm text-muted-foreground', previewAspect(work))}>{t('preview.noImmersiveEntry')}</div>}
  </PreviewFrame>
  if (version.preview?.kind === 'document') return <PreviewFrame work={work} version={version}>
    <div className="flex max-h-[72vh] justify-center overflow-auto bg-muted/30 p-4 sm:p-6">
      <div className="aspect-[4/5] w-full max-w-lg overflow-y-auto rounded-lg border bg-background p-5 shadow-sm sm:p-6">
        <DocumentPreview work={work} version={version} entryPath={pickDocumentEntry(version)} />
      </div>
    </div>
  </PreviewFrame>
  if (version.preview?.kind === 'collection') return <PreviewFrame work={work} version={version}>
    <div className="bg-muted/30 p-3 sm:p-4">
      {pickDocumentEntry(version)
        ? <div className="mx-auto max-h-[60vh] w-full max-w-2xl overflow-y-auto rounded-lg border bg-background p-5 shadow-sm sm:p-6"><DocumentPreview work={work} version={version} entryPath={pickDocumentEntry(version)} /></div>
        : <p className="py-6 text-center text-sm text-muted-foreground">{t('detail.collection.generated')}</p>}
    </div>
  </PreviewFrame>
  if (version.preview?.kind === 'file') {
    if (work.kind === 'prompt') return <PreviewFrame work={work} version={version}>
      <div className="flex justify-center bg-muted/30 p-4 sm:p-6">
        <div className="max-h-[60vh] w-full max-w-2xl overflow-y-auto rounded-lg border bg-background p-5 shadow-sm sm:p-6">
          <DocumentPreview work={work} version={version} entryPath={pickFileEntry(version)} />
        </div>
      </div>
    </PreviewFrame>
    return <PreviewFrame work={work} version={version}>
      <div className="bg-muted/30 p-3 sm:p-4">
        <div className={cn('overflow-hidden rounded-lg border bg-background', previewAspect(work))}><FileEntryPreview work={work} version={version} /></div>
      </div>
    </PreviewFrame>
  }
  return <PreviewFrame work={work} version={version}>
    <div className={cn('grid place-items-center bg-muted/30 p-8 text-sm text-muted-foreground', previewAspect(work))}>{t('preview.none')}</div>
  </PreviewFrame>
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
  if (query.loading) content = <FullScreenState><LoadingBlock label={t('preview.immersive.loading')} /></FullScreenState>
  else if (query.error) {
    if (query.error.code === 'version_not_found' || query.error.code === 'invalid_version_query') content = <FullScreenState><div className="w-full max-w-md"><NoResults title={t('preview.immersive.versionMissing.title')} detail={t('preview.immersive.versionMissing.detail')} /></div></FullScreenState>
    else content = <FullScreenState><div className="grid w-full max-w-md gap-3"><ErrorBlock error={query.error} title={t('preview.immersive.failed')} onRetry={query.reload} />{query.error.status === 401 ? <Button type="button" className="justify-self-start" onClick={openLogin}>{t('common.login')}</Button> : null}<Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/">{t('preview.immersive.back')}</Link></Button></div></FullScreenState>
  } else if (!view) content = <FullScreenState><LoadingBlock label={t('preview.immersive.loading')} /></FullScreenState>
  else if (!selected?.version) content = <FullScreenState><div className="grid w-full max-w-md gap-3"><NoResults title={requested ? t('preview.immersive.versionMissing.title') : t('preview.immersive.noRecommended.title')} detail={t('preview.immersive.noVersionDetail')} /><Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/works/$workId" params={{ workId: view.work.id }}>{t('preview.immersive.workDetail')}</Link></Button></div></FullScreenState>
  else if (selected.version.status !== 'published') content = <FullScreenState><div className="grid w-full max-w-md gap-3"><NoResults title={t('preview.immersive.unpublished.title')} detail={t('preview.immersive.unpublished.detail', { status: versionStatusText(t, selected.version.status) })} /><Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/works/$workId" params={{ workId: view.work.id }} search={{ version: selected.version.id }}>{t('preview.immersive.workDetail')}</Link></Button></div></FullScreenState>
  else if (!selected.version.preview || selected.version.preview.kind !== 'web' || !selected.version.preview.entryPath) content = <FullScreenState><div className="grid w-full max-w-md gap-3"><NoResults title={t('preview.immersive.noEntry.title')} detail={t('preview.immersive.noEntry.detail')} /><Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/works/$workId" params={{ workId: view.work.id }} search={{ version: selected.version.id }}>{t('preview.immersive.workDetail')}</Link></Button></div></FullScreenState>
  else content = <ImmersiveTicketFrame work={view.work} version={selected.version} />

  return <div className="h-dvh w-full overflow-hidden bg-background">{content}</div>
}
