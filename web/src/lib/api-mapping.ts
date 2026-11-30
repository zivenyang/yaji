// Pure JSON -> domain mapping shared by the API client, pages and tests.
// Nothing here performs network I/O, so the mapping is easy to unit test and
// tolerant of the envelope details the contract leaves open.
import type {
  AdminOverview, ApiErrorPayload, Approval, ApprovalOutcome, ApprovalStatus, AuditRecord, BookmarkView,
  DownloadTicket, Feedback, FeedbackStatus, Identity, InstanceInfo, JobRecord, LikeResult, MemberSummary,
  FollowingUser, FollowResult, Page, PreviewTicket, SessionResponse, User, UserProfile, UserRole, UserStatus, VersionStatus, VersionSummary,
  VersionView, WorkCard, WorkEnvironment, WorkKind, WorkView,
} from './api-types.ts'

export type JsonRecord = Record<string, unknown>

export function isRecord(value: unknown): value is JsonRecord {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function asString(value: unknown, fallback = ''): string {
  return typeof value === 'string' ? value : fallback
}

function asNullableString(value: unknown): string | null {
  return typeof value === 'string' ? value : null
}

function asNumber(value: unknown, fallback = 0): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback
}

function asBoolean(value: unknown, fallback = false): boolean {
  return typeof value === 'boolean' ? value : fallback
}

function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : []
}

function asRecord(value: unknown): JsonRecord {
  return isRecord(value) ? value : {}
}

function stringArray(value: unknown): string[] {
  return asArray(value).filter((entry): entry is string => typeof entry === 'string')
}

const WORK_KINDS: readonly WorkKind[] = ['skill', 'site', 'doc', 'prompt', 'mcp', 'plugin']
const WORK_ENVIRONMENTS: readonly WorkEnvironment[] = ['offline', 'intranet', 'client']
const VERSION_STATUSES: readonly VersionStatus[] = ['draft', 'validating', 'ready', 'published', 'withdrawn']
const FEEDBACK_STATUSES: readonly FeedbackStatus[] = ['open', 'tracking', 'resolved', 'dismissed']
const APPROVAL_STATUSES: readonly ApprovalStatus[] = ['pending', 'approved', 'denied', 'expired', 'consumed', 'cancelled']

export function isWorkKind(value: string): value is WorkKind {
  return (WORK_KINDS as readonly string[]).includes(value)
}

export function isWorkEnvironment(value: string): value is WorkEnvironment {
  return (WORK_ENVIRONMENTS as readonly string[]).includes(value)
}

export function isVersionStatus(value: string): value is VersionStatus {
  return (VERSION_STATUSES as readonly string[]).includes(value)
}

export function isFeedbackStatus(value: string): value is FeedbackStatus {
  return (FEEDBACK_STATUSES as readonly string[]).includes(value)
}

export function isApprovalStatus(value: string): value is ApprovalStatus {
  return (APPROVAL_STATUSES as readonly string[]).includes(value)
}

const PAGE_KEYS = [
  'items', 'data', 'results', 'works', 'bookmarks', 'versions', 'feedback', 'todo',
  'members', 'reports', 'quality', 'approvals', 'audit', 'jobs', 'records', 'notifications',
]

/** Accept either a bare array or any common list envelope (`{items,...}`). */
export function toPage<T>(payload: unknown, map: (value: unknown) => T, keys: readonly string[] = PAGE_KEYS): Page<T> {
  if (Array.isArray(payload)) return { items: payload.map(map), nextCursor: null }
  if (!isRecord(payload)) return { items: [], nextCursor: null }
  let records: unknown[] | null = null
  for (const key of [...keys, ...PAGE_KEYS]) {
    if (Array.isArray(payload[key])) { records = payload[key] as unknown[]; break }
  }
  if (!records) {
    for (const value of Object.values(payload)) {
      if (Array.isArray(value)) { records = value; break }
    }
  }
  const nextCursor = asNullableString(payload.nextCursor) ?? asNullableString(payload.next) ?? null
  return { items: (records ?? []).map(map), nextCursor }
}

export function mapUser(raw: unknown): User {
  const record = asRecord(raw)
  const role: UserRole = record.role === 'admin' ? 'admin' : 'member'
  const status: UserStatus = record.status === 'disabled' ? 'disabled' : 'active'
  return {
    id: asString(record.id),
    username: asString(record.username, asString(record.displayName)),
    displayName: asString(record.displayName, asString(record.username, '雅集用户')),
    role,
    status,
    createdAt: asNullableString(record.createdAt),
  }
}



export function mapFollowingUser(raw: unknown): FollowingUser {
  const record = asRecord(raw)
  const role: UserRole = record.role === 'admin' ? 'admin' : 'member'
  return {
    id: asString(record.id),
    username: asString(record.username, asString(record.displayName)),
    displayName: asString(record.displayName, asString(record.username, '雅集用户')),
    role,
    followedAt: asNullableString(record.followedAt),
  }
}

export function mapUserProfile(raw: unknown): UserProfile {
  const record = asRecord(raw)
  const user = mapUser(record)
  return {
    ...user,
    followers: asNumber(record.followers),
    following: asNumber(record.following),
    publicWorks: asNumber(record.publicWorks),
    followedByMe: asBoolean(record.followedByMe),
    isSelf: asBoolean(record.isSelf),
  }
}

export function mapFollowResult(raw: unknown): FollowResult {
  const record = asRecord(raw)
  return {
    followed: asBoolean(record.followed),
    followers: asNumber(record.followers),
  }
}

function mapOwner(raw: unknown, fallback = '未知维护者'): { id: string; displayName: string } {
  if (isRecord(raw)) {
    return {
      id: asString(raw.id),
      displayName: asString(raw.displayName, asString(raw.username, asString(raw.name, fallback))),
    }
  }
  if (typeof raw === 'string' && raw) return { id: '', displayName: raw }
  return { id: '', displayName: fallback }
}

export function mapWorkCard(raw: unknown): WorkCard {
  const record = asRecord(raw)
  const kindRaw = asString(record.kind, 'skill')
  const environmentRaw = asString(record.environment)
  const forkedRaw = asRecord(record.forkedFrom)
  const capabilities = asRecord(record.capabilities)
  return {
    id: asString(record.id),
    title: asString(record.title, '未命名作品'),
    kind: isWorkKind(kindRaw) ? kindRaw : 'skill',
    summary: asString(record.summary),
    owner: mapOwner(record.owner),
    visibility: record.visibility === 'public' ? 'public' : 'private',
    allowFork: asBoolean(record.allowFork),
    featured: asBoolean(record.featured),
    recommendedVersionId: asNullableString(record.recommendedVersionId) ?? asNullableString(record.recommended),
    visibleVersionId: asNullableString(record.visibleVersionId),
    tags: stringArray(record.tags),
    cover: asNullableString(record.cover),
    environment: isWorkEnvironment(environmentRaw) ? environmentRaw : null,
    network: asNullableString(record.network),
    publishedAt: asNullableString(record.publishedAt),
    likes: asNumber(record.likes),
    liked: asBoolean(record.liked),
    bookmarked: asBoolean(record.bookmarked),
    archived: asBoolean(record.archived),
    previewAvailable: asBoolean(record.previewAvailable) || isRecord(record.preview),
    forkedFrom: isRecord(record.forkedFrom) ? {
      workId: asString(forkedRaw.workId),
      versionId: asString(forkedRaw.versionId),
      title: asString(forkedRaw.title),
      author: asString(forkedRaw.author),
    } : null,
    capabilities: {
      canFork: asBoolean(capabilities.canFork),
      canEdit: asBoolean(capabilities.canEdit),
      canPublish: asBoolean(capabilities.canPublish),
    },
  }
}

export function mapVersionView(raw: unknown): VersionView {
  const record = asRecord(raw)
  const previewRaw = asRecord(record.preview)
  const sourceRaw = asRecord(record.source)
  const statusRaw = asString(record.status, 'draft')
  const taskRaw = asRecord(record.taskSpec)
  return {
    id: asString(record.id),
    workId: asString(record.workId),
    semver: asString(record.semver, asString(record.id)),
    notes: asString(record.notes),
    status: isVersionStatus(statusRaw) ? statusRaw : 'draft',
    digest: asString(record.digest),
    packageSha256: asString(record.packageSha256),
    formatCheck: asString(record.formatCheck, 'unchecked'),
    createdAt: asNullableString(record.createdAt),
    publishedAt: asNullableString(record.publishedAt),
    source: isRecord(record.source) ? {
      type: asString(sourceRaw.type, 'unknown'),
      label: asString(sourceRaw.label, '来源未说明'),
      commit: asNullableString(sourceRaw.commit),
      urlVisibleToOwner: asNullableString(sourceRaw.urlVisibleToOwner) ?? asNullableString(sourceRaw.url),
    } : null,
    preview: previewRaw.kind === 'web' || previewRaw.kind === 'document' || previewRaw.kind === 'file' ? {
      kind: previewRaw.kind,
      entryPath: asString(previewRaw.entryPath),
      url: asNullableString(previewRaw.url),
    } : null,
    files: asArray(record.files).filter(isRecord).map(file => {
      const mapped: VersionView['files'][number] = {
        path: asString(file.path),
        size: asNumber(file.size),
        sha256: asString(file.sha256),
        contentType: asString(file.contentType, 'application/octet-stream'),
      }
      if (typeof file.text === 'string') mapped.text = file.text
      return mapped
    }),
    requirements: stringArray(record.requirements),
    dependencies: asArray(record.dependencies).filter(isRecord).map(dependency => ({
      kind: asString(dependency.kind, 'unknown'),
      instance: asString(dependency.instance),
      namespace: asString(dependency.namespace),
      name: asString(dependency.name),
      version: asString(dependency.version),
    })),
    yajiManifest: record.yajiManifest ?? null,
    evidence: asArray(record.evidence).filter(isRecord),
    taskSpec: typeof taskRaw.expected === 'string' || typeof taskRaw.example === 'string' ? {
      expected: asString(taskRaw.expected),
      example: asString(taskRaw.example),
    } : null,
  }
}

/**
 * Contract names a `WorkView` without spelling out its envelope. Accept the
 * canonical `{work, version}` shape as well as a flattened card with `version`.
 */
export function mapWorkView(payload: unknown): WorkView {
  const root = isRecord(payload) && isRecord(payload.data) && !isRecord(payload.work) ? payload.data : payload
  const record = asRecord(root)
  const workRaw = isRecord(record.work) ? record.work : record
  const versionRaw = isRecord(record.version) ? record.version : null
  return {
    work: mapWorkCard(workRaw),
    version: versionRaw ? mapVersionView(versionRaw) : null,
  }
}

function asVersionStatus(value: unknown): VersionStatus | null {
  return typeof value === 'string' && isVersionStatus(value) ? value : null
}

/**
 * `/api/me/bookmarks` item. The saved fixed version is the point of this view:
 * `versionId` and `readable` are preserved verbatim so the feed can link to the
 * fixed version and never substitute the work's recommended version.
 */
export function mapBookmarkView(raw: unknown): BookmarkView {
  const record = asRecord(raw)
  const workRaw = isRecord(record.work) ? record.work : record
  return {
    work: mapWorkCard(workRaw),
    versionId: asString(record.versionId),
    versionStatus: asVersionStatus(record.versionStatus),
    readable: asBoolean(record.readable),
    unavailableReason: asNullableString(record.unavailableReason),
  }
}

export function mapVersionSummary(raw: unknown): VersionSummary {
  const record = asRecord(raw)
  const statusRaw = asString(record.status, 'draft')
  return {
    id: asString(record.id),
    workId: asString(record.workId),
    semver: asString(record.semver, asString(record.id)),
    notes: asString(record.notes),
    status: isVersionStatus(statusRaw) ? statusRaw : 'draft',
    digest: asString(record.digest),
    formatCheck: asString(record.formatCheck, 'unchecked'),
    createdAt: asNullableString(record.createdAt),
    publishedAt: asNullableString(record.publishedAt),
  }
}

export function mapInstance(raw: unknown): InstanceInfo {
  const record = asRecord(raw)
  const mode = asString(record.mode, 'intranet')
  return {
    id: asString(record.id),
    mode,
    registrationEnabled: asBoolean(record.registrationEnabled),
    ldapEnabled: asBoolean(record.ldapEnabled),
    oidcEnabled: asBoolean(record.oidcEnabled),
    previewEnabled: record.previewEnabled === undefined ? true : asBoolean(record.previewEnabled),
  }
}

export function mapSession(payload: unknown): SessionResponse {
  const record = asRecord(payload)
  return {
    user: isRecord(record.user) ? mapUser(record.user) : null,
    csrfToken: asNullableString(record.csrfToken),
    instance: mapInstance(record.instance),
  }
}

export function mapIdentities(payload: unknown): Identity[] {
  const record = asRecord(payload)
  const raw = Array.isArray(record.identities) ? record.identities : Array.isArray(payload) ? payload : []
  return raw.filter(isRecord).map(item => ({
    provider: asString(item.provider),
    available: asBoolean(item.available),
    subject: asNullableString(item.subject),
    status: asString(item.status),
    description: asString(item.description),
    directory: asNullableString(item.directory),
    username: asNullableString(item.username),
    boundAt: asNullableString(item.boundAt),
    lastLoginAt: asNullableString(item.lastLoginAt),
  }))
}

export function mapAuthResult(payload: unknown): { user: User; csrfToken: string | null } {
  const record = asRecord(payload)
  return {
    user: mapUser(record.user),
    csrfToken: asNullableString(record.csrfToken),
  }
}

export function mapFeedback(raw: unknown): Feedback {
  const record = asRecord(raw)
  const workRaw = asRecord(record.work)
  const resolutionRaw = asRecord(record.resolution)
  const statusRaw = asString(record.status, 'open')
  return {
    id: asString(record.id),
    kind: record.kind === 'report' ? 'report' : 'quality',
    work: {
      id: asString(workRaw.id, asString(record.workId)),
      title: asString(workRaw.title, '关联作品'),
    },
    versionId: asString(record.versionId, asString(record.version && isRecord(record.version) ? record.version.id : '')),
    reporter: mapOwner(record.reporter, '提交者'),
    assignee: isRecord(record.assignee) ? mapOwner(record.assignee) : null,
    title: asString(record.title, '未命名问题'),
    expected: asString(record.expected),
    actual: asString(record.actual),
    environment: asNullableString(record.environment),
    status: isFeedbackStatus(statusRaw) ? statusRaw : 'open',
    resolution: isRecord(record.resolution) ? {
      explanation: asString(resolutionRaw.explanation),
      fixedVersionId: asNullableString(resolutionRaw.fixedVersionId),
      fixedVersion: asNullableString(resolutionRaw.fixedVersion),
      at: asNullableString(resolutionRaw.at),
    } : null,
    createdAt: asNullableString(record.createdAt),
    updatedAt: asNullableString(record.updatedAt),
    canReply: asBoolean(record.canReply),
  }
}

export function mapApproval(raw: unknown): Approval {
  const record = asRecord(raw)
  const statusRaw = asString(record.status, 'pending')
  const requester = isRecord(record.requester) ? mapOwner(record.requester) : mapOwner(record.requester, '发起人')
  return {
    id: asString(record.id),
    action: asString(record.action, 'unknown'),
    requester,
    targetId: asString(record.targetId),
    payload: asRecord(record.payload),
    status: isApprovalStatus(statusRaw) ? statusRaw : 'pending',
    expiresAt: asNullableString(record.expiresAt),
    createdAt: asNullableString(record.createdAt),
  }
}

export function mapMember(raw: unknown): MemberSummary {
  const record = asRecord(raw)
  const role: UserRole = record.role === 'admin' ? 'admin' : 'member'
  const status: UserStatus = record.status === 'disabled' ? 'disabled' : 'active'
  const emergencyAdmin = asBoolean(record.emergencyAdmin) || asBoolean(record.recovery) ||
    asBoolean(record.isRecoveryAdmin) || asBoolean(record.lastEmergencyAdmin)
  return {
    id: asString(record.id),
    username: asString(record.username, asString(record.displayName)),
    displayName: asString(record.displayName, asString(record.username, '未命名成员')),
    role,
    status,
    emergencyAdmin,
    createdAt: asNullableString(record.createdAt),
  }
}

export function mapAudit(raw: unknown): AuditRecord {
  const record = asRecord(raw)
  const actor = isRecord(record.actor) ? asString(record.actor.displayName, asString(record.actor.id)) : asString(record.actor, '未知操作者')
  const targetType = asString(record.targetType)
  const targetId = asString(record.targetId)
  const target = isRecord(record.target)
    ? asString(record.target.title, asString(record.target.id))
    : asString(record.target) || (targetId ? (targetType ? `${targetType}: ${targetId}` : targetId) : '')
  return {
    id: asString(record.id),
    actor,
    action: asString(record.action),
    target,
    reason: asString(record.reason),
    at: asNullableString(record.at) ?? asNullableString(record.createdAt),
    operationId: asNullableString(record.operationId),
  }
}

export function mapJob(raw: unknown): JobRecord {
  const record = asRecord(raw)
  return {
    id: asString(record.id),
    target: asString(record.target) || asString(record.targetId),
    type: asString(record.type) || asString(record.kind, '作业'),
    status: asString(record.status, 'unknown'),
    message: asString(record.message) || asString(record.error) || asString(record.commit),
    attempts: asNumber(record.attempts),
    startedAt: asNullableString(record.startedAt),
    finishedAt: asNullableString(record.finishedAt),
    commit: asNullableString(record.commit),
  }
}

export function mapAdminOverview(raw: unknown): AdminOverview {
  const record = asRecord(raw)
  const pick = (...keys: string[]) => {
    for (const key of keys) if (typeof record[key] === 'number') return asNumber(record[key])
    return 0
  }
  return {
    pendingReports: pick('pendingReports', 'reportsPending', 'pendingReportCount', 'openReports', 'reports'),
    openQuality: pick('openQuality', 'qualityOpen', 'openQualityCount', 'pendingQuality', 'quality'),
    failedJobs: pick('failedJobs', 'jobsFailed', 'failedJobCount', 'failed'),
    activeMembers: pick('activeMembers', 'membersActive', 'activeMemberCount', 'members'),
  }
}

export function mapPreviewTicket(raw: unknown): PreviewTicket {
  const record = asRecord(raw)
  return { url: asString(record.url), expiresAt: asNullableString(record.expiresAt) }
}

export function mapDownloadTicket(raw: unknown): DownloadTicket {
  const record = asRecord(raw)
  return {
    url: asString(record.url),
    sha256: asString(record.sha256),
    size: asNumber(record.size),
    expiresAt: asNullableString(record.expiresAt),
  }
}

export function mapLikeResult(raw: unknown): LikeResult {
  const record = asRecord(raw)
  return { liked: asBoolean(record.liked), count: asNumber(record.count) }
}

/** A version POST may answer with the VersionView itself or `{version}`. */
export function mapUploadedVersion(payload: unknown): VersionView {
  const record = asRecord(payload)
  if (isRecord(record.version)) return mapVersionView(record.version)
  if (isRecord(record.data) && isRecord(record.data.version)) return mapVersionView(record.data.version)
  return mapVersionView(payload)
}

export type ApprovalParsed = ApprovalOutcome

/** Interpret a PATCH /api/works/{id} response, including 202 approval_required. */
export function parseApprovalOutcome(status: number, payload: unknown): ApprovalOutcome {
  const record = asRecord(payload)
  if (status === 202) {
    const approvalRaw = isRecord(record.approval) ? record.approval : null
    const approval = approvalRaw ? mapApproval(approvalRaw) : null
    return {
      approvalRequired: true,
      approvalId: asNullableString(record.approvalId) ?? approval?.id ?? null,
      approval,
      work: null,
    }
  }
  const workRaw = isRecord(record.work) ? record.work : record
  return {
    approvalRequired: false,
    approvalId: null,
    approval: null,
    work: isRecord(workRaw) && typeof workRaw.id === 'string' ? mapWorkCard(workRaw) : null,
  }
}

export function parseErrorBody(payload: unknown, status: number): ApiErrorPayload {
  const record = asRecord(payload)
  const error = asRecord(record.error)
  if (typeof error.code === 'string' || typeof error.message === 'string') {
    return {
      code: asString(error.code, 'error'),
      message: asString(error.message, '请求未成功。'),
      details: isRecord(error.details) ? error.details : {},
      operationId: asNullableString(error.operationId),
    }
  }
  if (typeof record.code === 'string' || typeof record.message === 'string') {
    return {
      code: asString(record.code, 'error'),
      message: asString(record.message, '请求未成功。'),
      details: isRecord(record.details) ? record.details : {},
      operationId: asNullableString(record.operationId),
    }
  }
  const fallback: Record<number, [string, string]> = {
    400: ['invalid', '请求未通过校验。'],
    401: ['unauthorized', '请登录后再操作。'],
    403: ['forbidden', '当前账号没有执行此操作的权限。'],
    404: ['not_found', '对象不存在或对你不可见。'],
    409: ['conflict', '对象状态已变化，请刷新后重试。'],
    415: ['unsupported', '不支持该文件类型或内容。'],
    429: ['rate_limited', '操作过于频繁，请稍后重试。'],
    500: ['internal', '服务端处理失败。'],
  }
  const [code, message] = fallback[status] ?? ['error', `请求失败（HTTP ${status}）。`]
  return { code, message, details: {}, operationId: null }
}

/**
 * Enforce the fixed-version contract in the UI: an explicit version either
 * matches what the server returned, or it is missing. It never silently falls
 * back to the recommended version.
 */
export function selectFixedVersion(view: WorkView, requested?: string | null): {
  version: VersionView | null
  missing: boolean
  requested: string | null
} {
  if (!requested) return { version: view.version, missing: false, requested: null }
  const version = view.version
  if (!version) return { version: null, missing: true, requested }
  if (version.id === requested || version.semver === requested) return { version, missing: false, requested }
  return { version: null, missing: true, requested }
}

export function canAccessAdmin(user: User | null): boolean {
  return !!user && user.role === 'admin' && user.status === 'active'
}

export function canEditWorkTags(work: WorkCard, user: User | null): boolean {
  return !!user && work.capabilities.canEdit
}

export function canPublishVersion(work: WorkCard, version: VersionSummary | VersionView | null, user: User | null): boolean {
  return !!user && work.capabilities.canPublish && version?.status === 'ready'
}

export function canForkVersion(work: WorkCard, version: VersionView | null, user: User | null): boolean {
  return !!user && work.visibility === 'public' && work.allowFork && work.capabilities.canFork && version?.status === 'published'
}

export function canWithdrawVersion(work: WorkCard, version: VersionView | VersionSummary | null, user: User | null): boolean {
  if (!user || !version || version.status !== 'published') return false
  return work.capabilities.canEdit || user.role === 'admin'
}

export function isWorkOwner(work: WorkCard, user: User | null): boolean {
  return !!user && !!work.owner.id && work.owner.id === user.id
}

export const versionStatusLabels: Record<VersionStatus, string> = {
  draft: '草稿',
  validating: '校验中',
  ready: '待发布',
  published: '已发布',
  withdrawn: '已撤回',
}

export const feedbackStatusLabels: Record<FeedbackStatus, string> = {
  open: '待处理',
  tracking: '跟进中',
  resolved: '已解决',
  dismissed: '已处置',
}

export const approvalStatusLabels: Record<ApprovalStatus, string> = {
  pending: '待审批',
  approved: '已批准',
  denied: '已拒绝',
  expired: '已过期',
  consumed: '已执行',
  cancelled: '已取消',
}

export function versionStatusLabel(status: string): string {
  return isVersionStatus(status) ? versionStatusLabels[status] : status || '未知状态'
}

export function formatCheckLabel(value: string): string {
  if (value === 'passed') return '格式检查通过'
  if (value === 'failed') return '格式检查未通过'
  if (value === 'warning') return '格式检查有警告'
  return '未执行格式检查'
}

export function describeVersionTime(version: { createdAt: string | null; publishedAt: string | null }): string {
  if (version.publishedAt) return `发布于 ${version.publishedAt}`
  if (version.createdAt) return `创建于 ${version.createdAt}`
  return '时间未提供'
}

export function feedbackStatusLabel(status: string): string {
  return isFeedbackStatus(status) ? feedbackStatusLabels[status] : status || '未知状态'
}
