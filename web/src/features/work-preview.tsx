import { useEffect, useState, type ReactNode } from 'react'
import type { VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { workTypeLabel } from '@/lib/labels'
import { cn } from '@/lib/utils'
import { MarkdownModeToggle, type MarkdownMode } from './markdown-mode-toggle'
import { PdfControls, type PdfViewerController, type PdfViewerState } from './pdf-controls'
import { PreviewContent } from './preview-content'
import { describePreview } from '@/lib/preview-descriptor'

const initialPdfState: PdfViewerState = { page: 1, pages: 0, scale: 1.1, loading: true, error: null }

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

function previewAspect(work: WorkCard) {
  if (work.kind === 'site') return 'aspect-[4/3] sm:aspect-video'
  if (work.kind === 'doc') return 'aspect-[4/5]'
  if (work.kind === 'prompt') return 'aspect-[4/3]'
  return 'aspect-[4/3] sm:aspect-[16/10]'
}

/** Inline preview on the work detail page; all viewer kinds use the same descriptor/content core as the modal. */
export function WorkPreview({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  const descriptor = describePreview(work, version)
  const [markdownMode, setMarkdownMode] = useState<MarkdownMode>('preview')
  const [pdfState, setPdfState] = useState<PdfViewerState>(initialPdfState)
  const [pdfController, setPdfController] = useState<PdfViewerController | null>(null)
  useEffect(() => { setMarkdownMode('preview'); setPdfState(initialPdfState); setPdfController(null) }, [version.id, descriptor.path])

  if (descriptor.kind === 'web') return <PreviewFrame work={work} version={version}>
    <div className={cn('bg-muted/30', previewAspect(work))}><PreviewContent work={work} version={version} descriptor={descriptor} /></div>
  </PreviewFrame>

  if (descriptor.kind === 'pdf') return <PreviewFrame work={work} version={version}>
    <div className="flex h-[70vh] min-h-80 flex-col bg-muted/30">
      <div className="flex shrink-0 items-center justify-between gap-3 border-b bg-background px-3 py-2">
        <span className="font-mono text-[10px] uppercase tracking-wide text-muted-foreground">PDF</span>
        <PdfControls state={pdfState} controller={pdfController} variant="inline" />
      </div>
      <div className="min-h-0 flex-1"><PreviewContent work={work} version={version} descriptor={descriptor} onPdfState={setPdfState} onPdfController={setPdfController} /></div>
    </div>
  </PreviewFrame>

  if (descriptor.kind === 'markdown') return <PreviewFrame work={work} version={version}>
    <div className="bg-muted/30 p-3 sm:p-6">
      <div className="mx-auto max-h-[72vh] w-full max-w-3xl overflow-hidden rounded-lg border bg-background shadow-sm">
        <div className="flex items-center justify-between gap-3 border-b px-3 py-2">
          <span className="font-mono text-[10px] uppercase tracking-wide text-muted-foreground">Markdown</span>
          <MarkdownModeToggle mode={markdownMode} onChange={setMarkdownMode} />
        </div>
        {markdownMode === 'source'
          ? <div className="h-[60vh] p-2.5"><PreviewContent work={work} version={version} descriptor={descriptor} markdownMode="source" /></div>
          : <div className="max-h-[60vh] overflow-y-auto p-5 sm:p-8"><PreviewContent work={work} version={version} descriptor={descriptor} /></div>}
      </div>
    </div>
  </PreviewFrame>

  if (descriptor.kind === 'document') return <PreviewFrame work={work} version={version}>
    <div className="flex max-h-[72vh] justify-center overflow-auto bg-muted/30 p-4 sm:p-6">
      <div className="aspect-[4/5] w-full max-w-lg overflow-y-auto rounded-lg border bg-background p-5 shadow-sm sm:p-6">
        <PreviewContent work={work} version={version} descriptor={descriptor} />
      </div>
    </div>
  </PreviewFrame>

  if (descriptor.kind === 'code') return <PreviewFrame work={work} version={version}>
    <div className="h-[60vh] min-h-80 bg-muted/30 p-3 sm:p-4"><PreviewContent work={work} version={version} descriptor={descriptor} /></div>
  </PreviewFrame>

  if (descriptor.kind === 'file') return <PreviewFrame work={work} version={version}>
    <div className="bg-muted/30 p-3 sm:p-4">
      <div className={cn('overflow-hidden rounded-lg border bg-background', previewAspect(work))}><PreviewContent work={work} version={version} descriptor={descriptor} /></div>
    </div>
  </PreviewFrame>

  return <PreviewFrame work={work} version={version}>
    <div className={cn('grid place-items-center bg-muted/30 p-8 text-center text-sm text-muted-foreground', previewAspect(work))}>
      {version.preview?.kind === 'collection' ? t('detail.collection.generated') : version.preview?.kind === 'web' ? t('preview.noImmersiveEntry') : t('preview.none')}
    </div>
  </PreviewFrame>
}
