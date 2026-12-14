import { Example } from './showcase'
import { Link } from '@tanstack/react-router'
import { ExternalLink, Maximize2, Monitor, RefreshCw, Shield } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { NoResults } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'
import type { VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { MarkdownModeToggle, type MarkdownMode } from './markdown-mode-toggle'
import { PdfControls, type PdfViewerController, type PdfViewerState } from './pdf-controls'
import { PreviewContent } from './preview-content'
import { describePreview } from '@/lib/preview-descriptor'

const initialPdfState: PdfViewerState = { page: 1, pages: 0, scale: 1.1, loading: true, error: null }

export function PreviewStage({ work, version, selectedFile, reloadKey, onReload, exampleIndex, onExample }: {
  exampleIndex: number
  onExample: (index: number) => void
  work: WorkCard
  version: VersionView
  selectedFile: string
  reloadKey: number
  onReload: () => void
}) {
  const { t } = useI18n()
  const stageRef = useRef<HTMLDivElement>(null)
  const descriptor = describePreview(work, version, selectedFile)
  const activePath = descriptor.path
  const canWeb = descriptor.kind === 'web'
  const canPdf = descriptor.kind === 'pdf'
  const activeIsMarkdown = descriptor.kind === 'markdown'
  const activeIsCode = descriptor.kind === 'code'
  const [markdownMode, setMarkdownMode] = useState<MarkdownMode>('preview')
  const [pdfState, setPdfState] = useState<PdfViewerState>(initialPdfState)
  const [pdfController, setPdfController] = useState<PdfViewerController | null>(null)
  useEffect(() => { setMarkdownMode('preview') }, [version.id, activePath])
  useEffect(() => { setPdfState(initialPdfState); setPdfController(null) }, [version.id, reloadKey])
  const ratio = canWeb ? t('preview.modal.adaptive') : canPdf ? 'PDF' : activeIsMarkdown ? 'MD' : activeIsCode ? 'CODE' : descriptor.kind === 'document' ? 'Markdown' : 'A4'

  function toggleFullscreen() {
    if (document.fullscreenElement) { void document.exitFullscreen?.(); return }
    void stageRef.current?.requestFullscreen?.()
  }

  if (!selectedFile && version.showcase?.examples?.length) {
    return <div className="grid min-h-0 min-w-0 items-center overflow-auto bg-muted/40 p-4 sm:p-10"><Example key={version.id} sample={version.showcase} index={exampleIndex} onSelect={onExample} /></div>
  }

  let content: ReactNode
  if (canWeb) content = <PreviewContent work={work} version={version} descriptor={descriptor} />
  else if (canPdf) content = <PreviewContent work={work} version={version} descriptor={descriptor} onPdfState={setPdfState} onPdfController={setPdfController} />
  else if (activeIsMarkdown && markdownMode === 'source') content = <div className="h-full min-h-0 overflow-hidden bg-muted/30 p-2.5 pb-16 sm:p-3 sm:pb-16"><PreviewContent work={work} version={version} descriptor={descriptor} markdownMode="source" /></div>
  else if (activeIsCode) content = <div className="h-full min-h-0 overflow-hidden bg-muted/30 p-2.5 pb-16 sm:p-3 sm:pb-16"><PreviewContent work={work} version={version} descriptor={descriptor} /></div>
  else if (descriptor.kind === 'markdown' || descriptor.kind === 'document') content = <div className="h-full overflow-auto bg-muted/30 px-4 py-4 pb-20 sm:px-12">
    <div className="mx-auto min-h-full w-full max-w-3xl rounded-lg border bg-background p-5 shadow-sm sm:p-8">
      {activePath ? <PreviewContent work={work} version={version} descriptor={descriptor} markdownMode={markdownMode} /> : <p className="text-sm text-muted-foreground">{t('preview.modal.entryMissing')}</p>}
    </div>
  </div>
  else if (descriptor.kind === 'file') content = <div className="h-full overflow-auto bg-muted/30 px-4 py-4 pb-20 sm:px-12">
    <div className="mx-auto h-full min-h-80 w-full max-w-3xl overflow-hidden rounded-lg border bg-background p-4 shadow-sm sm:p-6">
      <PreviewContent work={work} version={version} descriptor={descriptor} />
    </div>
  </div>
  else content = <div className="grid h-full place-items-center p-6"><NoResults title={t('preview.modal.noPreview')} detail={t('preview.modal.entryMissing')} /></div>

  return <div ref={stageRef} className="relative min-h-0 min-w-0 overflow-hidden bg-muted/40">
    <div key={`${reloadKey}:${activePath}:${descriptor.kind}`} className="size-full">{content}</div>
    <div className="absolute bottom-3 left-1/2 z-20 flex max-w-[calc(100%-1.5rem)] -translate-x-1/2 items-center gap-1 rounded-xl border border-background/15 bg-foreground/75 px-1.5 py-1 text-background shadow-lg backdrop-blur-md">
      <span className="inline-flex h-6 items-center gap-1 rounded-md bg-background/15 px-1.5 font-mono text-[10px]"><Monitor className="size-3" aria-hidden="true" /><span className="max-[20rem]:hidden">{ratio}</span></span>
      <span className="inline-flex h-6 items-center gap-1 rounded-md bg-background/15 px-1.5 font-mono text-[10px] max-sm:hidden"><Shield className="size-3" aria-hidden="true" />{t('preview.modal.sandbox')}</span>
      {activeIsMarkdown ? <MarkdownModeToggle mode={markdownMode} onChange={setMarkdownMode} variant="dock" /> : null}
      {canPdf && pdfController && pdfState.pages > 0 ? <>
        <Separator orientation="vertical" className="mx-1 h-4 bg-background/20" />
        <PdfControls state={pdfState} controller={pdfController} variant="dock" />
      </> : null}
      <Separator orientation="vertical" className="mx-1 h-4 bg-background/20" />
      <Button type="button" size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background" title={t('preview.modal.reload')} aria-label={t('preview.modal.reload')} onClick={onReload}><RefreshCw aria-hidden="true" /></Button>
      <Button type="button" size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background" title={t('preview.modal.fullscreen')} aria-label={t('preview.modal.fullscreen')} onClick={toggleFullscreen}><Maximize2 aria-hidden="true" /></Button>
      {canWeb ? <Button asChild size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background">
        <Link to="/preview/$workId" params={{ workId: work.id }} search={{ version: version.id }} target="_blank" rel="noopener noreferrer" title={t('preview.openNewWindow')} aria-label={t('preview.openNewWindow')}><ExternalLink aria-hidden="true" /></Link>
      </Button> : null}
    </div>
  </div>
}
