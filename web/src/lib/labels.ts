// Locale-aware labels for stable server enums and shared UI metadata.
//
// These helpers keep the typed message keys in one place and never guess a
// server value: unknown statuses fall back to an explicit "unknown" label.
import type { ApprovalStatus, FeedbackStatus, VersionStatus, WorkEnvironment, WorkKind, WorkVisibility } from './api-types.ts'
import { formatDateTime, type Language, type Translate } from './i18n.ts'
import { maxWorkTags, validateWorkTags } from './domain.ts'

export function workKindLabel(t: Translate, kind: WorkKind): string {
  switch (kind) {
    case 'skill': return t('kind.skill')
    case 'site': return t('kind.site')
    case 'doc': return t('kind.doc')
    case 'prompt': return t('kind.prompt')
    case 'mcp': return t('kind.mcp')
    case 'plugin': return t('kind.plugin')
  }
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

export function versionStatusText(t: Translate, status: VersionStatus | string): string {
  switch (status) {
    case 'draft': return t('versionStatus.draft')
    case 'validating': return t('versionStatus.validating')
    case 'ready': return t('versionStatus.ready')
    case 'published': return t('versionStatus.published')
    case 'withdrawn': return t('versionStatus.withdrawn')
    default: return t('common.unknownStatus')
  }
}

export function feedbackStatusText(t: Translate, status: FeedbackStatus | string): string {
  switch (status) {
    case 'open': return t('feedbackStatus.open')
    case 'tracking': return t('feedbackStatus.tracking')
    case 'resolved': return t('feedbackStatus.resolved')
    case 'dismissed': return t('feedbackStatus.dismissed')
    default: return t('common.unknownStatus')
  }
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
