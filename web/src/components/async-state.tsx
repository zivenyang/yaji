import { AlertCircle, Loader2 } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { toApiError, type ApiError } from '@/lib/api'
import { cn } from '@/lib/utils'

export function LoadingBlock({ label = '正在读取服务端数据…', className }: { label?: string; className?: string }) {
  return <div role="status" className={cn('flex items-center gap-2 rounded-md border bg-muted/30 p-4 text-sm text-muted-foreground', className)}>
    <Loader2 className="size-4 shrink-0 animate-spin" aria-hidden="true" />{label}
  </div>
}

export function ErrorBlock({ error, title = '读取失败', onRetry, className }: {
  error: ApiError | Error | null
  title?: string
  onRetry?: () => void
  className?: string
}) {
  if (!error) return null
  const failure = toApiError(error)
  return <Alert variant="destructive" className={className}>
    <AlertCircle aria-hidden="true" />
    <AlertTitle>{title}</AlertTitle>
    <AlertDescription className="grid gap-2">
      <p className="wrap-break-word">{failure.message}</p>
      {failure.code ? <p className="text-xs opacity-80">错误代码：{failure.code}{failure.operationId ? ` · 操作编号：${failure.operationId}` : ''}</p> : null}
      {onRetry ? <Button type="button" size="sm" variant="outline" className="justify-self-start" onClick={onRetry}>重试</Button> : null}
    </AlertDescription>
  </Alert>
}

export function ErrorDetails({ error }: { error: ApiError | null }) {
  if (!error || !error.details || !Object.keys(error.details).length) return null
  return <pre className="overflow-auto rounded-md bg-muted p-3 text-xs whitespace-pre-wrap wrap-anywhere" aria-label="错误详情">{JSON.stringify(error.details, null, 2)}</pre>
}

export function ActionStatus({ message, error, className }: {
  message?: string | null
  error?: ApiError | Error | null
  className?: string
}) {
  if (error) return <p role="alert" className={cn('text-sm text-destructive wrap-break-word', className)}>{toApiError(error).message}</p>
  if (!message) return null
  return <p role="status" className={cn('text-sm text-muted-foreground wrap-break-word', className)}>{message}</p>
}

/** Compact form-level error used by auth and admin dialogs. */
export function FormError({ message }: { message: string | null }) {
  if (!message) return null
  return <p role="alert" className="text-sm text-destructive wrap-break-word">{message}</p>
}
