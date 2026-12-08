import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'

export type MarkdownMode = 'preview' | 'source'

/** Shared preview/source switch; dock variant sits on the dark floating toolbar. */
export function MarkdownModeToggle({ mode, onChange, variant = 'inline', className }: {
  mode: MarkdownMode
  onChange: (mode: MarkdownMode) => void
  variant?: 'dock' | 'inline'
  className?: string
}) {
  const { t } = useI18n()
  const dock = variant === 'dock'
  return <div className={cn('flex items-center rounded-md p-0.5', dock ? 'bg-background/15' : 'border bg-background', className)} role="group" aria-label={t('preview.markdown.mode')}>
    <button type="button" className={cn('rounded px-1.5 py-0.5 text-[10px] transition-colors', mode === 'preview' ? (dock ? 'bg-background text-foreground' : 'bg-primary text-primary-foreground') : (dock ? 'text-background/75 hover:text-background' : 'text-muted-foreground hover:text-foreground'))} aria-pressed={mode === 'preview'} onClick={() => onChange('preview')}>{t('preview.markdown.preview')}</button>
    <button type="button" className={cn('rounded px-1.5 py-0.5 text-[10px] transition-colors', mode === 'source' ? (dock ? 'bg-background text-foreground' : 'bg-primary text-primary-foreground') : (dock ? 'text-background/75 hover:text-background' : 'text-muted-foreground hover:text-foreground'))} aria-pressed={mode === 'source'} onClick={() => onChange('source')}>{t('preview.markdown.source')}</button>
  </div>
}
