import { FileText } from 'lucide-react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import type { VersionFile, VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'

function formatBytes(size: number, unknown: string): string {
  if (!Number.isFinite(size) || size < 0) return unknown
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`
}

export function WorkFiles({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  if (!version.files.length) return <p className="text-sm text-muted-foreground">{t('files.empty')}</p>
  return <ul className="grid min-w-0 gap-2">
    {version.files.map(file => <FileRow key={file.path} work={work} version={version} file={file} />)}
  </ul>
}

function FileRow({ work, version, file }: { work: WorkCard; version: VersionView; file: VersionFile }) {
  const { t } = useI18n()
  return <li className="min-w-0">
    <Dialog>
      <DialogTrigger asChild>
        <Button type="button" variant="outline" size="sm" className="h-auto min-h-9 w-full justify-start py-1.5 text-left whitespace-normal" aria-label={t('files.previewAria', { path: file.path })}>
          <FileText data-icon="inline-start" aria-hidden="true" />
          <code className="min-w-0 flex-1 wrap-anywhere">{file.path}</code>
          <span className="shrink-0 text-xs text-muted-foreground">{formatBytes(file.size, t('files.unknownSize'))} · {t('files.view')}</span>
        </Button>
      </DialogTrigger>
      <DialogContent showCloseButton={false} className="max-h-[calc(100dvh-2rem)] min-w-0 grid-rows-[auto_minmax(0,1fr)_auto] gap-3 sm:max-w-3xl">
        <DialogHeader className="min-w-0">
          <DialogTitle className="wrap-anywhere">{file.path}</DialogTitle>
          <DialogDescription>{version.id} · {version.semver} · {formatBytes(file.size, t('files.unknownSize'))} · {t('files.readonlyNote')}</DialogDescription>
        </DialogHeader>
        <FileContent work={work} version={version} file={file} />
        <DialogFooter className="flex-wrap items-center justify-between gap-2">
          <p className="text-xs text-muted-foreground wrap-anywhere">sha256: {file.sha256 || t('files.shaMissing')}</p>
          <DialogClose asChild><Button type="button" variant="outline">{t('common.close')}</Button></DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </li>
}

function FileContent({ work, version, file }: { work: WorkCard; version: VersionView; file: VersionFile }) {
  const { t } = useI18n()
  const query = useApiQuery(['file', work.id, version.id, file.path], () => api.getFile(work.id, version.id, file.path))
  if (query.loading) return <LoadingBlock label={t('files.loading')} />
  if (query.error) return <ErrorBlock error={query.error} title={t('files.loadFailed')} onRetry={query.reload} />
  const text = query.data ?? ''
  return <pre tabIndex={0} aria-label={t('files.contentAria')} className="min-h-0 min-w-0 overflow-auto rounded-md bg-muted p-3 text-sm whitespace-pre-wrap wrap-anywhere"><code>{text || t('common.emptyFile')}</code></pre>
}
