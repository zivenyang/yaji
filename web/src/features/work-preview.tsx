import { useEffect, useState } from 'react'
import type { VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'
import { MarkdownModeToggle, type MarkdownMode } from './markdown-mode-toggle'
import { PdfControls, type PdfViewerController, type PdfViewerState } from './pdf-controls'
import { PreviewContent } from './preview-content'
import { describePreview } from '@/lib/preview-descriptor'

const initialPdfState: PdfViewerState = { page: 1, pages: 0, scale: 1.1, loading: true, error: null }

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

  if (descriptor.kind === 'web') return <div className="work-viewer">
    <div className="web-viewport"><PreviewContent work={work} version={version} descriptor={descriptor} /></div>
  </div>

  if (descriptor.kind === 'pdf') return <div className="work-viewer">
    <div className="flex h-[70vh] min-h-80 flex-col bg-muted/30">
      <div className="flex shrink-0 items-center justify-between gap-3 border-b bg-background px-3 py-2">
        <span className="font-mono text-[10px] uppercase tracking-wide text-muted-foreground">PDF</span>
        <PdfControls state={pdfState} controller={pdfController} variant="inline" />
      </div>
      <div className="min-h-0 flex-1"><PreviewContent work={work} version={version} descriptor={descriptor} onPdfState={setPdfState} onPdfController={setPdfController} /></div>
    </div>
  </div>

  if (descriptor.kind === 'markdown') return <div className="work-viewer">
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
  </div>

  if (descriptor.kind === 'document') return <div className="work-viewer">
    <div className="flex max-h-[72vh] justify-center overflow-auto bg-muted/30 p-4 sm:p-6">
      <div className="aspect-[4/5] w-full max-w-lg overflow-y-auto rounded-lg border bg-background p-5 shadow-sm sm:p-6">
        <PreviewContent work={work} version={version} descriptor={descriptor} />
      </div>
    </div>
  </div>

  if (descriptor.kind === 'code') return <div className="work-viewer">
    <div className="h-[60vh] min-h-80 bg-muted/30 p-3 sm:p-4"><PreviewContent work={work} version={version} descriptor={descriptor} /></div>
  </div>

  if (descriptor.kind === 'file') return <div className="work-viewer">
    <div className="bg-muted/30 p-3 sm:p-4">
      <div className={cn('overflow-hidden rounded-lg border bg-background', previewAspect(work))}><PreviewContent work={work} version={version} descriptor={descriptor} /></div>
    </div>
  </div>

  return <div className="work-viewer">
    <div className={cn('grid place-items-center bg-muted/30 p-8 text-center text-sm text-muted-foreground', previewAspect(work))}>
      {version.preview?.kind === 'collection' ? t('detail.collection.generated') : version.preview?.kind === 'web' ? t('preview.noImmersiveEntry') : t('preview.none')}
    </div>
  </div>
}
