import { getRouteApi, Link, useNavigate, useRouter, useRouterState } from '@tanstack/react-router'
import { ArrowLeft, Bookmark, Copy, Ellipsis, Flag, GitFork, Heart, MessageSquare, Share2, Tags, Terminal } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Textarea } from '@/components/ui/textarea'
import { NoResults, Note } from '@/components/review-ui'
import { WorkTagBadges, WorkTagInput } from '@/components/work-tags'
import { canEditWorkTags, canFork, canReadWork, demonstration, editWorkTags, findWorkVersion, forkWork, getVersionPreview, parseWorkTags, validateWorkTags, workKinds, workLikes, type Feedback, type Harness, type Role, type Work, type WorkVersion } from '@/lib/domain'
import { newId, today, useDemo } from '@/lib/demo-store'
import { cn } from '@/lib/utils'
import { ImmersivePreviewAction, WorkPreview } from './preview-sample'
import { VersionEvidence } from './version-evidence'
import { WorkFiles } from './work-files'

const detailSections = [['preview','预览'],['files','目录'],['requirements','依赖'],['versions','版本与验证']] as const
const sectionLayout='scroll-mt-[calc(var(--yaji-header-height)+var(--yaji-detail-nav-height)+1rem)] outline-none'
const workRoute=getRouteApi('/works/$workId')

type Overlay = 'install'|'share'|'copy'|'fork'|Feedback['kind']

function showSection(section:typeof detailSections[number][0]) {
  const target=document.getElementById(`work-${section}`)
  target?.scrollIntoView({block:'start'})
  target?.focus({preventScroll:true})
}

export function WorkRoute() {
  const {workId}=workRoute.useParams()
  const {version}=workRoute.useSearch()
  const navigate=workRoute.useNavigate()
  return <WorkPage key={workId} workId={workId} requested={version} onVersion={value=>{void navigate({search:{version:value},state:previous=>previous,replace:true,resetScroll:false})}} />
}

function WorkPage({workId,requested,onVersion}:{workId:string; requested?:string; onVersion:(version:string)=>void}) {
  const {data,role}=useDemo()
  const work=data.works.find(item=>item.id===workId)
  if (!work || !canReadWork(work,role)) return <div className="grid gap-4"><BackToFeed /><NoResults title="作品不可见或不存在" detail="请检查链接，或使用有权访问此作品的账号。" /></div>
  const version=findWorkVersion(work,requested)
  const editableTags=canEditWorkTags(work,role)
  return <div className="grid min-w-0 gap-5">
    <BackToFeed />
    <header className="grid min-w-0 gap-3">
      <h1 className="wrap-break-word text-3xl font-semibold tracking-tight sm:text-4xl">{work.title}</h1>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
        <div className="flex items-center gap-2 font-medium"><Avatar size="sm"><AvatarFallback aria-hidden="true">{work.maintainer.slice(0,1)}</AvatarFallback></Avatar><span>{work.maintainer}</span></div>
        <Badge variant="secondary">{workKinds[work.kind]}</Badge>
        <Badge variant="outline">{work.visibility==='public'?'公开':'私有'}</Badge>
        {work.featured&&work.visibility==='public'?<Badge variant="outline">精选</Badge>:null}
        <Select value={version?.id??''} onValueChange={onVersion}>
          <SelectTrigger size="sm" aria-label="选择作品版本"><SelectValue placeholder="选择版本" /></SelectTrigger>
          <SelectContent><SelectGroup>{work.versions.map(item=><SelectItem key={item.id} value={item.id}>{item.id}{item.id===work.recommended?' · 推荐':''}{item.state==='withdrawn'?' · 已撤回':''}</SelectItem>)}</SelectGroup></SelectContent>
        </Select>
      </div>
      {version?.state==='published'?<p className="max-w-3xl wrap-break-word text-sm leading-relaxed text-muted-foreground">{work.summary}</p>:null}
      {editableTags||(version?.state==='published'&&work.tags.length>0)?<div className="flex min-w-0 flex-wrap items-center gap-2"><WorkTagBadges tags={work.tags} />{editableTags?<EditTagsDialog work={work} />:null}</div>:null}
      {work.forkedFrom?<p className="text-sm text-muted-foreground">Fork 自 {work.forkedFrom.author} / {work.forkedFrom.title} · {work.forkedFrom.version}</p>:null}
    </header>
    {version?.state==='published'?<PublishedWork key={version.id} work={work} version={version} />:<Note title={version?.state==='withdrawn'?'此版本已撤回':requested!==undefined?'找不到所选版本':'当前没有推荐版本'}>可以选择仍可用的历史版本；固定链接不会自动跳到别的版本。</Note>}
  </div>
}

function EditTagsDialog({work}:{work:Work}) {
  const {role,update}=useDemo()
  const [open,setOpen]=useState(false)
  const [input,setInput]=useState('')
  const tags=parseWorkTags(input)
  const error=validateWorkTags(tags)
  function submit(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (error||!canEditWorkTags(work,role)) return
    update(current=>editWorkTags(current,role,work.id,tags))
    setOpen(false)
  }
  return <Dialog open={open} onOpenChange={value=>{if(value)setInput(work.tags.join('、'));setOpen(value)}}>
    <DialogTrigger asChild><Button type="button" size="xs" variant="ghost"><Tags data-icon="inline-start" aria-hidden="true" />编辑标签</Button></DialogTrigger>
    <DialogContent showCloseButton={false}>
      <DialogHeader><DialogTitle>编辑作品标签</DialogTitle><DialogDescription>标签用于发现与筛选。修改标签不会创建新版本，也不会改变作品可见范围。</DialogDescription></DialogHeader>
      <form className="grid gap-4" onSubmit={submit}>
        <FieldGroup><WorkTagInput value={input} count={tags.length} error={error} onChange={setInput} /></FieldGroup>
        <DialogFooter><DialogClose asChild><Button type="button" variant="outline">取消</Button></DialogClose><Button type="submit" disabled={!!error}>保存标签</Button></DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function BackToFeed() {
  const router=useRouter()
  const fromFeed=useRouterState({select:state=>'yajiFromFeed' in state.location.state && state.location.state.yajiFromFeed===true})
  return <Button asChild variant="ghost" size="sm" className="justify-self-start"><Link to="/" search={{}} onClick={event=>{
    if (fromFeed && router.history.canGoBack() && event.button===0 && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey) {
      event.preventDefault()
      router.history.back()
    }
  }}><ArrowLeft data-icon="inline-start" aria-hidden="true" />返回列表</Link></Button>
}

function PublishedWork({work,version}:{work:Work;version:WorkVersion}) {
  const {data,role,update,setAccountOpen}=useDemo()
  const navigate=useNavigate()
  const router=useRouter()
  const [overlay,setOverlay]=useState<Overlay|null>(null)
  const [message,setMessage]=useState('')
  const account=role?data.activity[role]:undefined
  const liked=account?.likes.includes(work.id)??false
  const saved=account?.saved[work.id]===version.id
  const forkable=canFork(work,version)
  const preview=getVersionPreview(version)
  const link=router.buildLocation({to:'/works/$workId',params:{workId:work.id},search:{version:version.id}}).href
  const fixedLink=new URL(link,window.location.origin).href
  const promptText=work.kind==='prompt'?version.files?.find(file=>file.path==='prompt.txt')?.text:undefined
  const handoff=work.kind==='skill'||work.kind==='plugin'||work.kind==='mcp'
  const primary=work.kind==='mcp'?'连接 MCP':work.kind==='plugin'?'获取插件':work.kind==='skill'?'一键安装':promptText?'复制提示词':undefined
  const PrimaryIcon=handoff?Terminal:Copy

  function authenticated(action:(actor:Role)=>void) {
    if (role) action(role)
    else setAccountOpen(true)
  }

  function like() {
    authenticated(actor=>update(current=>{
      const activity=current.activity[actor]
      const likes=activity.likes.includes(work.id)?activity.likes.filter(id=>id!==work.id):[...activity.likes,work.id]
      return {...current,activity:{...current.activity,[actor]:{...activity,likes}}}
    }))
  }

  function bookmark() {
    authenticated(actor=>update(current=>{
      const activity=current.activity[actor]
      const next={...activity.saved}
      if (next[work.id]===version.id) delete next[work.id]
      else next[work.id]=version.id
      return {...current,activity:{...current.activity,[actor]:{...activity,saved:next}}}
    }))
  }

  async function usePrimary() {
    if (handoff) {setOverlay('install');return}
    if (promptText) {
      try {await navigator.clipboard.writeText(promptText);setMessage('已复制提示词。')}
      catch {setOverlay('copy')}
    }
  }

  function confirmFork() {
    authenticated(actor=>{
      const id=newId('fork')
      update(current=>forkWork(current,actor,work.id,version.id,id))
      setOverlay(null)
      void navigate({to:'/works/$workId',params:{workId:id},search:{version:version.id}})
    })
  }

  const renderPrimary=(className:string)=>preview?<ImmersivePreviewAction work={work} version={version} className={className} />
    :primary?<Button type="button" className={className} onClick={usePrimary}><PrimaryIcon data-icon="inline-start" aria-hidden="true" />{primary}</Button>:null

  return <div className="grid min-w-0 items-start gap-6 pb-18 lg:grid-cols-[minmax(0,1fr)_17rem] lg:pb-0 xl:grid-cols-[minmax(0,1fr)_19rem]">
    <div className="grid min-w-0 gap-5">
      <nav aria-label="详情分区" className="sticky top-[calc(var(--yaji-header-height)+1px)] z-20 flex h-[var(--yaji-detail-nav-height)] min-w-0 items-center gap-1 overflow-x-auto border-b bg-background px-1">
        {detailSections.map(([id,label])=><Button key={id} type="button" size="sm" variant="ghost" onClick={()=>showSection(id)}>{label}</Button>)}
      </nav>
      <section id="work-preview" tabIndex={-1} aria-labelledby="work-preview-title" className={sectionLayout}>
        <Card className="gap-3">
          <CardHeader><CardTitle><h2 id="work-preview-title">作品预览</h2></CardTitle>{preview&&work.visibility==='owner'?<CardDescription>私有预览不可分享；离开这个版本时，其预览窗口也会关闭。</CardDescription>:null}</CardHeader>
          <CardContent><WorkPreview work={work} version={version} /></CardContent>
        </Card>
      </section>
      <section id="work-files" tabIndex={-1} aria-labelledby="work-files-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-files-title">目录</h2></CardTitle><CardDescription>对应固定版本 {version.id} 的示例内容。</CardDescription></CardHeader>
          <CardContent><WorkFiles version={version} /></CardContent>
        </Card>
      </section>
      <section id="work-requirements" tabIndex={-1} aria-labelledby="work-requirements-title" className={sectionLayout}>
        <Card className="gap-3"><CardHeader><CardTitle><h2 id="work-requirements-title">依赖与使用条件</h2></CardTitle><CardDescription>{work.network}</CardDescription></CardHeader>
          <CardContent className="grid gap-3 text-sm">
            {version.requirements?.length?<ul className="ml-5 grid list-disc gap-1">{version.requirements.map(item=><li key={item}>{item}</li>)}</ul>:<p className="text-muted-foreground">没有可核对的示例依赖清单；不等于没有依赖。</p>}
            <p className="wrap-break-word"><span className="font-medium">来源：</span>{version.source}</p>
            {version.taskSpec?<dl className="grid gap-2"><div><dt className="font-medium">预期产出</dt><dd>{version.taskSpec.expected}</dd></div><div><dt className="font-medium">示例用例</dt><dd>{version.taskSpec.example}</dd></div></dl>:null}
          </CardContent>
        </Card>
      </section>
      <section id="work-versions" aria-label="版本与验证" tabIndex={-1} className={sectionLayout}><VersionEvidence work={work} version={version} /></section>
    </div>
    <aside aria-label="作品操作" className="min-w-0 lg:sticky lg:top-[calc(var(--yaji-header-height)+1rem)] lg:max-h-[calc(100dvh-var(--yaji-header-height)-2rem)] lg:overflow-y-auto">
      <Card className="gap-4">
        <CardHeader><CardTitle>{handoff?'在你的项目里使用':'作品操作'}</CardTitle><CardDescription>当前版本 {version.id} · {workKinds[work.kind]}</CardDescription></CardHeader>
        <CardContent className="grid gap-3">
          {renderPrimary('hidden w-full lg:inline-flex')}
          {handoff?<p className="text-xs text-muted-foreground">{work.kind==='plugin'?'把固定版本交给 Agent 核对并获取；不自动安装或启用插件。':'把固定版本交给本地 Agent；Web 不直接修改工作区。'}</p>:null}
          <div className="grid grid-cols-2 gap-2">
            <Button type="button" size="sm" variant={liked?'secondary':'outline'} aria-pressed={liked} onClick={like}><Heart aria-hidden="true" />{liked?'已点赞':'点赞'} {workLikes(data,work)}</Button>
            <Button type="button" size="sm" variant={saved?'secondary':'outline'} aria-pressed={saved} onClick={bookmark}><Bookmark aria-hidden="true" />{saved?'已收藏':'收藏此版'}</Button>
          </div>
          {forkable?<Button type="button" size="sm" variant="outline" className="w-full" onClick={()=>authenticated(()=>setOverlay('fork'))}><GitFork data-icon="inline-start" aria-hidden="true" />Fork 此版本</Button>:null}
          <Separator />
          <div className="flex flex-wrap items-center gap-1">
            {work.visibility==='public'?<Button type="button" variant="ghost" size="sm" onClick={()=>setOverlay('share')}><Share2 data-icon="inline-start" aria-hidden="true" />分享</Button>:<span className="px-2 text-xs text-muted-foreground">私有作品不对外分享</span>}
            <Button type="button" variant="ghost" size="sm" onClick={()=>authenticated(()=>setOverlay('quality'))}><MessageSquare data-icon="inline-start" aria-hidden="true" />反馈</Button>
            <DropdownMenu><DropdownMenuTrigger asChild><Button type="button" variant="ghost" size="icon-sm" aria-label="更多作品操作"><Ellipsis aria-hidden="true" /></Button></DropdownMenuTrigger>
              <DropdownMenuContent align="end"><DropdownMenuGroup><DropdownMenuItem onSelect={()=>authenticated(()=>setOverlay('report'))}><Flag aria-hidden="true" />举报此版本</DropdownMenuItem></DropdownMenuGroup></DropdownMenuContent>
            </DropdownMenu>
          </div>
          {message?<p role="status" className="text-xs text-muted-foreground">{message}</p>:null}
        </CardContent>
      </Card>
    </aside>
    <div className={cn('fixed inset-x-0 bottom-0 z-20 grid items-center gap-2 border-t bg-background px-4 pt-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] lg:hidden',preview||primary?'grid-cols-[minmax(0,1fr)_auto]':'justify-items-end')} aria-label="快捷作品操作">
      {renderPrimary('w-full')}
      <Button type="button" size="icon" variant={saved?'secondary':'outline'} aria-label={saved?'取消收藏此版本':'收藏此版本'} aria-pressed={saved} onClick={bookmark}><Bookmark aria-hidden="true" /></Button>
      {message?<span role="status" className="col-span-2 text-xs text-muted-foreground">{message}</span>:null}
    </div>
    {overlay==='install'?<Acquire work={work} version={version} fixedLink={fixedLink} onClose={()=>setOverlay(null)} />:null}
    {overlay==='share'?<TextDialog title="分享作品" detail={`${work.title} · ${version.id} · 固定版本链接`} label="作品链接" value={fixedLink} action="复制链接" onClose={()=>setOverlay(null)} />:null}
    {overlay==='copy'&&promptText?<TextDialog title="复制提示词" detail={`${work.title} · ${version.id}`} label="提示词原文" value={promptText} action="复制提示词" onClose={()=>setOverlay(null)} />:null}
    {overlay==='fork'&&forkable?<Dialog open onOpenChange={open=>{if(!open)setOverlay(null)}}><DialogContent>
      <DialogHeader><DialogTitle>Fork 此版本</DialogTitle><DialogDescription>把「{work.title} · {version.id}」的示例快照复制到你名下。新作品默认私有，不包含原作的历史、点赞或验证记录。</DialogDescription></DialogHeader>
      <DialogFooter><Button variant="outline" onClick={()=>setOverlay(null)}>取消</Button><Button onClick={confirmFork}>创建私有副本</Button></DialogFooter>
    </DialogContent></Dialog>:null}
    {(overlay==='quality'||overlay==='report')&&role?<FeedbackForm work={work} version={version} kind={overlay} onClose={()=>setOverlay(null)} onSent={()=>{setMessage(overlay==='report'?'举报已进入后台示例队列。':'问题已提交给维护者。');setOverlay(null)}} />:null}
  </div>
}

function FeedbackForm({work,version,kind,onClose,onSent}: {work:Work;version:WorkVersion;kind:Feedback['kind'];onClose:()=>void;onSent:()=>void}) {
  const {role,update}=useDemo()
  const [error,setError]=useState(false)
  const report=kind==='report'
  function submit(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!role) return
    const form=new FormData(event.currentTarget)
    const get=(name:string)=>String(form.get(name) ?? '').trim()
    const title=get('title'), expected=get('expected'), actual=get('actual')
    if (!title||!actual||(!report&&!expected)) {setError(true);return}
    const entry:Feedback={id:newId('feedback'),workId:work.id,version:version.id,kind,reporter:demonstration[role].name,assignedTo:report?'平台治理':work.maintainer,title,expected,actual,optionalEnvironment:get('environment'),status:'open',date:today()}
    update(data=>({...data,feedback:[entry,...data.feedback]}));onSent()
  }
  return <Dialog open onOpenChange={open=>{if(!open)onClose()}}><DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
    <DialogHeader><DialogTitle>{report?'举报此版本':'反馈版本问题'}</DialogTitle><DialogDescription>{work.title} · {version.id}。{report?'由管理员处理。':'由维护者处理。'}可在「我的 → 我提交的」查看状态。不要提交密钥、对话或内部地址。</DialogDescription></DialogHeader>
    <form onSubmit={submit} className="grid gap-4">
      <FieldGroup>
        <Field><FieldLabel htmlFor="feedback-title">问题标题</FieldLabel><Input id="feedback-title" name="title" required maxLength={80} /></Field>
        {!report ? <Field><FieldLabel htmlFor="feedback-expected">期望结果</FieldLabel><Textarea id="feedback-expected" name="expected" required maxLength={400} /></Field> : null}
        <Field><FieldLabel htmlFor="feedback-actual">{report?'举报说明':'实际结果'}</FieldLabel><Textarea id="feedback-actual" name="actual" required maxLength={400} /></Field>
        <Field><FieldLabel htmlFor="feedback-env">运行条件（选填）</FieldLabel><Input id="feedback-env" name="environment" maxLength={100} /><FieldDescription>例如 Claude Code 与无公网的样例环境，不记录执行轨迹。</FieldDescription></Field>
      </FieldGroup>
      {error ? <p role="alert" className="text-sm text-destructive">请填写必要说明，不能仅输入空格。</p> : null}
      <DialogFooter><Button type="button" variant="outline" onClick={onClose}>取消</Button><Button type="submit">提交{report?'举报':'问题'}</Button></DialogFooter>
    </form>
  </DialogContent></Dialog>
}

function Acquire({work,version,fixedLink,onClose}:{work:Work;version:WorkVersion;fixedLink:string;onClose:()=>void}) {
  const [harness,setHarness]=useState<Harness>('Claude Code')
  const [verb,action]=work.kind==='mcp'?['连接','connect']:work.kind==='plugin'?['获取插件','get']:['安装','install']
  const guidance=work.kind==='plugin'?'仅核对并获取包；不要自动安装、启用或执行其中内容。':'只在获授权的当前项目中操作；有配置冲突则停止，不覆盖已有配置。'
  const text=`请通过已配置且受信的雅集官方 MCP 核对以下固定版引用，并检查摘要、依赖、客户端及权限。实例不匹配或权限不足时停止并说明。${guidance}\n${JSON.stringify({action,harness,version:version.id,reference:fixedLink},null,2)}`
  return <Dialog open onOpenChange={open=>{if(!open)onClose()}}><DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
    <DialogHeader><DialogTitle>{`交给 Agent ${verb}`}</DialogTitle><DialogDescription>{work.title} · {version.id}。这里只生成交接请求；复制不会启动客户端或执行操作。</DialogDescription></DialogHeader>
    <FieldGroup>
      <Field><FieldLabel htmlFor="acquire-harness">使用的客户端</FieldLabel><Select value={harness} onValueChange={value=>{if(value==='Codex CLI'||value==='Claude Code')setHarness(value)}}><SelectTrigger id="acquire-harness"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="Claude Code">Claude Code</SelectItem><SelectItem value="Codex CLI">Codex CLI</SelectItem></SelectGroup></SelectContent></Select></Field>
      <Field><FieldLabel htmlFor="acquire-text">交接请求</FieldLabel><Textarea id="acquire-text" readOnly value={text} rows={5} /></Field>
    </FieldGroup>
    <DialogFooter><Button variant="outline" onClick={onClose}>返回作品</Button><ClipboardButton text={text} label="复制给 Agent" /></DialogFooter>
  </DialogContent></Dialog>
}

function TextDialog({title,detail,label,value,action,onClose}:{title:string;detail:string;label:string;value:string;action:string;onClose:()=>void}) {
  return <Dialog open onOpenChange={open=>{if(!open)onClose()}}><DialogContent>
    <DialogHeader><DialogTitle>{title}</DialogTitle><DialogDescription>{detail}</DialogDescription></DialogHeader>
    <Field><FieldLabel htmlFor="action-text">{label}</FieldLabel><Textarea id="action-text" readOnly value={value} rows={3} /></Field>
    <DialogFooter><Button variant="outline" onClick={onClose}>关闭</Button><ClipboardButton text={value} label={action} /></DialogFooter>
  </DialogContent></Dialog>
}

function ClipboardButton({text,label}:{text:string;label:string}) {
  const [status,setStatus]=useState<'copied'|'fallback'|null>(null)
  return <div className="grid justify-items-end gap-1">
    <Button type="button" onClick={async()=>{try {await navigator.clipboard.writeText(text);setStatus('copied')} catch {setStatus('fallback')}}}><Copy data-icon="inline-start" aria-hidden="true" />{label}</Button>
    {status?<p role="status" className="text-xs text-muted-foreground">{status==='copied'?'已复制。':'无法访问剪贴板，请从输入框手动复制。'}</p>:null}
  </div>
}
