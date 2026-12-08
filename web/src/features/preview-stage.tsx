import { Link } from '@tanstack/react-router'
import { ExternalLink, Maximize2, Monitor, RefreshCw, Shield } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { NoResults } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'
import { isCodeFilePath, isMarkdownFilePath } from '@/lib/code-highlight'
import type { VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { canOpenImmersivePreview, officeEntryPath, pdfEntryPath, pickDocumentEntry, pickFileEntry } from '@/lib/version-file'
import { cn } from '@/lib/utils'
import { CodeFilePreview } from './code-file-preview'
import { DocumentPreview, FileEntryPreview, PdfFrame, TicketFrame } from './preview-sample'

export function PreviewStage({ work, version, selectedFile, reloadKey, onReload }: {
  work: WorkCard
  version: VersionView
  selectedFile: string
  reloadKey: number
  onReload: () => void
}) {
  const { t } = useI18n()
  const stageRef = useRef<HTMLDivElement>(null)
  const canWeb = canOpenImmersivePreview(version)
  const canPdf = !!pdfEntryPath(version) || !!officeEntryPath(version)
  const documentKind = version.preview?.kind === 'document' || version.preview?.kind === 'collection'
  const fileKind = version.preview?.kind === 'file'
  const entry = work.kind === 'prompt' ? pickFileEntry(version) : pickDocumentEntry(version)
  const activePath = selectedFile || entry
  const activeIsCode = isCodeFilePath(activePath)
  const activeIsMarkdown = isMarkdownFilePath(activePath)
  const [markdownMode, setMarkdownMode] = useState<'preview' | 'source'>('preview')
  useEffect(() => { setMarkdownMode('preview') }, [version.id, activePath])
  const ratio = canWeb ? t('preview.modal.adaptive') : canPdf ? 'PDF' : activeIsCode ? 'CODE' : activeIsMarkdown ? 'MD' : work.kind === 'prompt' ? 'Markdown' : 'A4'

  function toggleFullscreen() {
    if (document.fullscreenElement) { void document.exitFullscreen?.(); return }
    void stageRef.current?.requestFullscreen?.()
  }

  let content: ReactNode
  if (canWeb) content = <TicketFrame key={reloadKey} work={work} version={version} />
  else if (canPdf) content = <PdfFrame key={reloadKey} work={work} version={version} />
  else if (activeIsMarkdown && markdownMode === 'source') content = <div className="h-full min-h-0 overflow-hidden bg-muted/30 p-2.5 pb-16 sm:p-3 sm:pb-16"><CodeFilePreview work={work} version={version} path={activePath} fill languageLabel="MD" /></div>
  else if (activeIsCode) content = <div className="h-full min-h-0 overflow-hidden bg-muted/30 p-2.5 pb-16 sm:p-3 sm:pb-16"><CodeFilePreview work={work} version={version} path={activePath} fill /></div>
  else if (documentKind || work.kind === 'prompt') content = <div className="h-full overflow-auto bg-muted/30 px-4 py-4 pb-20 sm:px-12">
    <div className="mx-auto min-h-full w-full max-w-3xl rounded-lg border bg-background p-5 shadow-sm sm:p-8">
      {activePath ? <DocumentPreview work={work} version={version} entryPath={activePath} /> : <p className="text-sm text-muted-foreground">{t('preview.modal.entryMissing')}</p>}
    </div>
  </div>
  else if (fileKind) content = <div className="h-full overflow-auto bg-muted/30 px-4 py-4 pb-20 sm:px-12">
    <div className="mx-auto h-full min-h-80 w-full max-w-3xl overflow-hidden rounded-lg border bg-background p-4 shadow-sm sm:p-6">
      {activePath ? <FileEntryPreview work={work} version={version} entryPath={activePath} /> : <p className="text-sm text-muted-foreground">{t('preview.modal.entryMissing')}</p>}
    </div>
  </div>
  else content = <div className="grid h-full place-items-center p-6"><NoResults title={t('preview.modal.noPreview')} detail={t('preview.modal.entryMissing')} /></div>

  return <div ref={stageRef} className="relative min-h-0 min-w-0 overflow-hidden bg-muted/40">
    <div key={`${reloadKey}:${activePath}`} className="size-full">{content}</div>
    <div className="absolute bottom-3 left-1/2 z-20 flex max-w-[calc(100%-1.5rem)] -translate-x-1/2 items-center gap-1 rounded-xl border border-background/15 bg-foreground/75 px-1.5 py-1 text-background shadow-lg backdrop-blur-md">
      <span className="inline-flex h-6 items-center gap-1 rounded-md bg-background/15 px-1.5 font-mono text-[10px]"><Monitor className="size-3" aria-hidden="true" /><span className="max-[20rem]:hidden">{ratio}</span></span>
      <span className="inline-flex h-6 items-center gap-1 rounded-md bg-background/15 px-1.5 font-mono text-[10px] max-sm:hidden"><Shield className="size-3" aria-hidden="true" />{t('preview.modal.sandbox')}</span>
      {activeIsMarkdown ? <div className="flex items-center rounded-md bg-background/15 p-0.5" role="group" aria-label={t('preview.markdown.mode')}>
        <button type="button" className={cn('rounded px-1.5 py-0.5 text-[10px] transition-colors', markdownMode === 'preview' ? 'bg-background text-foreground' : 'text-background/75 hover:text-background')} aria-pressed={markdownMode === 'preview'} onClick={() => setMarkdownMode('preview')}>{t('preview.markdown.preview')}</button>
        <button type="button" className={cn('rounded px-1.5 py-0.5 text-[10px] transition-colors', markdownMode === 'source' ? 'bg-background text-foreground' : 'text-background/75 hover:text-background')} aria-pressed={markdownMode === 'source'} onClick={() => setMarkdownMode('source')}>{t('preview.markdown.source')}</button>
      </div> : null}
      <Separator orientation="vertical" className="mx-1 h-4 bg-background/20" />
      <Button type="button" size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background" title={t('preview.modal.reload')} aria-label={t('preview.modal.reload')} onClick={onReload}><RefreshCw aria-hidden="true" /></Button>
      <Button type="button" size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background" title={t('preview.modal.fullscreen')} aria-label={t('preview.modal.fullscreen')} onClick={toggleFullscreen}><Maximize2 aria-hidden="true" /></Button>
      {canWeb ? <Button asChild size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background">
        <Link to="/preview/$workId" params={{ workId: work.id }} search={{ version: version.id }} target="_blank" rel="noopener noreferrer" title={t('preview.openNewWindow')} aria-label={t('preview.openNewWindow')}><ExternalLink aria-hidden="true" /></Link>
      </Button> : null}
    </div>
  </div>
}

