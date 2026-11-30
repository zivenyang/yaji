import assert from 'node:assert/strict'
import test from 'node:test'
import {
  canAccessAdmin, canEditWorkTags, canForkVersion, canPublishVersion, canWithdrawVersion,
  describeVersionTime, mapAdminOverview, mapApproval, mapAudit, mapBookmarkView, mapFeedback, mapJob, mapSession, mapUploadedVersion,
  mapFollowingUser, mapFollowResult, mapUserProfile, mapVersionSummary, mapVersionView, mapWorkCard, mapWorkView, parseApprovalOutcome, parseErrorBody,
  selectFixedVersion, toPage, versionStatusLabel,
} from '../src/lib/api-mapping.ts'

const user = { id: 'usr_member', username: 'mingjing', displayName: '明镜', role: 'member' as const, status: 'active' as const, createdAt: '2026-11-29T10:00:00Z' }
const admin = { ...user, id: 'usr_admin', username: 'admin', displayName: '管理员', role: 'admin' as const }

const work = {
  id: 'wk_1', title: '周报速写', kind: 'skill', summary: '整理周报。',
  owner: { id: 'usr_member', displayName: '明镜' }, visibility: 'public', allowFork: true, featured: true,
  recommendedVersionId: 'ver_2', visibleVersionId: 'ver_2', tags: ['工作效率'], cover: 'notes',
  environment: 'client', network: '本地工作区', publishedAt: '2026-11-29T11:00:00Z',
  likes: 3, liked: true, bookmarked: true, previewAvailable: true,
  forkedFrom: { workId: 'wk_src', versionId: 'ver_src', title: '源作品', author: '林见' },
  capabilities: { canFork: true, canEdit: true, canPublish: true },
}
const version = {
  id: 'ver_2', workId: 'wk_1', semver: 'v1.2.0', notes: '修复负责人。', status: 'published',
  digest: 'sha256:aaa', packageSha256: 'sha256:bbb', formatCheck: 'passed',
  createdAt: '2026-11-29T10:00:00Z', publishedAt: '2026-11-29T11:00:00Z',
  source: { type: 'upload', label: '本地上传', commit: null, urlVisibleToOwner: 'https://example.invalid/private' },
  preview: { kind: 'web', entryPath: 'index.html', url: null },
  files: [{ path: 'index.html', size: 12, sha256: 'sha256:ccc', contentType: 'text/html', text: '<p>hi</p>' }],
  requirements: ['浏览器'], dependencies: [{ kind: 'yaji', instance: 'yaji-local', namespace: 'ns', name: 'dep', version: 'v1.0.0' }],
  yajiManifest: {}, evidence: [{ id: 'ev_1', harness: 'Claude Code', outcome: 'passed' }],
  taskSpec: { expected: '列出风险', example: '给一份会议记录' },
}

test('session mapping keeps the real user/role/instance and never invents one', () => {
  const session = mapSession({ user, csrfToken: 'csrf-1', instance: { id: 'yaji-local', mode: 'intranet', registrationEnabled: true, ldapEnabled: false, oidcEnabled: false, previewEnabled: true } })
  assert.equal(session.user?.displayName, '明镜')
  assert.equal(session.user?.role, 'member')
  assert.equal(session.csrfToken, 'csrf-1')
  assert.equal(session.instance.registrationEnabled, true)
  const guest = mapSession({ user: null, csrfToken: null, instance: { id: 'yaji-local', mode: 'intranet' } })
  assert.equal(guest.user, null)
  assert.equal(guest.instance.registrationEnabled, false)
})

test('list responses accept both {items,nextCursor} and a bare array', () => {
  const envelope = toPage({ items: [{ ...work }, { ...work, id: 'wk_2' }], nextCursor: 'opaque' }, mapWorkCard)
  assert.deepEqual(envelope.items.map(item => item.id), ['wk_1', 'wk_2'])
  assert.equal(envelope.nextCursor, 'opaque')
  const alias = toPage({ works: [{ ...work }], nextCursor: null }, mapWorkCard, ['works'])
  assert.equal(alias.items[0].title, '周报速写')
  const bare = toPage([{ ...work }], mapWorkCard)
  assert.equal(bare.items.length, 1)
  assert.equal(bare.nextCursor, null)
})

test('work cards map server-provided capabilities instead of inferring UI permissions', () => {
  const mapped = mapWorkCard({ ...work, capabilities: { canFork: false, canEdit: false, canPublish: false } })
  assert.equal(mapped.owner.displayName, '明镜')
  assert.equal(mapped.visibility, 'public')
  assert.equal(mapped.allowFork, true)
  assert.equal(mapped.archived, false)
  assert.equal(mapped.liked, true)
  assert.equal(mapped.recommendedVersionId, 'ver_2')
  assert.deepEqual(mapped.capabilities, { canFork: false, canEdit: false, canPublish: false })
  const ownedButNoRights = { ...mapped, capabilities: { canFork: false, canEdit: false, canPublish: false } }
  assert.equal(canEditWorkTags(ownedButNoRights, user), false, 'ownership alone must not grant tag editing')
  const editable = mapWorkCard(work)
  assert.equal(canEditWorkTags(editable, user), true)
  assert.equal(canEditWorkTags(editable, null), false)
  assert.equal(canAccessAdmin(user), false)
  assert.equal(canAccessAdmin(admin), true)
  assert.equal(canAccessAdmin(null), false)
  const versionMapped = mapVersionView(version)
  assert.equal(canForkVersion(editable, versionMapped, user), true)
  assert.equal(canForkVersion(editable, versionMapped, null), false)
  assert.equal(canForkVersion({ ...editable, allowFork: false }, versionMapped, user), false)
  assert.equal(canForkVersion({ ...editable, visibility: 'private' }, versionMapped, user), false)
  assert.equal(canForkVersion(editable, { ...versionMapped, status: 'withdrawn' }, user), false)
  assert.equal(canPublishVersion(editable, mapVersionSummary({ ...version, status: 'ready' }), user), true)
  assert.equal(canPublishVersion(editable, mapVersionSummary(version), user), false)
  assert.equal(canWithdrawVersion(editable, versionMapped, user), true)
  assert.equal(canWithdrawVersion({ ...editable, capabilities: { ...editable.capabilities, canEdit: false } }, versionMapped, user), false)
  assert.equal(canWithdrawVersion({ ...editable, capabilities: { ...editable.capabilities, canEdit: false } }, versionMapped, admin), true)
})

test('fixed-version selection never falls back to the recommendation', () => {
  const view = mapWorkView({ work, version })
  assert.equal(selectFixedVersion(view).version?.id, 'ver_2')
  assert.equal(selectFixedVersion(view, 'ver_2').version?.id, 'ver_2')
  assert.equal(selectFixedVersion(view, 'v1.2.0').version?.id, 'ver_2', 'semver is accepted for the requested version')
  const missing = selectFixedVersion(view, 'ver_withdrawn')
  assert.equal(missing.version, null)
  assert.equal(missing.missing, true)
  assert.equal(missing.requested, 'ver_withdrawn')
  const empty = selectFixedVersion({ work: mapWorkCard(work), version: null }, 'ver_2')
  assert.equal(empty.version, null)
  assert.equal(empty.missing, true)
})

test('bookmark mapping preserves the saved fixed version and its readability verdict', () => {
  const readable = mapBookmarkView({ work, versionId: 'ver_saved', versionStatus: 'published', readable: true, unavailableReason: null })
  assert.equal(readable.work.id, 'wk_1')
  assert.equal(readable.versionId, 'ver_saved')
  assert.equal(readable.versionStatus, 'published')
  assert.equal(readable.readable, true)
  assert.equal(readable.unavailableReason, null)
  const withdrawn = mapBookmarkView({ work, versionId: 'ver_withdrawn', versionStatus: 'withdrawn', readable: false, unavailableReason: '收藏版本已撤回或不可用' })
  assert.equal(withdrawn.versionId, 'ver_withdrawn')
  assert.equal(withdrawn.versionStatus, 'withdrawn')
  assert.equal(withdrawn.readable, false)
  assert.equal(withdrawn.unavailableReason, '收藏版本已撤回或不可用')
  const missingVersion = mapBookmarkView({ work, versionId: 'ver_gone', versionStatus: null, readable: false })
  assert.equal(missingVersion.versionStatus, null)
  assert.equal(missingVersion.readable, false)
  assert.equal(missingVersion.unavailableReason, null)
  const unknownStatus = mapBookmarkView({ work, versionId: 'ver_new', versionStatus: 'future_status', readable: false })
  assert.equal(unknownStatus.versionStatus, null, 'unknown server statuses are not invented as a VersionStatus')
  assert.equal(mapBookmarkView({ work, versionId: 'ver_x' }).readable, false, 'missing readable is never assumed readable')
})

test('WorkView mapping accepts {work,version} and flattened card+version envelopes', () => {
  assert.equal(mapWorkView({ work, version }).work.id, 'wk_1')
  assert.equal(mapWorkView({ work, version }).version?.semver, 'v1.2.0')
  const flat = mapWorkView({ ...work, version })
  assert.equal(flat.work.title, '周报速写')
  assert.equal(flat.version?.status, 'published')
  assert.equal(mapWorkView({ work, version: null }).version, null)
})

test('version mapping preserves files, dependencies, source visibility and evidence', () => {
  const mapped = mapVersionView(version)
  assert.equal(mapped.status, 'published')
  assert.equal(mapped.files[0].path, 'index.html')
  assert.equal(mapped.files[0].text, '<p>hi</p>')
  assert.equal(mapped.dependencies[0].name, 'dep')
  assert.equal(mapped.source?.urlVisibleToOwner, 'https://example.invalid/private')
  assert.equal(mapped.evidence[0].harness, 'Claude Code')
  assert.equal(mapped.taskSpec?.example, '给一份会议记录')
  assert.equal(versionStatusLabel(mapped.status), '已发布')
  assert.match(describeVersionTime(mapped), /发布于/)
  const uploaded = mapUploadedVersion({ version: { ...version, status: 'ready' } })
  assert.equal(uploaded.status, 'ready')
  assert.equal(mapVersionView({ ...version, preview: { kind: 'file', entryPath: 'SKILL.md', url: null } }).preview?.kind, 'file', 'file preview entries must not be discarded')
})

test('a 202 first-public response exposes approvalId and does not claim the work changed', () => {
  const outcome = parseApprovalOutcome(202, { code: 'approval_required', approvalId: 'apr_1', approval: { id: 'apr_1', action: 'work.publish', requester: { id: 'usr_member' }, targetId: 'wk_1', payload: {}, status: 'pending', expiresAt: '2026-11-30T00:00:00Z', createdAt: '2026-11-29T00:00:00Z' }, message: '待审批' })
  assert.equal(outcome.approvalRequired, true)
  assert.equal(outcome.approvalId, 'apr_1')
  assert.equal(outcome.approval?.status, 'pending')
  assert.equal(outcome.work, null)
  const immediate = parseApprovalOutcome(200, { work })
  assert.equal(immediate.approvalRequired, false)
  assert.equal(immediate.work?.visibility, 'public')
  assert.equal(parseApprovalOutcome(200, work).work?.id, 'wk_1')
})

test('admin overview maps contract field names and tolerates documented aliases', () => {
  assert.deepEqual(mapAdminOverview({ pendingReports: 2, openQuality: 1, failedJobs: 0, activeMembers: 7 }), { pendingReports: 2, openQuality: 1, failedJobs: 0, activeMembers: 7 })
  assert.deepEqual(mapAdminOverview({ reportsPending: 3, qualityOpen: 4, jobsFailed: 5, membersActive: 6 }), { pendingReports: 3, openQuality: 4, failedJobs: 5, activeMembers: 6 })
  assert.deepEqual(mapAdminOverview(null), { pendingReports: 0, openQuality: 0, failedJobs: 0, activeMembers: 0 })
})

test('feedback mapping keeps the reporter-visible resolution and fixed version', () => {
  const mapped = mapFeedback({
    id: 'fb_1', kind: 'quality', work: { id: 'wk_1', title: '周报速写' }, versionId: 'ver_1',
    reporter: { id: 'usr_member', displayName: '明镜' }, assignee: { id: 'usr_author', displayName: '林见' },
    title: '负责人被补造', expected: '标注待确认', actual: '补了人名', environment: 'Claude Code', status: 'resolved',
    resolution: { explanation: '已修复', fixedVersionId: 'ver_2', fixedVersion: 'v1.2.0', at: '2026-11-29T12:00:00Z' },
    createdAt: '2026-11-29T10:00:00Z', updatedAt: '2026-11-29T12:00:00Z', canReply: false,
  })
  assert.equal(mapped.status, 'resolved')
  assert.equal(mapped.resolution?.fixedVersionId, 'ver_2')
  assert.equal(mapped.reporter.displayName, '明镜')
  const report = mapFeedback({ id: 'fb_2', kind: 'report', work: { id: 'wk_1', title: '周' }, versionId: 'ver_1', status: 'dismissed' })
  assert.equal(report.kind, 'report')
  assert.equal(report.resolution, null, 'internal dismissal reason is not a public reply')
})

test('admin audit and job views map the backend target/kind fields', () => {
  const audit = mapAudit({
    id: 'aud_1', operationId: 'op_1', actor: { id: 'usr_admin', displayName: '管理员' },
    action: 'version.withdraw', targetType: 'version', targetId: 'ver_2', result: 'success',
    reason: '违规', createdAt: '2026-11-29T12:00:00Z',
  })
  assert.equal(audit.actor, '管理员')
  assert.equal(audit.target, 'version: ver_2')
  assert.equal(audit.action, 'version.withdraw')
  assert.equal(audit.at, '2026-11-29T12:00:00Z')
  const job = mapJob({ id: 'job_1', kind: 'git_import', status: 'failed', targetId: 'wk_1', commit: 'abc123', error: '证书不受信', startedAt: '2026-11-29T12:00:00Z', finishedAt: null })
  assert.equal(job.type, 'git_import')
  assert.equal(job.target, 'wk_1')
  assert.equal(job.message, '证书不受信')
  assert.equal(job.startedAt, '2026-11-29T12:00:00Z')
  const auditFallback = mapAudit({ id: 'aud_2', actor: null, action: 'work.feature', targetId: 'wk_1', createdAt: '2026-11-29T13:00:00Z' })
  assert.equal(auditFallback.target, 'wk_1')
  assert.equal(auditFallback.actor, '未知操作者')
})

test('approval mapping and unified error parsing keep operation ids', () => {
  const approval = mapApproval({ id: 'apr_1', action: 'work.publish', requester: { id: 'usr_member', displayName: '明镜' }, targetId: 'wk_1', payload: { visibility: 'public' }, status: 'pending', expiresAt: null, createdAt: null })
  assert.equal(approval.action, 'work.publish')
  assert.equal(approval.requester.displayName, '明镜')
  const parsed = parseErrorBody({ error: { code: 'version_not_found', message: '找不到该版本', details: { version: 'x' }, operationId: 'op_1' } }, 404)
  assert.equal(parsed.code, 'version_not_found')
  assert.equal(parsed.operationId, 'op_1')
  assert.deepEqual(parsed.details, { version: 'x' })
  const fallback = parseErrorBody('<html>proxy error</html>', 403)
  assert.equal(fallback.code, 'forbidden')
  assert.match(fallback.message, /权限/)
})


test('user profile and follow results preserve social counts and relationship', () => {
  const profile = mapUserProfile({
    ...user, followers: 3, following: 1, publicWorks: 6, followedByMe: true, isSelf: false,
  })
  assert.equal(profile.displayName, '明镜')
  assert.equal(profile.followers, 3)
  assert.equal(profile.following, 1)
  assert.equal(profile.publicWorks, 6)
  assert.equal(profile.followedByMe, true)
  assert.equal(profile.isSelf, false)
  assert.deepEqual(mapFollowResult({ followed: false, followers: 2 }), { followed: false, followers: 2 })
})


test('following user mapping keeps username, display name and follow time', () => {
  const person = mapFollowingUser({ id: 'usr_author', username: 'linjian', displayName: '林见', role: 'admin', followedAt: '2026-11-30T08:00:00Z' })
  assert.equal(person.username, 'linjian')
  assert.equal(person.displayName, '林见')
  assert.equal(person.role, 'admin')
  assert.equal(person.followedAt, '2026-11-30T08:00:00Z')
})


test('archived work cards preserve the server archive flag', () => {
  const mapped = mapWorkCard({ ...work, archived: true })
  assert.equal(mapped.archived, true)
})
