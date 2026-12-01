// Pure JSON -> domain mapping shared by the API client, pages and tests.
// Nothing here performs network I/O, so the mapping is easy to unit test and
// tolerant of the envelope details the contract leaves open.
//
// P1: 默认版本/收藏固定版/packageSha256 已删除；类型识别、协议版权、默认/最新
// 版本指针、治理与申诉都按 docs/publish-model-redesign.md §5.1 的冻结形状映射。
import type {
  AdminAppeal, AdminModerationOverview, AdminModerationWork, AdminOverview, AdminQuarantinedVersion,
  ApiErrorPayload, AppealDecision, AppealStatus, AppealSubmission, Approval, ApprovalOutcome, ApprovalStatus,
  AuditRecord, BookmarkView, CopyrightDeclaration, DecideAppealInput, DocSubtype, Feedback,
  FeedbackStatus, FollowingUser, FollowResult, Identity, InstanceInfo, JobRecord, KindConfidence, KindSource,
  KindStatus, LatestVersionRef, LegalCopyrightCandidate, LegalDetection, LegalLicenseCandidate, LicenseDeclaration, LicenseKind, LicenseSource, LikeResult,
  MemberSummary, ModerationAction, ModerationActionKind, ModerationCategory, ModerationScope, ModerationState,
  LicenseOption, MyAppeal, PackageAvailability, PackageMetadata, PackageResolution, Page, PreviewTicket,
  PublishVersionResult, RegistryCatalogEntry, RegistryDiscovery, RegistryHealth, RegistryManifest,
  RegistryPackument, RestoreInput, SessionResponse, TakedownInput, UploadComplete, UploadPartClaim, UploadPartResult, UploadSession,
  UploadStatus, User, UserProfile, UserRole, UserStatus, VersionDist, VersionStatus, VersionSummary, VersionView,
  WorkAppealSummary, WorkCard, WorkEnvironment, WorkKind, WorkModeration, WorkModerationAction, WorkModerationDetail, WorkState, WorkStatsResponse,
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
const FEEDBACK_STATUSES: readonly FeedbackStatus[] = ['open', 'tracking', 'resolved', 'dismissed']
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

export function isFeedbackStatus(value: string): value is FeedbackStatus {
  return includesValue(FEEDBACK_STATUSES, value)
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
  'items', 'data', 'results', 'works', 'bookmarks', 'versions', 'feedback', 'todo',
  'members', 'reports', 'quality', 'approvals', 'appeals', 'audit', 'jobs', 'records', 'notifications',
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
    environment: includesValue(WORK_ENVIRONMENTS, environmentRaw) ? environmentRaw : null,
    network: asNullableString(record.network),
    publishedAt: asNullableString(record.publishedAt),
    likes,
    liked: asBoolean(record.liked),
    bookmarked: asBoolean(record.bookmarked),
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
  const taskRaw = asRecord(record.taskSpec)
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
    legalDetection: mapLegalDetection(record.legalDetection),
    formatCheck: asString(record.formatCheck, 'unchecked'),
    createdAt: asNullableString(record.createdAt),
    publishedAt: asNullableString(record.publishedAt),
    withdrawnAt: asNullableString(record.withdrawnAt),
    source: isRecord(record.source) ? {
      type: asString(sourceRaw.type, 'unknown'),
      label: asString(sourceRaw.label, '来源未说明'),
      commit: asNullableString(sourceRaw.commit),
      urlVisibleToOwner: asNullableString(sourceRaw.urlVisibleToOwner) ?? asNullableString(sourceRaw.url),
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

/** 后台总览：默认没有首次公开审批；manual 模式由页面另行读取审批队列。 */
export function mapAdminOverview(raw: unknown): AdminOverview {
  const record = asRecord(raw)
  const pick = (...keys: string[]) => {
    for (const key of keys) if (typeof record[key] === 'number') return asNumber(record[key])
    return 0
  }
  return {
    pendingReports: pick('pendingReports', 'reportsPending', 'pendingReportCount', 'openReports', 'reports'),
    pendingAppeals: pick('pendingAppeals', 'appealsPending', 'pendingAppealCount', 'openAppeals', 'appeals'),
    quarantinedVersions: pick('quarantinedVersions', 'quarantined', 'quarantineCount', 'versionsQuarantined'),
    failedJobs: pick('failedJobs', 'jobsFailed', 'failedJobCount', 'failed'),
    activeMembers: pick('activeMembers', 'membersActive', 'activeMemberCount', 'members'),
  }
}

export function mapPreviewTicket(raw: unknown): PreviewTicket {
  const record = asRecord(raw)
  return { url: asString(record.url), expiresAt: asNullableString(record.expiresAt) }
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
    installs: asNumber(record.installs),
    views: typeof record.views === 'number' && Number.isFinite(record.views) ? asNumber(record.views) : null,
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

/** 归档仍可 Fork/预览/下载；下架与隔离版本不可 Fork。 */
export function canForkVersion(work: WorkCard, version: VersionView | null, user: User | null): boolean {
  return !!user && work.visibility === 'public' && work.moderation.state === 'clear' &&
    work.allowFork && work.capabilities.canFork && version?.status === 'published'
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
