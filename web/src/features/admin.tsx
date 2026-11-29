import { getRouteApi, Link } from '@tanstack/react-router'
import { useState, type FormEvent } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ConfirmReason, NoResults, Note, type Confirmation } from '@/components/review-ui'
import { isValidGitHost, resolveAdminContent, type AdminCommand } from '@/lib/admin-actions'
import { useDemo } from '@/lib/demo-store'
import { canRetry, workKinds, type Data, type Feedback, type Job, type Member, type Settings, type Work, type WorkVersion } from '@/lib/domain'

const contentRoute=getRouteApi('/admin/content')
const reportsRoute=getRouteApi('/admin/reports')

function visibleAdminFeedback(data:Data,kind:Feedback['kind']) {
  return data.feedback.filter(item=>item.kind===kind&&(kind==='report'||data.works.some(work=>work.id===item.workId&&work.visibility==='public')))
}

export function AdminOverview() {
  const {data}=useDemo()
  const stats=[
    { title:'待处理举报', count:visibleAdminFeedback(data,'report').filter(f=>f.status==='open').length, to:'/admin/reports', detail:'版权、安全或滥用，只进入管理队列。' },
    { title:'待跟进质量问题', count:visibleAdminFeedback(data,'quality').filter(f=>f.status==='open'||f.status==='tracking').length, to:'/admin/reports', queue:'quality', detail:'关联具体版本，维护者负责改进。' },
    { title:'失败作业', count:data.jobs.filter(j=>j.status==='failed').length, to:'/admin/jobs', detail:'查看脱敏原因，按重试上限处理。' },
    { title:'实例成员', count:data.members.filter(m=>m.status==='active').length, to:'/admin/members', detail:'本地、LDAP、OIDC 的演示账号。' },
  ] as const
  return <section aria-label="运营总览" className="grid gap-4">
    <h2 className="text-xl font-semibold">运营总览</h2>
    <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">{stats.map(entry=><Card key={entry.title}><CardHeader><CardTitle>{entry.title}</CardTitle><CardDescription>{entry.detail}</CardDescription></CardHeader><CardContent><p className="text-3xl font-semibold tabular-nums">{entry.count}</p></CardContent><CardFooter><Button asChild variant="outline" size="sm"><Link to={entry.to} search={'queue' in entry?{queue:entry.queue}:{}}>查看记录<span className="sr-only">：{entry.title}</span></Link></Button></CardFooter></Card>)}</div>
    <Note title="这里不生成质量总分">格式检查、客户端任务验证、人工精选和内容可见性单独呈现。没有实际运行数据时，不推测成功率或模型成本。</Note>
  </section>
}

function useAdminActions() {
  const {commitAdmin,adminOutcome}=useDemo()
  const [pending,setPending]=useState<Confirmation|null>(null)
  const [operation,setOperation]=useState('')
  function requireReason(config:Omit<Confirmation,'commit'>,command:AdminCommand) {
    setPending({...config,commit:reason=>setOperation(commitAdmin(command,reason))})
  }
  const outcome=adminOutcome?.id===operation?adminOutcome:undefined
  const message=outcome?.status==='applied'?`已模拟执行「${outcome.action}」，已记录到审计。`
    :outcome?'未执行，且未写入成功审计。请核对当前权限、目标状态与填写内容。':''
  return { message, pending, requireReason, onClose:()=>setPending(null) }
}

function ActionResult({text}: {text:string}) {return text ? <p role="status" className="text-sm text-muted-foreground">{text}</p> : null}

export function AdminContentPage() {
  const {data}=useDemo()
  const search=contentRoute.useSearch()
  const selectedVersion=search.version
  const navigate=contentRoute.useNavigate()
  const [query,setQuery]=useState('')
  const ops=useAdminActions()
  const works=data.works.filter(item=>item.visibility==='public')
  const {work,missingVersion}=resolveAdminContent(works,search)
  const keyword=query.trim().toLowerCase()
  const results=works.filter(item=>!keyword||`${item.title} ${item.id} ${item.maintainer}`.toLowerCase().includes(keyword))
  function setFeatured(item:Work) {
    const action=item.featured?'取消精选':'设为精选'
    ops.requireReason({title:`${action}：${item.title}`,description:'精选只是一种运营标记，不代表任务验证通过。',action},{type:'feature',workId:item.id,expected:item.featured})
  }
  function setRecommendation(item:Work,version:WorkVersion) {
    ops.requireReason({title:`推荐 ${item.title} ${version.id}`,description:'替换作品默认打开的版本，不会修改任何历史快照或旧链接。',action:'设为推荐版本'},{type:'recommend',workId:item.id,versionId:version.id,expected:item.recommended})
  }
  function withdraw(item:Work,version:WorkVersion) {
    ops.requireReason({title:`撤回 ${item.title} ${version.id}`,description:'撤回后，本会话不能再预览或获取此版。若它是推荐版，作品从发现页移除，不会自动回退。独立演示窗口不共享此会话状态。',action:'撤回版本',destructive:true},{type:'withdraw',workId:item.id,versionId:version.id})
  }
  return <div className="grid gap-4">
    <Card className="min-w-0"><CardHeader><CardTitle>公开内容与版本</CardTitle><CardDescription>日常管理仅列出公开作品。撤回单版和精选分别管理，不覆盖历史文件。</CardDescription></CardHeader><CardContent className="grid min-w-0 gap-3">
      <FieldGroup><Field><FieldLabel htmlFor="admin-work-query">查找作品</FieldLabel><Input id="admin-work-query" type="search" placeholder="作品、ID 或维护者" value={query} maxLength={100} onChange={event=>setQuery(event.target.value)} /></Field></FieldGroup>
      {results.length?<div role="region" aria-label="公开作品列表" tabIndex={0} className="max-h-72 overflow-auto rounded-md border"><Table aria-label="作品管理"><TableHeader><TableRow><TableHead>作品</TableHead><TableHead className="hidden md:table-cell">维护者</TableHead><TableHead className="hidden md:table-cell">推荐版本</TableHead><TableHead className="text-right md:text-left">操作</TableHead></TableRow></TableHeader><TableBody>
        {results.map(item=><TableRow key={item.id} data-state={work?.id===item.id?'selected':undefined}>
          <TableCell className="whitespace-normal"><div className="flex flex-wrap items-center gap-x-2 gap-y-1"><span className="max-w-56 wrap-anywhere">{item.title}</span><Badge variant="outline">{workKinds[item.kind]}</Badge></div><p className="mt-1 text-xs text-muted-foreground md:hidden">{item.maintainer} · {item.recommended ?? '未设推荐版'}</p></TableCell>
          <TableCell className="hidden md:table-cell">{item.maintainer}</TableCell><TableCell className="hidden md:table-cell">{item.recommended ?? '未设定'}</TableCell>
          <TableCell className="text-right md:text-left"><Button size="sm" variant="ghost" aria-pressed={work?.id===item.id} onClick={()=>void navigate({search:{work:item.id},replace:true,resetScroll:false})}>查看版本<span className="sr-only">：{item.title}</span></Button></TableCell>
        </TableRow>)}
      </TableBody></Table></div>:<NoResults title="没有匹配的公开作品" detail="换个关键词后重试。" />}
    </CardContent></Card>
    {work ? <Card className="min-w-0"><CardHeader><CardTitle>{work.title} · 版本管理</CardTitle><CardDescription aria-live="polite">{work.featured?'当前为人工精选':'未设精选'}{selectedVersion!==undefined?` · 指定版次：${selectedVersion}`:''}</CardDescription></CardHeader><CardContent>
      <Table aria-label={`${work.title}的版本`}><TableHeader><TableRow><TableHead>版本</TableHead><TableHead className="hidden md:table-cell">状态</TableHead><TableHead className="hidden md:table-cell">发布说明</TableHead><TableHead className="text-right md:text-left">操作</TableHead></TableRow></TableHeader><TableBody>{work.versions.map(version=>{
        const status=version.state==='withdrawn'?'已撤回':version.id===work.recommended?'已发布 · 推荐':'已发布'
        return <TableRow key={version.id} data-state={selectedVersion===version.id?'selected':undefined}>
          <TableCell className="whitespace-normal wrap-anywhere">{version.id}{selectedVersion===version.id?<span className="sr-only">（指定版次）</span>:null}<div className="mt-1 grid justify-items-start gap-1 md:hidden"><Badge variant="outline">{status}</Badge><p className="text-xs text-muted-foreground">{version.notes}</p></div></TableCell>
          <TableCell className="hidden md:table-cell"><Badge variant="outline">{status}</Badge></TableCell><TableCell className="hidden min-w-28 whitespace-normal wrap-anywhere md:table-cell">{version.notes}</TableCell>
          <TableCell className="text-right md:text-left">{version.state==='published'?<div className="flex flex-col items-end gap-1 md:flex-row md:flex-wrap md:items-center">{work.recommended!==version.id?<Button size="sm" variant="outline" onClick={()=>setRecommendation(work,version)}>设为推荐<span className="sr-only">：{version.id}</span></Button>:null}<Button size="sm" variant="ghost" onClick={()=>withdraw(work,version)}>撤回<span className="sr-only">：{version.id}</span></Button></div>:'—'}</TableCell>
        </TableRow>
      })}</TableBody></Table>
    </CardContent><CardFooter className="flex-wrap gap-2"><Button size="sm" variant="outline" onClick={()=>setFeatured(work)} disabled={!work.featured&&!work.recommended}>{work.featured?'取消精选':'设为精选'}</Button><Button size="sm" variant="ghost" asChild><Link to="/works/$workId" params={{workId:work.id}} search={{version:selectedVersion}}>查看社区详情</Link></Button></CardFooter></Card> : <NoResults title={missingVersion?'指定版次不存在':'没有可管理的公开作品'} detail="未自动切换到其他作品或版本，请从公开作品列表重新选择。" />}
    <ActionResult text={ops.message} /><ConfirmReason pending={ops.pending} onClose={ops.onClose} />
  </div>
}

const feedbackLabels={open:'待处理',tracking:'跟进中',resolved:'已解决',dismissed:'已驳回'} as const
export function AdminReportsPage() {
  const {data}=useDemo()
  const {queue}=reportsRoute.useSearch()
  const navigate=reportsRoute.useNavigate()
  const ops=useAdminActions()
  function resolve(item:Feedback,status:'dismissed'|'resolved') {
    const action=status==='dismissed'?'驳回举报':'记录已处置'
    ops.requireReason({ title:`${action}：${item.title}`,description:'这只更新举报记录，不等于撤回作品。操作理由留在管理员审计中。',action },{type:'report',feedbackId:item.id,result:status})
  }
  const list=(kind:Feedback['kind'])=>{
    const items=visibleAdminFeedback(data,kind)
    return items.length?items.map(item=>{
      const work=data.works.find(w=>w.id===item.workId)
      const publicTarget=work?.visibility==='public'&&work.versions.some(v=>v.id===item.version)
      return <Card key={item.id} className="min-w-0 wrap-anywhere"><CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{publicTarget?work.title:'关联作品当前不可公开查看'} · {item.version} · {item.date} · {item.assignedTo}</CardDescription></CardHeader><CardContent className="grid gap-2 text-sm">
        <div><Badge variant="outline">{kind==='report'&&item.status==='resolved'?'已处置':feedbackLabels[item.status]}</Badge></div>
        {item.expected?<p><strong>期望：</strong>{item.expected}</p>:null}<p><strong>{kind==='report'?'举报说明':'实际结果'}：</strong>{item.actual}</p>{item.result?<p><strong>处理记录：</strong>{item.result.explanation}{item.result.fixedVersion?` · 修复版 ${item.result.fixedVersion}`:''}</p>:null}
      </CardContent><CardFooter className="flex-wrap gap-2">{publicTarget?<><Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{workId:item.workId}} search={{version:item.version}}>查看社区版次</Link></Button><Button asChild variant="outline" size="sm"><Link to="/admin/content" search={{work:item.workId,version:item.version}}>管理对应版次</Link></Button></>:null}
        {kind==='report'&&item.status==='open'?<><Button variant="ghost" size="sm" onClick={()=>resolve(item,'dismissed')}>驳回</Button><Button size="sm" onClick={()=>resolve(item,'resolved')}>标记已处置</Button></>:null}</CardFooter></Card>
    }):<NoResults title="没有记录" detail="该分流暂时没有需要查看的记录。" />
  }
  return <div className="grid gap-4"><h2 className="text-xl font-semibold">反馈与举报</h2><Tabs value={queue??'report'} onValueChange={value=>void navigate({search:{queue:value==='quality'?'quality':undefined},replace:true,resetScroll:false})}><TabsList aria-label="问题分流"><TabsTrigger value="report">举报队列</TabsTrigger><TabsTrigger value="quality">质量问题</TabsTrigger></TabsList><TabsContent value="report" className="grid gap-3">{list('report')}</TabsContent><TabsContent value="quality" className="grid gap-3">{list('quality')}</TabsContent></Tabs><ActionResult text={ops.message} /><ConfirmReason pending={ops.pending} onClose={ops.onClose} /></div>
}

export function AdminMembersPage() {
  const {data}=useDemo()
  const ops=useAdminActions()
  function toggle(member:Member) {
    if(member.recovery)return
    const active=member.status==='active', action=active?'停用成员':'恢复成员'
    ops.requireReason({title:`${action}：${member.name}`,description:active?'此成员在当前演示会话中将不能再被选为登录身份。正式系统还须撤销全部登录会话与 Agent 委托。':'只恢复成员访问状态，不改变其身份绑定和角色。',action,destructive:active},{type:'member',memberId:member.id,expected:member.status})
  }
  return <div className="grid gap-4"><Card className="min-w-0"><CardHeader><CardTitle>成员与身份</CardTitle><CardDescription>查看登录来源和角色。应急管理员不在普通停用流程内。</CardDescription></CardHeader><CardContent><Table aria-label="成员状态"><TableHeader><TableRow><TableHead>成员</TableHead><TableHead>身份来源</TableHead><TableHead>角色</TableHead><TableHead>状态</TableHead><TableHead>操作</TableHead></TableRow></TableHeader><TableBody>{data.members.map(m=><TableRow key={m.id}><TableCell>{m.name}</TableCell><TableCell>{m.identity}</TableCell><TableCell>{m.role}{m.recovery?' · 应急':''}</TableCell><TableCell><Badge variant="outline">{m.status==='active'?'正常':'已停用'}</Badge></TableCell><TableCell><Button variant="outline" size="sm" disabled={m.recovery} onClick={()=>toggle(m)}>{m.status==='active'?'停用':'恢复'}<span className="sr-only">：{m.name}</span></Button></TableCell></TableRow>)}</TableBody></Table></CardContent></Card><ActionResult text={ops.message} /><ConfirmReason pending={ops.pending} onClose={ops.onClose} /></div>
}

export function AdminJobsPage() {
  const {data}=useDemo()
  const ops=useAdminActions()
  function retry(job:Job) {
    if(!canRetry(job))return
    ops.requireReason({title:`重试 ${job.type}：${job.target}`,description:'只有失败且尝试少于三次的任务可重新排队。不运行真实仓库导入或检查。',action:'重试作业'},{type:'retry',jobId:job.id,expectedAttempts:job.attempts})
  }
  return <div className="grid gap-4"><Card className="min-w-0"><CardHeader><CardTitle>导入与检查作业</CardTitle><CardDescription>只展示脱敏概要；部署后应由具备权限的工作进程消费任务。</CardDescription></CardHeader><CardContent><Table aria-label="后台作业"><TableHeader><TableRow><TableHead>目标 / 类型</TableHead><TableHead>状态</TableHead><TableHead>尝试</TableHead><TableHead>信息</TableHead><TableHead>操作</TableHead></TableRow></TableHeader><TableBody>{data.jobs.map(job=><TableRow key={job.id}><TableCell>{job.target}<br /><span className="text-muted-foreground">{job.type}</span></TableCell><TableCell><Badge variant="outline">{job.status==='failed'?'失败':job.status==='queued'?'已排队':'已完成'}</Badge></TableCell><TableCell>{job.attempts} / 3</TableCell><TableCell>{job.message}</TableCell><TableCell><Button variant="outline" size="sm" disabled={!canRetry(job)} onClick={()=>retry(job)}>重试<span className="sr-only">：{job.target}</span></Button></TableCell></TableRow>)}</TableBody></Table></CardContent></Card><ActionResult text={ops.message} /><ConfirmReason pending={ops.pending} onClose={ops.onClose} /></div>
}

export function AdminSettingsPage() {
  const {data}=useDemo()
  const [settings,setSettings]=useState<Omit<Settings,'mode'>>(data.settings)
  const [error,setError]=useState<'host'|'unchanged'|null>(null)
  const ops=useAdminActions()
  function submit(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const gitHost=settings.gitHost.trim().toLowerCase()
    if (!isValidGitHost(gitHost)) {setError('host');return}
    const {registration,ldap,oidc}=settings
    const current=data.settings
    if (registration===current.registration&&ldap===current.ldap&&oidc===current.oidc&&gitHost===current.gitHost) {setError('unchanged');return}
    setError(null)
    ops.requireReason({title:'保存实例策略',description:'只更新示例策略视图，不写入真实配置，不验证目录服务。部署环境不在此处修改。',action:'保存策略'},{type:'settings',expected:current,changes:{registration,ldap,oidc,gitHost}})
  }
  return <div className="grid gap-4"><Note title="配置状态，不是密钥管理器">内网与公网部署各自管理身份和 Git 网络策略。此页不得填真实目录地址、密钥或口令。</Note><form onSubmit={submit}><Card><CardHeader><CardTitle>实例设置</CardTitle><CardDescription>核对自助注册、LDAP 与 OIDC 状态，以及允许的 Git 来源。</CardDescription></CardHeader><CardContent><FieldGroup>
    <dl className="grid gap-1 text-sm"><dt className="font-medium">部署环境</dt><dd><Badge variant="outline">{data.settings.mode}</Badge></dd><dd className="text-muted-foreground">由部署配置决定，不能通过后台表单切换网络边界。</dd></dl>
    <FieldGroup className="grid gap-4 sm:grid-cols-3">{([['registration','自助注册'],['ldap','LDAP 登录'],['oidc','OAuth2 / OIDC']] as const).map(([key,label])=><Field key={key}><FieldLabel htmlFor={`setting-${key}`}>{label}</FieldLabel><Select value={settings[key]?'on':'off'} onValueChange={value=>{setSettings(s=>({...s,[key]:value==='on'}));setError(null)}}><SelectTrigger id={`setting-${key}`} className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="on">启用</SelectItem><SelectItem value="off">停用</SelectItem></SelectGroup></SelectContent></Select></Field>)}</FieldGroup>
    <Field data-invalid={error==='host'}><FieldLabel htmlFor="allowed-git">Git 来源主机（示例）</FieldLabel><Input id="allowed-git" value={settings.gitHost} maxLength={255} aria-invalid={error==='host'} aria-describedby={`git-host-hint${error==='host'?' git-host-error':''}`} onChange={event=>{setSettings(s=>({...s,gitHost:event.target.value}));setError(null)}} /><FieldDescription id="git-host-hint">生产由管理员配置允许的主机和端口；这个表单不发起联网。</FieldDescription>{error==='host'?<p id="git-host-error" role="alert" className="text-sm text-destructive">请输入域名或主机名；可带 1–65535 的端口，不含 URL、路径或凭据。</p>:null}</Field>
    {error==='unchanged'?<p role="status" className="text-sm text-muted-foreground">没有待保存的更改。</p>:null}
  </FieldGroup></CardContent><CardFooter><Button type="submit">审阅保存</Button></CardFooter></Card></form><ActionResult text={ops.message} /><ConfirmReason pending={ops.pending} onClose={ops.onClose} /></div>
}

export function AdminAuditPage() {
  const {data}=useDemo()
  const [q,setQ]=useState('')
  const query=q.trim().toLowerCase()
  const records=data.audit.filter(a=>!query||`${a.id} ${a.actor} ${a.action} ${a.target} ${a.at}`.toLowerCase().includes(query))
  return <Card className="min-w-0"><CardHeader><CardTitle>操作审计</CardTitle><CardDescription>示例记录含操作者、动作、对象、理由和时间。刷新后重置，不可用作合规凭证。</CardDescription></CardHeader><CardContent className="grid min-w-0 gap-4"><FieldGroup><Field><FieldLabel htmlFor="audit-query">查找审计记录</FieldLabel><Input id="audit-query" type="search" placeholder="记录编号、操作者、对象、动作或日期" value={q} onChange={event=>setQ(event.target.value)} /></Field></FieldGroup>
    {records.length?<Table aria-label="操作审计"><TableHeader><TableRow><TableHead>时间</TableHead><TableHead>操作者</TableHead><TableHead>动作</TableHead><TableHead>对象</TableHead><TableHead>理由</TableHead></TableRow></TableHeader><TableBody>{records.map(a=><TableRow key={a.id}><TableCell>{a.at}</TableCell><TableCell>{a.actor}</TableCell><TableCell className="min-w-24 whitespace-normal">{a.action}<code className="mt-1 block max-w-42 text-xs text-muted-foreground wrap-anywhere">{a.id}</code></TableCell><TableCell className="min-w-28 whitespace-normal wrap-anywhere">{a.target}</TableCell><TableCell className="min-w-32 whitespace-normal wrap-anywhere">{a.reason}</TableCell></TableRow>)}</TableBody></Table>:<NoResults title="没有匹配的审计记录" detail="试试缩短关键词。" />}
  </CardContent></Card>
}
