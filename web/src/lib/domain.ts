export const workKinds = {
  skill: 'Skill', site: '静态网页', doc: '文档', prompt: '提示词', mcp: 'MCP', plugin: '插件', bundle: '文件',
} as const
export type WorkKind = keyof typeof workKinds
/** 创建页不再出现类型下拉；bundle 只作为自动兜底类型出现在发现流筛选中。 */
export const creatableWorkKinds = ['skill', 'site', 'doc', 'prompt', 'mcp', 'plugin'] as const
export type Harness = 'Claude Code' | 'Codex CLI'
export type Visibility = 'public' | 'owner'
export type Role = 'member' | 'author' | 'admin'
export type DemoRole = Role | null
export const workEnvironments = { offline:'无需公网', intranet:'需内网服务', client:'依赖本地客户端' } as const
export type WorkEnvironment = keyof typeof workEnvironments
export type EvidenceRecord = {
  id: string; harness: Harness; harnessVersion?: string; environment: string;
  method: '人工' | '外部导入'; task: string; outcome: 'passed' | 'failed'; date: string; recordedBy: string;
}
export type WorkFile = { path: string; text?: string }
export type WorkVersion = {
  id: string; date: string; notes: string; source: string; state: 'published' | 'withdrawn';
  formatCheck: 'passed' | 'unchecked';
  taskSpec?: { expected: string; example: string };
  files?: WorkFile[]; requirements?: string[];
  previewEntry?: { kind: 'web' | 'document'; path: string };
  evidence: EvidenceRecord[];
}
export type Work = {
  id: string; title: string; kind: WorkKind; summary: string; maintainer: string;
  visibility: Visibility; featured: boolean; recommended: string | null; network: string; tags: string[];
  preview: 'map' | 'skill' | 'report' | 'mcp' | 'prompt' | 'plugin'; versions: WorkVersion[];
  cover?: string; sampleText?: string; environment?: WorkEnvironment; likes?: number; allowFork?: boolean;
  forkedFrom?: { workId: string; title: string; version: string; author: string };
}
export type Draft = {
  id: string; owner: string; title: string; kind: WorkKind; goal: string; expected: string; example: string;
  method: 'upload' | 'git'; source: string; visibility: Visibility; version: string;
  notes: string; dependencies: string; tags: string[]; allowFork?: boolean; state: 'draft' | 'checked' | 'published'; errors: string[];
}
export type Feedback = {
  id: string; workId: string; version: string; kind: 'quality' | 'report'; reporter: string; assignedTo: string;
  title: string; expected: string; actual: string; optionalEnvironment: string;
  status: 'open' | 'tracking' | 'resolved' | 'dismissed';
  result?: { explanation: string; fixedVersion?: string }; date: string;
}
export type Member = { id: string; name: string; identity: '本地' | 'LDAP' | 'OIDC'; role: '成员' | '管理员'; status: 'active' | 'disabled'; recovery?: boolean }
export type Job = { id: string; target: string; type: 'Git 导入' | '包检查' | '预览检查'; status: 'failed' | 'queued' | 'done'; message: string; attempts: number }
export type Audit = { id: string; actor: string; action: string; target: string; reason: string; at: string }
export type Settings = { registration: boolean; mode: '内网离线' | '公网联网'; ldap: boolean; oidc: boolean; gitHost: string }
export type Data = {
  works: Work[]; drafts: Draft[]; feedback: Feedback[]; members: Member[]; jobs: Job[]; audit: Audit[];
  settings: Settings; activity: Record<Role, { saved: Record<string, string>; likes: string[] }>;
}

export const demonstration = {
  member: { memberId:'person-2', name: '明镜', label: '成员' },
  author: { memberId:'person-1', name: '林见', label: '创作者' },
  admin: { memberId:'person-4', name: '雅集管理员', label: '管理员' },
} as const

export function isDemoRoleActive(members: readonly Member[], role: Role) {
  return members.some(member=>member.id===demonstration[role].memberId&&member.status==='active')
}

export function canReadWork(work: Work, role: DemoRole) {
  return work.visibility === 'public' || (role !== null && work.maintainer === demonstration[role].name)
}

export const maxWorkTags = 5
const maxWorkTagLength = 24

function cleanTag(value: string) {
  return value.normalize('NFC').trim().replace(/\s+/g, ' ')
}

export function workTagKey(value: string) {
  return cleanTag(value).toLowerCase()
}

export function normalizeWorkTags(values: readonly string[]) {
  const tags = new Map<string, string>()
  for (const value of values) {
    const label = cleanTag(value)
    const key = workTagKey(label)
    if (key && !tags.has(key)) tags.set(key, label)
  }
  return Array.from(tags.values())
}

export function parseWorkTags(input: string) {
  return normalizeWorkTags(input.split(/[,，、]+/))
}

export function validateWorkTags(values: readonly string[]) {
  const tags = normalizeWorkTags(values)
  if (tags.length > maxWorkTags) return `每件作品最多 ${maxWorkTags} 个标签。`
  if (tags.some(tag => Array.from(workTagKey(tag)).length > maxWorkTagLength)) return `每个标签最多 ${maxWorkTagLength} 个字符。`
}

export function canEditWorkTags(work: Work, role: DemoRole) {
  return role !== null && work.maintainer === demonstration[role].name
}

export function editWorkTags(data: Data, role: DemoRole, workId: string, values: readonly string[]) {
  const work = data.works.find(item => item.id === workId)
  if (!role||!isDemoRoleActive(data.members,role)||!work||!canEditWorkTags(work,role)||validateWorkTags(values)) return data
  const tags = normalizeWorkTags(values)
  return { ...data, works: data.works.map(item => item === work ? { ...item, tags } : item) }
}

export function publicWorkTags(works: readonly Work[]) {
  return normalizeWorkTags(works.flatMap(work =>
    work.visibility === 'public' && work.versions.some(version => version.id === work.recommended && version.state === 'published')
      ? work.tags : [],
  )).sort((a, b) => a.localeCompare(b, 'zh-Hans'))
}

export function normalizeTagSearch(value: unknown) {
  const values: unknown[] = Array.isArray(value) ? value : [value]
  const keys = normalizeWorkTags(values.filter((tag): tag is string => typeof tag === 'string'))
    .map(workTagKey).filter(tag => Array.from(tag).length <= maxWorkTagLength).sort()
  return keys.length ? keys : undefined
}

export function matchesWorkTags(work: Work, keys?: readonly string[]) {
  return !keys?.length || work.tags.some(tag => keys.includes(workTagKey(tag)))
}

export function toggleWorkTag(keys: readonly string[] | undefined, key: string) {
  return normalizeTagSearch(keys?.includes(key) ? keys.filter(tag => tag !== key) : [...(keys ?? []), key])
}

export function getVersionPreview(version: WorkVersion) {
  const entry = version.previewEntry
  if (version.state !== 'published' || !entry) return undefined
  const file = version.files?.find(item => item.path === entry.path)
  return file?.text !== undefined ? { ...entry, text: file.text } : undefined
}

export function validateVersionSearch(search:Record<string,unknown>): {version?:string} {
  // Distinguish malformed fixed links from a request for the recommendation.
  const value=search.version
  return {version:value===undefined?undefined:typeof value==='string'&&value.length<=80?value:''}
}

export function findWorkVersion(work:Work,requested?:string) {
  return work.versions.find(version=>version.id===(requested===undefined?work.recommended:requested))
}

export function ownsFeedbackSubmission(item:Feedback,role:DemoRole) {
  return role!==null&&item.reporter===demonstration[role].name
}

export function canReadFeedback(item:Feedback,work:Work|undefined,role:DemoRole) {
  return ownsFeedbackSubmission(item,role)||canManageQualityFeedback(item,work,role)||(role==='admin'&&(item.kind==='report'||work?.visibility==='public'))
}

export function canManageQualityFeedback(item:Feedback,work:Work|undefined,role:DemoRole) {
  return role!==null&&item.kind==='quality'&&!!work&&item.assignedTo===work.maintainer&&work.maintainer===demonstration[role].name
}

export function availableFixVersions(work:Work,reportedVersion:string) {
  const index=work.versions.findIndex(version=>version.id===reportedVersion)
  // Demo versions are ordered by publication (newest first), not by version text.
  return index<0?[]:work.versions.slice(0,index).filter(version=>version.state==='published')
}

export function updateQualityFeedback(data:Data,role:DemoRole,id:string,transition:{status:'tracking'}|{status:'resolved';explanation:string;fixedVersion?:string}): Data {
  const item=data.feedback.find(entry=>entry.id===id)
  const work=item&&data.works.find(entry=>entry.id===item.workId)
  if (!role||!isDemoRoleActive(data.members,role)||!item||!work||!canManageQualityFeedback(item,work,role)) return data
  if (transition.status==='tracking') {
    if (item.status!=='open') return data
    return {...data,feedback:data.feedback.map(entry=>entry===item?{...entry,status:'tracking'}:entry)}
  }
  const explanation=transition.explanation.trim()
  const {fixedVersion}=transition
  if (item.status!=='tracking'||!explanation||explanation.length>400||fixedVersion&&!availableFixVersions(work,item.version).some(version=>version.id===fixedVersion)) return data
  return {...data,feedback:data.feedback.map(entry=>entry===item?{...entry,status:'resolved',result:{explanation,fixedVersion}}:entry)}
}

export function canRecordEvidence(work: Work, role: DemoRole) {
  return role !== null && work.kind === 'skill' && demonstration[role].name === work.maintainer
}

export function workLikes(data: Data, work: Work) {
  return (work.likes ?? 0) + Object.values(data.activity).filter(account => account.likes.includes(work.id)).length
}

export function canFork(work: Work, version: WorkVersion) {
  return work.visibility === 'public' && work.allowFork === true && version.state === 'published'
}

export function forkWork(data: Data, role: DemoRole, workId: string, versionId: string, id: string): Data {
  const work = data.works.find(item => item.id === workId)
  const version = work?.versions.find(item => item.id === versionId)
  if (!role||!isDemoRoleActive(data.members,role)||!work||!version||!canFork(work,version)||data.works.some(item=>item.id===id)) return data

  const copied: Work = {
    ...work, id, maintainer: demonstration[role].name, visibility:'owner', allowFork:false,
    featured:false, likes:0, recommended:version.id,
    tags:[...work.tags],
    forkedFrom:{ workId:work.id, title:work.title, version:version.id, author:work.maintainer },
    versions:[{ ...structuredClone(version), source:'雅集 Fork 快照 · 不继承上游权限', formatCheck:'unchecked', evidence:[] }],
  }
  return { ...data, works:[copied, ...data.works] }
}

export function recordEvidence(data: Data, role: Role, workId: string, versionId: string, evidence: EvidenceRecord): Data {
  const work = data.works.find(item => item.id === workId)
  const version = work?.versions.find(item => item.id === versionId)
  if (!isDemoRoleActive(data.members,role)||!work||!canRecordEvidence(work,role)||version?.state!=='published') return data
  return { ...data, works: data.works.map(item => item.id !== workId ? item : {
    ...item, versions: item.versions.map(entry => entry.id !== versionId ? entry : {
      ...entry, evidence: [...entry.evidence, { ...evidence, recordedBy: demonstration[role].name }],
    }),
  }) }
}

export function validateDraft(draft: Draft) {
  const errors: string[] = []
  const tagError = validateWorkTags(draft.tags)
  if (tagError) errors.push(tagError)
  if (!draft.title.trim()) errors.push('请填写作品标题。')
  if (!draft.goal.trim()) errors.push('请说明适用任务。')
  if (!draft.expected.trim()) errors.push('请说明预期产出。')
  if (!draft.example.trim()) errors.push('请提供至少一个不含敏感信息的用例。')
  if (!/^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(draft.version.trim())) errors.push('版本格式应如 v1.0.0。')
  if (draft.method === 'git') {
    try {
      const parsed = new URL(draft.source)
      if (parsed.protocol !== 'https:' || parsed.username || parsed.password || parsed.search || parsed.hash || parsed.pathname === '/') throw Error()
    } catch { errors.push('请输入不含凭据、查询参数或片段的 HTTPS Git 仓库地址。') }
  } else if (!draft.source.trim()) errors.push('请填写样例文件名。')
  return errors
}

export function recommendedAfterWithdrawal(work: Work, versionId: string) {
  if (work.recommended !== versionId) return work.recommended
  // Do not silently move the community's recommended pointer.
  return null
}

export function canRetry(job: Job) {
  return job.status === 'failed' && job.attempts < 3
}
