import assert from 'node:assert/strict'
import test from 'node:test'
import { canAccessAdmin, canEditWorkTags, canPublishVersion, canWithdrawVersion, describeVersionTime, hasPrereleaseAhead, isVersionDefault, isVersionLatest, mapAdminAppeal, mapAdminModeration, mapAdminOverview, mapAppealDecision, mapAppealSubmission, mapApproval, mapAudit, mapBookmarkView, mapJob, mapLegalDetection, mapLatestVersion, mapLicenseOptions, mapMyAppeal, mapPackageAvailability, mapPackageMetadata, mapPackageResolution, mapPreviewTicket, mapPublishVersionResult, mapRegistryCatalogEntry, mapRegistryDiscovery, mapRegistryHealth, mapRegistryManifest, mapRegistryPackument, mapSession, mapTopicReply, mapUploadedVersion, mapUserProfile, mapVersionSummary, mapVersionView, mapWorkCard, mapWorkTopic, mapWorkModerationDetail, mapWorkStatsResponse, mapWorkView, parseApprovalOutcome, parseErrorBody, selectFixedVersion, toPage, versionStatusLabel, workVersionChannel } from '../src/lib/api-mapping.ts'

const user = { id: 'usr_member', username: 'mingjing', displayName: '明镜', role: 'member' as const, status: 'active' as const, createdAt: '2026-11-29T10:00:00Z' }
const admin = { ...user, id: 'usr_admin', username: 'admin', displayName: '管理员', role: 'admin' as const }

const license = { kind: 'spdx', id: 'MIT', name: 'MIT License', url: 'https://spdx.org/licenses/MIT.html', file: 'LICENSE', text: null }
const copyright = { holder: '林见', years: '2020-2026', notice: '© 2020-2026 林见', files: ['LICENSE'] }
const dist = { sha256: 'sha256:dist', size: 456, format: 'tgz-v1' }

const work = {
  id: 'wk_1', title: '周报速写', packageName: '@linjian/weekly-notes', kind: 'doc', kindStatus: 'resolved', kindSource: 'auto',
  docSubtype: 'collection', summary: '整理周报。', owner: { id: 'usr_member', displayName: '明镜' }, visibility: 'public',
  state: 'archived', archived: true, archivedAt: '2026-11-30T10:00:00Z', moderation: { state: 'clear' },
  allowFork: true, featured: true, defaultVersionId: 'ver_2', latestVersion: { id: 'ver_3', semver: 'v1.3.0-rc.1', prerelease: true },
  tags: ['工作效率'], cover: 'notes', environment: 'client', network: '本地工作区', publishedAt: '2026-11-29T11:00:00Z',
  likes: 3, liked: true, bookmarked: true, previewAvailable: true,
  license, copyright, licenseConflict: false, licenseSource: 'user',
  stats: { views: 1200, installs: 87, likes: 32, bookmarks: 18, forks: 4 },
  forkedFrom: null,
  draftVersionCount: 1,
  capabilities: { canFork: true, canEdit: true, canPublish: true, canArchive: true, canManageIssues: true },
}
const version = {
  id: 'ver_2', workId: 'wk_1', semver: 'v1.2.0', notes: '修复负责人。', status: 'published', prerelease: false,
  digest: 'sha256:aaa', dist, license, copyright, licenseConflict: false, licenseSource: 'user',
  formatCheck: 'passed', createdAt: '2026-11-29T10:00:00Z', publishedAt: '2026-11-29T11:00:00Z',
  source: { type: 'upload', label: '本地上传', commit: null, urlVisibleToOwner: 'https://example.invalid/private' },
  preview: { kind: 'collection', entryPath: '', url: null },
  files: [{ path: 'README.md', size: 12, sha256: 'sha256:ccc', contentType: 'text/markdown', text: '# 周报' }],
  requirements: ['浏览器'], capability: { task: '整理会议', input: '记录', output: '纪要', usage: '本地执行' },
  yajiManifest: {}, evidence: [{ id: 'ev_1', harness: 'Claude Code', outcome: 'passed' }],
  showcase: { headline: '一页纪要', exampleCount: 3, examples: [{ before: '给一份会议记录', after: '列出风险' }] },
}

test('topic and reply work cards retain the cited fixed version', () => {
  const workCard = {
    kind: 'doc', workId: 'wk_shared', versionId: 'ver_fixed', title: '萤火来信',
    author: '陈鹿', authorId: 'usr_creator', cover: 'night', semver: '1.2.0',
  }
  const topic = mapWorkTopic({ id: 'top_1', workId: 'wk_host', body: '我做了一版', author: { id: 'usr_1', displayName: '林见' }, workCard })
  const reply = mapTopicReply({ id: 'trp_1', topicId: 'top_1', body: '也分享一下', author: { id: 'usr_2', displayName: '明镜' }, workCard })
  assert.equal(topic.workCard?.versionId, 'ver_fixed')
  assert.equal(reply.workCard?.workId, 'wk_shared')
  assert.equal(reply.workCard?.semver, '1.2.0')
  assert.equal(mapWorkTopic({ id: 'top_2', workCard: null }).workCard, undefined)
})

test('session mapping keeps the real user/role/instance and reads publishReview with auto fallback', () => {
  const session = mapSession({ user, csrfToken: 'csrf-1', instance: { id: 'yaji-local', mode: 'intranet', registrationEnabled: true, ldapEnabled: false, oidcEnabled: false, previewEnabled: true, publishReview: 'manual' } })
  assert.equal(session.user?.displayName, '明镜')
  assert.equal(session.user?.role, 'member')
  assert.equal(session.csrfToken, 'csrf-1')
  assert.equal(session.instance.registrationEnabled, true)
  assert.equal(session.instance.publishReview, 'manual')
  const guest = mapSession({ user: null, csrfToken: null, instance: { id: 'yaji-local', mode: 'intranet' } })
  assert.equal(guest.user, null)
  assert.equal(guest.instance.registrationEnabled, false)
  assert.equal(guest.instance.publishReview, 'auto', 'missing publishReview is compatible and stays auto')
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

test('P1 work cards map package name, three states, default/latest pointers, legal snapshot, stats and capabilities', () => {
  const mapped = mapWorkCard(work)
  assert.equal(mapped.packageName, '@linjian/weekly-notes')
  assert.equal(mapped.kind, 'doc')
  assert.equal(mapped.docSubtype, 'collection')
  assert.equal(mapped.state, 'archived')
  assert.equal(mapped.archived, true)
  assert.equal(mapped.archivedAt, '2026-11-30T10:00:00Z')
  assert.equal(mapped.moderation.state, 'clear')
  assert.equal(mapped.defaultVersionId, 'ver_2')
  assert.equal(mapped.latestVersion?.semver, 'v1.3.0-rc.1')
  assert.equal(mapped.latestVersion?.prerelease, true)
  assert.equal(mapped.license?.id, 'MIT')
  assert.equal(mapped.copyright?.holder, '林见')
  assert.equal(mapped.licenseSource, 'user')
  assert.equal(mapped.licenseConflict, false)
  assert.equal(mapped.kindConfidence, null)
  assert.deepEqual(mapped.stats, { views: 1200, installs: 87, likes: 32, bookmarks: 18, forks: 4 })
  assert.deepEqual(mapped.capabilities, { canFork: true, canEdit: true, canPublish: true, canArchive: true, canManageIssues: true, canAppeal: false })
  assert.equal(mapped.allowDownload, true)
  assert.equal(mapped.showInstallCount, true)
  assert.equal(mapped.draftVersionCount, 1)
  assert.deepEqual(mapped.issues, { enabled: true, visibility: 'internal', openCount: 0 })
  assert.equal(mapped.licenseSource === 'user' ? canEditWorkTags(mapped, user) : null, false, 'archived works stop tag editing')
})

test('takedown overrides archive; a pending kind stays null instead of being invented', () => {
  const takenDown = mapWorkCard({ ...work, state: 'taken_down', archived: false, archivedAt: null, moderation: { state: 'taken_down' } })
  assert.equal(takenDown.state, 'taken_down')
  assert.equal(takenDown.archived, false)
  assert.equal(takenDown.moderation.state, 'taken_down')
  const pending = mapWorkCard({ ...work, kind: null, kindStatus: 'pending', kindSource: 'auto', docSubtype: null, state: 'active', archived: false, archivedAt: null })
  assert.equal(pending.kind, null)
  assert.equal(pending.kindStatus, 'pending')
  assert.equal(pending.docSubtype, null)
  const hiddenInstalls = mapWorkCard({ ...work, kindConfidence: 'high', showInstallCount: false, stats: { ...work.stats, installs: null } })
  assert.equal(hiddenInstalls.kindConfidence, 'high')
  assert.equal(hiddenInstalls.showInstallCount, false)
  assert.equal(hiddenInstalls.stats.installs, null)
  const legacy = mapWorkCard({ ...work, kindStatus: undefined, kindSource: undefined })
  assert.equal(legacy.kindStatus, 'resolved', 'legacy cards with a kind are treated as resolved')
  assert.equal(legacy.kindSource, 'legacy')
})

test('version mapping keeps prerelease/dist/license/copyright and the collection preview', () => {
  const mapped = mapVersionView(version)
  assert.equal(mapped.status, 'published')
  assert.equal(mapped.prerelease, false)
  assert.deepEqual(mapped.dist, { ...dist, contentType: null })
  assert.equal(mapped.license?.id, 'MIT')
  assert.equal(mapped.licenseSource, 'user')
  assert.equal(mapped.copyright?.notice, '© 2020-2026 林见')
  assert.equal(mapped.preview?.kind, 'collection', 'collection previews must not be discarded')
  assert.equal(mapped.withdrawnAt, null)
  assert.equal(mapped.files[0].text, '# 周报')
  assert.equal(mapped.capability?.output, '纪要')
  assert.equal(mapped.evidence[0].harness, 'Claude Code')
  assert.equal(mapped.showcase?.examples?.[0].before, '给一份会议记录')
  const card = mapWorkCard({ ...work, showcase: version.showcase })
  assert.equal(card.showcase?.exampleCount, 3)
  assert.equal(card.showcase?.examples?.length, 1)
  assert.equal(versionStatusLabel(mapped.status), '已发布')
  assert.match(describeVersionTime(mapped), /发布于/)
  const prerelease = mapVersionView({ ...version, prerelease: false, semver: 'v1.3.0-rc.1' })
  assert.equal(prerelease.prerelease, false, 'explicit false wins even when the semver has a pre-release suffix (W-03)')
  const quarantined = mapVersionSummary({ ...version, status: 'quarantined', isDefault: true, isLatest: false })
  assert.equal(quarantined.status, 'quarantined')
  assert.equal(quarantined.isDefault, true)
  assert.equal(quarantined.isLatest, false)
  assert.equal(versionStatusLabel('quarantined'), '已隔离')
})

test('upload results add detection/legal fields without pretending they were confirmed', () => {
  const uploaded = mapUploadedVersion({
    version: { ...version, status: 'ready' },
    kind: 'doc', kindStatus: 'resolved', kindSource: 'auto', kindConfidence: 'low', docSubtype: 'collection',
    legalDetection: {
      license: { source: 'license_file', confidence: 'high', spdxId: 'MIT', evidence: ['LICENSE', 'package.json'], conflict: true },
      copyright: { source: 'notice_file', confidence: 'medium', notices: ['© 2020-2026 林见'], files: ['NOTICE'] },
    },
  })
  assert.equal(uploaded.status, 'ready')
  assert.equal(uploaded.kind, 'doc')
  assert.equal(uploaded.kindConfidence, 'low')
  assert.equal(uploaded.legalDetection.license?.spdxId, 'MIT')
  assert.equal(uploaded.legalDetection.license?.conflict, true)
  assert.deepEqual(uploaded.legalDetection.copyright?.notices, ['© 2020-2026 林见'])
})

test('publish results expose only the recomputed default/latest pointers', () => {
  assert.deepEqual(mapPublishVersionResult({ defaultVersionId: 'ver_2', latestVersionId: 'ver_3', ignored: true }), { defaultVersionId: 'ver_2', latestVersionId: 'ver_3' })
  assert.deepEqual(mapPublishVersionResult({ data: { defaultVersionId: null, latestVersionId: 'ver_3' } }), { defaultVersionId: null, latestVersionId: 'ver_3' })
})

test('work-level bookmarks no longer carry a fixed version or version status', () => {
  const readable = mapBookmarkView({ work, bookmarkedAt: '2026-11-30T10:00:00Z', readable: true, unavailableReason: null })
  assert.equal(readable.work.id, 'wk_1')
  assert.equal(readable.bookmarkedAt, '2026-11-30T10:00:00Z')
  assert.equal(readable.readable, true)
  assert.equal(readable.unavailableReason, null)
  assert.equal('versionId' in readable, false, 'bookmarks are work-level in P1')
  assert.equal('versionStatus' in readable, false)
  const privateWork = mapBookmarkView({ work: { ...work, visibility: 'private' }, readable: false })
  assert.equal(privateWork.readable, false, 'missing readable is never assumed readable')
  assert.equal(privateWork.unavailableReason, null)
})

test('WorkView mapping accepts {work,version} and flattened card+version envelopes', () => {
  assert.equal(mapWorkView({ work, version }).work.id, 'wk_1')
  assert.equal(mapWorkView({ work, version }).version?.semver, 'v1.2.0')
  const flat = mapWorkView({ ...work, version })
  assert.equal(flat.work.title, '周报速写')
  assert.equal(flat.version?.status, 'published')
  assert.equal(mapWorkView({ work, version: null }).version, null)
})

test('fixed-version selection never falls back to the default version', () => {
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

test('version channel helpers distinguish stable, prerelease-only and no version', () => {
  const stable = mapWorkCard({ ...work, state: 'active', archived: false, archivedAt: null })
  assert.equal(workVersionChannel(stable), 'stable')
  assert.equal(hasPrereleaseAhead(stable), true)
  const prereleaseOnly = mapWorkCard({ ...work, defaultVersionId: null, latestVersion: { id: 'ver_3', semver: 'v1.3.0-rc.1', prerelease: true } })
  assert.equal(workVersionChannel(prereleaseOnly), 'prerelease-only')
  assert.equal(hasPrereleaseAhead(prereleaseOnly), false)
  const none = mapWorkCard({ ...work, defaultVersionId: null, latestVersion: null })
  assert.equal(workVersionChannel(none), 'none')
  assert.equal(isVersionDefault(stable, 'ver_2'), true)
  assert.equal(isVersionLatest(stable, { ...mapVersionSummary(version), id: 'ver_2' }), false)
})

test('capability helpers honor the P1 state matrix', () => {
  const active = mapWorkCard({ ...work, state: 'active', archived: false, archivedAt: null })
  const versionMapped = mapVersionView(version)
  assert.equal(canAccessAdmin(user), false)
  assert.equal(canAccessAdmin(admin), true)
  assert.equal(canAccessAdmin(null), false)
  assert.equal(canEditWorkTags(active, user), true)
  assert.equal(canPublishVersion(active, mapVersionSummary({ ...version, status: 'ready' }), user), true)
  assert.equal(canPublishVersion({ ...active, state: 'archived' }, mapVersionSummary({ ...version, status: 'ready' }), user), false, 'archived works cannot publish')
  assert.equal(canWithdrawVersion(active, versionMapped, user), true)
  assert.equal(canWithdrawVersion({ ...active, state: 'archived' }, versionMapped, user), false)
})

test('a 202 manual-mode response exposes approvalId and does not claim the work changed', () => {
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

test('moderation detail, appeals and admin moderation map the frozen P1 shapes', () => {
  const detail = mapWorkModerationDetail({
    state: 'taken_down', takenDownAt: '2026-11-30T10:00:00Z', canAppeal: true,
    action: { id: 'mod_1', scope: 'work', category: 'copyright', reasonPublic: '版权投诉', reasonInternal: '权利人提供了登记证明', createdAt: '2026-11-30T10:00:00Z' },
    appeal: { id: 'apl_1', status: 'open', message: '已获授权', createdAt: '2026-12-01T10:00:00Z', decidedAt: null, decisionReason: null },
  })
  assert.equal(detail.state, 'taken_down')
  assert.equal(detail.action?.category, 'copyright')
  assert.equal(detail.action?.reasonInternal, '权利人提供了登记证明')
  assert.equal(detail.appeal?.status, 'open')
  assert.equal(detail.canAppeal, true)
  const submission = mapAppealSubmission({ id: 'apl_1', workId: 'wk_1', actionId: 'mod_1', status: 'open', message: '已获授权', createdAt: '2026-12-01T10:00:00Z' })
  assert.equal(submission.actionId, 'mod_1')
  const mine = mapMyAppeal({ id: 'apl_1', workId: 'wk_1', workTitle: '周报速写', status: 'rejected', message: '已获授权', createdAt: '2026-12-01T10:00:00Z', decidedAt: '2026-12-02T10:00:00Z', decisionReason: '证据不足' })
  assert.equal(mine.workTitle, '周报速写')
  assert.equal(mine.decisionReason, '证据不足')
  const adminAppeal = mapAdminAppeal({ id: 'apl_1', workId: 'wk_1', workTitle: '周报速写', status: 'open', message: '已获授权', createdAt: null, decidedAt: null, decisionReason: null, work: { id: 'wk_1', title: '周报速写', packageName: '@linjian/weekly-notes', owner: { id: 'usr_member', displayName: '明镜' } } })
  assert.equal(adminAppeal.work.packageName, '@linjian/weekly-notes')
  assert.deepEqual(mapAppealDecision({ id: 'apl_1', status: 'accepted', decidedAt: '2026-12-02T10:00:00Z', restored: true }), { id: 'apl_1', status: 'accepted', decidedAt: '2026-12-02T10:00:00Z', restored: true })
  const overview = mapAdminModeration({
    counts: { pendingAppeals: 2, quarantinedVersions: 1, takenDownWorks: 1 },
    works: [{ id: 'wk_1', title: '周报速写', owner: { id: 'usr_member', displayName: '明镜' }, state: 'taken_down', archived: false, takenDownAt: '2026-11-30T10:00:00Z', latestAction: { id: 'mod_1', scope: 'work', action: 'takedown', category: 'copyright', reasonInternal: '证明', reasonPublic: '', actor: { id: 'usr_admin', displayName: '管理员' }, createdAt: '2026-11-30T10:00:00Z', revokedAt: null } }],
    quarantined: [{ workId: 'wk_2', workTitle: '资料包', versionId: 'ver_9', semver: 'v1.0.1', scanState: 'quarantined', findingsCount: 2, actionId: 'mod_9', category: 'malware', reasonPublic: '扫描命中', quarantinedAt: '2026-12-01T09:00:00Z' }],
  })
  assert.deepEqual(overview.counts, { pendingAppeals: 2, quarantinedVersions: 1, takenDownWorks: 1 })
  assert.equal(overview.works[0].latestAction?.category, 'copyright')
  assert.equal(overview.quarantined[0].findingsCount, 2)
  assert.equal(overview.quarantined[0].actionId, 'mod_9')
  assert.equal(overview.quarantined[0].category, 'malware')
  assert.equal(overview.quarantined[0].quarantinedAt, '2026-12-01T09:00:00Z')
})

test('real API package/registry/license/stats shapes map without inventing fields', () => {
  const discovery = mapRegistryDiscovery({
    schema: 'yaji-registry/v1', protocol: '1', instance: 'yaji-local', origin: 'http://127.0.0.1:18092',
    distFormat: 'tgz-v1', endpoints: { catalog: '/api/registry/catalog', dist: '/dist', files: '/files', manifest: '/manifest', packument: '/packument' },
  })
  assert.equal(discovery.schema, 'yaji-registry/v1')
  assert.equal(discovery.endpoints.packument, '/packument')
  const catalog = mapRegistryCatalogEntry({ package: '@linjian/archived-sample', workId: 'wk_1', owner: { id: 'usr_1', username: 'linjian', displayName: '林见' }, visibility: 'public', archived: true, updatedAt: '2026-12-01T02:33:40Z' })
  assert.deepEqual(catalog, { package: '@linjian/archived-sample', workId: 'wk_1', owner: { id: 'usr_1', username: 'linjian', displayName: '林见' }, visibility: 'public', archived: true, updatedAt: '2026-12-01T02:33:40Z' })
  const packument = mapRegistryPackument({
    package: '@linjian/weekly-notes', owner: { id: 'usr_1', username: 'linjian', displayName: '林见' },
    visibility: 'public', archived: false, moderation: { state: 'clear' },
    distTags: { latest: 'v1.2.0', next: 'v1.3.0-rc.1' }, defaultVersionId: 'ver_1',
    latestVersion: { id: 'ver_2', semver: 'v1.3.0-rc.1', prerelease: true },
    versions: [{ ...mapVersionSummary(version), isDefault: true, isLatest: false }],
    license, copyright, origin: { instanceId: 'yaji-local', package: '@linjian/weekly-notes' }, updatedAt: '2026-12-01T02:38:00Z',
  })
  assert.equal(packument.distTags.latest, 'v1.2.0')
  assert.equal(packument.versions[0].semver, 'v1.2.0')
  assert.equal(packument.updatedAt, '2026-12-01T02:38:00Z')
  const manifest = mapRegistryManifest({
    schema: 'yaji/package-manifest/v1', package: '@linjian/weekly-notes', version: '1.2.0', kind: 'skill', tool: 'yaji-dist/1',
    dist: { sha256: 'sha256:d', size: 497, format: 'tgz-v1', contentType: 'application/gzip' },
    files: [{ path: 'SKILL.md', size: 290, sha256: 'sha256:f' }], license, copyright,
  })
  assert.equal(manifest.tool, 'yaji-dist/1')
  assert.equal(manifest.dist?.contentType, 'application/gzip')
  const licenses = mapLicenseOptions({ licenses: [{ id: 'MIT', name: 'MIT License', url: 'https://spdx.org/licenses/MIT.html', hasText: true }] })
  assert.deepEqual(licenses, [{ id: 'MIT', name: 'MIT License', url: 'https://spdx.org/licenses/MIT.html', hasText: true }])
  const stats = mapWorkStatsResponse({ likes: 1, bookmarks: 1, forks: 0, installs: 0, views: null, comments: 4, installCountVisible: true })
  assert.deepEqual(stats, { likes: 1, bookmarks: 1, forks: 0, installs: 0, views: null, comments: 4, installCountVisible: true })
})

test('admin appeals with only owner id fall back to the id instead of a placeholder', () => {
  const appeal = mapAdminAppeal({ id: 'apl_2', workId: 'wk_2', workTitle: '山脊线', status: 'open', message: '申诉', createdAt: null, decidedAt: null, decisionReason: null, work: { id: 'wk_2', title: '山脊线', packageName: '@mingjing/ridge', owner: { id: 'usr_seedmingjing' } } })
  assert.equal(appeal.work.owner.id, 'usr_seedmingjing')
  assert.equal(appeal.work.owner.displayName, 'usr_seedmingjing')
})

test('admin overview maps the governance counters and tolerates documented aliases', () => {
  assert.deepEqual(
    mapAdminOverview({ openReports: 2, openIssues: 4, unreadNotifications: 5, openAppeals: 1, quarantinedVersions: 3, failedJobs: 0, activeMembers: 7, pendingApprovals: 2 }),
    { openReports: 2, openIssues: 4, unreadNotifications: 5, openAppeals: 1, quarantinedVersions: 3, failedJobs: 0, activeMembers: 7, pendingApprovals: 2 },
  )
  // 旧 feedback/quality 计数不再映射；缺省 pendingApprovals 为 null（auto 模式）。
  assert.deepEqual(
    mapAdminOverview({ pendingReports: 9, pendingAppeals: 9, quarantineCount: 2, jobsFailed: 5, membersActive: 6 }),
    { openReports: 0, openIssues: 0, unreadNotifications: 0, openAppeals: 0, quarantinedVersions: 2, failedJobs: 5, activeMembers: 6, pendingApprovals: null },
  )
  const funnel = mapAdminOverview({ openReports: 1, funnel: { days: 30, worksCreated: 10, withVersion: 7, published: 5, public: 3 } })
  assert.deepEqual(funnel.funnel, { days: 30, worksCreated: 10, withVersion: 7, published: 5, public: 3 })
  assert.deepEqual(mapAdminOverview(null), { openReports: 0, openIssues: 0, unreadNotifications: 0, openAppeals: 0, quarantinedVersions: 0, failedJobs: 0, activeMembers: 0, pendingApprovals: null })
})

test('package metadata and resolution follow artifact-registry fields', () => {
  const metadata = mapPackageMetadata({
    package: '@linjian/weekly-notes', owner: { id: 'usr_member', username: 'linjian', displayName: '林见' },
    visibility: 'public', archived: false, moderation: { state: 'clear' },
    distTags: { latest: '1.2.0', next: '1.3.0-rc.1' }, defaultVersionId: 'ver_2',
    latestVersion: { id: 'ver_3', semver: '1.3.0-rc.1', prerelease: true },
    versions: [{ ...mapVersionSummary(version), semver: 'v1.2.0' }],
    license, copyright, origin: { instanceId: 'yaji-local', package: '@linjian/weekly-notes' },
  })
  assert.equal(metadata.package, '@linjian/weekly-notes')
  assert.equal(metadata.owner.username, 'linjian')
  assert.equal(metadata.distTags.latest, '1.2.0')
  assert.equal(metadata.distTags.next, '1.3.0-rc.1')
  assert.equal(metadata.versions[0].id, 'ver_2')
  assert.equal(metadata.origin?.instanceId, 'yaji-local')
  const resolved = mapPackageResolution({
    package: '@linjian/weekly-notes', version: '1.2.0', versionId: 'ver_2', prerelease: false,
    digest: 'sha256:aaa', integrity: 'sha512-xyz', dist, tarballUrl: 'https://example.invalid/dist',
    license, licenseSource: 'user', copyright, licenseConflict: false,
  })
  assert.equal(resolved.version, '1.2.0')
  assert.equal(resolved.dist?.format, 'tgz-v1')
  assert.equal(resolved.tarballUrl, 'https://example.invalid/dist')
  assert.equal(resolved.licenseSource, 'user')
  assert.deepEqual(mapPackageAvailability({ slug: 'weekly-notes', normalized: 'weekly-notes', generated: false, available: false, suggestions: ['weekly-notes-2'], reason: 'taken' }), { slug: 'weekly-notes', normalized: 'weekly-notes', generated: false, available: false, suggestions: ['weekly-notes-2'], reason: 'taken' })
})

test('registry health maps the frozen read-only summary', () => {
  assert.deepEqual(mapRegistryHealth({ available: true, distCount: 12, missingDist: 1, pendingPurges: 2, checkedAt: '2026-12-01T10:00:00Z' }), { available: true, distCount: 12, missingDist: 1, pendingPurges: 2, checkedAt: '2026-12-01T10:00:00Z' })
  assert.deepEqual(mapRegistryHealth(null), { available: false, distCount: 0, missingDist: 0, pendingPurges: 0, checkedAt: null })
})

test('audit, job and approval mapping keep their existing fields', () => {
  const audit = mapAudit({ id: 'aud_1', operationId: 'op_1', actor: { id: 'usr_admin', displayName: '管理员' }, action: 'work.takedown', targetType: 'work', targetId: 'wk_1', reason: '版权', createdAt: '2026-11-30T12:00:00Z' })
  assert.equal(audit.actor, '管理员')
  assert.equal(audit.target, 'work: wk_1')
  const job = mapJob({ id: 'job_1', kind: 'git_import', status: 'failed', targetId: 'wk_1', commit: 'abc123', error: '证书不受信', startedAt: '2026-11-29T12:00:00Z' })
  assert.equal(job.type, 'git_import')
  assert.equal(job.message, '证书不受信')
  const approval = mapApproval({ id: 'apr_1', action: 'work.publish', requester: { id: 'usr_member', displayName: '明镜' }, targetId: 'wk_1', payload: {}, status: 'pending', expiresAt: null, createdAt: null })
  assert.equal(approval.requester.displayName, '明镜')
})

test('error parsing keeps operation ids and recognizes work_taken_down', () => {
  const parsed = parseErrorBody({ error: { code: 'work_taken_down', message: '作品已下架', details: { category: 'copyright' }, operationId: 'op_1' } }, 410)
  assert.equal(parsed.code, 'work_taken_down')
  assert.equal(parsed.operationId, 'op_1')
  assert.deepEqual(parsed.details, { category: 'copyright' })
  const fallback = parseErrorBody('<html>proxy error</html>', 410)
  assert.equal(fallback.code, 'work_taken_down')
  assert.match(fallback.message, /下架/)
  const forbidden = parseErrorBody('<html>proxy error</html>', 403)
  assert.equal(forbidden.code, 'forbidden')
})

test('user profile mapping keeps social counts', () => {
  const profile = mapUserProfile({ ...user, followers: 3, following: 1, publicWorks: 6, followedByMe: true, isSelf: false })
  assert.equal(profile.followers, 3)
  assert.equal(profile.followedByMe, true)
})


test('legal detection keeps reloaded candidates, suggested values and warnings', () => {
  const detection = mapLegalDetection({
    license: {
      source: 'native_manifest', confidence: 'medium', spdxId: 'MIT', evidence: ['LICENSE', 'package.json'], conflict: true,
      suggested: { kind: 'spdx', id: 'MIT', name: 'MIT License', url: 'https://spdx.org/licenses/MIT.html' },
      suggestedSource: 'manifest',
      candidates: [{ name: 'Apache License', kind: 'custom', file: 'LICENSE', confidence: 'low', similarity: 0 }],
    },
    copyright: {
      source: 'license_file', confidence: 'high', files: ['LICENSE'],
      notices: ['© notice that is included in or attached to the work', '© 2026 林见'],
      suggested: { holder: 'notice that is included in or attached to the work', years: '', notice: '© notice that is included in or attached to the work', files: ['LICENSE'] },
      candidates: [{ holder: 'notice that is included in or attached to the work', notice: '© notice that is included in or attached to the work', file: 'LICENSE', source: 'license_file', confidence: 'high' }],
    },
    warnings: ['发现多个版权持有人，全部并列展示，请作者选择或合并后再发布'],
  })
  assert.equal(detection.license?.suggested?.id, 'MIT')
  assert.equal(detection.license?.suggestedSource, 'manifest')
  assert.deepEqual(detection.license?.candidates.map(candidate => candidate.name), ['Apache License'])
  assert.equal(detection.copyright?.suggested?.holder, 'notice that is included in or attached to the work')
  assert.equal(detection.copyright?.candidates[0].file, 'LICENSE')
  assert.deepEqual(detection.warnings, ['发现多个版权持有人，全部并列展示，请作者选择或合并后再发布'])
})


test('prerelease mapping honors explicit flags, v prefix and build metadata', () => {
  const stable = mapVersionSummary({
    id: 'ver_build', workId: 'wk_1', semver: 'v1.0.0+first.1', notes: '', status: 'ready', prerelease: false,
    digest: 'sha256:x', dist: { sha256: 'sha256:x', size: 1, format: 'tgz-v1' },
  })
  assert.equal(stable.prerelease, false, 'explicit false wins over a suffix-like form')
  const explicitTrue = mapVersionSummary({ ...{
    id: 'ver_true', workId: 'wk_1', semver: '1.0.0', notes: '', status: 'ready', prerelease: true,
    digest: 'sha256:x', dist: { sha256: 'sha256:x', size: 1, format: 'tgz-v1' },
  } })
  assert.equal(explicitTrue.prerelease, true, 'explicit true wins for a stable-looking semver')
  const inferred = mapVersionSummary({ ...{
    id: 'ver_rc', workId: 'wk_1', semver: '1.0.0-rc.1+build.7', notes: '', status: 'ready',
    digest: 'sha256:x', dist: { sha256: 'sha256:x', size: 1, format: 'tgz-v1' },
  } })
  assert.equal(inferred.prerelease, true, 'missing flag infers from a real pre-release suffix')
  assert.equal(mapLatestVersion({ id: 'ver_rc', semver: 'v1.0.0-rc.1+build.7', prerelease: false })?.prerelease, false)
  assert.equal(mapPackageResolution({ package: '@a/b', version: '1.0.0-rc.1+build.7', prerelease: false })?.prerelease, false)
})

test('fixed version matching accepts only a complete normalized SemVer, including build metadata', () => {
  const version = mapVersionView({
    id: 'ver_1', workId: 'wk_1', semver: '1.0.0+first.1', status: 'published',
    files: [], preview: null,
  })
  const view = { work: mapWorkCard({ id: 'wk_1', title: 'x' }), version }
  assert.equal(selectFixedVersion(view, 'v1.0.0+first.1').version?.id, 'ver_1', 'leading v is accepted')
  assert.equal(selectFixedVersion(view, '1.0.0+second.1').missing, true, 'different build metadata never matches')
  assert.equal(selectFixedVersion(view, '1.0.0').missing, true, 'build metadata is preserved, not dropped')
})


test('latest/default pointer comparison normalizes the allowed v prefix', () => {
  const work = mapWorkCard({ id: 'wk_1', title: 'x', defaultVersionId: 'ver_1', latestVersion: { id: 'ver_2', semver: 'v1.2.0+first.1', prerelease: false } })
  const version = mapVersionView({ id: 'ver_2', workId: 'wk_1', semver: '1.2.0+first.1', status: 'published', files: [], preview: null })
  assert.equal(isVersionLatest(work, version), true)
  assert.equal(isVersionLatest(work, { ...version, id: 'ver_other', semver: '1.2.0+second.1' }), false)
})

test('preview ticket mode drives iframe sandbox defaults safely', () => {
  assert.deepEqual(mapPreviewTicket({ url: 'https://abc.pv.example.com/', expiresAt: '2026-12-07T10:00:00Z', mode: 'host', viewer: 'pdf' }), {
    url: 'https://abc.pv.example.com/', expiresAt: '2026-12-07T10:00:00Z', mode: 'host', viewer: 'pdf',
  })
  assert.equal(mapPreviewTicket({ url: '/pv/tk/x', expiresAt: null }).mode, 'path')
  assert.equal(mapPreviewTicket({ url: '/pv/tk/x', expiresAt: null }).viewer, 'web')
  assert.equal(mapPreviewTicket({ url: '/pv/tk/x', expiresAt: null, mode: 'unexpected' }).mode, 'path')
})
