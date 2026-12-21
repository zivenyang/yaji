import type { Issue, LicenseKind, VersionSummary } from './api-types.ts'

export type Verification = NonNullable<Issue['authorVerification']>
export type VersionCheck = {
  verificationKind: Verification['verificationKind'] | 'unspecified'
  passed: number
  failed: number
  outcome: Verification['outcome']
  recordedAt: string
  harness: string
  harnessVersion?: string
  environment?: string
  method?: string
  task: string
}

type PathChanges = { count: number; paths: string[] }
type Declarations = {
  license: { kind: LicenseKind; id?: string; name?: string }
  required: number
  optional: number
  requirements: string[]
}
export type Comparison = {
  fromVersionId: string
  fromSemver: string
  added: PathChanges
  modified: PathChanges
  removed: PathChanges
  changed: ('license' | 'copyright' | 'requirements' | 'dependencies' | 'capability' | 'showcase')[]
  before: Declarations
  after: Declarations
}
export type VersionQuality = {
  workId: string
  versionId: string
  semver: string
  formatCheck: string
  verification: VersionCheck[]
  comparison?: Comparison
  maintenance: {
    status: 'feedback_open' | 'feedback_not_public' | 'archived'
    archivedAt?: string
    latestRelease?: { versionId: string; semver: string; publishedAt: string; prerelease: boolean }
    publicIssues?: {
      openCount: number
      fixedCount: number
      fixes: Pick<Issue, 'number' | 'title' | 'authorVerification'>[]
    }
  }
}

export function qualityBaselines(versions: VersionSummary[], workId: string, versionId: string) {
  return versions.filter(v => v.workId === workId && v.id !== versionId && v.status === 'published' && !v.withdrawnAt)
}

function validCount(value: number) {
  return Number.isSafeInteger(value) && value >= 0
}

function validGroup(group: PathChanges) {
  return group && validCount(group.count) && Array.isArray(group.paths) &&
    group.paths.length === Math.min(30, group.count) && group.paths.every(path => typeof path === 'string' && path.length > 0)
}

function validDeclarations(snapshot: Declarations) {
  return snapshot?.license && validCount(snapshot.required) && validCount(snapshot.optional) &&
    Array.isArray(snapshot.requirements) && snapshot.requirements.every(item => typeof item === 'string')
}

function validVerification(row: Verification | VersionCheck, allowUnspecified = false) {
  return ['passed', 'failed'].includes(row.outcome) && typeof row.recordedAt === 'string' &&
    Number.isFinite(Date.parse(row.recordedAt)) && (['file_check', 'isolated_run', 'real_environment'].includes(row.verificationKind) ||
      (allowUnspecified && row.verificationKind === 'unspecified'))
}

function validCheck(row: VersionCheck) {
  return row && validVerification(row, true) && validCount(row.passed) && validCount(row.failed) &&
    row[row.outcome] > 0 && typeof row.task === 'string' && typeof row.harness === 'string'
}

function validMaintenance({ status, archivedAt, publicIssues, latestRelease }: VersionQuality['maintenance'], target: string) {
  if (!['feedback_open', 'feedback_not_public', 'archived'].includes(status) || (status === 'archived') !== !!archivedAt) return false
  if (latestRelease && (!latestRelease.versionId || !latestRelease.semver || !latestRelease.publishedAt)) return false
  if (!publicIssues) return status !== 'feedback_open'
  if (status === 'feedback_not_public') return false
  const { openCount, fixedCount, fixes } = publicIssues
  if (!validCount(openCount) || !validCount(fixedCount) || !Array.isArray(fixes) || fixes.length !== Math.min(5, fixedCount)) return false
  return fixes.every(fix => {
    if (!fix || !Number.isInteger(fix.number) || fix.number < 1 || typeof fix.title !== 'string') return false
    const proof = fix.authorVerification
    return !proof || (proof.versionId === target && validVerification(proof))
  })
}

// A stale response must never attach checks for another version to this one.
export function matchesReview(report: VersionQuality, workId: string, versionId: string, from?: string) {
  if (!report || report.workId !== workId || report.versionId !== versionId || !report.maintenance ||
    typeof report.semver !== 'string' || typeof report.formatCheck !== 'string' ||
    !Array.isArray(report.verification) || !report.verification.every(validCheck) || !validMaintenance(report.maintenance, versionId)) return false
  const diff = report.comparison
  if (from === undefined) return diff === undefined
  return !!diff && from !== versionId && diff.fromVersionId === from && typeof diff.fromSemver === 'string' && validDeclarations(diff.before) &&
    validDeclarations(diff.after) && Array.isArray(diff.changed) && [diff.added, diff.modified, diff.removed].every(validGroup)
}
