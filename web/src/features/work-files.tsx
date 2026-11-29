import { FileText } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import type { WorkFile, WorkVersion } from '@/lib/domain'

export function WorkFiles({version}: {version:WorkVersion}) {
  if (!version.files?.length) return <p className="text-sm text-muted-foreground">此版本没有可检查的文件清单。</p>
  return <ul className="grid min-w-0 gap-2">{version.files.map(file=><FileRow key={file.path} file={file} version={version.id} />)}</ul>
}

function FileRow({file,version}: {file:WorkFile;version:string}) {
  return <li className="min-w-0">
    <Dialog>
      <DialogTrigger asChild>
        <Button type="button" variant="outline" size="sm" className="h-auto min-h-9 w-full justify-start py-1.5 text-left whitespace-normal" aria-label={`预览文件：${file.path}`}>
          <FileText data-icon="inline-start" aria-hidden="true" /><code className="min-w-0 flex-1 wrap-anywhere">{file.path}</code><span className="shrink-0 text-xs text-muted-foreground">预览</span>
        </Button>
      </DialogTrigger>
      <DialogContent showCloseButton={false} className="max-h-[calc(100dvh-2rem)] min-w-0 grid-rows-[auto_minmax(0,1fr)_auto] gap-3 sm:max-w-3xl">
        <DialogHeader className="min-w-0"><DialogTitle className="wrap-anywhere">{file.path}</DialogTitle><DialogDescription>{version} · {file.text===undefined?'文件清单记录':'内置样例 · 源文件文本'}</DialogDescription></DialogHeader>
        {file.text===undefined?<p className="overflow-y-auto text-sm text-muted-foreground">此原型只有文件名，没有该文件的可预览内容。</p>
          :<pre tabIndex={0} aria-label="文件内容" className="min-h-0 min-w-0 overflow-auto rounded-md bg-muted p-3 text-sm whitespace-pre-wrap wrap-anywhere"><code>{file.text||'（空文件）'}</code></pre>}
        <DialogFooter><DialogClose asChild><Button type="button" variant="outline">关闭</Button></DialogClose></DialogFooter>
      </DialogContent>
    </Dialog>
  </li>
}
