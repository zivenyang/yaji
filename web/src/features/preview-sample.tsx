import { Link } from '@tanstack/react-router'
import { ExternalLink, RefreshCw } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { api, ApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { PreviewTicket, VersionView, WorkCard } from '@/lib/api-types'
import type { PdfViewerController, PdfViewerState } from './pdf-controls'
import { useAuth } from '@/lib/auth'
import type { Language, Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'
import { canOpenImmersivePreview } from '@/lib/version-file'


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

function usePreviewTicket(work: WorkCard, version: Pick<VersionView, 'id'>) {
  const { user } = useAuth()
  return useApiQuery<PreviewTicket>(['preview-ticket', work.id, version.id, user?.id ?? 'guest'], signal => api.previewTicket(work.id, version.id, signal))
}

export function TicketFrame({ work, version, immersive }: { work: WorkCard; version: Pick<VersionView, 'id'>; immersive?: boolean }) {
  const { t } = useI18n()
  const ticket = usePreviewTicket(work, version)
  if (ticket.loading) return <div className="grid size-full place-items-center p-4"><LoadingBlock label={t('preview.ticket.loading')} /></div>
  if (ticket.error) return <div className="grid size-full place-content-center gap-3 overflow-auto p-4">
    <TicketFailure error={ticket.error} onRetry={ticket.reload} />
    {immersive && <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/works/$workId" params={{ workId: work.id }} search={{ version: version.id }}>{t('preview.immersive.workDetail')}</Link></Button>}
  </div>
  if (!ticket.data) return null
  return <iframe
    title={t('preview.frameTitle', { title: work.title })}
    className="size-full border-0 bg-background"
    sandbox={ticket.data.mode === 'host' ? 'allow-scripts allow-same-origin' : 'allow-scripts'}
    referrerPolicy="no-referrer"
    src={ticket.data.url}
  />
}

let pdfjsPromise: Promise<any> | null = null
function loadPdfJs(): Promise<any> {
  if (!pdfjsPromise) {
    const moduleUrl = '/vendor/pdfjs/pdf.mjs'
    pdfjsPromise = import(/* @vite-ignore */ moduleUrl).then((mod: any) => {
      mod.GlobalWorkerOptions.workerSrc = '/vendor/pdfjs/pdf.worker.mjs'
      return mod
    }).catch((cause: unknown) => {
      // A failed module fetch/parse must be retryable after deploy/recovery.
      pdfjsPromise = null
      throw cause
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
  const loadingTaskRef = useRef<any>(null)
  const abortRef = useRef<AbortController | null>(null)
  const [page, setPage] = useState(1)
  const [pages, setPages] = useState(0)
  const [scale, setScale] = useState(1.1)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<ApiError | null>(null)
  const [reloadKey, setReloadKey] = useState(0)

  useEffect(() => {
    if (!ticket.data || ticket.data.viewer !== 'pdf') return
    let cancelled = false
    const controller = new AbortController()
    abortRef.current = controller
    setLoading(true)
    setError(null)
    setPage(1)
    setPages(0)
    ;(async () => {
      try {
        if (!ticket.data!.url) throw new ApiError(0, 'preview_fetch_failed', t('preview.file.failed'))
        const response = await fetch(ticket.data!.url, { cache: 'no-store', signal: controller.signal })
        if (!response.ok) throw new ApiError(response.status, 'preview_fetch_failed', t('preview.file.failed'))
        const data = new Uint8Array(await response.arrayBuffer())
        const pdfjs = await loadPdfJs()
        if (cancelled) return
        const task = pdfjs.getDocument({
          data,
          cMapUrl: '/vendor/pdfjs/cmaps/',
          cMapPacked: true,
          standardFontDataUrl: '/vendor/pdfjs/standard_fonts/',
        })
        loadingTaskRef.current = task
        const doc = await task.promise
        if (cancelled) { await doc.destroy(); return }
        pdfRef.current = doc
        setPages(doc.numPages)
        setLoading(false)
      } catch (cause) {
        if (!cancelled && (cause as { name?: string })?.name !== 'AbortError') {
          setError(cause instanceof ApiError ? cause : new ApiError(0, 'preview_pdf_failed', t('preview.file.failed')))
          setLoading(false)
        }
      }
    })()
    return () => {
      cancelled = true
      controller.abort()
      abortRef.current = null
      loadingTaskRef.current?.destroy?.()
      loadingTaskRef.current = null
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
  if (error) return <div className="size-full overflow-auto p-4"><ErrorBlock error={error} onRetry={() => { ticket.reload(); setReloadKey(value => value + 1) }} /></div>
  return <div ref={containerRef} className="size-full overflow-auto bg-muted/30 p-4">
    <canvas ref={canvasRef} className="mx-auto block bg-white shadow-sm" aria-label={t('preview.pdf.canvasAria', { title: work.title })} />
  </div>
}
