import assert from 'node:assert/strict'
import test from 'node:test'
import { availableFixVersions, canReadFeedback, canReadWork, canRetry, editWorkTags, findWorkVersion, forkWork, getVersionPreview, matchesWorkTags, normalizeTagSearch, parseWorkTags, publicWorkTags, recordEvidence, recommendedAfterWithdrawal, toggleWorkTag, updateQualityFeedback, validateDraft, validateVersionSearch, validateWorkTags, workLikes } from '../src/lib/domain.ts'
import { seed } from '../src/lib/sample-data.ts'

test('draft gates distinguish missing fields from the format/check engine', () => {
  const [draft] = seed.drafts
  assert.deepEqual(validateDraft(draft), [])
  const failures=validateDraft({...draft,title:'  ',example:' ',version:'current',source:'https://user:secret@git.example.invalid/team/app.git'})
  assert.equal(failures.length,4)
  assert.equal(validateDraft({...draft,source:'https://git.example.invalid/team/app.git?key=secret'}).length,1)
  assert.equal(validateDraft({...draft,method:'upload', source:'weekly.zip'}).length,0)
})

test('withdrawing recommended does not silently switch to an older version', () => {
  const work=seed.works[0]
  assert.equal(recommendedAfterWithdrawal(work,'v1.2.0'),null)
  assert.equal(recommendedAfterWithdrawal(work,'v1.1.0'),'v1.2.0')
})

test('private works and reports follow separate read boundaries', () => {
  const privateWork={...seed.works[0],visibility:'owner' as const}
  assert.equal(canReadWork(seed.works[0],null),true)
  assert.equal(canReadWork(privateWork,null),false)
  assert.equal(canReadWork(privateWork,'member'),false)
  assert.equal(canReadWork(privateWork,'author'),true)
  assert.equal(canReadWork(privateWork,'admin'),false)
  const [quality,report]=seed.feedback
  const reportWork=seed.works.find(work=>work.id===report.workId)
  assert.equal(canReadFeedback(quality,seed.works[0],'author'),true)
  assert.equal(canReadFeedback(quality,seed.works[0],'member'),true)
  assert.equal(canReadFeedback(quality,privateWork,'admin'),false)
  assert.equal(canReadFeedback(report,reportWork,'author'),true)
  assert.equal(canReadFeedback(report,reportWork,'member'),false)
  assert.equal(canReadFeedback(report,reportWork,'admin'),true)
})

test('only an absent version query follows the recommendation', () => {
  const work=seed.works[1]
  assert.equal(findWorkVersion(work,validateVersionSearch({}).version)?.id,work.recommended)
  assert.equal(findWorkVersion(work,validateVersionSearch({version:'v1.2.0'}).version)?.id,'v1.2.0')
  for (const version of ['',null,1,['v1.2.0','v1.3.0'],'missing','a'.repeat(90)]) {
    assert.equal(findWorkVersion(work,validateVersionSearch({version}).version),undefined)
  }
})

test('maintainer resolves a quality issue only from tracking and can point to a later available release', () => {
  const [item]=seed.feedback
  const work=seed.works[0]
  assert.deepEqual(availableFixVersions(work,item.version).map(v=>v.id),['v1.2.0'])
  assert.deepEqual(availableFixVersions(work,'missing'),[])
  assert.deepEqual(availableFixVersions(work,work.recommended!),[])
  const request={status:'resolved',explanation:'  已用场景样例复查。',fixedVersion:'v1.2.0'} as const
  assert.equal(updateQualityFeedback(seed,'author',item.id,request),seed)
  assert.equal(updateQualityFeedback(seed,'member',item.id,{status:'tracking'}),seed)
  assert.equal(updateQualityFeedback(seed,'admin',item.id,{status:'tracking'}),seed)
  assert.equal(updateQualityFeedback(seed,'author',seed.feedback[1].id,{status:'tracking'}),seed)
  const tracking=updateQualityFeedback(seed,'author',item.id,{status:'tracking'})
  assert.equal(tracking.feedback[0].status,'tracking')
  assert.equal(updateQualityFeedback(tracking,'author',item.id,{...request,fixedVersion:item.version}),tracking)
  assert.equal(updateQualityFeedback(tracking,'author',item.id,{...request,explanation:' '}),tracking)
  const withdrawn={...tracking,works:[{...work,versions:[{...work.versions[0],state:'withdrawn' as const},work.versions[1]]},...tracking.works.slice(1)]}
  assert.equal(updateQualityFeedback(withdrawn,'author',item.id,request),withdrawn)
  const done=updateQualityFeedback(tracking,'author',item.id,request)
  assert.deepEqual(done.feedback[0].result,{explanation:'已用场景样例复查。',fixedVersion:'v1.2.0'})
  assert.equal(done.feedback[0].status,'resolved')
  assert.equal(done.works,tracking.works)
})

test('a Fork copies only the requested public version into an independent private work', () => {
  const source=seed.works[0]
  const current=forkWork(seed,'member',source.id,'v1.2.0','fork-weekly')
  const copied=current.works[0]
  assert.equal(copied.maintainer,'明镜')
  assert.equal(copied.visibility,'owner')
  assert.deepEqual(copied.forkedFrom,{workId:source.id,title:source.title,author:source.maintainer,version:'v1.2.0'})
  assert.deepEqual(copied.versions.map(v=>v.id),['v1.2.0'])
  assert.deepEqual(copied.versions[0].files,source.versions[0].files)
  assert.notEqual(copied.versions[0].files,source.versions[0].files)
  assert.deepEqual(copied.tags,source.tags)
  assert.notEqual(copied.tags,source.tags)
  assert.deepEqual(copied.versions[0].evidence,[])
  assert.equal(copied.allowFork,false)
  assert.equal(canReadWork(copied,'author'),false)
  assert.equal(forkWork(seed,null,source.id,'v1.2.0','guest-fork'),seed)
  assert.equal(forkWork(seed,'member','knowledge','v1.0.0','disabled-fork'),seed)
  const withdrawn={...seed,works:[{...source,versions:source.versions.map(v=>({...v,state:'withdrawn' as const}))}]}
  assert.equal(forkWork(withdrawn,'member',source.id,'v1.2.0','withdrawn-fork'),withdrawn)
})

test('feed and detail share the same aggregate likes, without changing seed counts', () => {
  const work=seed.works[0]
  const changed={...seed,activity:{...seed.activity,member:{...seed.activity.member,likes:[work.id]}}}
  assert.equal(workLikes(changed,work),workLikes(seed,work)+1)
})

test('only failed jobs within attempt budget can be queued again', () => {
  const job=seed.jobs[0]
  assert.equal(canRetry(job),true)
  assert.equal(canRetry({...job,status:'queued'}),false)
  assert.equal(canRetry({...job,attempts:3}),false)
})

test('work tags are optional, deduplicated and limited to five in drafts and existing works', () => {
  const tags=parseWorkTags(' 地图 、 Map ,地图, map， 可视化、地图 研发  ')
  assert.deepEqual(tags,['地图','Map','可视化','地图 研发'])
  assert.equal(validateWorkTags([]),undefined)
  const six=[...tags,'文档','设计']
  assert.match(validateWorkTags(six)??'',/最多 5/)
  assert.match(validateWorkTags(['一'.repeat(25)])??'',/24/)
  assert.equal(validateDraft({...seed.drafts[0],tags:six}).length,1)
  const work=seed.works[0]
  assert.equal(editWorkTags(seed,'author',work.id,six),seed)
  assert.equal(editWorkTags(seed,'member',work.id,tags),seed)
  const changed=editWorkTags(seed,'author',work.id,[...tags,'map'])
  assert.deepEqual(changed.works[0].tags,tags)
  assert.equal(changed.works[0].versions,work.versions)
})

test('public tag choices exclude private and unavailable works; multi-select matches any tag', () => {
  const first=seed.works[0]
  const second=seed.works[1]
  const privateWork={...first,visibility:'owner' as const,tags:['仅自己']}
  const withdrawn={...second,versions:second.versions.map(v=>({...v,state:'withdrawn' as const})),tags:['已撤回']}
  const noRecommendation={...first,recommended:null,tags:['不在发现流']}
  assert.deepEqual(new Set(publicWorkTags([first,second,privateWork,withdrawn,noRecommendation])),new Set([...first.tags,...second.tags]))
  const selected=normalizeTagSearch(['地图',' 写作 ','地图',false])
  assert.equal(matchesWorkTags(first,selected),true)
  assert.equal(matchesWorkTags(second,selected),true)
  assert.equal(matchesWorkTags(seed.works[2],selected),false)
  assert.deepEqual(toggleWorkTag(selected,'地图'),['写作'])
  assert.equal(toggleWorkTag(['写作'],'写作'),undefined)
  assert.deepEqual(normalizeTagSearch('MAP'),['map'])
})

test('interactive and document previews use the same file text as the selected version', () => {
  const [latest,previous]=seed.works[1].versions
  assert.equal(getVersionPreview(latest)?.text,latest.files?.[0].text)
  assert.match(getVersionPreview(latest)?.text??'',/data-route="valley"/)
  assert.doesNotMatch(getVersionPreview(previous)?.text??'',/data-route="valley"/)
  assert.equal(getVersionPreview({...latest,state:'withdrawn'}),undefined)
  assert.equal(getVersionPreview({...latest,files:[{path:'index.html'}]}),undefined)
  const document=seed.works.find(item=>item.id==='city-index')!.versions[0]
  assert.equal(getVersionPreview(document)?.kind,'document')
  assert.equal(getVersionPreview(document)?.text,document.files?.[0].text)
  const copied=forkWork(seed,'member','ridge',previous.id,'fork-ridge').works[0]
  assert.deepEqual(getVersionPreview(copied.versions[0]),getVersionPreview(previous))
})

test('bundled Skill and MCP examples show original manifests without claiming validation', () => {
  for (const work of seed.works.filter(item=>item.kind==='skill')) {
    for (const version of work.versions) {
      const file=version.files?.find(entry=>entry.path===`${work.id}/SKILL.md`)
      assert.match(file?.text??'',new RegExp(`^---\\nname: ${work.id}\\ndescription: .+\\n---\\n`))
      assert.equal(version.formatCheck,'unchecked')
    }
  }
  const version=seed.works.find(item=>item.id==='knowledge')!.versions[0]
  const descriptor=JSON.parse(version.files!.find(entry=>entry.path==='server.json')!.text!)
  assert.equal(descriptor.version,version.id.slice(1))
  assert.deepEqual(descriptor.remotes,[{type:'streamable-http',url:'https://knowledge.example.invalid/mcp'}])
  assert.equal(version.formatCheck,'unchecked')
})

test('manual evidence is attached only to the selected published Skill version by its maintainer', () => {
  const work = seed.works[0]
  const entry = { ...work.versions[0].evidence[0], id:'evidence-qa' }
  const updated = recordEvidence(seed, 'author', work.id, 'v1.1.0', entry)
  assert.equal(updated.works[0].versions[1].evidence[0]?.id, entry.id)
  assert.equal(updated.works[0].versions[0], work.versions[0])
  assert.equal(updated.works[0].versions[1].source, work.versions[1].source)
  assert.equal(updated.works[0].versions[1].formatCheck, work.versions[1].formatCheck)
  assert.equal(work.versions[1].evidence.length, 0)
  assert.equal(recordEvidence(seed, 'member', work.id, 'v1.1.0', entry), seed)
  const withdrawn = {...seed, works:[{...work, versions:[{...work.versions[0],state:'withdrawn' as const},work.versions[1]]},...seed.works.slice(1)]}
  assert.equal(recordEvidence(withdrawn, 'author', work.id, 'v1.2.0', entry), withdrawn)
})
