import { Download, FileText } from 'lucide-react'
import { useState } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { CodeBlock } from '@/components/code-block'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import type { VersionFile, VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { packageDistUrl } from '@/lib/package-ref'
import { canReadVersionText } from '@/lib/download-access'
import { requiresPrereleaseConfirmation } from '@/lib/work-actions'
import { useApiQuery } from '@/lib/use-api'
import { readVersionFileText } from '@/lib/version-file'
import { isCodeFilePath, languageForPath } from '@/lib/code-highlight'

function formatBytes(size: number, unknown: string): string {
  if (!Number.isFinite(size) || size < 0) return unknown
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`
}

/**
 * 确定性 tarball 下载：真实 API 为 GET 直接返回 attachment 字节，
 * 不是票据 JSON；锁定精确版本，不使用 latest/next。
 */
export function PackageDownloadButton({ work, version, className, iconOnly = false }: { work: WorkCard; version: VersionView; className?: string; iconOnly?: boolean }) {
  const { t } = useI18n()
  const [confirmOpen, setConfirmOpen] = useState(false)
  const url = work.packageName ? packageDistUrl(work.packageName, version.semver) : ''
  if (!url || (!work.allowDownload && !work.capabilities.canEdit)) return null
  const prerelease = requiresPrereleaseConfirmation(version)
  return <>
    {iconOnly
      ? <Button asChild variant="outline" size="icon" className={className}>
        <a href={url} download={url.split('/').at(-1) ?? true} aria-label={t('files.downloadAll')} title={t('files.downloadAll')} onClick={event => {
          if (!prerelease) return
          event.preventDefault()
          setConfirmOpen(true)
        }}>
          <Download aria-hidden="true" /><span className="sr-only">{t('files.downloadAll')}</span>
        </a>
      </Button>
      : <Button asChild variant="outline" size="sm" className={className}>
        <a href={url} download={url.split('/').at(-1) ?? true} onClick={event => {
          if (!prerelease) return
          event.preventDefault()
          setConfirmOpen(true)
        }}>
          <Download data-icon="inline-start" aria-hidden="true" />{t('files.downloadAll')}
        </a>
      </Button>}
    {prerelease ? <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('files.prereleaseConfirmTitle')}</DialogTitle>
          <DialogDescription>{t('files.prereleaseConfirmDetail', { version: version.semver })}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => setConfirmOpen(false)}>{t('common.cancel')}</Button>
          <Button asChild><a href={url} download={url.split('/').at(-1) ?? true} onClick={() => setConfirmOpen(false)}>{t('files.prereleaseConfirmDownload')}</a></Button>
        </DialogFooter>
      </DialogContent>
    </Dialog> : null}
  </>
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
  // 详情响应已带正文时直接只读展示，不触发下载/文件请求；关闭下载时也不进入 403 死路。
  if (typeof file.text === 'string') return <ReadonlyFileText text={file.text} label={t('files.contentAria')} empty={t('common.emptyFile')} path={file.path} />
  if (!canReadVersionText(work)) return <p className="text-sm text-muted-foreground">{t('files.readonlyDownloadDisabled')}</p>
  return <RemoteFileContent work={work} version={version} file={file} />
}

function ReadonlyFileText({ text, label, empty, path }: { text: string; label: string; empty: string; path: string }) {
  if (isCodeFilePath(path)) return <div className="min-h-0 overflow-auto"><CodeBlock code={text || empty} language={languageForPath(path)} title={path} /></div>
  return <pre tabIndex={0} aria-label={label} className="min-h-0 min-w-0 overflow-auto rounded-md bg-muted p-3 text-sm whitespace-pre-wrap wrap-anywhere"><code>{text || empty}</code></pre>
}

function RemoteFileContent({ work, version, file }: { work: WorkCard; version: VersionView; file: VersionFile }) {
  const { t } = useI18n()
  const query = useApiQuery(['file', work.id, version.id, file.path], () => readVersionFileText(work, version, file.path))
  if (query.loading) return <LoadingBlock label={t('files.loading')} />
  if (query.error) return <ErrorBlock error={query.error} title={t('files.loadFailed')} onRetry={query.reload} />
  return <ReadonlyFileText text={query.data ?? ''} label={t('files.contentAria')} empty={t('common.emptyFile')} path={file.path} />
}
