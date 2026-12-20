import { useState } from 'react'
import { usesNativePreview, type ExperienceProps } from '@/lib/experience'
import { useI18n } from '@/lib/i18n-context'
import { canOpenImmersivePreview } from '@/lib/version-file'
import { Experience } from './experience'
import { PdfControls, type PdfViewerController, type PdfViewerState } from './pdf-controls'
import { PdfFrame, TicketFrame } from './preview-sample'

export function PreviewStage(props: ExperienceProps) {
  return (
    <Experience key={props.version.id} {...props}>
      {usesNativePreview(props.version, props.selectedFile) ? <MediaStage {...props} /> : null}
    </Experience>
  )
}

// Native previews stay ticket-backed. They are only mounted while visible.
function MediaStage({ work, version }: ExperienceProps) {
  const { t } = useI18n()
  const [state, setState] = useState<PdfViewerState>({ page: 1, pages: 0, scale: 1.1, loading: true, error: null })
  const [controller, setController] = useState<PdfViewerController | null>(null)
  const web = version.preview?.kind === 'web'
  if (web && !canOpenImmersivePreview(version)) return <div className="exp-empty">{t('preview.noImmersiveEntry')}</div>
  const content = web ? (
    <TicketFrame work={work} version={version} />
  ) : (
    <PdfFrame work={work} version={version} onState={setState} onController={setController} />
  )
  return (
    <div className="work-viewer">
      {web ? (
        <div className="web-viewport">{content}</div>
      ) : (
        <div className="flex h-full min-h-0 flex-col bg-muted/30">
          <div className="flex flex-wrap items-center justify-between gap-3 border-b bg-background px-3 py-2">
            <span className="font-mono text-xs text-muted-foreground">PDF</span>
            <PdfControls state={state} controller={controller} />
          </div>
          <div className="min-h-0 flex-1">{content}</div>
        </div>
      )}
    </div>
  )
}
