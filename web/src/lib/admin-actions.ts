import { canRetry, demonstration, isDemoRoleActive, recommendedAfterWithdrawal, validateVersionSearch, type Audit, type Data, type DemoRole, type Member, type Settings, type Work } from './domain.ts'

export type AdminCommand =
  | { type:'feature'; workId:string; expected:boolean }
  | { type:'recommend'; workId:string; versionId:string; expected:string|null }
  | { type:'withdraw'; workId:string; versionId:string }
  | { type:'report'; feedbackId:string; result:'dismissed'|'resolved' }
  | { type:'member'; memberId:string; expected:Member['status'] }
  | { type:'retry'; jobId:string; expectedAttempts:number }
  | { type:'settings'; expected:Settings; changes:Omit<Settings,'mode'> }

type ActionResult = 'applied'|'denied'|'stale'|'invalid'
export type AdminOutcome = { id:string; action?:string; status:ActionResult }
type AuditRequest = Pick<Audit,'id'|'at'|'reason'>

export function validateAdminContentSearch(search:Record<string,unknown>): {work?:string;version?:string} {
  const {work}=search
  return {work:work===undefined?undefined:typeof work==='string'&&work.length<=100?work:'',...validateVersionSearch(search)}
}

export function resolveAdminContent(publicWorks:readonly Work[],search:ReturnType<typeof validateAdminContentSearch>) {
  if (search.work===undefined) return {work:search.version===undefined?publicWorks[0]:undefined,missingVersion:false}
  const work=publicWorks.find(item=>item.id===search.work)
  if (!work) return {work:undefined,missingVersion:false}
  if (search.version!==undefined&&!work.versions.some(item=>item.id===search.version)) return {work:undefined,missingVersion:true}
  return {work,missingVersion:false}
}

export function isValidGitHost(value:string) {
  const [host,port,...rest]=value.split(':')
  return !rest.length && host.length>0 && host.length<=253 && host.split('.').every(label=>
    /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(label),
  ) && (port===undefined || /^\d{1,5}$/.test(port)&&Number(port)>0&&Number(port)<=65535)
}

function sameSettings(a:Settings,b:Settings) {
  return a.mode===b.mode&&a.registration===b.registration&&a.ldap===b.ldap&&a.oidc===b.oidc&&a.gitHost===b.gitHost
}

// Prototype model only; production must enforce these invariants server-side.
export function applyAdminCommand(data:Data,role:DemoRole,command:AdminCommand,request:AuditRequest): {data:Data;outcome:AdminOutcome} {
  const stop=(status:Exclude<ActionResult,'applied'>)=>({data,outcome:{id:request.id,status}})
  if (role!=='admin'||!isDemoRoleActive(data.members,role)) return stop('denied')
  const reason=request.reason.trim()
  if (!reason||reason.length>400) return stop('invalid')
  if (data.audit.some(entry=>entry.id===request.id)) return stop('stale')
  function applied(next:Data,action:string,target:string) {
    const entry:Audit={...request,reason,action,target,actor:demonstration.admin.name}
    return {data:{...next,audit:[entry,...data.audit]},outcome:{id:request.id,status:'applied' as const,action}}
  }
  if (command.type==='feature'||command.type==='recommend'||command.type==='withdraw') {
    const work=data.works.find(item=>item.id===command.workId)
    if (!work||work.visibility!=='public') return stop('stale')
    const change=(patch:Partial<typeof work>)=>({...data,works:data.works.map(item=>item===work?{...work,...patch}:item)})
    if (command.type==='feature') {
      if (work.featured!==command.expected||(!work.featured&&!work.versions.some(v=>v.id===work.recommended&&v.state==='published'))) return stop('stale')
      return applied(change({featured:!work.featured}),work.featured?'取消精选':'设为精选',`${work.title} · ${work.id}`)
    }
    const version=work.versions.find(item=>item.id===command.versionId)
    if (!version||version.state!=='published') return stop('stale')
    const target=`${work.title} · ${work.id} @ ${version.id}`
    if (command.type==='recommend') {
      if (work.recommended!==command.expected||work.recommended===version.id) return stop('stale')
      return applied(change({recommended:version.id}),'设为推荐版本',target)
    }
    return applied(change({recommended:recommendedAfterWithdrawal(work,version.id),versions:work.versions.map(v=>v===version?{...v,state:'withdrawn'}:v)}),'撤回版本',target)
  }
  if (command.type==='report') {
    const item=data.feedback.find(f=>f.id===command.feedbackId)
    if (!item||item.kind!=='report'||item.status!=='open') return stop('stale')
    const feedback=data.feedback.map(f=>f===item?{...f,status:command.result}:f)
    return applied({...data,feedback},command.result==='dismissed'?'驳回举报':'记录已处置',item.id)
  }
  if (command.type==='member') {
    const member=data.members.find(m=>m.id===command.memberId)
    if (!member||member.recovery||member.status!==command.expected) return stop('stale')
    const active=member.status==='active'
    const members=data.members.map(m=>m===member?{...m,status:active?'disabled' as const:'active' as const}:m)
    return applied({...data,members},active?'停用成员':'恢复成员',`${member.name} · ${member.id}`)
  }
  if (command.type==='retry') {
    const job=data.jobs.find(j=>j.id===command.jobId)
    if (!job||job.attempts!==command.expectedAttempts||!canRetry(job)) return stop('stale')
    const jobs=data.jobs.map(j=>j===job?{...j,status:'queued' as const,attempts:j.attempts+1,message:'已加入示例重试队列；没有真实 worker。'}:j)
    return applied({...data,jobs},'重试作业',job.id)
  }
  const {registration,ldap,oidc,gitHost}=command.changes
  const settings:Settings={mode:data.settings.mode,registration,ldap,oidc,gitHost:gitHost.trim().toLowerCase()}
  if (!isValidGitHost(settings.gitHost)) return stop('invalid')
  if (!sameSettings(data.settings,command.expected)||sameSettings(data.settings,settings)) return stop('stale')
  return applied({...data,settings},'保存策略','当前演示实例')
}
