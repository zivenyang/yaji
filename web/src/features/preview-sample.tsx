import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, ExternalLink } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { WorkCover } from '@/components/work-cover'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { NoResults } from '@/components/review-ui'
import { getVersionPreview, type Work, type WorkVersion } from '@/lib/domain'
import { useDemo } from '@/lib/demo-store'
import { cn } from '@/lib/utils'

const previewRoute = getRouteApi('/preview/$workId')
type VersionPreview = NonNullable<ReturnType<typeof getVersionPreview>>

function PreviewContent({work,preview,immersive=false}: {work:Work;preview:VersionPreview;immersive?:boolean}) {
  if (preview.kind==='web') return <iframe title={`${work.title}交互预览`} className={cn('w-full rounded-lg border',immersive?'min-h-72 flex-1':'h-64 sm:h-72')} sandbox="allow-scripts" referrerPolicy="no-referrer" srcDoc={preview.text} />
  return <article aria-label="文档预览" className={cn('grid min-w-0 gap-3 text-sm leading-relaxed wrap-anywhere',immersive?'mx-auto w-full max-w-2xl py-6':'max-w-2xl')}>
    {preview.text.split(/\n\n+/).map((block,index)=>block.startsWith('# ')?<h2 key={index} className="text-lg font-semibold">{block.slice(2)}</h2>
      :block.startsWith('## ')?<h3 key={index} className="font-semibold">{block.slice(3)}</h3>
      :<p key={index} className="whitespace-pre-line">{block}</p>)}
  </article>
}

type PreviewActionProps = {work:Work;version:WorkVersion;className?:string}

export function ImmersivePreviewAction({work,version,className}: PreviewActionProps) {
  if (work.visibility==='owner') return <PrivatePreviewAction work={work} version={version} className={className} />
  return <Button asChild className={className}><Link to="/preview/$workId" params={{workId:work.id}} search={{version:version.id}} target="_blank" rel="noopener noreferrer"><ExternalLink data-icon="inline-start" aria-hidden="true" />在新窗口打开预览</Link></Button>
}

// A demo Fork lives only in its owner's tab. Keep its popout tethered to this
// authorized detail view instead of copying private bytes into a URL or storage.
function PrivatePreviewAction({work,version,className}: PreviewActionProps) {
  const popup=useRef<Window|null>(null)
  const [host,setHost]=useState<HTMLElement|null>(null)
  const [blocked,setBlocked]=useState(false)
  const preview=getVersionPreview(version)
  useEffect(()=>{
    let stopObserving:(()=>void)|undefined
    function onReady(event:MessageEvent) {
      const win=popup.current
      if (!win||event.source!==win||event.origin!==window.location.origin||event.data!=='yaji-private-preview-ready') return
      const doc=win.document
      const root=doc.getElementById('private-preview-root')
      const fallback=doc.getElementById('preview-fallback')
      if (!root||!fallback) return
      win.opener=null
      doc.title=`${work.title} · ${version.id} · 私有预览`
      for (const style of document.head.querySelectorAll('style,link[rel="stylesheet"]')) doc.head.append(style.cloneNode(true))
      fallback.hidden=true
      function detach() {
        if (popup.current===win) {popup.current=null;setHost(null)}
      }
      stopObserving?.()
      win.addEventListener('pagehide',detach,{once:true})
      stopObserving=()=>win.removeEventListener('pagehide',detach)
      setHost(root)
    }
    const close=()=>{if(popup.current&&!popup.current.closed)popup.current.close()}
    window.addEventListener('message',onReady)
    window.addEventListener('pagehide',close,{once:true})
    return ()=>{window.removeEventListener('message',onReady);window.removeEventListener('pagehide',close);stopObserving?.();close()}
  },[version.id,work.title])
  function open() {
    if (popup.current&&!popup.current.closed) {popup.current.focus();return}
    popup.current=window.open(`${import.meta.env.BASE_URL}private-preview.html`,'_blank')
    setBlocked(!popup.current)
  }
  if (!preview) return null
  return <><Button type="button" className={className} onClick={open}><ExternalLink data-icon="inline-start" aria-hidden="true" />在新窗口打开预览</Button>
    {blocked?<p role="status" className="text-xs text-muted-foreground">新窗口未能打开，可继续在本页预览。</p>:null}
    {host?createPortal(<ImmersiveContent work={work} version={version} preview={preview} action={<Button type="button" variant="outline" size="sm" onClick={()=>popup.current?.close()}>关闭预览</Button>} />,host):null}
  </>
}

export function ImmersivePreviewRoute() {
  const {workId}=previewRoute.useParams()
  const {version:versionId}=previewRoute.useSearch()
  const {data}=useDemo()
  const work=data.works.find(item=>item.id===workId&&item.visibility==='public')
  const version=work?.versions.find(item=>item.id===versionId)
  const preview=version?getVersionPreview(version):undefined
  if (!work||!version||!preview) return <main className="mx-auto grid max-w-2xl gap-4 p-6">
    <NoResults title="不能打开此预览" detail="请从可访问的作品详情进入。私有演示副本没有可分享的预览链接。" />
    <Button asChild variant="outline" className="justify-self-start"><Link to="/" search={{}}>返回发现</Link></Button>
  </main>
  return <ImmersiveContent work={work} version={version} preview={preview} notice="独立演示窗口，不同步后台撤回等会话状态。" action={<Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{workId:work.id}} search={{version:version.id}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />作品详情</Link></Button>} />
}

function ImmersiveContent({work,version,preview,action,notice}:{work:Work;version:WorkVersion;preview:VersionPreview;action:ReactNode;notice?:string}) {
  return <main className="flex min-h-dvh flex-col gap-3 p-4 sm:px-6">
    <header className="flex flex-wrap items-center justify-between gap-2 border-b pb-3">
      <div className="flex min-w-0 flex-wrap items-center gap-2"><h1 className="text-lg font-semibold wrap-anywhere">{work.title}</h1><Badge variant="outline">{version.id}</Badge>{work.visibility==='owner'?<Badge variant="secondary">私有 · 仅本次会话</Badge>:null}</div>
      {action}
    </header>
    {notice?<p className="text-xs text-muted-foreground">{notice}</p>:null}
    <PreviewContent work={work} preview={preview} immersive />
  </main>
}

export function WorkPreview({work,version}: {work:Work;version:WorkVersion}) {
  const preview=getVersionPreview(version)
  if (preview) return <PreviewContent work={work} preview={preview} />
  if (work.id.startsWith('work-draft-')) return <p className="text-sm text-muted-foreground">此版本仅记录了演示发布信息，没有上传实际产物。可在下方查看用途、条件和样例。</p>
  const original=work.forkedFrom?.workId??work.id
  if (work.preview==='skill') return <div className="grid gap-3 text-sm">
    <Badge className="justify-self-start" variant="outline">{original==='weekly-notes'?'SKILL.md · 示例摘要':'说明摘录'}</Badge>
    {original==='weekly-notes'?<ul className="ml-5 grid list-disc gap-1"><li>只使用用户指定的原始记录。</li><li>把事实、风险和待确认项分开。</li><li>{version.notes}</li></ul>:<p>{work.summary}</p>}
  </div>
  if (work.preview==='mcp') return <div className="grid min-w-0 gap-3 text-sm">
    <Badge className="justify-self-start" variant="outline">远程 MCP · 连接说明</Badge>
    <p>{original==='knowledge'?'由本地客户端连接并授权，雅集不托管、不转发。':work.summary} 原型不请求任何真实端点。</p>
    {original==='knowledge'?<code className="wrap-anywhere rounded-md bg-muted p-3">https://knowledge.example.invalid/mcp</code>:null}
  </div>
  const promptText=work.kind==='prompt'?version.files?.find(file=>file.path==='prompt.txt')?.text:undefined
  if (promptText) return <pre className="min-w-0 whitespace-pre-wrap wrap-anywhere rounded-md bg-muted p-3 text-sm"><code>{promptText}</code></pre>
  return <div className="grid min-w-0 gap-3 text-sm">{work.cover?<WorkCover work={work} eager className="max-h-72 rounded-lg" />:null}<p>{work.summary}</p><p className="text-xs text-muted-foreground">当前只展示封面或说明，没有可运行的文件样例。</p></div>
}
