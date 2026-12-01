import { Download, FileText } from 'lucide-react'
import { useState } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { VersionFile, VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'

function formatBytes(size: number, unknown: string): string {
  if (!Number.isFinite(size) || size < 0) return unknown
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`
}

/**
 * 确定性 tarball 下载：锁定精确版本，不使用 latest/next（§6.2）。
 * 仅在作品有稳定包名时显示；没有包名时不伪造下载入口。
 */
export function PackageDownloadButton({ work, version, className }: { work: WorkCard; version: VersionView; className?: string }) {
  const { t, language } = useI18n()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  if (!work.packageName || (!work.allowDownload && !work.capabilities.canEdit)) return null
  async function download() {
    if (!work.packageName) return
    setPending(true)
    setError(null)
    try {
      const ticket = await api.packageDist(work.packageName, version.semver)
      window.location.assign(ticket.url)
    } catch (cause) {
      setError(localizeApiErrorMessage(cause, language) || t('files.downloadFailed'))
    } finally {
      setPending(false)
    }
  }
  return <div className="grid gap-1">
    <Button type="button" variant="outline" size="sm" className={className} disabled={pending} onClick={() => void download()}>
      <Download data-icon="inline-start" aria-hidden="true" />{pending ? t('files.downloadPending') : t('files.downloadAll')}
    </Button>
    {error ? <p role="alert" className="text-xs text-destructive">{error}</p> : null}
  </div>
}

export function WorkFiles({ work, version, download = false }: { work: WorkCard; version: VersionView; download?: boolean }) {
  const { t } = useI18n()
  if (!version.files.length) return <p className="text-sm text-muted-foreground">{t('files.empty')}</p>
  return <div className="grid min-w-0 gap-3">
    <ul className="grid min-w-0 gap-2">
      {version.files.map(file => <FileRow key={file.path} work={work} version={version} file={file} />)}
    </ul>
    {download ? <PackageDownloadButton work={work} version={version} className="justify-self-start" /> : null}
  </div>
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
