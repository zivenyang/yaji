import { ChevronLeft, ChevronRight, Minus, Plus, Scan } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'

export type PdfViewerState = { page: number; pages: number; scale: number; loading: boolean; error: unknown }

export type PdfViewerController = {
  prev: () => void
  next: () => void
  zoomIn: () => void
  zoomOut: () => void
  fit: () => void
}

/** Page/zoom controls shared by the modal dock and the work-detail preview. */
export function PdfControls({ state, controller, variant = 'inline', className }: {
  state: PdfViewerState
  controller: PdfViewerController | null
  variant?: 'dock' | 'inline'
  className?: string
}) {
  const { t } = useI18n()
  if (!controller || state.pages <= 0) return null
  const dock = variant === 'dock'
  const buttonClass = dock ? 'text-background hover:bg-background/15 hover:text-background' : undefined
  return <div role="group" aria-label="PDF" className={cn('flex items-center gap-0.5', className)}>
    <Button type="button" size={dock ? 'icon-xs' : 'icon-sm'} variant={dock ? 'ghost' : 'outline'} className={buttonClass} title={t('preview.pdf.previous')} aria-label={t('preview.pdf.previous')} disabled={state.page <= 1} onClick={controller.prev}><ChevronLeft aria-hidden="true" /></Button>
    <span className={cn('px-0.5 text-center font-mono text-[10px]', dock ? 'text-background' : 'min-w-10 text-muted-foreground')} aria-label={t('preview.pdf.page', { page: state.page, pages: state.pages })}>{state.page}/{state.pages}</span>
    <Button type="button" size={dock ? 'icon-xs' : 'icon-sm'} variant={dock ? 'ghost' : 'outline'} className={buttonClass} title={t('preview.pdf.next')} aria-label={t('preview.pdf.next')} disabled={state.page >= state.pages} onClick={controller.next}><ChevronRight aria-hidden="true" /></Button>
    <Button type="button" size={dock ? 'icon-xs' : 'icon-sm'} variant={dock ? 'ghost' : 'outline'} className={buttonClass} title={t('preview.pdf.zoomOut')} aria-label={t('preview.pdf.zoomOut')} onClick={controller.zoomOut}><Minus aria-hidden="true" /></Button>
    <span className={cn('hidden w-8 text-center font-mono text-[10px] min-[20rem]:inline', dock ? 'text-background' : 'text-muted-foreground')}>{Math.round(state.scale * 100)}%</span>
    <Button type="button" size={dock ? 'icon-xs' : 'icon-sm'} variant={dock ? 'ghost' : 'outline'} className={buttonClass} title={t('preview.pdf.zoomIn')} aria-label={t('preview.pdf.zoomIn')} onClick={controller.zoomIn}><Plus aria-hidden="true" /></Button>
    <Button type="button" size={dock ? 'icon-xs' : 'icon-sm'} variant={dock ? 'ghost' : 'outline'} className={buttonClass} title={t('preview.pdf.fit')} aria-label={t('preview.pdf.fit')} onClick={() => void controller.fit()}><Scan aria-hidden="true" /></Button>
  </div>
}
