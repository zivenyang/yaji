import { FileText } from 'lucide-react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import type { VersionFile, VersionView, WorkCard } from '@/lib/api-types'
import { useApiQuery } from '@/lib/use-api'

function formatBytes(size: number): string {
  if (!Number.isFinite(size) || size < 0) return '大小未知'
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`
}

export function WorkFiles({ work, version }: { work: WorkCard; version: VersionView }) {
  if (!version.files.length) return <p className="text-sm text-muted-foreground">此版本没有可检查的文件清单。</p>
  return <ul className="grid min-w-0 gap-2">
    {version.files.map(file => <FileRow key={file.path} work={work} version={version} file={file} />)}
  </ul>
}

function FileRow({ work, version, file }: { work: WorkCard; version: VersionView; file: VersionFile }) {
  return <li className="min-w-0">
    <Dialog>
      <DialogTrigger asChild>
        <Button type="button" variant="outline" size="sm" className="h-auto min-h-9 w-full justify-start py-1.5 text-left whitespace-normal" aria-label={`预览文件：${file.path}`}>
          <FileText data-icon="inline-start" aria-hidden="true" />
          <code className="min-w-0 flex-1 wrap-anywhere">{file.path}</code>
          <span className="shrink-0 text-xs text-muted-foreground">{formatBytes(file.size)} · 查看</span>
        </Button>
      </DialogTrigger>
      <DialogContent showCloseButton={false} className="max-h-[calc(100dvh-2rem)] min-w-0 grid-rows-[auto_minmax(0,1fr)_auto] gap-3 sm:max-w-3xl">
        <DialogHeader className="min-w-0">
          <DialogTitle className="wrap-anywhere">{file.path}</DialogTitle>
          <DialogDescription>{version.id} · {version.semver} · {formatBytes(file.size)} · 只读文本，HTML/脚本不会执行</DialogDescription>
        </DialogHeader>
        <FileContent work={work} version={version} file={file} />
        <DialogFooter className="flex-wrap items-center justify-between gap-2">
          <p className="text-xs text-muted-foreground wrap-anywhere">sha256: {file.sha256 || '未提供'}</p>
          <DialogClose asChild><Button type="button" variant="outline">关闭</Button></DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </li>
}

function FileContent({ work, version, file }: { work: WorkCard; version: VersionView; file: VersionFile }) {
  const query = useApiQuery(['file', work.id, version.id, file.path], () => api.getFile(work.id, version.id, file.path))
  if (query.loading) return <LoadingBlock label="正在读取只读文件内容…" />
  if (query.error) return <ErrorBlock error={query.error} title="无法读取该文件" onRetry={query.reload} />
  const text = query.data ?? ''
  return <pre tabIndex={0} aria-label="文件内容" className="min-h-0 min-w-0 overflow-auto rounded-md bg-muted p-3 text-sm whitespace-pre-wrap wrap-anywhere"><code>{text || '（空文件）'}</code></pre>
}
