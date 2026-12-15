import { AlertCircle, Loader2 } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { toApiError, type ApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'

export function LoadingBlock({ label, className }: { label?: string; className?: string }) {
  const { t } = useI18n()
  return <div role="status" className={cn('flex items-center gap-2 rounded-md border bg-muted/30 p-4 text-sm text-muted-foreground', className)}>
    <Loader2 className="size-4 shrink-0 animate-spin" aria-hidden="true" />{label ?? t('common.loadingDefault')}
  </div>
}

export function ErrorReference({ error }: { error: ApiError }) {
  const { t } = useI18n()
  if (!error.code) return null
  return <details className="text-xs text-muted-foreground">
    <summary className="cursor-pointer">{t('common.errorDetails')}</summary>
    <p className="mt-1 wrap-anywhere">{t('common.errorCode', { code: error.code })}{error.operationId ? ` · ${t('common.operationId', { id: error.operationId })}` : ''}</p>
  </details>
}

export function ErrorBlock({ error, title, onRetry, className }: {
  error: ApiError | Error | null
  title?: string
  onRetry?: () => void
  className?: string
}) {
  const { t, language } = useI18n()
  if (!error) return null
  const failure = toApiError(error)
  return <Alert variant="destructive" className={className}>
    <AlertCircle aria-hidden="true" />
    <AlertTitle>{title ?? t('common.loadFailed')}</AlertTitle>
    <AlertDescription className="grid gap-2">
      <p className="wrap-break-word">{localizeApiErrorMessage(failure, language)}</p>
      <ErrorReference error={failure} />
      {onRetry ? <Button type="button" size="sm" variant="outline" className="justify-self-start" onClick={onRetry}>{t('common.retry')}</Button> : null}
    </AlertDescription>
  </Alert>
}

export function ErrorDetails({ error }: { error: ApiError | null }) {
  const { t } = useI18n()
  if (!error || !error.details || !Object.keys(error.details).length) return null
  return <pre className="overflow-auto rounded-md bg-muted p-3 text-xs whitespace-pre-wrap wrap-anywhere" aria-label={t('common.errorDetails')}>{JSON.stringify(error.details, null, 2)}</pre>
}

export function ActionStatus({ message, error, className }: {
  message?: string | null
  error?: ApiError | Error | null
  className?: string
}) {
  const { language } = useI18n()
  if (error) return <p role="alert" className={cn('text-sm text-destructive wrap-break-word', className)}>{localizeApiErrorMessage(toApiError(error), language)}</p>
  if (!message) return null
  return <p role="status" className={cn('text-sm text-muted-foreground wrap-break-word', className)}>{message}</p>
}

/** Compact form-level error used by auth and admin dialogs. */
export function FormError({ message }: { message: string | null }) {
  if (!message) return null
  return <p role="alert" className="text-sm text-destructive wrap-break-word">{message}</p>
}
