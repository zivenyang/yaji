// Locale-aware labels for stable server enums and shared UI metadata.
//
// These helpers keep the typed message keys in one place and never guess a
// server value: unknown statuses fall back to an explicit "unknown" label.
import { sanitizeCopyright } from './legal-display.ts'
import type {
  AppealStatus, ApprovalStatus, DocSubtype, IssueState, IssueStateReason, IssueTimelineEntry, IssueVisibility,
  KindConfidence, KindSource, KindStatus, LicenseDeclaration, LicenseSource, ModerationCategory, ModerationState,
  Notification, ReportCategory, ReportStatus, VersionStatus, VersionSummary, WorkEnvironment, WorkKind, WorkState, WorkVisibility,
} from './api-types.ts'
import { formatDateTime, type Language, type Translate } from './i18n.ts'
import { maxWorkTags, validateWorkTags } from './domain.ts'

export function verificationKindText(t: Translate, kind: string): string {
  switch (kind) {
    case 'file_check': return t('evidence.kind.fileCheck')
    case 'isolated_run': return t('evidence.kind.isolatedRun')
    case 'real_environment': return t('evidence.kind.realEnvironment')
    default: return t('common.unknown')
  }
}

/** 创建页不再要求选类型，因此 null 是合法状态（kindStatus=pending）。 */
export function workKindLabel(t: Translate, kind: WorkKind | null): string {
  switch (kind) {
    case 'skill': return t('kind.skill')
    case 'site': return t('kind.site')
    case 'doc': return t('kind.doc')
    case 'prompt': return t('kind.prompt')
    case 'mcp': return t('kind.mcp')
    case 'plugin': return t('kind.plugin')
    case 'bundle': return t('kind.bundle')
    case null: return t('kind.pending')
  }
}

/** 文档集用「文档集」，其余沿用类型名；发现/详情页头使用。 */
export function workTypeLabel(t: Translate, kind: WorkKind | null, docSubtype: DocSubtype | null): string {
  if (kind === 'doc' && docSubtype === 'collection') return t('kind.doc.collection')
  if (kind === 'doc' && docSubtype === 'single') return t('kind.doc.single')
  return workKindLabel(t, kind)
}

export function kindStatusText(t: Translate, status: KindStatus | string): string {
  return status === 'resolved' ? t('kindStatus.resolved') : t('kindStatus.pending')
}

export function kindSourceText(t: Translate, source: KindSource | string): string {
  switch (source) {
    case 'auto': return t('kindSource.auto')
    case 'manifest': return t('kindSource.manifest')
    case 'user': return t('kindSource.user')
    default: return t('kindSource.legacy')
  }
}

export function confidenceText(t: Translate, confidence: KindConfidence | null): string {
  switch (confidence) {
    case 'high': return t('confidence.high')
    case 'medium': return t('confidence.medium')
    case 'low': return t('confidence.low')
    case null: return t('common.unknown')
  }
}

export function docSubtypeText(t: Translate, subtype: DocSubtype | null): string {
  if (subtype === 'collection') return t('kind.doc.collection')
  if (subtype === 'single') return t('kind.doc.single')
  return t('kind.doc')
}

export function workStateText(t: Translate, state: WorkState): string {
  switch (state) {
    case 'active': return t('state.active')
    case 'archived': return t('state.archived')
    case 'taken_down': return t('state.taken_down')
  }
}

export function moderationStateText(t: Translate, state: ModerationState): string {
  return state === 'taken_down' ? t('common.takenDown') : t('moderation.clear')
}

export function scanStateText(t: Translate, state: string): string {
  switch (state) {
    case 'pending': return t('scanState.pending')
    case 'passed': return t('scanState.passed')
    case 'warned': return t('scanState.warned')
    case 'blocked': return t('scanState.blocked')
    case 'quarantined': return t('scanState.quarantined')
    default: return t('scanState.unknown')
  }
}

export function appealStatusText(t: Translate, status: AppealStatus | string): string {
  switch (status) {
    case 'open': return t('appealStatus.open')
    case 'accepted': return t('appealStatus.accepted')
    case 'rejected': return t('appealStatus.rejected')
    default: return t('common.unknownStatus')
  }
}

export function moderationCategoryText(t: Translate, category: ModerationCategory | null): string {
  switch (category) {
    case 'illegal': return t('admin.moderation.category.illegal')
    case 'malware': return t('admin.moderation.category.malware')
    case 'security': return t('admin.moderation.category.security')
    case 'privacy': return t('admin.moderation.category.privacy')
    case 'harassment': return t('admin.moderation.category.harassment')
    case 'hate': return t('admin.moderation.category.hate')
    case 'spam': return t('admin.moderation.category.spam')
    case 'copyright': return t('admin.moderation.category.copyright')
    case 'impersonation': return t('admin.moderation.category.impersonation')
    case 'other': return t('admin.moderation.category.other')
    case null: return t('detail.takenDown.missing')
  }
}

/** 协议摘要：SPDX 显示 ID；自定义显示名称；未声明给默认保留所有权利。 */
export function licenseSummary(t: Translate, license: (Pick<LicenseDeclaration, 'kind'> & Partial<LicenseDeclaration>) | null): string {
  if (!license || license.kind === 'unspecified') return t('license.unspecified')
  if (license.kind === 'all-rights-reserved') return t('license.allRightsReserved')
  if (license.kind === 'custom') return license.name || t('license.custom')
  return license.id || license.name || t('common.notDeclared')
}

export function licenseSourceText(t: Translate, source: LicenseSource | null): string {
  switch (source) {
    case 'user': return t('license.source.user')
    case 'detected': return t('license.source.detected')
    case 'manifest': return t('license.source.manifest')
    case 'default': return t('license.source.default')
    case 'legacy': return t('license.source.legacy')
    case null: return t('common.unknown')
  }
}

export function copyrightSummary(t: Translate, copyright: { notice: string; holder: string; years: string } | null): string {
  const clean = sanitizeCopyright(copyright ? { ...copyright, files: [] } : null)
  if (!clean) return t('common.notDeclared')
  if (clean.notice) return clean.notice
  if (clean.holder) return `© ${clean.years ? `${clean.years} ` : ''}${clean.holder}`.trim()
  return t('common.notDeclared')
}

export function workEnvironmentLabel(t: Translate, environment: WorkEnvironment): string {
  switch (environment) {
    case 'offline': return t('environment.offline')
    case 'intranet': return t('environment.intranet')
    case 'client': return t('environment.client')
  }
}

export function visibilityLabel(t: Translate, visibility: WorkVisibility): string {
  return visibility === 'public' ? t('visibility.public') : t('visibility.private')
}

export function versionOptionLabel(t: Translate, version: VersionSummary, defaultVersionId: string | null, latestVersionId: string | null): string {
  const badges = [versionStatusText(t, version.status)]
  if (version.prerelease) badges.push(t('detail.versionBadge.prerelease'))
  if (version.id === defaultVersionId) badges.push(t('detail.defaultVersionBadge'))
  else if (version.id === latestVersionId) badges.push(t('detail.versionBadge.latest'))
  return `${version.semver} · ${badges.join(' · ')}`
}

export function versionStatusText(t: Translate, status: VersionStatus | string): string {
  switch (status) {
    case 'draft': return t('versionStatus.draft')
    case 'validating': return t('versionStatus.validating')
    case 'ready': return t('versionStatus.ready')
    case 'published': return t('versionStatus.published')
    case 'withdrawn': return t('versionStatus.withdrawn')
    case 'quarantined': return t('versionStatus.quarantined')
    default: return t('common.unknownStatus')
  }
}

export function issueStateText(t: Translate, state: IssueState | string): string {
  return state === 'closed' ? t('issueState.closed') : state === 'open' ? t('issueState.open') : t('common.unknownStatus')
}

export function issueStateReasonText(t: Translate, reason: IssueStateReason | string | null): string {
  switch (reason) {
    case 'completed': return t('issueStateReason.completed')
    case 'not_planned': return t('issueStateReason.not_planned')
    case 'duplicate': return t('issueStateReason.duplicate')
    case 'invalid': return t('issueStateReason.invalid')
    default: return t('common.notProvided')
  }
}

export function issueVisibilityText(t: Translate, visibility: IssueVisibility | string): string {
  return visibility === 'public' ? t('issueVisibility.public') : t('issueVisibility.internal')
}

function payloadText(payload: Record<string, unknown>, keys: readonly string[]): string {
  for (const key of keys) {
    const value = payload[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
    if (typeof value === 'number' && Number.isFinite(value)) return String(value)
  }
  return ''
}

/**
 * 时间线事件文案。payload 只按事件类型读取白名单字段；
 * 隐藏/删除等治理事件不展示内部理由，避免泄漏举报人/私有来源。
 */
export function issueEventText(t: Translate, entry: Pick<IssueTimelineEntry, 'type' | 'payload'>): string {
  const payload = entry.payload ?? {}
  const label = payloadText(payload, ['labelName', 'label', 'name'])
  const assignee = payloadText(payload, ['assigneeDisplayName', 'assigneeName', 'displayName', 'assignee'])
  switch (entry.type) {
    case 'opened': return t('issueEvent.opened')
    case 'edited': return t('issueEvent.edited')
    case 'closed': return t('issueEvent.closed', { reason: issueStateReasonText(t, typeof payload.stateReason === 'string' ? payload.stateReason : null) })
    case 'reopened': return t('issueEvent.reopened')
    case 'locked': return t('issueEvent.locked')
    case 'unlocked': return t('issueEvent.unlocked')
    case 'labeled': return label ? t('issueEvent.labeled', { label }) : t('issueEvent.labeled.generic')
    case 'unlabeled': return label ? t('issueEvent.unlabeled', { label }) : t('issueEvent.unlabeled.generic')
    case 'assigned': return assignee ? t('issueEvent.assigned', { assignee }) : t('issueEvent.assigned.generic')
    case 'unassigned': return assignee ? t('issueEvent.unassigned', { assignee }) : t('issueEvent.unassigned.generic')
    case 'hidden': return t('issueEvent.hidden')
    case 'unhidden': return t('issueEvent.unhidden')
    case 'deleted': return t('issueEvent.deleted')
    default: return t('issueEvent.unknown')
  }
}

export function reportStatusText(t: Translate, status: ReportStatus | string): string {
  switch (status) {
    case 'open': return t('reportStatus.open')
    case 'reviewing': return t('reportStatus.reviewing')
    case 'resolved': return t('reportStatus.resolved')
    case 'dismissed': return t('reportStatus.dismissed')
    default: return t('common.unknownStatus')
  }
}

export function reportCategoryText(t: Translate, category: ReportCategory | string | null): string {
  switch (category) {
    case 'illegal': return t('reportCategory.illegal')
    case 'malware': return t('reportCategory.malware')
    case 'privacy': return t('reportCategory.privacy')
    case 'copyright': return t('reportCategory.copyright')
    case 'harassment': return t('reportCategory.harassment')
    case 'hate': return t('reportCategory.hate')
    case 'spam': return t('reportCategory.spam')
    case 'impersonation': return t('reportCategory.impersonation')
    case 'other': return t('reportCategory.other')
    default: return t('common.unknownStatus')
  }
}

export function notificationTypeText(t: Translate, type: string): string {
  switch (type) {
    case 'creator_featured': return t('notificationType.creator_featured')
    case 'new_reuse': return t('notificationType.new_reuse')
    case 'first_reuse': return t('notificationType.first_reuse')
    case 'followed_release': return t('notificationType.followed_release')
    case 'related_release': return t('notificationType.related_release')
    case 'topic_reply': return t('notificationType.topic_reply')
    case 'topic_resolved': return t('notificationType.topic_resolved')
    case 'issue_fixed': return t('notificationType.issue_fixed')
    case 'issue_opened': return t('notificationType.issue_opened')
    case 'issue_commented': return t('notificationType.issue_commented')
    case 'issue_closed': return t('notificationType.issue_closed')
    case 'issue_assigned': return t('notificationType.issue_assigned')
    case 'takedown': return t('notificationType.takedown')
    case 'restored': return t('notificationType.restored')
    case 'appeal_decided': return t('notificationType.appeal_decided')
    case 'quarantined': return t('notificationType.quarantined')
    default: return t('notificationType.unknown')
  }
}

/**
 * 通知标题只使用白名单 payload：issueNumber/title/versionId。
 * 不拼接 reporter、internalReason 或任何私有来源字段。
 */
export function notificationTitleText(t: Translate, notification: Pick<Notification, 'type' | 'issueNumber' | 'payload'>): string {
  const title = notification.payload.title?.trim()
  if (title) return title
  if (notification.issueNumber !== null) return t('notifications.issueRef', { number: notification.issueNumber })
  return notificationTypeText(t, notification.type)
}

export function approvalStatusText(t: Translate, status: ApprovalStatus | string): string {
  switch (status) {
    case 'pending': return t('approvalStatus.pending')
    case 'approved': return t('approvalStatus.approved')
    case 'denied': return t('approvalStatus.denied')
    case 'expired': return t('approvalStatus.expired')
    case 'consumed': return t('approvalStatus.consumed')
    case 'cancelled': return t('approvalStatus.cancelled')
    default: return t('common.unknownStatus')
  }
}

export function formatCheckText(t: Translate, value: string): string {
  switch (value) {
    case 'passed': return t('formatCheck.passed')
    case 'failed': return t('formatCheck.failed')
    case 'warning': return t('formatCheck.warning')
    default: return t('formatCheck.unchecked')
  }
}

export function approvalActionText(t: Translate, action: string): string {
  switch (action) {
    case 'work.publish': return t('admin.approvalAction.work.publish')
    case 'work.visibility': return t('admin.approvalAction.work.visibility')
    case 'version.withdraw': return t('admin.approvalAction.version.withdraw')
    default: return action
  }
}

/** Parse a server timestamp with Intl; missing/invalid values become "unknown". */
export function displayDateTime(t: Translate, language: Language, value: string | null | undefined): string {
  return formatDateTime(value, language) ?? t('common.unknown')
}

export function describeVersionTimeText(t: Translate, language: Language, version: { createdAt: string | null; publishedAt: string | null }): string {
  const published = formatDateTime(version.publishedAt, language)
  if (published) return t('time.publishedAt', { time: published })
  const created = formatDateTime(version.createdAt, language)
  if (created) return t('time.createdAt', { time: created })
  return t('time.unknown')
}

export function validateWorkTagsText(t: Translate, tags: readonly string[]): string | undefined {
  const error = validateWorkTags(tags)
  if (!error) return undefined
  if (tags.length > maxWorkTags) return t('tags.error.max', { max: maxWorkTags })
  return t('tags.error.length', { max: 24 })
}
