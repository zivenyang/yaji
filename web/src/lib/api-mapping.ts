// Pure JSON -> domain mapping shared by the API client, pages and tests.
// Nothing here performs network I/O, so the mapping is easy to unit test and
// tolerant of the envelope details the contract leaves open.
//
// P1: 类型识别、协议版权、默认/最新版本指针、治理与申诉按冻结形状映射。
// 版本指针、治理与申诉都按 docs/publish-model-redesign.md §5.1 的冻结形状映射。
import { communityCardTypes, communityTypes, type NotificationWork } from './api-types.ts'
import type {
  AccountAnalytics, AccountAnalyticsWork, AdminAppeal, AdminModerationOverview, AdminModerationWork, AdminOverview, AdminQuarantinedVersion, AdminReport,
  AnalyticsConversion, AnalyticsDay, AnalyticsRange, AnalyticsReferrer, AnalyticsTotals,
  ApiErrorPayload, AppealDecision, AppealStatus, AppealSubmission, Approval, ApprovalOutcome, ApprovalStatus,
  AuditRecord, BookmarkView, CopyrightDeclaration, DecideAppealInput, DocSubtype, FollowingUser, FollowResult,
  Identity, InstanceInfo, Issue, IssueCapabilities, IssueComment, IssueDetail, IssueLabel, IssueListResponse,
  IssueState, IssueStateReason, IssueTimelineEntry, IssueVisibility, JobRecord, KindConfidence, KindSource,
  KindStatus, LatestVersionRef, LegalCopyrightCandidate, LegalDetection, LegalLicenseCandidate, LicenseDeclaration, LicenseKind, LicenseSource, LikeResult,
  MeProfile, MeStats, MemberSummary, MirrorHealth, ModerationAction, ModerationActionKind, ModerationCategory, ModerationScope, ModerationState,
  LicenseOption, MyAppeal, Notification, NotificationListResponse, NotificationPayload, NotificationType,
  PackageAvailability, PackageMetadata, PackageResolution, Page, PersonRef, PreviewTicket,
  PublishVersionResult, RegistryCatalogEntry, RegistryDiscovery, RegistryHealth, RegistryManifest,
  RegistryPackument, Report, ReportCategory, ReportStatus, RestoreInput, SessionResponse, TakedownInput, UploadComplete, UploadPartClaim, UploadPartResult, UploadSession,
  UploadStatus, User, UserProfile, UserRole, UserStatus, VersionDist, VersionStatus, VersionSummary, VersionView,
  WorkAnalytics, WorkAnalyticsVersion, WorkAppealSummary, WorkCard, WorkTopic, WorkTopicDetail, TopicReply, LinkedIssue, WorkEnvironment, WorkKind, WorkModeration, WorkModerationAction, WorkModerationDetail, WorkState, WorkStatsResponse,
  WorkStats, WorkView,
} from './api-types.ts'
import { isPrereleaseSemver, normalizeSemver } from './package-ref.ts'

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

function numberArray(value: unknown): number[] {
  return asArray(value).filter((entry): entry is number => typeof entry === 'number' && Number.isFinite(entry))
}

const WORK_KINDS: readonly WorkKind[] = ['skill', 'site', 'doc', 'prompt', 'mcp', 'plugin', 'bundle']
const WORK_ENVIRONMENTS: readonly WorkEnvironment[] = ['offline', 'intranet', 'client']
const WORK_STATES: readonly WorkState[] = ['active', 'archived', 'taken_down']
const VERSION_STATUSES: readonly VersionStatus[] = ['draft', 'validating', 'ready', 'published', 'withdrawn', 'quarantined']
const ISSUE_STATES: readonly IssueState[] = ['open', 'closed']
const ISSUE_STATE_REASONS: readonly IssueStateReason[] = ['completed', 'not_planned', 'duplicate', 'invalid']
const ISSUE_VISIBILITIES: readonly IssueVisibility[] = ['public', 'internal']
const REPORT_STATUSES: readonly ReportStatus[] = ['open', 'reviewing', 'resolved', 'dismissed']
const REPORT_CATEGORIES: readonly ReportCategory[] = [
  'illegal', 'malware', 'privacy', 'copyright', 'harassment', 'hate', 'spam', 'impersonation', 'other',
]
const NOTIFICATION_TYPES: readonly NotificationType[] = [
  ...communityTypes,
  'issue_opened', 'issue_commented', 'issue_closed', 'issue_fixed', 'issue_assigned',
  'takedown', 'restored', 'appeal_decided', 'quarantined',
]
const APPROVAL_STATUSES: readonly ApprovalStatus[] = ['pending', 'approved', 'denied', 'expired', 'consumed', 'cancelled']
const KIND_STATUSES: readonly KindStatus[] = ['pending', 'resolved']
const KIND_SOURCES: readonly KindSource[] = ['auto', 'manifest', 'user', 'legacy']
const KIND_CONFIDENCES: readonly KindConfidence[] = ['high', 'medium', 'low']
const DOC_SUBTYPES: readonly DocSubtype[] = ['single', 'collection']
const LICENSE_KINDS: readonly LicenseKind[] = ['spdx', 'custom', 'all-rights-reserved', 'unspecified']
const LICENSE_SOURCES: readonly LicenseSource[] = ['user', 'detected', 'manifest', 'default', 'legacy']
const APPEAL_STATUSES: readonly AppealStatus[] = ['open', 'accepted', 'rejected']
const MODERATION_CATEGORIES: readonly ModerationCategory[] = [
  'illegal', 'malware', 'security', 'privacy', 'harassment', 'hate', 'spam', 'copyright', 'impersonation', 'other',
]
const MODERATION_SCOPES: readonly ModerationScope[] = ['work', 'version']
const MODERATION_ACTIONS: readonly ModerationActionKind[] = ['takedown', 'restore', 'quarantine', 'restore_version']

function includesValue<T extends string>(values: readonly T[], value: string): value is T {
  return (values as readonly string[]).includes(value)
}

export function isWorkKind(value: string): value is WorkKind {
  return includesValue(WORK_KINDS, value)
}

export function isWorkEnvironment(value: string): value is WorkEnvironment {
  return includesValue(WORK_ENVIRONMENTS, value)
}

export function isWorkState(value: string): value is WorkState {
  return includesValue(WORK_STATES, value)
}

export function isVersionStatus(value: string): value is VersionStatus {
  return includesValue(VERSION_STATUSES, value)
}

export function isIssueState(value: string): value is IssueState {
  return includesValue(ISSUE_STATES, value)
}

export function isIssueStateReason(value: string): value is IssueStateReason {
  return includesValue(ISSUE_STATE_REASONS, value)
}

export function isIssueVisibility(value: string): value is IssueVisibility {
  return includesValue(ISSUE_VISIBILITIES, value)
}

export function isReportStatus(value: string): value is ReportStatus {
  return includesValue(REPORT_STATUSES, value)
}

export function isReportCategory(value: string): value is ReportCategory {
  return includesValue(REPORT_CATEGORIES, value)
}

export function isNotificationType(value: string): value is NotificationType {
  return includesValue(NOTIFICATION_TYPES, value)
}

export function isApprovalStatus(value: string): value is ApprovalStatus {
  return includesValue(APPROVAL_STATUSES, value)
}

export function isKindStatus(value: string): value is KindStatus {
  return includesValue(KIND_STATUSES, value)
}

export function isKindSource(value: string): value is KindSource {
  return includesValue(KIND_SOURCES, value)
}

export function isKindConfidence(value: string): value is KindConfidence {
  return includesValue(KIND_CONFIDENCES, value)
}

export function isDocSubtype(value: string): value is DocSubtype {
  return includesValue(DOC_SUBTYPES, value)
}

export function isLicenseKind(value: string): value is LicenseKind {
  return includesValue(LICENSE_KINDS, value)
}

export function isLicenseSource(value: string): value is LicenseSource {
  return includesValue(LICENSE_SOURCES, value)
}

export function isAppealStatus(value: string): value is AppealStatus {
  return includesValue(APPEAL_STATUSES, value)
}

export function isModerationCategory(value: string): value is ModerationCategory {
  return includesValue(MODERATION_CATEGORIES, value)
}

export function isModerationScope(value: string): value is ModerationScope {
  return includesValue(MODERATION_SCOPES, value)
}

export function isModerationActionKind(value: string): value is ModerationActionKind {
  return includesValue(MODERATION_ACTIONS, value)
}

const PAGE_KEYS = [
  'items', 'data', 'results', 'works', 'bookmarks', 'versions', 'issues',
  'members', 'reports', 'approvals', 'appeals', 'audit', 'jobs', 'records', 'notifications',
]

/** Accept either a bare array or any common list envelope (`{items,...}`). */
export function toPage<T>(payload: unknown, map: (value: unknown) => T, keys: readonly string[] = PAGE_KEYS): Page<T> {
  if (Array.isArray(payload)) return { items: payload.map(map), nextCursor: null, nextSemver: null }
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
  const nextSemver = asNullableString(payload.nextSemver)
  return { items: (records ?? []).map(map), nextCursor, nextSemver }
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
    avatar: asString(record.avatar, 'jade'),
    artRevision: asNumber(record.artRevision),
    followers: asNumber(record.followers),
    following: asNumber(record.following),
    publicWorks: asNumber(record.publicWorks),
    pick: isRecord(record.pick) ? {
      kind: typeof record.pick.kind === 'string' && isWorkKind(record.pick.kind) ? record.pick.kind : null,
      workId: asString(record.pick.workId), versionId: asString(record.pick.versionId),
      title: asString(record.pick.title), author: asString(record.pick.author), cover: asString(record.pick.cover),
    } : undefined,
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
    const id = asString(raw.id)
    // 真实 admin/appeals 的 work.owner 只有 id；优先展示 id 而不是丢失主体。
    return {
      id,
      displayName: asString(raw.displayName, asString(raw.username, asString(raw.name, id || fallback))),
    }
  }
  if (typeof raw === 'string' && raw) return { id: '', displayName: raw }
  return { id: '', displayName: fallback }
}

/** 协议声明：未知 kind 不猜测，返回 null（页面按「未声明」处理）。 */
export function mapLicense(raw: unknown): LicenseDeclaration | null {
  const record = asRecord(raw)
  if (!Object.keys(record).length) return null
  const kindRaw = asString(record.kind)
  if (!isLicenseKind(kindRaw)) return null
  return {
    kind: kindRaw,
    id: asNullableString(record.id),
    name: asString(record.name, asString(record.id)),
    url: asNullableString(record.url),
    file: asNullableString(record.file),
    text: asNullableString(record.text),
  }
}

export function mapCopyright(raw: unknown): CopyrightDeclaration | null {
  const record = asRecord(raw)
  if (!Object.keys(record).length) return null
  const holder = asString(record.holder)
  const years = asString(record.years)
  const notice = asString(record.notice)
  const files = stringArray(record.files)
  if (!holder && !years && !notice && !files.length) return null
  return { holder, years, notice, files }
}

function mapLegalLicenseCandidate(raw: unknown): LegalLicenseCandidate {
  const record = asRecord(raw)
  const confidence = asString(record.confidence, 'low')
  return {
    name: asString(record.name, asString(record.file)),
    kind: asString(record.kind, 'custom'),
    file: asString(record.file),
    confidence: isKindConfidence(confidence) ? confidence : 'low',
    similarity: asNumber(record.similarity),
  }
}

function mapLegalCopyrightCandidate(raw: unknown): LegalCopyrightCandidate {
  const record = asRecord(raw)
  const confidence = asString(record.confidence, 'low')
  return {
    holder: asString(record.holder),
    notice: asString(record.notice),
    file: asString(record.file),
    source: asString(record.source),
    confidence: isKindConfidence(confidence) ? confidence : 'low',
  }
}

export function mapLegalDetection(raw: unknown): LegalDetection {
  const record = asRecord(raw)
  const licenseRaw = asRecord(record.license)
  const copyrightRaw = asRecord(record.copyright)
  const license = Object.keys(licenseRaw).length
    ? {
        source: asString(licenseRaw.source),
        confidence: isKindConfidence(asString(licenseRaw.confidence, 'low')) ? asString(licenseRaw.confidence, 'low') as KindConfidence : 'low' as const,
        spdxId: asNullableString(licenseRaw.spdxId),
        evidence: stringArray(licenseRaw.evidence),
        conflict: asBoolean(licenseRaw.conflict),
        suggested: mapLicense(licenseRaw.suggested),
        suggestedSource: asString(licenseRaw.suggestedSource),
        candidates: asArray(licenseRaw.candidates).map(mapLegalLicenseCandidate),
      }
    : null
  const copyright = Object.keys(copyrightRaw).length
    ? {
        source: asString(copyrightRaw.source),
        confidence: isKindConfidence(asString(copyrightRaw.confidence, 'low')) ? asString(copyrightRaw.confidence, 'low') as KindConfidence : 'low' as const,
        notices: stringArray(copyrightRaw.notices),
        files: stringArray(copyrightRaw.files),
        suggested: mapCopyright(copyrightRaw.suggested),
        candidates: asArray(copyrightRaw.candidates).map(mapLegalCopyrightCandidate),
      }
    : null
  return { license, copyright, warnings: stringArray(record.warnings) }
}


/** 字段缺失才按 SemVer 后缀推断；显式 false/true 一律优先（W-03）。 */
function mapPrereleaseFlag(record: Record<string, unknown>, semver: string): boolean {
  const value = record.prerelease
  if (typeof value === 'boolean') return value
  return isPrereleaseSemver(semver)
}

export function mapLatestVersion(raw: unknown): LatestVersionRef | null {
  const record = asRecord(raw)
  const id = asString(record.id)
  const semver = asString(record.semver)
  if (!id && !semver) return null
  return { id, semver, prerelease: mapPrereleaseFlag(record, semver) }
}

export function mapWorkStats(raw: unknown, fallbackLikes = 0): WorkStats {
  const record = asRecord(raw)
  return {
    views: typeof record.views === 'number' && Number.isFinite(record.views) ? asNumber(record.views) : null,
    installs: typeof record.installs === 'number' && Number.isFinite(record.installs) ? asNumber(record.installs) : null,
    likes: asNumber(record.likes, fallbackLikes),
    bookmarks: asNumber(record.bookmarks),
    forks: asNumber(record.forks),
  }
}

export function mapWorkModeration(raw: unknown): WorkModeration {
  const record = asRecord(raw)
  return { state: record.state === 'taken_down' ? 'taken_down' : 'clear' }
}

export function mapShowcase(raw: unknown): WorkCard['showcase'] {
  if (!isRecord(raw) || !asString(raw.headline)) return null
  const examples = Array.isArray(raw.examples) ? raw.examples.flatMap(item => {
    if (!isRecord(item) || !asString(item.before).trim() || !asString(item.after).trim()) return []
    return [{ label: asString(item.label), before: asString(item.before), after: asString(item.after) }]
  }) : []
  return { headline: asString(raw.headline), examples, exampleCount: asNumber(raw.exampleCount, examples.length) }
}

export function mapWorkCard(raw: unknown): WorkCard {
  const record = asRecord(raw)
  const kindRaw = asString(record.kind)
  const kind = isWorkKind(kindRaw) ? kindRaw : null
  const kindStatusRaw = asString(record.kindStatus)
  const kindSourceRaw = asString(record.kindSource)
  const kindConfidenceRaw = asString(record.kindConfidence)
  const docSubtypeRaw = asString(record.docSubtype)
  const environmentRaw = asString(record.environment)
  const forkedRaw = asRecord(record.forkedFrom)
  const capabilities = asRecord(record.capabilities)
  const archivedAt = asNullableString(record.archivedAt)
  const moderation = mapWorkModeration(record.moderation)
  const stateRaw = asString(record.state)
  const archived = asBoolean(record.archived) || archivedAt !== null || stateRaw === 'archived'
  const state: WorkState = moderation.state === 'taken_down' || stateRaw === 'taken_down'
    ? 'taken_down'
    : archived || stateRaw === 'archived'
      ? 'archived'
      : 'active'
  const licenseSourceRaw = asString(record.licenseSource)
  const likes = asNumber(record.likes)
  return {
    id: asString(record.id),
    title: asString(record.title, '未命名作品'),
    packageName: asNullableString(record.packageName),
    kind,
    ...(typeof record.methodTask === 'string' && record.methodTask.trim() ? { methodTask: record.methodTask.trim() } : {}),
    kindStatus: isKindStatus(kindStatusRaw) ? kindStatusRaw : kind ? 'resolved' : 'pending',
    kindSource: isKindSource(kindSourceRaw) ? kindSourceRaw : 'legacy',
    kindConfidence: isKindConfidence(kindConfidenceRaw) ? kindConfidenceRaw : null,
    docSubtype: isDocSubtype(docSubtypeRaw) ? docSubtypeRaw : null,
    summary: asString(record.summary),
    owner: mapOwner(record.owner),
    visibility: record.visibility === 'public' ? 'public' : 'private',
    state,
    archived: state === 'archived' || state === 'taken_down' ? archived || state === 'archived' : false,
    archivedAt,
    moderation,
    allowFork: asBoolean(record.allowFork),
    allowDownload: record.allowDownload === undefined ? true : asBoolean(record.allowDownload),
    showInstallCount: record.showInstallCount === undefined ? true : asBoolean(record.showInstallCount),
    issues: {
      enabled: asRecord(record.issues).enabled === undefined ? true : asBoolean(asRecord(record.issues).enabled),
      visibility: asRecord(record.issues).visibility === 'public' ? 'public' : 'internal',
      openCount: asNumber(asRecord(record.issues).openCount),
    },
    featured: asBoolean(record.featured),
    defaultVersionId: asNullableString(record.defaultVersionId),
    latestVersion: mapLatestVersion(record.latestVersion),
    tags: stringArray(record.tags),
    cover: asNullableString(record.cover),
    coverUrl: asNullableString(record.coverUrl),
    environment: includesValue(WORK_ENVIRONMENTS, environmentRaw) ? environmentRaw : null,
    network: asNullableString(record.network),
    publishedAt: asNullableString(record.publishedAt),
    likes,
    liked: asBoolean(record.liked),
    bookmarked: asBoolean(record.bookmarked),
    showcase: mapShowcase(record.showcase),
    hasCapability: asBoolean(record.hasCapability),
    previewAvailable: asBoolean(record.previewAvailable) || isRecord(record.preview),
    license: mapLicense(record.license),
    copyright: mapCopyright(record.copyright),
    licenseConflict: asBoolean(record.licenseConflict),
    licenseSource: isLicenseSource(licenseSourceRaw) ? licenseSourceRaw : null,
    stats: mapWorkStats(record.stats, likes),
    forkedFrom: isRecord(record.forkedFrom) ? {
      workId: asString(forkedRaw.workId),
      versionId: asString(forkedRaw.versionId),
      title: asString(forkedRaw.title),
      author: asString(forkedRaw.author),
    } : null,
    draftVersionCount: asNumber(record.draftVersionCount),
    capabilities: {
      canFork: asBoolean(capabilities.canFork),
      canEdit: asBoolean(capabilities.canEdit),
      canPublish: asBoolean(capabilities.canPublish),
      canArchive: asBoolean(capabilities.canArchive),
      canManageIssues: asBoolean(capabilities.canManageIssues),
      canAppeal: asBoolean(capabilities.canAppeal),
    },
  }
}

function mapVersionDist(raw: unknown): VersionDist | null {
  const record = asRecord(raw)
  const sha256 = asString(record.sha256)
  if (!sha256) return null
  return { sha256, size: asNumber(record.size), format: asString(record.format, 'tgz-v1'), contentType: asNullableString(record.contentType) }
}

function mapPreview(raw: unknown): VersionView['preview'] {
  const record = asRecord(raw)
  if (record.kind === 'web' || record.kind === 'document' || record.kind === 'collection' || record.kind === 'file') {
    return {
      kind: record.kind,
      entryPath: asNullableString(record.entryPath),
      url: asNullableString(record.url),
    }
  }
  return null
}

export function mapVersionView(raw: unknown): VersionView {
  const record = asRecord(raw)
  const sourceRaw = asRecord(record.source)
  const statusRaw = asString(record.status, 'draft')
  const capability = asRecord(record.capability)
  const semver = asString(record.semver, asString(record.id))
  const licenseSourceRaw = asString(record.licenseSource)
  return {
    id: asString(record.id),
    workId: asString(record.workId),
    semver,
    notes: asString(record.notes),
    status: isVersionStatus(statusRaw) ? statusRaw : 'draft',
    prerelease: mapPrereleaseFlag(record, semver),
    digest: asString(record.digest),
    dist: mapVersionDist(record.dist),
    license: mapLicense(record.license),
    copyright: mapCopyright(record.copyright),
    licenseConflict: asBoolean(record.licenseConflict),
    licenseSource: isLicenseSource(licenseSourceRaw) ? licenseSourceRaw : null,
    licenseConfirmation: isRecord(record.licenseConfirmation) ? record.licenseConfirmation : null,
    licenseConfirmationRequired: asBoolean(record.licenseConfirmationRequired),
    legalDetection: mapLegalDetection(record.legalDetection),
    formatCheck: asString(record.formatCheck, 'unchecked'),
    createdAt: asNullableString(record.createdAt),
    publishedAt: asNullableString(record.publishedAt),
    withdrawnAt: asNullableString(record.withdrawnAt),
    source: isRecord(record.source) ? {
      type: asString(sourceRaw.type, 'unknown'),
      label: asString(sourceRaw.label, '来源未说明'),
      provider: asString(sourceRaw.provider, ''),
      url: asNullableString(sourceRaw.url),
      ref: asNullableString(sourceRaw.ref),
      commit: asNullableString(sourceRaw.commit),
      path: asString(sourceRaw.path, ''),
      author: asString(sourceRaw.author, ''),
      retrievedAt: asNullableString(sourceRaw.retrievedAt),
      private: asBoolean(sourceRaw.private),
      urlVisibleToOwner: asNullableString(sourceRaw.urlVisibleToOwner),
    } : null,
    preview: mapPreview(record.preview),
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
    showcase: mapShowcase(record.showcase),
    capability: asString(capability.task) ? {
      task: asString(capability.task), input: asString(capability.input),
      output: asString(capability.output), usage: asString(capability.usage),
    } : null,
    yajiManifest: record.yajiManifest ?? null,
    evidence: asArray(record.evidence).filter(isRecord),
    evidenceUnavailable: record.evidenceUnavailable === true || !Array.isArray(record.evidence) || !record.evidence.every(isRecord),
  }
}

function unwrapVersionRecord(payload: unknown): JsonRecord {
  const root = isRecord(payload) && isRecord(payload.data) ? payload.data : payload
  const record = asRecord(root)
  // 上传响应把识别/法务字段放在外层、版本对象放在 version；两处都要合并。
  if (isRecord(record.version)) return { ...record, ...record.version }
  return record
}

/** 上传结果：VersionView + 识别/法务检测字段（§5.1）。 */
export function mapUploadedVersion(payload: unknown): VersionView & {
  kind: WorkKind | null
  kindStatus: KindStatus
  kindSource: KindSource
  kindConfidence: KindConfidence | null
  docSubtype: DocSubtype | null
  legalDetection: LegalDetection
} {
  const record = unwrapVersionRecord(payload)
  const version = mapVersionView(record)
  const kindRaw = asString(record.kind)
  const kind = isWorkKind(kindRaw) ? kindRaw : null
  const kindStatusRaw = asString(record.kindStatus)
  const kindSourceRaw = asString(record.kindSource)
  const confidenceRaw = asString(record.kindConfidence)
  const docSubtypeRaw = asString(record.docSubtype)
  return {
    ...version,
    kind,
    kindStatus: isKindStatus(kindStatusRaw) ? kindStatusRaw : kind ? 'resolved' : 'pending',
    kindSource: isKindSource(kindSourceRaw) ? kindSourceRaw : 'auto',
    kindConfidence: isKindConfidence(confidenceRaw) ? confidenceRaw : null,
    docSubtype: isDocSubtype(docSubtypeRaw) ? docSubtypeRaw : null,
    legalDetection: mapLegalDetection(record.legalDetection),
  }
}

/**
 * Contract names a `WorkView` without spelling out its envelope. Accept the
 * canonical `{work, version}` shape as well as a flattened card with `version`.
 * `version: null` means the work has no default stable version; it never
 * silently falls back to another version.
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
 * `/api/me/bookmarks` 是作品级收藏：不再保存固定版本，也不再有 versionStatus。
 * `readable` 仍按服务端结论保留，用于收藏页的「不可读」状态。
 */
export function mapBookmarkView(raw: unknown): BookmarkView {
  const record = asRecord(raw)
  const workRaw = isRecord(record.work) ? record.work : record
  return {
    work: mapWorkCard(workRaw),
    bookmarkedAt: asNullableString(record.bookmarkedAt),
    readable: asBoolean(record.readable),
    unavailableReason: asNullableString(record.unavailableReason),
  }
}

export function mapVersionSummary(raw: unknown): VersionSummary {
  const record = asRecord(raw)
  const statusRaw = asString(record.status, 'draft')
  const semver = asString(record.semver, asString(record.id))
  const licenseSourceRaw = asString(record.licenseSource)
  return {
    id: asString(record.id),
    workId: asString(record.workId),
    semver,
    notes: asString(record.notes),
    status: isVersionStatus(statusRaw) ? statusRaw : 'draft',
    prerelease: mapPrereleaseFlag(record, semver),
    isDefault: asBoolean(record.isDefault),
    isLatest: asBoolean(record.isLatest),
    digest: asString(record.digest),
    dist: mapVersionDist(record.dist),
    license: mapLicense(record.license),
    copyright: mapCopyright(record.copyright),
    licenseConflict: asBoolean(record.licenseConflict),
    licenseSource: isLicenseSource(licenseSourceRaw) ? licenseSourceRaw : null,
    formatCheck: asString(record.formatCheck, 'unchecked'),
    createdAt: asNullableString(record.createdAt),
    publishedAt: asNullableString(record.publishedAt),
    withdrawnAt: asNullableString(record.withdrawnAt),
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
    publishReview: record.publishReview === 'manual' ? 'manual' : 'auto',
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

// ---- P2 issues / reports / notifications ----------------------------------

function listFrom(record: JsonRecord, keys: readonly string[]): unknown[] {
  for (const key of keys) if (Array.isArray(record[key])) return record[key] as unknown[]
  return []
}

export function mapIssueCapabilities(raw: unknown): IssueCapabilities {
  const record = asRecord(raw)
  return {
    canEdit: asBoolean(record.canEdit),
    canComment: asBoolean(record.canComment),
    canClose: asBoolean(record.canClose),
    canReopen: asBoolean(record.canReopen),
    canLock: asBoolean(record.canLock),
    canManage: asBoolean(record.canManage),
    canDelete: asBoolean(record.canDelete),
    canSetVisibility: asBoolean(record.canSetVisibility),
  }
}

export function mapIssueLabel(raw: unknown): IssueLabel {
  const record = asRecord(raw)
  const color = asString(record.color, 'ededed').replace(/^#/, '').toLowerCase()
  return {
    id: asString(record.id),
    name: asString(record.name, '未命名标签'),
    color: /^[0-9a-f]{6}$/.test(color) ? color : 'ededed',
    description: asString(record.description),
  }
}

/** GET /api/works/{workId}/labels：接受裸数组或 `{labels}` 信封。 */
export function mapIssueLabels(payload: unknown): IssueLabel[] {
  if (Array.isArray(payload)) return payload.map(mapIssueLabel)
  const record = asRecord(payload)
  const data = asRecord(record.data)
  const raw = Array.isArray(record.labels) ? record.labels
    : Array.isArray(record.items) ? record.items
      : Array.isArray(data.labels) ? data.labels
        : Array.isArray(data.items) ? data.items : []
  return raw.map(mapIssueLabel)
}

/** 标签写响应是 `{label}`；只取 label 本身，避免把外层 operationId 当成标签。 */
export function mapIssueLabelResponse(payload: unknown): IssueLabel {
  const outer = isRecord(payload) && isRecord(payload.data) ? payload.data : payload
  const record = asRecord(outer)
  return mapIssueLabel(isRecord(record.label) ? record.label : record)
}

export function mapIssue(raw: unknown): Issue {
  const record = asRecord(raw)
  const stateRaw = asString(record.state, 'open')
  const reasonRaw = asString(record.stateReason)
  const visibilityRaw = asString(record.visibility, 'internal')
  const workRaw = asRecord(record.work)
  const fixedVersionId = asNullableString(record.fixedVersionId)
  const proof = asRecord(record.authorVerification)
  const kind = proof.verificationKind
  return {
    id: asString(record.id),
    workId: asString(record.workId, asString(workRaw.id)),
    number: asNumber(record.number),
    title: asString(record.title, '未命名 Issue'),
    body: asString(record.body),
    author: mapOwner(record.author, '提交者'),
    state: isIssueState(stateRaw) ? stateRaw : 'open',
    stateReason: isIssueStateReason(reasonRaw) ? reasonRaw : null,
    visibility: isIssueVisibility(visibilityRaw) ? visibilityRaw : 'internal',
    locked: asBoolean(record.locked),
    versionContextId: asNullableString(record.versionContextId),
    fixedVersionId,
    authorVerification: fixedVersionId && proof.versionId === fixedVersionId
      && (kind === 'file_check' || kind === 'isolated_run' || kind === 'real_environment')
      && (proof.outcome === 'passed' || proof.outcome === 'failed') && typeof proof.recordedAt === 'string'
      ? { versionId: fixedVersionId, verificationKind: kind, outcome: proof.outcome, recordedAt: proof.recordedAt }
      : null,
    labels: asArray(record.labels).map(mapIssueLabel),
    assignees: asArray(record.assignees).map(item => mapOwner(item, '被指派者')),
    commentCount: asNumber(record.commentCount, Array.isArray(record.comments) ? record.comments.length : 0),
    hidden: asBoolean(record.hidden),
    hiddenReason: asNullableString(record.hiddenReason),
    createdAt: asNullableString(record.createdAt),
    updatedAt: asNullableString(record.updatedAt),
    editedAt: asNullableString(record.editedAt),
    closedAt: asNullableString(record.closedAt),
    closedBy: isRecord(record.closedBy) || typeof record.closedBy === 'string' ? mapOwner(record.closedBy, '关闭者') : null,
    capabilities: mapIssueCapabilities(record.capabilities),
    work: Object.keys(workRaw).length
      ? { id: asString(workRaw.id, asString(record.workId)), title: asString(workRaw.title, '关联作品') }
      : null,
  }
}

/** 写入响应可能是裸 issue、`{issue}` 或 `{data:{issue}}`；只取 issue 本身。 */
export function mapIssueResponse(payload: unknown): Issue {
  const outer = isRecord(payload) && isRecord(payload.data) && !isRecord(payload.issue) ? payload.data : payload
  const record = asRecord(outer)
  return mapIssue(isRecord(record.issue) ? record.issue : record)
}

export function mapIssueComment(raw: unknown): IssueComment {
  const record = asRecord(raw)
  return {
    id: asString(record.id),
    issueId: asString(record.issueId),
    author: mapOwner(record.author, '评论者'),
    body: asString(record.body),
    createdAt: asNullableString(record.createdAt),
    editedAt: asNullableString(record.editedAt),
  }
}

export function mapIssueTimelineEntry(raw: unknown): IssueTimelineEntry {
  const record = asRecord(raw)
  const actorRaw = record.actor
  return {
    id: asString(record.id),
    type: asString(record.type, 'unknown'),
    actor: isRecord(actorRaw) || typeof actorRaw === 'string' ? mapOwner(actorRaw, '系统') : null,
    payload: asRecord(record.payload),
    createdAt: asNullableString(record.createdAt),
  }
}

/** GET /api/works/{workId}/issues/{number} → `{issue,comments,timeline}`。 */
export function mapIssueDetail(payload: unknown): IssueDetail {
  const outer = isRecord(payload) && isRecord(payload.data) ? payload.data : payload
  const record = asRecord(outer)
  const issue = mapIssue(isRecord(record.issue) ? record.issue : record)
  const release = asRecord(record.fix)
  const sourceIds = new Set<string>()
  if (isIssueEffectivelyPublic(issue)) {
    for (const raw of asArray(record.sourceTopics)) {
      if (!isRecord(raw) || raw.hidden || (raw.workId !== undefined && raw.workId !== issue.workId)) continue
      if (typeof raw.id === 'string' && /^top_[\w-]{1,90}$/.test(raw.id)) sourceIds.add(raw.id)
    }
  }
  const { fixedVersionId } = issue
  let fix: IssueDetail['fix']
  if (issue.state === 'closed' && issue.stateReason === 'completed' && fixedVersionId && /^ver_[\w-]+$/.test(fixedVersionId)
      && release.versionId === fixedVersionId && (release.workId === undefined || release.workId === issue.workId)
      && typeof release.semver === 'string' && release.semver.trim()) {
    fix = {
      versionId: fixedVersionId, semver: release.semver, prerelease: asBoolean(release.prerelease),
      publishedAt: asNullableString(release.publishedAt), notes: asString(release.notes),
    }
  }
  return {
    issue: fix ? issue : { ...issue, authorVerification: null },
    sourceTopics: Array.from(sourceIds, id => ({ id })),
    fix,
    comments: listFrom(record, ['comments']).map(mapIssueComment),
    timeline: listFrom(record, ['timeline', 'events']).map(mapIssueTimelineEntry),
  }
}

/**
 * 列表额外定义 open/closed 计数（§3.1 + Web 筛选器）。
 * 服务端没给计数时按当前页推断，仅用于占位，不改变筛选语义。
 */
export function mapIssueList(payload: unknown): IssueListResponse {
  const page = toPage(payload, mapIssue, ['issues'])
  const record = asRecord(payload)
  const counts = asRecord(record.counts)
  const pick = (...keys: string[]): number | null => {
    for (const source of [record, counts]) for (const key of keys) if (typeof source[key] === 'number') return asNumber(source[key])
    return null
  }
  const openCount = pick('openCount', 'open', 'totalOpen') ?? page.items.filter(item => item.state === 'open').length
  const closedCount = pick('closedCount', 'closed', 'totalClosed') ?? page.items.filter(item => item.state === 'closed').length
  return { ...page, openCount, closedCount }
}

export function mapWorkTopic(raw: unknown): WorkTopic {
  const record = asRecord(raw)
  const author = asRecord(record.author)
  return {
    id: asString(record.id), workId: asString(record.workId), body: asString(record.body),
    author: { id: asString(author.id), displayName: asString(author.displayName, '雅集成员') },
    createdAt: asString(record.createdAt), updatedAt: asString(record.updatedAt),
    replyCount: asNumber(record.replyCount), isCreator: record.isCreator === true, hidden: record.hidden === true,
    ...(isRecord(record.workCard) ? { workCard: mapTopicWorkCard(record.workCard) } : {}),
  }
}

// Keep the public topic projection narrow. Issue bodies, private metadata and
// verification records are available only on the separately authorized detail.
export function mapWorkTopicDetail(raw: unknown): WorkTopicDetail {
  const record = asRecord(raw)
  const topic = mapWorkTopic(record.topic)
  const linkedIssues: LinkedIssue[] = []
  if (!topic.hidden) {
    for (const item of asArray(record.linkedIssues)) {
      if (!isRecord(item) || item.hidden || (item.visibility !== undefined && item.visibility !== 'public')) continue
      if (item.workId !== undefined && item.workId !== topic.workId) continue
      const { id, title, number, state, fixedVersionId } = item
      if (typeof id !== 'string' || !id || typeof title !== 'string' || !title ||
          typeof number !== 'number' || !Number.isSafeInteger(number) || number < 1 ||
          (state !== 'open' && state !== 'closed')) continue
      linkedIssues.push({ id, title, number, state, ...(state === 'closed' && typeof fixedVersionId === 'string'
        && /^ver_[A-Za-z0-9_-]+$/.test(fixedVersionId) ? { fixedVersionId } : {}) })
    }
  }
  return {
    topic, linkedIssues, canManageIssues: !topic.hidden && record.canManageIssues === true,
    replies: asArray(record.replies).filter(isRecord).map(mapTopicReply).filter(reply => reply.topicId === topic.id),
  }
}

function mapTopicWorkCard(raw: unknown): NonNullable<WorkTopic['workCard']> {
  const record = asRecord(raw)
  const kind = asNullableString(record.kind)
  const allowedKinds: WorkKind[] = ['skill', 'site', 'doc', 'prompt', 'mcp', 'plugin', 'bundle']
  return {
    kind: allowedKinds.includes(kind as WorkKind) ? kind as WorkKind : null,
    workId: asString(record.workId), versionId: asString(record.versionId), title: asString(record.title),
    author: asString(record.author), authorId: asString(record.authorId), cover: asString(record.cover), semver: asString(record.semver),
  }
}

export function mapTopicReply(raw: unknown): TopicReply {
  const record = asRecord(raw)
  const author = asRecord(record.author)
  return {
    id: asString(record.id), topicId: asString(record.topicId), body: asString(record.body),
    author: { id: asString(author.id), displayName: asString(author.displayName, '雅集成员') },
    createdAt: asString(record.createdAt), isCreator: record.isCreator === true,
    ...(isRecord(record.workCard) ? { workCard: mapTopicWorkCard(record.workCard) } : {}),
  }
}

export function mapReport(raw: unknown): Report {
  const record = asRecord(raw)
  const workRaw = asRecord(record.work)
  const statusRaw = asString(record.status, 'open')
  const categoryRaw = asString(record.category, 'other')
  const resolutionRaw = asRecord(record.resolution)
  return {
    id: asString(record.id),
    targetType: record.targetType === 'topic' || record.targetType === 'topic_reply' ? record.targetType : 'work',
    targetId: asNullableString(record.targetId),
    targetTopicId: asNullableString(record.targetTopicId),
    work: {
      id: asString(workRaw.id, asString(record.workId)),
      title: asString(workRaw.title, asString(record.workTitle, '关联作品')),
    },
    versionId: asNullableString(record.versionId),
    category: isReportCategory(categoryRaw) ? categoryRaw : 'other',
    detail: asString(record.detail),
    status: isReportStatus(statusRaw) ? statusRaw : 'open',
    resolution: asNullableString(record.resolution) ?? asNullableString(resolutionRaw.resolution) ?? asNullableString(resolutionRaw.explanation),
    createdAt: asNullableString(record.createdAt),
    updatedAt: asNullableString(record.updatedAt),
    handledAt: asNullableString(record.handledAt),
  }
}

/** 管理端举报：额外 reporter/internalReason/handledBy，绝不进入提交者视图。 */
export function mapAdminReport(raw: unknown): AdminReport {
  const record = asRecord(raw)
  const handledRaw = record.handledBy
  return {
    ...mapReport(record),
    reporter: mapOwner(record.reporter, '提交者'),
    internalReason: asNullableString(record.internalReason),
    handledBy: isRecord(handledRaw) || typeof handledRaw === 'string' ? mapOwner(handledRaw, '处理人') : null,
  }
}

export function mapAdminReportList(payload: unknown): Page<AdminReport> {
  return toPage(payload, mapAdminReport, ['reports'])
}

const NOTIFICATION_PAYLOAD_STRING_KEYS = [
  'workId', 'issueId', 'commentId', 'actionId', 'versionId', 'sourceVersionId', 'stateReason', 'title', 'actorDisplayName',
] as const

/**
 * 通知 payload 白名单（§2.3）。即使服务端响应意外包含 reporter/internalReason，
 * 也不会被复制进前端状态或渲染。
 */
export function mapNotificationPayload(raw: unknown): NotificationPayload {
  const record = asRecord(raw)
  const payload: NotificationPayload = {}
  for (const key of NOTIFICATION_PAYLOAD_STRING_KEYS) {
    const value = record[key]
    if (typeof value === 'string' && value) payload[key] = value
  }
  if (typeof record.topicId === 'string' && /^top_[\w-]{1,90}$/.test(record.topicId)) payload.topicId = record.topicId
  if (typeof record.replyId === 'string' && /^trp_[\w-]+$/.test(record.replyId)) payload.replyId = record.replyId
  if (typeof record.semver === 'string' && record.semver.trim() && payload.versionId) payload.semver = record.semver
  const issueNumber = record.issueNumber
  if (typeof issueNumber === 'number' && Number.isFinite(issueNumber)) payload.issueNumber = issueNumber
  return payload
}

function notificationWork(raw: unknown): NotificationWork | undefined {
  const work = asRecord(raw)
  const workId = asString(work.workId), versionId = asString(work.versionId), authorId = asString(work.authorId)
  if (!/^wk_[\w-]+$/.test(workId) || !/^ver_[\w-]+$/.test(versionId) || !/^usr_[\w-]+$/.test(authorId)) return
  const kind = asString(work.kind)
  return { workId, versionId, authorId, title: asString(work.title), author: asString(work.author),
    cover: asString(work.cover), kind: isWorkKind(kind) ? kind : null, semver: asString(work.semver) }
}

function communityDetail(record: Record<string, unknown>, payload: NotificationPayload): Notification['community'] {
  if (!communityCardTypes.some(type => type === record.type)) return
  const detail = asRecord(record.community)
  const result = notificationWork(detail.result)
  if (!result || result.versionId !== payload.versionId || result.workId !== asRecord(record.work).id) return
  if (record.type === 'followed_release') return { result }
  const source = notificationWork(detail.source)
  if (source && source.versionId === payload.sourceVersionId) {
    if (record.type === 'creator_featured' && typeof detail.note === 'string') return { result, source, note: detail.note }
    return { result, source }
  }
}

export function mapNotification(raw: unknown): Notification {
  const record = asRecord(raw)
  const data = asRecord(record.payload)
  const payload = mapNotificationPayload(record.type === 'topic_reply'
    ? { topicId: data.topicId, replyId: data.replyId, actorDisplayName: data.actorDisplayName }
    : record.type === 'topic_resolved' || record.type === 'issue_fixed'
      ? { topicId: record.type === 'topic_resolved' ? data.topicId : undefined, issueNumber: data.issueNumber,
          versionId: data.versionId, semver: data.semver }
      : data)
  const issueNumber = record.type === 'topic_reply' ? null : typeof record.issueNumber === 'number' && Number.isFinite(record.issueNumber)
    ? record.issueNumber : payload.issueNumber ?? null
  const workRef = asRecord(record.work)
  const discussion = record.type === 'topic_reply' || record.type === 'topic_resolved' || record.type === 'issue_fixed'
  const mismatch = discussion && [record.workId, data.workId].some(id => id !== undefined && id !== workRef.id)
  return {
    id: asString(record.id),
    type: asString(record.type, 'unknown'),
    workId: mismatch ? null : asNullableString(record.workId) ?? asNullableString(workRef.id) ?? payload.workId ?? null,
    workTitle: asNullableString(workRef.title),
    community: communityDetail(record, payload),
    issueId: record.type === 'topic_reply' ? null : asNullableString(record.issueId) ?? payload.issueId ?? null,
    issueNumber,
    actorDisplayName: asNullableString(record.actorDisplayName) ?? payload.actorDisplayName ?? null,
    payload,
    readAt: asNullableString(record.readAt),
    createdAt: asNullableString(record.createdAt),
  }
}

export function mapNotificationList(payload: unknown): NotificationListResponse {
  const page = toPage(payload, mapNotification, ['notifications'])
  const record = asRecord(payload)
  const provided = typeof record.unreadCount === 'number' && Number.isFinite(record.unreadCount) ? asNumber(record.unreadCount) : null
  const items = page.items.filter(item => {
    const { type, workId, issueId, issueNumber, payload } = item
    if (type !== 'topic_reply' && type !== 'topic_resolved' && type !== 'issue_fixed') {
      return item.community || !communityCardTypes.some(kind => kind === type)
    }
    if (!workId || !/^wk_[\w-]+$/.test(workId)) return false
    if (type === 'topic_reply') return payload.topicId && payload.replyId
    return (type !== 'topic_resolved' || payload.topicId) && issueId && issueNumber && Number.isSafeInteger(issueNumber)
      && issueNumber > 0 && payload.semver && payload.versionId && /^ver_[\w-]+$/.test(payload.versionId)
  })
  return { ...page, items, unreadCount: notificationUnreadCount(items, provided) }
}

/** GET /api/admin/mirror：未配置时只有 configured=false，其余字段保持 null。 */
export function mapMirrorHealth(raw: unknown): MirrorHealth {
  const record = asRecord(raw)
  const optionalNumber = (value: unknown): number | null => typeof value === 'number' && Number.isFinite(value) ? asNumber(value) : null
  return {
    configured: asBoolean(record.configured),
    url: asNullableString(record.url),
    healthy: asBoolean(record.healthy),
    mode: asNullableString(record.mode),
    staleItems: optionalNumber(record.staleItems),
    lastSyncAt: asNullableString(record.lastSyncAt),
    lastError: asNullableString(record.lastError),
    checkedAt: asNullableString(record.checkedAt),
  }
}

/** /api/me stats（P2 破坏性计数）：旧 feedbackSubmitted 不再读取。 */
export function mapMeStats(raw: unknown): MeStats {
  const record = asRecord(raw)
  const statsRaw = asRecord(record.stats)
  const pick = (...keys: string[]): number => {
    for (const source of [statsRaw, record]) for (const key of keys) if (typeof source[key] === 'number') return asNumber(source[key])
    return 0
  }
  return {
    works: pick('works'),
    publishedVersions: pick('publishedVersions', 'published_versions'),
    likesReceived: pick('likesReceived', 'likes_received'),
    bookmarks: pick('bookmarks'),
    issuesSubmitted: pick('issuesSubmitted', 'issues'),
    reportsSubmitted: pick('reportsSubmitted', 'reports'),
  }
}

export function mapMeProfile(payload: unknown): MeProfile {
  const record = asRecord(payload)
  const userRaw = isRecord(record.user) ? record.user : record
  return { ...mapUser(userRaw), stats: mapMeStats(record) }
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

/** 后台总览：默认没有首次公开审批；manual 模式由页面另行读取审批队列。 */
export function mapAdminOverview(raw: unknown): AdminOverview {
  const record = asRecord(raw)
  const pick = (...keys: string[]) => {
    for (const key of keys) if (typeof record[key] === 'number') return asNumber(record[key])
    return 0
  }
  const funnelRaw = asRecord(record.funnel)
  // 只优先新字段；旧 quality/feedback 计数不再映射。
  return {
    openReports: pick('openReports'),
    openIssues: pick('openIssues'),
    unreadNotifications: pick('unreadNotifications'),
    openAppeals: pick('openAppeals'),
    quarantinedVersions: pick('quarantinedVersions', 'quarantined', 'quarantineCount', 'versionsQuarantined'),
    failedJobs: pick('failedJobs', 'jobsFailed', 'failedJobCount', 'failed'),
    activeMembers: pick('activeMembers', 'membersActive', 'activeMemberCount', 'members'),
    pendingApprovals: typeof record.pendingApprovals === 'number' ? pick('pendingApprovals') : null,
    ...(isRecord(record.funnel) ? {
      funnel: {
        days: asNumber(funnelRaw.days, 30),
        worksCreated: asNumber(funnelRaw.worksCreated),
        withVersion: asNumber(funnelRaw.withVersion),
        published: asNumber(funnelRaw.published),
        public: asNumber(funnelRaw.public),
      },
    } : {}),
  }
}

export function mapPreviewTicket(raw: unknown): PreviewTicket {
  const record = asRecord(raw)
  return {
    url: asString(record.url),
    expiresAt: asNullableString(record.expiresAt),
    mode: record.mode === 'host' ? 'host' : 'path',
    viewer: record.viewer === 'pdf' ? 'pdf' : 'web',
  }
}

export function mapLikeResult(raw: unknown): LikeResult {
  const record = asRecord(raw)
  return { liked: asBoolean(record.liked), count: asNumber(record.count) }
}

export type ApprovalParsed = ApprovalOutcome

/** Interpret a PATCH /api/works/{id} response, including 202 approval_required (manual 模式). */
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
    410: ['work_taken_down', '作品已下架。'],
    415: ['unsupported', '不支持该文件类型或内容。'],
    429: ['rate_limited', '操作过于频繁，请稍后重试。'],
    500: ['internal', '服务端处理失败。'],
  }
  const [code, message] = fallback[status] ?? ['error', `请求失败（HTTP ${status}）。`]
  return { code, message, details: {}, operationId: null }
}

// ---- publish results / versions -------------------------------------------

export function mapPublishVersionResult(raw: unknown): PublishVersionResult {
  const record = asRecord(isRecord(raw) && isRecord(raw.data) ? raw.data : raw)
  return {
    defaultVersionId: asNullableString(record.defaultVersionId),
    latestVersionId: asNullableString(record.latestVersionId),
  }
}

// ---- packages / registry ---------------------------------------------------

export function mapPackageMetadata(raw: unknown): PackageMetadata {
  const record = asRecord(raw)
  const distTags = asRecord(record.distTags)
  const origin = asRecord(record.origin)
  return {
    package: asString(record.package, asString(record.packageName)),
    owner: {
      id: asString(asRecord(record.owner).id),
      username: asString(asRecord(record.owner).username),
      displayName: asString(asRecord(record.owner).displayName),
    },
    visibility: record.visibility === 'public' ? 'public' : 'private',
    archived: asBoolean(record.archived),
    moderation: mapWorkModeration(record.moderation),
    distTags: {
      latest: asNullableString(distTags.latest),
      next: asNullableString(distTags.next),
    },
    defaultVersionId: asNullableString(record.defaultVersionId),
    latestVersion: mapLatestVersion(record.latestVersion),
    versions: asArray(record.versions).map(mapVersionSummary),
    license: mapLicense(record.license),
    copyright: mapCopyright(record.copyright),
    origin: Object.keys(origin).length ? {
      instanceId: asString(origin.instanceId),
      package: asString(origin.package),
    } : null,
    updatedAt: asNullableString(record.updatedAt),
  }
}

export function mapPackageResolution(raw: unknown): PackageResolution {
  const record = asRecord(raw)
  const licenseSourceRaw = asString(record.licenseSource)
  return {
    package: asString(record.package),
    version: asString(record.version),
    versionId: asString(record.versionId),
    prerelease: mapPrereleaseFlag(record, asString(record.version)),
    digest: asString(record.digest),
    integrity: asString(record.integrity),
    dist: mapVersionDist(record.dist),
    tarballUrl: asNullableString(record.tarballUrl),
    license: mapLicense(record.license),
    licenseSource: isLicenseSource(licenseSourceRaw) ? licenseSourceRaw : null,
    copyright: mapCopyright(record.copyright),
    licenseConflict: asBoolean(record.licenseConflict),
  }
}

export function mapPackageAvailability(raw: unknown): PackageAvailability {
  const record = asRecord(raw)
  return {
    slug: asString(record.slug),
    normalized: asString(record.normalized, asString(record.slug)),
    available: asBoolean(record.available),
    generated: asBoolean(record.generated),
    suggestions: stringArray(record.suggestions),
    reason: asNullableString(record.reason),
  }
}

export function mapRegistryDiscovery(raw: unknown): RegistryDiscovery {
  const record = asRecord(raw)
  const endpoints = asRecord(record.endpoints)
  return {
    schema: asString(record.schema, 'yaji-registry/v1'),
    protocol: asString(record.protocol, '1'),
    instance: asString(record.instance),
    origin: asString(record.origin),
    distFormat: asString(record.distFormat, 'tgz-v1'),
    endpoints: {
      catalog: asString(endpoints.catalog),
      dist: asString(endpoints.dist),
      files: asString(endpoints.files),
      manifest: asString(endpoints.manifest),
      packument: asString(endpoints.packument),
    },
  }
}

export function mapRegistryCatalogEntry(raw: unknown): RegistryCatalogEntry {
  const record = asRecord(raw)
  const owner = asRecord(record.owner)
  return {
    package: asString(record.package),
    workId: asString(record.workId),
    owner: {
      id: asString(owner.id),
      username: asString(owner.username),
      displayName: asString(owner.displayName),
    },
    visibility: record.visibility === 'public' ? 'public' : 'private',
    archived: asBoolean(record.archived),
    updatedAt: asNullableString(record.updatedAt),
  }
}

export function mapRegistryPackument(raw: unknown): RegistryPackument {
  const record = asRecord(raw)
  const metadata = mapPackageMetadata(record)
  return {
    ...metadata,
    updatedAt: asNullableString(record.updatedAt),
  }
}

export function mapRegistryManifest(raw: unknown): RegistryManifest {
  const record = asRecord(raw)
  const kindRaw = asString(record.kind)
  return {
    schema: asString(record.schema),
    package: asString(record.package),
    version: asString(record.version),
    kind: isWorkKind(kindRaw) ? kindRaw : null,
    tool: asNullableString(record.tool),
    dist: mapVersionDist(record.dist),
    files: asArray(record.files).filter(isRecord).map(file => ({
      path: asString(file.path),
      size: asNumber(file.size),
      sha256: asString(file.sha256),
      contentType: asString(file.contentType, 'application/octet-stream'),
    })),
    license: mapLicense(record.license),
    copyright: mapCopyright(record.copyright),
  }
}

export function mapLicenseOption(raw: unknown): LicenseOption {
  const record = asRecord(raw)
  return {
    id: asString(record.id),
    name: asString(record.name),
    url: asNullableString(record.url),
    hasText: asBoolean(record.hasText),
  }
}

export function mapLicenseOptions(payload: unknown): LicenseOption[] {
  const record = asRecord(payload)
  const raw = Array.isArray(record.licenses) ? record.licenses : Array.isArray(payload) ? payload : []
  return raw.map(mapLicenseOption)
}

export function mapWorkStatsResponse(raw: unknown): WorkStatsResponse {
  const record = asRecord(raw)
  return {
    likes: asNumber(record.likes),
    bookmarks: asNumber(record.bookmarks),
    forks: asNumber(record.forks),
    installs: typeof record.installs === 'number' && Number.isFinite(record.installs) ? asNumber(record.installs) : null,
    views: typeof record.views === 'number' && Number.isFinite(record.views) ? asNumber(record.views) : null,
    comments: asNumber(record.comments),
    installCountVisible: record.installCountVisible === undefined ? true : asBoolean(record.installCountVisible),
  }
}

export function mapRegistryHealth(raw: unknown): RegistryHealth {
  const record = asRecord(raw)
  return {
    available: asBoolean(record.available),
    distCount: asNumber(record.distCount),
    missingDist: asNumber(record.missingDist),
    pendingPurges: asNumber(record.pendingPurges),
    checkedAt: asNullableString(record.checkedAt),
  }
}

// ---- uploads ---------------------------------------------------------------

export function mapUploadSession(raw: unknown): UploadSession {
  const record = asRecord(raw)
  return {
    uploadId: asString(record.uploadId),
    mode: record.mode === 'multipart' ? 'multipart' : 'single',
    partSize: typeof record.partSize === 'number' ? asNumber(record.partSize) : null,
    partCount: asNumber(record.partCount),
    parts: asArray(record.parts).filter(isRecord).map((part): UploadPartClaim => ({
      partNo: asNumber(part.partNo, asNumber(part.partNumber)),
      size: asNumber(part.size),
      sha256: asString(part.sha256),
    })),
    url: asNullableString(record.url) ?? asNullableString(record.putUrl),
    method: asString(record.method, 'PUT'),
    headers: asStringRecord(record.headers),
    expiresAt: asNullableString(record.expiresAt),
  }
}

function asStringRecord(value: unknown): Record<string, string> {
  const record = asRecord(value)
  const result: Record<string, string> = {}
  for (const [key, entry] of Object.entries(record)) if (typeof entry === 'string') result[key] = entry
  return result
}

export function mapUploadPartResult(raw: unknown): UploadPartResult {
  const record = asRecord(raw)
  return {
    partNo: asNumber(record.partNo, asNumber(record.partNumber)),
    size: asNumber(record.size),
    sha256: asString(record.sha256),
    receivedParts: numberArray(record.receivedParts),
  }
}

export function mapUploadStatus(raw: unknown): UploadStatus {
  const record = asRecord(raw)
  return {
    mode: record.mode === 'multipart' ? 'multipart' : 'single',
    partSize: typeof record.partSize === 'number' ? asNumber(record.partSize) : null,
    partCount: asNumber(record.partCount),
    receivedParts: numberArray(record.receivedParts),
    missingParts: numberArray(record.missingParts),
    sha256: asNullableString(record.sha256),
    size: asNumber(record.size),
    status: asString(record.status),
    expiresAt: asNullableString(record.expiresAt),
  }
}

export function mapUploadComplete(raw: unknown): UploadComplete {
  const record = asRecord(raw)
  return {
    uploadId: asString(record.uploadId),
    status: 'uploaded',
    sha256: asString(record.sha256),
    size: asNumber(record.size),
  }
}

// ---- governance / moderation ----------------------------------------------

function mapWorkModerationAction(raw: unknown): WorkModerationAction | null {
  const record = asRecord(raw)
  const id = asString(record.id)
  if (!id) return null
  const scopeRaw = asString(record.scope)
  const categoryRaw = asString(record.category)
  return {
    id,
    scope: isModerationScope(scopeRaw) ? scopeRaw : 'work',
    category: isModerationCategory(categoryRaw) ? categoryRaw : 'other',
    reasonPublic: asString(record.reasonPublic),
    reasonInternal: asString(record.reasonInternal),
    createdAt: asNullableString(record.createdAt),
  }
}

function mapWorkAppealSummary(raw: unknown): WorkAppealSummary | null {
  const record = asRecord(raw)
  const id = asString(record.id)
  if (!id) return null
  const statusRaw = asString(record.status)
  return {
    id,
    status: isAppealStatus(statusRaw) ? statusRaw : 'open',
    message: asString(record.message),
    createdAt: asNullableString(record.createdAt),
    decidedAt: asNullableString(record.decidedAt),
    decisionReason: asNullableString(record.decisionReason),
  }
}

export function mapWorkModerationDetail(raw: unknown): WorkModerationDetail {
  const record = asRecord(raw)
  return {
    state: record.state === 'taken_down' ? 'taken_down' : 'clear',
    takenDownAt: asNullableString(record.takenDownAt),
    action: mapWorkModerationAction(record.action),
    appeal: mapWorkAppealSummary(record.appeal),
    canAppeal: asBoolean(record.canAppeal),
  }
}

export function mapAppealSubmission(raw: unknown): AppealSubmission {
  const record = asRecord(raw)
  const statusRaw = asString(record.status)
  return {
    id: asString(record.id),
    workId: asString(record.workId),
    actionId: asString(record.actionId),
    status: isAppealStatus(statusRaw) ? statusRaw : 'open',
    message: asString(record.message),
    createdAt: asNullableString(record.createdAt),
  }
}

export function mapMyAppeal(raw: unknown): MyAppeal {
  const record = asRecord(raw)
  const statusRaw = asString(record.status)
  return {
    id: asString(record.id),
    workId: asString(record.workId),
    workTitle: asString(record.workTitle, '关联作品'),
    status: isAppealStatus(statusRaw) ? statusRaw : 'open',
    message: asString(record.message),
    createdAt: asNullableString(record.createdAt),
    decidedAt: asNullableString(record.decidedAt),
    decisionReason: asNullableString(record.decisionReason),
  }
}

export function mapAdminAppeal(raw: unknown): AdminAppeal {
  const record = asRecord(raw)
  const base = mapMyAppeal(record)
  const workRaw = asRecord(record.work)
  return {
    ...base,
    work: {
      id: asString(workRaw.id, base.workId),
      title: asString(workRaw.title, base.workTitle),
      packageName: asNullableString(workRaw.packageName),
      owner: mapOwner(workRaw.owner, '未知所有者'),
    },
  }
}

export function mapAppealDecision(raw: unknown): AppealDecision {
  const record = asRecord(raw)
  const statusRaw = asString(record.status)
  return {
    id: asString(record.id),
    status: isAppealStatus(statusRaw) ? statusRaw : 'open',
    decidedAt: asNullableString(record.decidedAt),
    restored: asBoolean(record.restored),
  }
}

export function mapModerationAction(raw: unknown): ModerationAction {
  const record = asRecord(raw)
  const scopeRaw = asString(record.scope)
  const actionRaw = asString(record.action)
  const categoryRaw = asString(record.category)
  return {
    id: asString(record.id),
    scope: isModerationScope(scopeRaw) ? scopeRaw : 'work',
    action: isModerationActionKind(actionRaw) ? actionRaw : 'takedown',
    category: isModerationCategory(categoryRaw) ? categoryRaw : null,
    reasonInternal: asString(record.reasonInternal),
    reasonPublic: asString(record.reasonPublic),
    actor: mapOwner(record.actor),
    createdAt: asNullableString(record.createdAt),
    revokedAt: asNullableString(record.revokedAt),
  }
}

export function mapAdminModerationWork(raw: unknown): AdminModerationWork {
  const record = asRecord(raw)
  const stateRaw = asString(record.state)
  const moderation = mapWorkModeration(record)
  const archived = asBoolean(record.archived)
  return {
    id: asString(record.id),
    title: asString(record.title, '未命名作品'),
    owner: mapOwner(record.owner),
    state: isWorkState(stateRaw)
      ? stateRaw
      : moderation.state === 'taken_down' ? 'taken_down' : archived ? 'archived' : 'active',
    archived,
    takenDownAt: asNullableString(record.takenDownAt),
    latestAction: isRecord(record.latestAction) ? mapModerationAction(record.latestAction) : null,
  }
}

export function mapAdminModeration(raw: unknown): AdminModerationOverview {
  const record = asRecord(raw)
  const counts = asRecord(record.counts)
  return {
    counts: {
      pendingAppeals: asNumber(counts.pendingAppeals),
      quarantinedVersions: asNumber(counts.quarantinedVersions),
      takenDownWorks: asNumber(counts.takenDownWorks),
    },
    works: asArray(record.works).map(mapAdminModerationWork),
    quarantined: asArray(record.quarantined).filter(isRecord).map((item): AdminQuarantinedVersion => ({
      workId: asString(item.workId),
      workTitle: asString(item.workTitle, '未命名作品'),
      versionId: asString(item.versionId),
      semver: asString(item.semver),
      scanState: asString(item.scanState, 'quarantined'),
      findingsCount: asNumber(item.findingsCount),
      actionId: asString(item.actionId),
      category: isModerationCategory(asString(item.category)) ? asString(item.category) as ModerationCategory : null,
      reasonPublic: asString(item.reasonPublic),
      quarantinedAt: asNullableString(item.quarantinedAt),
    })),
  }
}

/** Parse the input the UI sends to takedown/restore endpoints (typed guard). */
export function normalizeTakedownInput(input: TakedownInput): TakedownInput {
  return {
    category: input.category,
    internalReason: input.internalReason.trim(),
    ...(input.publicNotice?.trim() ? { publicNotice: input.publicNotice.trim() } : {}),
  }
}

export function normalizeRestoreInput(input: RestoreInput): RestoreInput {
  return { actionId: input.actionId, internalReason: input.internalReason.trim() }
}

export function normalizeDecideAppealInput(input: DecideAppealInput): DecideAppealInput {
  return { decision: input.decision, reason: input.reason.trim() }
}

// ---- P3 analytics（docs/publish-model-p3-plan.md §6） -----------------------

const ANALYTICS_RANGES: readonly AnalyticsRange[] = ['7d', '30d', '90d']

/** 只接受 7d/30d/90d；无效值回退到调用方范围（页面默认 30d），不猜其他周期。 */
export function normalizeAnalyticsRange(value: unknown, fallback: AnalyticsRange = '30d'): AnalyticsRange {
  return typeof value === 'string' && (ANALYTICS_RANGES as readonly string[]).includes(value)
    ? value as AnalyticsRange
    : fallback
}

function nullableNumber(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

/** 十项总量严格按契约映射；缺失/非数字一律 0，不发明指标。 */
export function mapAnalyticsTotals(raw: unknown): AnalyticsTotals {
  const record = asRecord(raw)
  return {
    views: asNumber(record.views),
    viewers: asNumber(record.viewers),
    previews: asNumber(record.previews),
    installs: asNumber(record.installs),
    installers: asNumber(record.installers),
    forks: asNumber(record.forks),
    likes: asNumber(record.likes),
    bookmarks: asNumber(record.bookmarks),
    issuesOpened: asNumber(record.issuesOpened),
    comments: asNumber(record.comments),
  }
}

function mapAnalyticsDay(raw: unknown): AnalyticsDay {
  const record = asRecord(raw)
  return { day: asString(record.day), ...mapAnalyticsTotals(record) }
}

/** series/recent 按 day 升序；服务端负责零填充，映射层只丢弃无效日期。 */
function mapAnalyticsDays(raw: unknown): AnalyticsDay[] {
  return asArray(raw)
    .filter(isRecord)
    .map(mapAnalyticsDay)
    .filter(entry => /^\d{4}-\d{2}-\d{2}$/.test(entry.day))
    .sort((a, b) => a.day.localeCompare(b.day))
}

/** 契约里 works[].moderation 是字符串；兼容旧对象形状时只读取 state。 */
function mapAnalyticsModeration(raw: unknown): ModerationState {
  const value = isRecord(raw) ? raw.state : raw
  return value === 'taken_down' ? 'taken_down' : 'clear'
}

function mapAccountAnalyticsWork(raw: unknown): AccountAnalyticsWork {
  const record = asRecord(raw)
  return {
    workId: asString(record.workId, asString(record.id)),
    title: asString(record.title),
    packageName: asNullableString(record.packageName),
    visibility: record.visibility === 'public' ? 'public' : 'private',
    archived: asBoolean(record.archived),
    moderation: mapAnalyticsModeration(record.moderation),
    showInstallCount: record.showInstallCount === undefined ? true : asBoolean(record.showInstallCount),
    ...mapAnalyticsTotals(record),
  }
}

/** 契约排序：installs desc、views desc、title asc。 */
export function sortAccountAnalyticsWorks(works: readonly AccountAnalyticsWork[]): AccountAnalyticsWork[] {
  return [...works].sort((a, b) => b.installs - a.installs || b.views - a.views || a.title.localeCompare(b.title))
}

function analyticsEnvelope(raw: unknown): Record<string, unknown> {
  const record = asRecord(isRecord(raw) && isRecord(raw.data) ? raw.data : raw)
  if (!isRecord(record) || record.timezone !== 'UTC' || !isRecord(record.totals)) {
    throw new Error('invalid analytics response envelope')
  }
  return record
}

export function mapAccountAnalytics(raw: unknown, fallbackRange: AnalyticsRange = '30d'): AccountAnalytics {
  const record = analyticsEnvelope(raw)
  const conversion = asRecord(record.conversion)
  return {
    range: normalizeAnalyticsRange(record.range, fallbackRange),
    timezone: 'UTC',
    generatedAt: asString(record.generatedAt),
    dataThrough: asNullableString(record.dataThrough),
    lastAggregatedAt: asNullableString(record.lastAggregatedAt),
    totals: mapAnalyticsTotals(record.totals),
    conversion: {
      installsPerView: nullableNumber(conversion.installsPerView),
      installersPerViewer: nullableNumber(conversion.installersPerViewer),
    },
    series: mapAnalyticsDays(record.series),
    works: sortAccountAnalyticsWorks(asArray(record.works).map(mapAccountAnalyticsWork)),
  }
}

function mapWorkAnalyticsVersion(raw: unknown): WorkAnalyticsVersion {
  const record = asRecord(raw)
  const statusRaw = asString(record.status)
  const semver = asString(record.semver)
  return {
    versionId: asString(record.versionId, asString(record.id)),
    semver,
    prerelease: mapPrereleaseFlag(record, semver),
    status: isVersionStatus(statusRaw) ? statusRaw : 'draft',
    views: asNumber(record.views),
    installs: asNumber(record.installs),
    installers: asNumber(record.installers),
  }
}

function mapAnalyticsReferrer(raw: unknown): AnalyticsReferrer {
  const record = asRecord(raw)
  return {
    source: asString(record.source),
    views: asNumber(record.views),
    viewers: asNumber(record.viewers),
  }
}

/** 契约排序：installs desc、views desc、semver desc（numeric 比较）。 */
function sortWorkAnalyticsVersions(versions: readonly WorkAnalyticsVersion[]): WorkAnalyticsVersion[] {
  return [...versions].sort((a, b) =>
    b.installs - a.installs ||
    b.views - a.views ||
    b.semver.localeCompare(a.semver, undefined, { numeric: true }))
}

/** 契约排序：views desc、source asc；Top 10。 */
function sortAnalyticsReferrers(referrers: readonly AnalyticsReferrer[]): AnalyticsReferrer[] {
  return [...referrers].sort((a, b) => b.views - a.views || a.source.localeCompare(b.source)).slice(0, 10)
}

export function mapWorkAnalytics(raw: unknown, fallbackRange: AnalyticsRange = '30d'): WorkAnalytics {
  const record = analyticsEnvelope(raw)
  const work = asRecord(record.work)
  return {
    range: normalizeAnalyticsRange(record.range, fallbackRange),
    timezone: 'UTC',
    generatedAt: asString(record.generatedAt),
    dataThrough: asNullableString(record.dataThrough),
    lastAggregatedAt: asNullableString(record.lastAggregatedAt),
    work: {
      id: asString(work.id, asString(record.workId)),
      title: asString(work.title),
      packageName: asNullableString(work.packageName),
      visibility: work.visibility === 'public' ? 'public' : 'private',
      archived: asBoolean(work.archived),
      moderation: mapAnalyticsModeration(work.moderation),
      showInstallCount: work.showInstallCount === undefined ? true : asBoolean(work.showInstallCount),
    },
    totals: mapAnalyticsTotals(record.totals),
    series: mapAnalyticsDays(record.series),
    versions: asArray(record.versions).map(mapWorkAnalyticsVersion).slice(0, 100),
    referrers: asArray(record.referrers).map(mapAnalyticsReferrer).filter(entry => !!entry.source),
    recent: mapAnalyticsDays(record.recent).slice(-30),
  }
}

// ---- capabilities / derived state -----------------------------------------

/**
 * Enforce the fixed-version contract in the UI: an explicit version either
 * matches what the server returned, or it is missing. It never silently falls
 * back to the default version.
 */
export function selectFixedVersion(view: WorkView, requested?: string | null): {
  version: VersionView | null
  missing: boolean
  requested: string | null
} {
  if (!requested) return { version: view.version, missing: false, requested: null }
  const version = view.version
  if (!version) return { version: null, missing: true, requested }
  if (version.id === requested || normalizeSemver(version.semver) === normalizeSemver(requested)) return { version, missing: false, requested }
  return { version: null, missing: true, requested }
}

export function canAccessAdmin(user: User | null): boolean {
  return !!user && user.role === 'admin' && user.status === 'active'
}

/** 归档作品只读：编辑标签同样停止（409 work_archived）。 */
export function canEditWorkTags(work: WorkCard, user: User | null): boolean {
  return !!user && work.capabilities.canEdit && work.state === 'active'
}

export function canPublishVersion(work: WorkCard, version: VersionSummary | VersionView | null, user: User | null): boolean {
  return !!user && work.capabilities.canPublish && work.state === 'active' && version?.status === 'ready'
}

export function canWithdrawVersion(work: WorkCard, version: VersionView | VersionSummary | null, user: User | null): boolean {
  if (!user || !version || version.status !== 'published') return false
  if (work.state !== 'active') return false
  return work.capabilities.canEdit || user.role === 'admin'
}

export function canArchiveWork(work: WorkCard, user: User | null): boolean {
  return !!user && work.state === 'active' && work.capabilities.canArchive
}

export function isWorkOwner(work: WorkCard, user: User | null): boolean {
  return !!user && !!work.owner.id && work.owner.id === user.id
}

/**
 * 公开安装量：showInstallCount=true 时对所有人可见；关闭后仅作品所有者/管理员
 * 仍能看到真实值。隐藏时页面不渲染 0，也不把 null 当 0（§6.4 / §8）。
 */
export function canViewWorkInstalls(
  work: Pick<WorkCard, 'showInstallCount' | 'owner'>,
  user: Pick<User, 'id' | 'role'> | null,
): boolean {
  if (work.showInstallCount) return true
  return !!user && (user.role === 'admin' || (!!work.owner.id && work.owner.id === user.id))
}

export function isVersionDefault(work: WorkCard, versionId: string): boolean {
  return work.defaultVersionId !== null && work.defaultVersionId === versionId
}

export function isVersionLatest(work: WorkCard, version: VersionSummary | VersionView): boolean {
  return work.latestVersion !== null && (work.latestVersion.id === version.id || normalizeSemver(work.latestVersion.semver) === normalizeSemver(version.semver))
}

export type WorkVersionChannel = 'stable' | 'prerelease-only' | 'none'

/**
 * 发现/详情共用的版本通道判断（§3.3.5）：
 * - stable：有默认正式版；
 * - prerelease-only：只有预发布，卡片显示「仅预发布」，不直接安装；
 * - none：没有任何已发布版本，卡片显示「暂无可用版本」。
 */
export function workVersionChannel(work: WorkCard): WorkVersionChannel {
  if (work.defaultVersionId) return 'stable'
  if (work.latestVersion?.prerelease) return 'prerelease-only'
  if (work.latestVersion) return 'stable'
  return 'none'
}

/** 有正式版且最新版本是更新的预发布：卡片显示「有预发布版本」。 */
export function hasPrereleaseAhead(work: WorkCard): boolean {
  return work.defaultVersionId !== null && work.latestVersion?.prerelease === true
}

export function isQuarantinedVersion(status: VersionStatus | string): boolean {
  return status === 'quarantined'
}

export const versionStatusLabels: Record<VersionStatus, string> = {
  draft: '草稿',
  validating: '校验中',
  ready: '待发布',
  published: '已发布',
  withdrawn: '已撤回',
  quarantined: '已隔离',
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

// ---- P2 pure visibility / permission helpers ------------------------------
// 这些函数只做 Web 侧展示与按钮门槛预判；服务端 policy 仍是唯一授权方，
// 页面在收到真实 401/403/404/409/410 时按错误码显示真实原因。

export type IssueAction = 'create' | 'comment' | 'edit' | 'close' | 'reopen' | 'lock' | 'manage' | 'delete'
export type IssueWriteBlockCode =
  | 'unauthorized' | 'not_found' | 'forbidden'
  | 'issues_disabled' | 'work_archived' | 'work_taken_down' | 'issue_locked'

type IssueWorkFacts = Pick<WorkCard, 'state' | 'visibility' | 'issues' | 'owner'>
type IssueFlags = Pick<Issue, 'locked' | 'hidden' | 'state'>

/** effective public = 作品公开 + Issue public + 未隐藏（作品可见性由调用方先校验）。 */
export function isIssueEffectivelyPublic(issue: Pick<Issue, 'visibility' | 'hidden'>): boolean {
  return issue.visibility === 'public' && !issue.hidden
}

/**
 * 写操作的前置拦截：未登录、作品归档/下架、Issues 关闭、私有作品越权、Issue 隐藏/锁定。
 * 归档作品对新建/评论/编辑/关闭/锁定/标签/指派/软删全部返回 work_archived（§2.1）。
 */
export function issueWriteBlockCode(
  work: IssueWorkFacts,
  issue: IssueFlags | null,
  user: Pick<User, 'id' | 'role'> | null,
  action: IssueAction,
): IssueWriteBlockCode | null {
  if (!user) return 'unauthorized'
  if (work.state === 'taken_down') return 'work_taken_down'
  if (work.state === 'archived') return 'work_archived'
  if (!work.issues.enabled) return 'issues_disabled'
  const owner = !!work.owner.id && work.owner.id === user.id
  const admin = user.role === 'admin'
  if (work.visibility === 'private' && !owner) return 'not_found'
  if (issue) {
    if (issue.hidden && !owner && !admin) return 'not_found'
    if (action === 'comment' && issue.locked && !owner && !admin) return 'issue_locked'
  }
  return null
}

export function canCreateIssue(work: IssueWorkFacts, user: Pick<User, 'id' | 'role'> | null): boolean {
  return issueWriteBlockCode(work, null, user, 'create') === null
}

export function canCommentOnIssue(
  work: IssueWorkFacts,
  issue: IssueFlags,
  user: Pick<User, 'id' | 'role'> | null,
): boolean {
  return issueWriteBlockCode(work, issue, user, 'comment') === null
}

/** open/closed 计数：服务端给了计数就用服务端值，否则按当前列表回退。 */
export function issueStateCounts(items: readonly Pick<Issue, 'state'>[]): { open: number; closed: number } {
  let open = 0
  let closed = 0
  for (const item of items) {
    if (item.state === 'closed') closed += 1
    else open += 1
  }
  return { open, closed }
}

/** 导航未读徽标：响应带 unreadCount 时以服务端为准，否则数当前页未读。 */
export function notificationUnreadCount(items: readonly Pick<Notification, 'readAt'>[], provided?: number | null): number {
  if (typeof provided === 'number' && Number.isFinite(provided) && provided >= 0) return provided
  return items.filter(item => item.readAt === null).length
}

/**
 * 本地已读状态的纯更新：标记已读后立即反映到列表/徽标，失败时由调用方 reload
 * 回到服务端事实，不伪造服务端结果。
 */
export function applyNotificationsRead<T extends Pick<Notification, 'id' | 'readAt'>>(
  items: readonly T[],
  choice: { ids?: readonly string[]; all?: boolean },
  readAt: string,
): T[] {
  const ids = choice.all ? null : new Set(choice.ids ?? [])
  return items.map(item => (ids === null || ids.has(item.id)) && item.readAt === null ? ({ ...item, readAt } as T) : item)
}
