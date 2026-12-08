import type { VersionView, WorkCard } from '@/lib/api-types'
import type { PdfViewerController, PdfViewerState } from './pdf-controls'
import { CodeFilePreview } from './code-file-preview'
import { DocumentPreview, FileEntryPreview, PdfFrame, TicketFrame } from './preview-sample'
import type { PreviewDescriptor } from '@/lib/preview-descriptor'
import type { MarkdownMode } from './markdown-mode-toggle'

type Props = {
  work: WorkCard
  version: VersionView
  descriptor: PreviewDescriptor
  markdownMode?: MarkdownMode
  onPdfState?: (state: PdfViewerState) => void
  onPdfController?: (controller: PdfViewerController | null) => void
}

/** Viewer-only rendering; containers own chrome, controls and sizing. */
export function PreviewContent({ work, version, descriptor, markdownMode = 'preview', onPdfState, onPdfController }: Props) {
  switch (descriptor.kind) {
    case 'web': return <TicketFrame work={work} version={version} />
    case 'pdf': return <PdfFrame work={work} version={version} onState={onPdfState} onController={onPdfController} />
    case 'markdown': return markdownMode === 'source'
      ? <CodeFilePreview work={work} version={version} path={descriptor.path} fill languageLabel="MD" />
      : <DocumentPreview work={work} version={version} entryPath={descriptor.path} />
    case 'document': return <DocumentPreview work={work} version={version} entryPath={descriptor.path} />
    case 'code': return <CodeFilePreview work={work} version={version} path={descriptor.path} fill />
    case 'file': return <FileEntryPreview work={work} version={version} entryPath={descriptor.path} />
    default: return null
  }
}
