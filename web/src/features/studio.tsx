import { Link, useNavigate, useParams } from '@tanstack/react-router'
import { Plus } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { NoResults, Note, PageHeading } from '@/components/review-ui'
import { WorkTagInput } from '@/components/work-tags'
import { blankDraft, today, useDemo } from '@/lib/demo-store'
import { availableFixVersions, canManageQualityFeedback, canReadWork, demonstration, normalizeWorkTags, ownsFeedbackSubmission, parseWorkTags, updateQualityFeedback, validateDraft, validateWorkTags, workKinds, type Draft, type Feedback, type Work, type WorkKind } from '@/lib/domain'

const draftStates={draft:'草稿',checked:'待发布',published:'已发布（演示）'} as const
const previewKind:Record<WorkKind,Work['preview']>={skill:'skill',site:'map',doc:'report',mcp:'mcp',prompt:'prompt',plugin:'plugin'}

export function StudioPage() {
  const {role,data,update}=useDemo()
  const navigate=useNavigate()
  if (!role) return <StudioGuest />
  const current=demonstration[role].name
  const drafts=data.drafts.filter(d=>d.owner===current)
  const works=data.works.filter(work=>work.maintainer===current)
  const quality=data.feedback.filter(item=>canManageQualityFeedback(item,works.find(work=>work.id===item.workId),role))
  const submitted=data.feedback.filter(item=>ownsFeedbackSubmission(item,role))
  function create() {
    if (!role) return
    const draft=blankDraft(role)
    update(state=>({...state,drafts:[draft,...state.drafts]}))
    void navigate({to:'/studio/drafts/$draftId',params:{draftId:draft.id}})
  }
  return <div className="grid gap-6">
    <PageHeading category="创作者工作台" title="我的作品与改进" description="先描述要解决的任务，再提交产物。把反馈对应到版次，避免修复与发布脱节。" action={<Button onClick={create}><Plus data-icon="inline-start" aria-hidden="true" />新建草稿</Button>} />
    <Tabs defaultValue="drafts"><TabsList aria-label="工作台分类" className="h-auto max-w-full flex-wrap justify-start"><TabsTrigger value="drafts">草稿与发版</TabsTrigger><TabsTrigger value="works">维护的作品</TabsTrigger><TabsTrigger value="feedback">待我处理</TabsTrigger><TabsTrigger value="submitted">我提交的</TabsTrigger></TabsList>
      <TabsContent value="drafts" className="grid gap-3">
        {drafts.length ? drafts.map(d=><Card key={d.id}><CardHeader><CardTitle>{d.title||'未命名草稿'}</CardTitle><CardDescription>{workKinds[d.kind]} · {d.version} · {d.method==='git'?'Git':'本地'}</CardDescription></CardHeader><CardContent><Badge variant="outline">{draftStates[d.state]}</Badge></CardContent><CardFooter><Button asChild variant="outline" size="sm"><Link to="/studio/drafts/$draftId" params={{draftId:d.id}}>打开草稿</Link></Button></CardFooter></Card>) : <NoResults title="还没有草稿" detail="可以从已构建产物或 Git 来源开始。" />}
      </TabsContent>
      <TabsContent value="works" className="grid gap-3">
        {works.length ? works.map(work=><Card key={work.id}><CardHeader><CardTitle>{work.title}</CardTitle><CardDescription>{workKinds[work.kind]} · {work.visibility==='owner'?'私有':'公开'} · {work.recommended ?? '无推荐版本'}{work.forkedFrom?` · Fork 自 ${work.forkedFrom.title}`:''}</CardDescription></CardHeader><CardFooter><Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{workId:work.id}}>查看作品</Link></Button></CardFooter></Card>) : <NoResults title="没有维护中的作品" detail="通过校验后可以发布你的第一件作品。" />}
      </TabsContent>
      <TabsContent value="feedback" className="grid gap-3">{quality.length ? quality.map(item=><AuthorFeedback key={item.id} item={item} />) : <NoResults title="没有维护者可见的问题" detail="版本问题会在这里汇总，举报在后台单独处理。" />}</TabsContent>
      <TabsContent value="submitted" className="grid gap-3">{submitted.length ? submitted.map(item=>{
        const work=data.works.find(entry=>entry.id===item.workId)
        return <Submission key={item.id} item={item} work={work&&canReadWork(work,role)?work:undefined} />
      }) : <NoResults title="还没有反馈或举报" detail="可以从作品详情提交，之后在这里查看自己提交的处理状态。" />}</TabsContent>
    </Tabs>
  </div>
}

function Submission({item,work}:{item:Feedback;work?:Work}) {
  const report=item.kind==='report'
  const state=item.status==='open'?'待处理':item.status==='tracking'?'跟进中':item.status==='dismissed'?'已驳回':report?'已处置':'已解决'
  const result=report?undefined:item.result
  const version=work?.versions.find(entry=>entry.id===item.version)
  const fixed=work?.versions.find(entry=>entry.id===result?.fixedVersion&&entry.state==='published')
  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{report?'举报':'质量反馈'} · {work?.title??'关联作品当前不可见'} · {item.version} · {item.date}</CardDescription></CardHeader>
    <CardContent className="grid gap-2 text-sm"><Badge variant="outline">{state}</Badge><p>{item.actual}</p>{result?<><p><strong>维护者回复：</strong>{result.explanation}</p>{result.fixedVersion&&!fixed?<p className="text-muted-foreground">关联的修复版当前不可查看。</p>:null}</>:null}</CardContent>
    {work&&(version||fixed)?<CardFooter className="flex-wrap gap-2">{version?<Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{workId:work.id}} search={{version:version.id}}>查看对应版次</Link></Button>:null}{fixed?<Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{workId:work.id}} search={{version:fixed.id}}>查看修复版 {fixed.id}</Link></Button>:null}</CardFooter>:null}
  </Card>
}

function StudioGuest() {
  const {setAccountOpen}=useDemo()
  return <div className="grid gap-3"><NoResults title="登录后查看我的作品" detail="草稿、私有作品和 Fork 副本只在你的账号下显示。" /><Button onClick={()=>setAccountOpen(true)} className="justify-self-start">登录</Button></div>
}

export function StudioDraftRoute() {
  const {draftId}=useParams({from:'/studio/drafts/$draftId'})
  return <DraftPage key={draftId} draftId={draftId} />
}

function DraftPage({draftId}: {draftId:string}) {
  const {data,role,update}=useDemo()
  const [message,setMessage]=useState('')
  const [tagInput,setTagInput]=useState<string|null>(null)
  const draft=data.drafts.find(d=>d.id===draftId)
  if (!role) return <StudioGuest />
  if (!draft || draft.owner!==demonstration[role].name) return <NoResults title="草稿不存在或不可见" detail="示例数据会在刷新时重置。" />
  const current=draft
  const locked=current.state==='published'
  function change(patch:Partial<Draft>) {
    update(state=>({...state,drafts:state.drafts.map(entry=>entry.id===draftId&&entry.state!=='published'?{...entry,...patch,state:'draft',errors:[]}:entry)}))
    setMessage('')
  }
  function check(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const errors=validateDraft(current)
    update(state=>({...state,drafts:state.drafts.map(entry=>entry.id===draftId?{...entry,state:errors.length?'draft':'checked',errors}:entry)}))
    setMessage(errors.length?'请修复校验问题。':'示例字段校验完成。还未运行格式检查或客户端任务。')
  }
  function publish() {
    const releaseDate=today()
    update(state=>{
      const d=state.drafts.find(entry=>entry.id===draftId)
      if (!d||d.state!=='checked'||validateDraft(d).length) return state
      const version=d.version.trim().startsWith('v') ? d.version.trim() : `v${d.version.trim()}`
      const work:Work={id:`work-${d.id}`,title:d.title.trim(),kind:d.kind,summary:d.goal.trim(),maintainer:d.owner,visibility:d.visibility,allowFork:d.allowFork,featured:false,recommended:version,network:d.dependencies.trim()||'未声明运行条件',tags:normalizeWorkTags(d.tags),preview:previewKind[d.kind],versions:[{id:version,date:releaseDate,taskSpec:{expected:d.expected.trim(),example:d.example.trim()},notes:d.notes.trim()||'演示发布',source:d.method==='git'?'Git · 仅记录来源字段（示例）':'本地 · 仅记录来源字段（示例）',state:'published',formatCheck:'unchecked',evidence:[]}]}
      return {...state,works:[work,...state.works],drafts:state.drafts.map(entry=>entry.id===draftId?{...entry,state:'published'}:entry)}
    })
    setMessage('已模拟发布。没有上传、导入或执行任何文件。')
  }
  return <div className="grid gap-5">
    <PageHeading category="创作者工作台 / 草稿" title={current.title||'未命名草稿'} description="修改后需要重新校验。这里验证字段与审批点，不读取文件内容，也不发起 Git 请求。" action={<Button asChild variant="outline"><Link to="/studio">返回工作台</Link></Button>} />
    <div className="flex flex-wrap items-center gap-2"><Badge variant="outline">{draftStates[current.state]}</Badge><span role="status" className="text-sm text-muted-foreground">{message}</span></div>
    {current.errors.length ? <Note title="校验未通过" destructive><ul className="ml-4 list-disc">{current.errors.map(item=><li key={item}>{item}</li>)}</ul></Note> : null}
    {locked ? <Card><CardHeader><CardTitle>此演示版本已发布</CardTitle><CardDescription>已发布快照只读。真实增量发版与构建留待后端接入。</CardDescription></CardHeader><CardFooter><Button asChild variant="outline"><Link to="/works/$workId" params={{workId:`work-${current.id}`}}>查看发布结果</Link></Button></CardFooter></Card> : <form onSubmit={check} className="grid gap-4" noValidate>
      <Card><CardHeader><CardTitle>1. 任务与预期</CardTitle><CardDescription>用途、结果和用例先明确，才知道什么时候算好用。</CardDescription></CardHeader><CardContent>
        <FieldGroup>
          <FieldGroup className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="draft-title">作品标题</FieldLabel><Input id="draft-title" maxLength={80} value={current.title} onChange={event=>change({title:event.target.value})} /></Field>
            <Field><FieldLabel htmlFor="draft-kind">作品类型</FieldLabel><Select value={current.kind} onValueChange={value=>{if(Object.hasOwn(workKinds,value))change({kind:value as WorkKind})}}><SelectTrigger className="w-full" id="draft-kind"><SelectValue /></SelectTrigger><SelectContent><SelectGroup>{Object.entries(workKinds).map(([value,label])=><SelectItem key={value} value={value}>{label}</SelectItem>)}</SelectGroup></SelectContent></Select></Field></FieldGroup>
          <WorkTagInput value={tagInput??current.tags.join('、')} count={current.tags.length} error={validateWorkTags(current.tags)} onChange={value=>{setTagInput(value);change({tags:parseWorkTags(value)})}} />
          <Field><FieldLabel htmlFor="draft-goal">适用任务</FieldLabel><Textarea id="draft-goal" value={current.goal} onChange={event=>change({goal:event.target.value})} maxLength={400} /></Field>
          <Field><FieldLabel htmlFor="draft-outcome">预期产出</FieldLabel><Textarea id="draft-outcome" value={current.expected} onChange={event=>change({expected:event.target.value})} maxLength={400} /></Field>
          <Field><FieldLabel htmlFor="draft-example">示例用例</FieldLabel><Textarea id="draft-example" value={current.example} onChange={event=>change({example:event.target.value})} maxLength={500} /><FieldDescription>写下输入、可观察的结果，或缺条件时的处理。不上传真实会话。</FieldDescription></Field>
          <Field><FieldLabel htmlFor="draft-dependencies">运行条件与工具边界</FieldLabel><Input id="draft-dependencies" value={current.dependencies} onChange={event=>change({dependencies:event.target.value})} maxLength={240} /></Field>
        </FieldGroup>
      </CardContent></Card>
      <Card><CardHeader><CardTitle>2. 来源与版本</CardTitle><CardDescription>设置导入方式、内容可见性与发版说明。</CardDescription></CardHeader><CardContent><FieldGroup>
        <FieldGroup className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="draft-method">来源</FieldLabel><Select value={current.method} onValueChange={value=>{if(value==='upload'||value==='git')change({method:value,source:''})}}><SelectTrigger id="draft-method" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="upload">本地文件（模拟）</SelectItem><SelectItem value="git">Git 来源（模拟）</SelectItem></SelectGroup></SelectContent></Select></Field><Field><FieldLabel htmlFor="draft-source">{current.method==='git'?'Git 克隆地址':'样例文件名'}</FieldLabel><Input id="draft-source" value={current.source} onChange={event=>change({source:event.target.value})} maxLength={200} /></Field></FieldGroup>
        <FieldGroup className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="draft-version">版本号</FieldLabel><Input id="draft-version" value={current.version} onChange={event=>change({version:event.target.value})} maxLength={40} /></Field><Field><FieldLabel htmlFor="draft-visibility">可见范围</FieldLabel><Select value={current.visibility} onValueChange={value=>{if(value==='owner'||value==='public')change({visibility:value})}}><SelectTrigger id="draft-visibility" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="owner">私有 · 仅自己</SelectItem><SelectItem value="public">公开 · 实例访客可见</SelectItem></SelectGroup></SelectContent></Select></Field></FieldGroup>
        <Field><FieldLabel htmlFor="draft-fork">是否允许 Fork</FieldLabel><Select value={current.allowFork?'yes':'no'} onValueChange={value=>change({allowFork:value==='yes'})}><SelectTrigger id="draft-fork"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="no">不允许（默认）</SelectItem><SelectItem value="yes">公开后允许 Fork</SelectItem></SelectGroup></SelectContent></Select><FieldDescription>公开与允许 Fork 分开设置；私有作品不能被他人 Fork。</FieldDescription></Field>
        <Field><FieldLabel htmlFor="draft-notes">发版说明</FieldLabel><Textarea id="draft-notes" value={current.notes} onChange={event=>change({notes:event.target.value})} maxLength={400} /></Field>
      </FieldGroup></CardContent><CardFooter className="flex-wrap gap-2"><Button type="submit" variant="outline">运行示例校验</Button><Button type="button" onClick={publish} disabled={current.state!=='checked'}>模拟发布</Button></CardFooter></Card>
    </form>}
  </div>
}

function AuthorFeedback({item}: {item:Feedback}) {
  const {data,role,update}=useDemo()
  const [explanation,setExplanation]=useState('')
  const [fixed,setFixed]=useState('')
  const work=data.works.find(entry=>entry.id===item.workId)
  const fixes=work?availableFixVersions(work,item.version):[]
  const invalidFix=!!fixed&&fixed!=='none'&&!fixes.some(version=>version.id===fixed)
  function act(status:'tracking'|'resolved') {
    update(state=>updateQualityFeedback(state,role,item.id,status==='tracking'?{status}:{status,explanation,fixedVersion:fixed&&fixed!=='none'?fixed:undefined}))
  }
  return <Card className="min-w-0 wrap-anywhere"><CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{work?.title ?? item.workId} · {item.version} · {item.date}</CardDescription></CardHeader><CardContent className="grid gap-3 text-sm">
    <div><Badge variant="outline">{item.status==='resolved'?'已解决':item.status==='tracking'?'跟进中':'新建'}</Badge></div>
    <p><strong>期望：</strong>{item.expected}</p><p><strong>实际：</strong>{item.actual}</p>
    {item.optionalEnvironment ? <p className="text-muted-foreground">运行条件：{item.optionalEnvironment}</p> : null}
    {item.result ? <p><strong>处理记录：</strong>{item.result.explanation}{item.result.fixedVersion ? ` · 修复版 ${item.result.fixedVersion}` : ''}</p> : null}
    {item.status==='tracking' ? <FieldGroup>
      <Field><FieldLabel htmlFor={`${item.id}-fixed`}>关联修复版本（选填）</FieldLabel><Select value={fixed||'none'} onValueChange={setFixed}><SelectTrigger id={`${item.id}-fixed`}><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="none">不关联版本</SelectItem>{invalidFix?<SelectItem value={fixed} disabled>已不可用：{fixed}</SelectItem>:null}{fixes.map(v=><SelectItem value={v.id} key={v.id}>{v.id}</SelectItem>)}</SelectGroup></SelectContent></Select><FieldDescription>{invalidFix?'所选修复版本已不可用，请重新选择。':'只可关联该问题版之后发布且未撤回的版本；单靠关联不代表通过验证。'}</FieldDescription></Field>
      <Field><FieldLabel htmlFor={`${item.id}-explanation`}>处理说明（提交者可见）</FieldLabel><Textarea id={`${item.id}-explanation`} value={explanation} onChange={event=>setExplanation(event.target.value)} maxLength={400} /></Field>
    </FieldGroup> : null}
  </CardContent>{item.status==='open'||item.status==='tracking' ? <CardFooter>{item.status==='open' ? <Button size="sm" variant="outline" onClick={()=>act('tracking')}>开始跟进</Button> : <Button size="sm" onClick={()=>act('resolved')} disabled={!explanation.trim()||invalidFix}>标记已解决</Button>}</CardFooter> : null}</Card>
}
