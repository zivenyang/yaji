import { Link } from '@tanstack/react-router'
import { ExternalLink, Maximize2, RefreshCw } from 'lucide-react'
import { useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { hasNativeViewer, type ExperienceProps } from '@/lib/experience'
import { useI18n } from '@/lib/i18n-context'
import { canOpenImmersivePreview } from '@/lib/version-file'
import { Experience } from './experience'
import { PdfControls, type PdfViewerController, type PdfViewerState } from './pdf-controls'
import { PdfFrame, TicketFrame } from './preview-sample'

type Props = ExperienceProps & { modal?: boolean }

export function PreviewStage(props: Props) {
  return (
    <Experience key={props.version.id} {...props}>
      {hasNativeViewer(props.version) ? <MediaStage {...props} /> : null}
    </Experience>
  )
}

// Native previews stay ticket-backed. They are only mounted while visible.
function MediaStage({ work, version, modal }: Props) {
  const { t } = useI18n()
  const ref = useRef<HTMLDivElement>(null)
  const [reload, setReload] = useState(0)
  const [state, setState] = useState<PdfViewerState>({ page: 1, pages: 0, scale: 1.1, loading: true, error: null })
  const [controller, setController] = useState<PdfViewerController | null>(null)
  const web = version.preview?.kind === 'web'
  if (web && !canOpenImmersivePreview(version)) return <div className="exp-empty">{t('preview.noImmersiveEntry')}</div>
  const content = web ? (
    <TicketFrame work={work} version={version} />
  ) : (
    <PdfFrame work={work} version={version} onState={setState} onController={setController} />
  )
  if (!modal)
    return (
      <div className="work-viewer">
        {web ? (
          <div className="web-viewport">{content}</div>
        ) : (
          <div className="flex h-[70vh] min-h-80 flex-col bg-muted/30">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b bg-background px-3 py-2">
              <span className="font-mono text-xs text-muted-foreground">PDF</span>
              <PdfControls state={state} controller={controller} variant="inline" />
            </div>
            <div className="min-h-0 flex-1">{content}</div>
          </div>
        )}
      </div>
    )
  return (
    <div ref={ref} className="relative size-full min-h-0 min-w-0 overflow-hidden bg-muted/40">
      <div key={reload} className="size-full">
        {content}
      </div>
      <div className="absolute bottom-3 left-1/2 flex max-w-[calc(100%-1.5rem)] -translate-x-1/2 items-center gap-1 rounded-xl border border-background/15 bg-foreground/75 px-1.5 py-1 text-background shadow-lg backdrop-blur-md">
        {!web && controller && state.pages > 0 && <PdfControls state={state} controller={controller} variant="dock" />}
        <Button
          type="button"
          size="icon-xs"
          variant="ghost"
          aria-label={t('preview.modal.reload')}
          onClick={() => setReload((v) => v + 1)}
        >
          <RefreshCw />
        </Button>
        {document.fullscreenEnabled && (
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('preview.modal.fullscreen')}
            onClick={() => {
              if (document.fullscreenElement) void document.exitFullscreen()
              else void ref.current?.requestFullscreen().catch(() => {})
            }}
          >
            <Maximize2 />
          </Button>
        )}
        {web && (
          <Button asChild size="icon-xs" variant="ghost">
            <Link
              to="/preview/$workId"
              params={{ workId: work.id }}
              search={{ version: version.id }}
              target="_blank"
              rel="noopener noreferrer"
              aria-label={t('preview.openNewWindow')}
            >
              <ExternalLink />
            </Link>
          </Button>
        )}
      </div>
    </div>
  )
}
