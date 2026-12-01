import assert from 'node:assert/strict'
import test from 'node:test'
import { applyAdminCommand, isValidGitHost, resolveAdminContent, validateAdminContentSearch } from '../src/lib/admin-actions.ts'
import { findWorkVersion, forkWork, getVersionPreview, isDemoRoleActive } from '../src/lib/domain.ts'
import { seed } from '../src/lib/sample-data.ts'

const audit={id:'audit-test',at:'2026-11-29 17:00',reason:'  回归检查  '}
const retry={type:'retry',jobId:'job-201',expectedAttempts:1} as const

test('malformed or missing targets never select a different work or version for moderation',()=>{
  const open=(search:Record<string,unknown>)=>resolveAdminContent(seed.works,validateAdminContentSearch(search))
  assert.equal(open({}).work?.id,seed.works[0].id)
  assert.equal(open({work:'ridge',version:'v1.2.0'}).work?.id,'ridge')
  assert.deepEqual(open({work:'ridge',version:42}),{work:undefined,missingVersion:true})
  for (const search of [{work:null},{work:'missing'},{work:['ridge']},{version:'v1.2.0'}]) assert.equal(open(search).work,undefined)
})

test('admin command denies wrong actor and incomplete confirmation without success audit',()=>{
  const denied=applyAdminCommand(seed,'author',retry,audit)
  assert.equal(denied.outcome.status,'denied')
  assert.equal(denied.data,seed)
  const badReason=applyAdminCommand(seed,'admin',retry,{...audit,reason:'  '})
  assert.equal(badReason.outcome.status,'invalid')
  assert.equal(badReason.data,seed)
})

test('retry applies once, and neither duplicate nor stale command adds an audit entry',()=>{
  const {data,outcome}=applyAdminCommand(seed,'admin',retry,audit)
  assert.equal(outcome.status,'applied')
  assert.equal(data.jobs[0].status,'queued')
  assert.equal(data.jobs[0].attempts,2)
  assert.equal(data.audit.length,seed.audit.length+1)
  assert.equal(data.audit[0].reason,'回归检查')
  assert.equal(applyAdminCommand(data,'admin',retry,audit).data,data)
  const stale=applyAdminCommand(data,'admin',retry,{...audit,id:'audit-new'})
  assert.equal(stale.data,data)
  assert.equal(stale.outcome.status,'stale')
})

test('withdrawal suppresses only the chosen public version and does not retarget fixed links',()=>{
  const cmd={type:'withdraw',workId:'ridge',versionId:'v1.3.0'} as const
  const {data,outcome}=applyAdminCommand(seed,'admin',cmd,audit)
  assert.equal(outcome.status,'applied')
  const ridge=data.works.find(w=>w.id==='ridge')!
  assert.equal(ridge.recommended,null)
  assert.equal(getVersionPreview(findWorkVersion(ridge,'v1.3.0')!),undefined)
  assert.equal(getVersionPreview(findWorkVersion(ridge,'v1.2.0')!)?.kind,'web')
  const withFork=forkWork(seed,'member','ridge','v1.3.0','private-test')
  const privateTarget=applyAdminCommand(withFork,'admin',{...cmd,workId:'private-test'},audit)
  assert.equal(privateTarget.data,withFork)
  assert.equal(privateTarget.outcome.status,'stale')
})

test('disabling a member affects demo sign-in, while recovery accounts cannot be disabled',()=>{
  const cmd={type:'member',memberId:'person-2',expected:'active'} as const
  const {data,outcome}=applyAdminCommand(seed,'admin',cmd,audit)
  assert.equal(outcome.status,'applied')
  assert.equal(isDemoRoleActive(data.members,'member'),false)
  assert.equal(forkWork(data,'member','ridge','v1.3.0','blocked'),data)
  const restored=applyAdminCommand(data,'admin',{...cmd,expected:'disabled'},{...audit,id:'restore'})
  assert.equal(isDemoRoleActive(restored.data.members,'member'),true)
  assert.equal(applyAdminCommand(seed,'admin',{...cmd,memberId:'person-4'},audit).data,seed)
})

test('resolving a report does not withdraw content or expose the audit reason as a reply',()=>{
  const {data,outcome}=applyAdminCommand(seed,'admin',{type:'report',feedbackId:'feedback-102',result:'resolved'},audit)
  assert.equal(outcome.status,'applied')
  assert.equal(data.feedback.find(item=>item.id==='feedback-102')?.status,'resolved')
  assert.equal(data.feedback.find(item=>item.id==='feedback-102')?.result,undefined)
  assert.equal(data.works,seed.works)
  assert.equal(applyAdminCommand(seed,'admin',{type:'report',feedbackId:'feedback-101',result:'resolved'},audit).data,seed)
})

test('strategy edit validates Git host, preserves deployment mode, and refuses stale input',()=>{
  for (const host of ['repo.example.invalid:65536','repo.example.invalid:0','-repo','foo..bar','https://git/a','user@git']) assert.equal(isValidGitHost(host),false,host)
  assert.equal(isValidGitHost('gitea:8443'),true)
  const cmd={type:'settings',expected:seed.settings,changes:{...seed.settings,gitHost:' Gitea.Example.Invalid:8443 ',mode:'公网联网'}} as const
  const changed=applyAdminCommand(seed,'admin',cmd,audit)
  assert.equal(changed.data.settings.gitHost,'gitea.example.invalid:8443')
  assert.equal(changed.data.settings.mode,seed.settings.mode)
  assert.equal(applyAdminCommand(changed.data,'admin',cmd,{...audit,id:'stale'}).data,changed.data)
})
