// P2 纯函数测试：映射、可见性/写入门槛、通知未读、错误码文案、时间线文案。
// 这些模块不碰网络/浏览器，因此用 node --test 直接跑（沿用现有测试模式）。
import assert from 'node:assert/strict'
import test from 'node:test'
import {
  applyNotificationsRead, issueStateCounts, issueWriteBlockCode, isIssueEffectivelyPublic,
  mapAdminOverview, mapAdminReport, mapAdminReportList, mapIssue, mapIssueDetail, mapIssueLabels,
  mapIssueList, mapIssueResponse, mapMeProfile, mapMeStats, mapMirrorHealth, mapNotification,
  mapNotificationList, mapNotificationPayload, mapReport, notificationUnreadCount,
} from '../src/lib/api-mapping.ts'
import { chineseApiErrorFor, englishApiErrorFor, localizeApiErrorMessage } from '../src/lib/api-errors.ts'
import { createTranslator } from '../src/lib/i18n.ts'
import { issueEventText, notificationTitleText, reportStatusText, verificationKindText } from '../src/lib/labels.ts'

const t = createTranslator()

const issueRaw = {
  id: 'iss_1', workId: 'wk_1', number: 12, title: '导出失败', body: '导出 CSV 时 500。',
  author: { id: 'usr_member', displayName: '明镜' },
  state: 'open' as const, stateReason: null, visibility: 'public' as const, locked: false,
  versionContextId: 'ver_1', fixedVersionId: null,
  labels: [{ id: 'lbl_bug', name: 'bug', color: '#D73A4A', description: '缺陷' }],
  assignees: [{ id: 'usr_author', displayName: '林见' }],
  commentCount: 2, hidden: false,
  createdAt: '2026-12-01T08:00:00Z', updatedAt: '2026-12-01T09:00:00Z', editedAt: null,
  closedAt: null, closedBy: null,
  capabilities: {
    canEdit: true, canComment: true, canClose: true, canReopen: false,
    canLock: false, canManage: false, canDelete: false, canSetVisibility: false,
  },
}

const work = {
  state: 'active' as const,
  visibility: 'public' as const,
  owner: { id: 'usr_author', displayName: '林见' },
  issues: { enabled: true, visibility: 'public' as const, openCount: 1 },
}
const user = { id: 'usr_member', role: 'member' as const }
const owner = { id: 'usr_author', role: 'member' as const }
const admin = { id: 'usr_admin', role: 'admin' as const }

test('issue mapping keeps public shape, labels, assignees and capabilities', () => {
  const issue = mapIssue(issueRaw)
  assert.equal(issue.id, 'iss_1')
  assert.equal(issue.number, 12)
  assert.equal(issue.author.displayName, '明镜')
  assert.equal(issue.state, 'open')
  assert.deepEqual(issue.labels, [{ id: 'lbl_bug', name: 'bug', color: 'd73a4a', description: '缺陷' }])
  assert.equal(issue.assignees[0].displayName, '林见')
  assert.equal(issue.capabilities.canEdit, true)
  assert.equal(issue.capabilities.canManage, false)
  assert.equal(issue.hidden, false)
  assert.equal(issue.hiddenReason, null)
  assert.equal(issue.work, null)
  // 列表可带作品标题；id 仍以 workId 为准
  assert.equal(mapIssue({ ...issueRaw, work: { id: 'wk_1', title: '周报速写' } }).work?.title, '周报速写')
  // 未知枚举回退为安全默认，不猜 public
  const unknown = mapIssue({ ...issueRaw, state: 'weird', visibility: 'weird', labels: [{ name: 'x', color: 'red' }] })
  assert.equal(unknown.state, 'open')
  assert.equal(unknown.visibility, 'internal')
  assert.equal(unknown.labels[0].color, 'ededed')
})

test('a linked fix only displays author evidence for the same version and preserves what was checked', () => {
  const linked = { ...issueRaw, state: 'closed', stateReason: 'completed', fixedVersionId: 'ver_2' }
  const proof = { versionId: 'ver_2', verificationKind: 'file_check', outcome: 'passed', recordedAt: '2026-12-02T08:00:00Z' }
  assert.equal(mapIssue(linked).authorVerification, null)
  assert.equal(mapIssue({ ...linked, authorVerification: { ...proof, versionId: 'ver_1' } }).authorVerification, null)
  assert.equal(mapIssue({ ...linked, authorVerification: { ...proof, verificationKind: 'automated' } }).authorVerification, null)
  assert.deepEqual(mapIssue({ ...linked, authorVerification: proof }).authorVerification, proof)
  assert.equal(verificationKindText(t, proof.verificationKind), '文件检查')
  assert.equal(mapIssue({ ...linked, authorVerification: { ...proof, outcome: 'failed' } }).authorVerification?.outcome, 'failed')
})

test('issue list keeps open/closed counts from the server and falls back to the page', () => {
  const page = mapIssueList({ issues: [issueRaw, { ...issueRaw, id: 'iss_2', number: 13, state: 'closed' }], nextCursor: 'c1', openCount: 7, closedCount: 4 })
  assert.equal(page.items.length, 2)
  assert.equal(page.nextCursor, 'c1')
  assert.equal(page.openCount, 7)
  assert.equal(page.closedCount, 4)
  const fallback = mapIssueList([issueRaw, { ...issueRaw, id: 'iss_2', state: 'closed' }])
  assert.equal(fallback.openCount, 1)
  assert.equal(fallback.closedCount, 1)
  assert.deepEqual(issueStateCounts([{ state: 'open' }, { state: 'closed' }, { state: 'open' }]), { open: 2, closed: 1 })
})

test('issue detail maps comments/timeline and write responses unwrap {issue}', () => {
  const detail = mapIssueDetail({
    data: {
      issue: issueRaw,
      comments: [{ id: 'cmt_1', author: { id: 'usr_author', displayName: '林见' }, body: '已复现', createdAt: '2026-12-01T09:00:00Z', editedAt: null }],
      timeline: [{ id: 'ev_1', type: 'labeled', actor: { id: 'usr_author', displayName: '林见' }, payload: { labelName: 'bug' }, createdAt: '2026-12-01T09:10:00Z' }],
    },
  })
  assert.equal(detail.issue.number, 12)
  assert.equal(detail.comments[0].author.displayName, '林见')
  assert.equal(detail.timeline[0].type, 'labeled')
  assert.equal(mapIssueLabels({ labels: [{ id: 'lbl_1', name: 'bug', color: 'ededed', description: '' }] })[0].name, 'bug')
  assert.equal(mapIssueLabels({ items: [{ id: 'lbl_2', name: 'enhancement', color: 'a2eeef', description: '' }] })[0].name, 'enhancement')
  assert.equal(mapIssueResponse({ issue: issueRaw }).id, 'iss_1')
  assert.equal(mapIssueResponse(issueRaw).id, 'iss_1')
})

test('visibility/write helper blocks anonymous, archived, taken-down, disabled, hidden and locked writes', () => {
  assert.equal(isIssueEffectivelyPublic(issueRaw), true)
  assert.equal(isIssueEffectivelyPublic({ visibility: 'public', hidden: true }), false)

  assert.equal(issueWriteBlockCode(work, null, null, 'create'), 'unauthorized')
  assert.equal(issueWriteBlockCode(work, null, user, 'create'), null)
  assert.equal(issueWriteBlockCode({ ...work, state: 'archived' }, null, user, 'create'), 'work_archived')
  assert.equal(issueWriteBlockCode({ ...work, state: 'taken_down' }, null, user, 'comment'), 'work_taken_down')
  assert.equal(issueWriteBlockCode({ ...work, issues: { ...work.issues, enabled: false } }, null, user, 'create'), 'issues_disabled')
  assert.equal(issueWriteBlockCode({ ...work, visibility: 'private' }, null, user, 'create'), 'not_found')
  assert.equal(issueWriteBlockCode({ ...work, visibility: 'private' }, null, owner, 'create'), null)

  const locked = { locked: true, hidden: false, state: 'open' as const }
  assert.equal(issueWriteBlockCode(work, locked, user, 'comment'), 'issue_locked')
  assert.equal(issueWriteBlockCode(work, locked, owner, 'comment'), null, 'owner can comment on a locked issue')
  assert.equal(issueWriteBlockCode(work, locked, admin, 'comment'), null, 'admin can comment on a readable locked issue')
  // 锁定只影响评论，不影响作者编辑
  assert.equal(issueWriteBlockCode(work, locked, user, 'edit'), null)

  const hidden = { locked: false, hidden: true, state: 'open' as const }
  assert.equal(issueWriteBlockCode(work, hidden, user, 'comment'), 'not_found')
  assert.equal(issueWriteBlockCode(work, hidden, owner, 'comment'), null)
})

test('report mapping keeps the reporter-facing shape and the admin shape separate', () => {
  const report = mapReport({
    id: 'rpt_1', work: { id: 'wk_1', title: '周报速写' }, versionId: 'ver_1', category: 'copyright',
    detail: '盗用了他人内容', status: 'reviewing', resolution: null,
    createdAt: '2026-12-01T08:00:00Z', updatedAt: '2026-12-01T09:00:00Z', handledAt: null,
    reporter: { id: 'usr_member', displayName: '明镜' }, internalReason: '仅管理员可见',
  })
  assert.equal(report.work.title, '周报速写')
  assert.equal(report.category, 'copyright')
  assert.equal('reporter' in report, false, 'submitter view never exposes the reporter')
  assert.equal('internalReason' in report, false, 'submitter view never exposes internalReason')
  const adminReport = mapAdminReport({
    id: 'rpt_1', work: { id: 'wk_1', title: '周报速写' }, versionId: null, category: 'malware', detail: '附件可疑',
    status: 'resolved', resolution: '已处置', createdAt: null, updatedAt: null, handledAt: '2026-12-01T10:00:00Z',
    reporter: { id: 'usr_member', displayName: '明镜' }, internalReason: '删除恶意附件',
    handledBy: { id: 'usr_admin', displayName: '管理员' },
  })
  assert.equal(adminReport.reporter.displayName, '明镜')
  assert.equal(adminReport.internalReason, '删除恶意附件')
  assert.equal(adminReport.handledBy?.displayName, '管理员')
  assert.equal(adminReport.resolution, '已处置')
  assert.equal(mapAdminReportList({ reports: [adminReport] }).items.length, 1)
  assert.equal(mapReport({ category: 'weird', status: 'weird' }).status, 'open')
  assert.equal(mapReport({ category: 'weird' }).category, 'other')
})

test('notification payload whitelist drops reporter/private fields and unreadCount stays authoritative', () => {
  const leaked = mapNotificationPayload({
    workId: 'wk_1', issueNumber: 12, title: '导出失败', actorDisplayName: '林见',
    reporter: { id: 'usr_member' }, reporterId: 'usr_member', internalReason: '私有来源',
  })
  assert.deepEqual(leaked, { workId: 'wk_1', title: '导出失败', actorDisplayName: '林见', issueNumber: 12 })
  assert.equal('reporter' in leaked, false)
  assert.equal('internalReason' in leaked, false)

  const notification = mapNotification({
    id: 'ntf_1', type: 'issue_commented', readAt: null, createdAt: '2026-12-01T09:00:00Z',
    payload: { issueId: 'iss_1', issueNumber: 12, workId: 'wk_1', title: '导出失败', internalReason: '不要泄漏' },
  })
  assert.equal(notification.issueNumber, 12)
  assert.equal(notification.workId, 'wk_1')
  assert.equal(notification.actorDisplayName, null)
  assert.equal('internalReason' in notification.payload, false)
  assert.equal(notificationTitleText(t, notification), '导出失败')

  const list = mapNotificationList({ notifications: [notification, { ...notification, id: 'ntf_2', readAt: '2026-12-01T10:00:00Z' }], nextCursor: null, unreadCount: 5 })
  assert.equal(list.unreadCount, 5)
  assert.equal(notificationUnreadCount(list.items, list.unreadCount), 5)
  assert.equal(notificationUnreadCount(list.items), 1)
  const read = applyNotificationsRead(list.items, { all: true }, '2026-12-01T11:00:00Z')
  assert.ok(read.every(item => item.readAt !== null))
  assert.equal(notificationUnreadCount(read), 0)
  const onlyOne = applyNotificationsRead(list.items, { ids: ['ntf_1'] }, '2026-12-01T11:00:00Z')
  assert.equal(onlyOne.find(item => item.id === 'ntf_1')?.readAt, '2026-12-01T11:00:00Z')
  assert.equal(onlyOne.find(item => item.id === 'ntf_2')?.readAt, '2026-12-01T10:00:00Z')
})

test('mirror health never invents values when the mirror is not configured', () => {
  assert.deepEqual(mapMirrorHealth({ configured: false }), {
    configured: false, url: null, healthy: false, mode: null, staleItems: null, lastSyncAt: null, lastError: null, checkedAt: null,
  })
  const configured = mapMirrorHealth({
    configured: true, url: 'http://mirror.internal:8089', healthy: true, mode: 'proxy',
    staleItems: 3, lastSyncAt: '2026-12-01T09:00:00Z', lastError: null, checkedAt: '2026-12-01T09:30:00Z',
  })
  assert.equal(configured.healthy, true)
  assert.equal(configured.mode, 'proxy')
  assert.equal(configured.staleItems, 3)
})

test('me stats (P2) read issuesSubmitted/reportsSubmitted and ignore legacy feedbackSubmitted', () => {
  assert.deepEqual(
    mapMeStats({ stats: { works: 4, publishedVersions: 5, likesReceived: 6, bookmarks: 7, issuesSubmitted: 2, reportsSubmitted: 1, feedbackSubmitted: 9 } }),
    { works: 4, publishedVersions: 5, likesReceived: 6, bookmarks: 7, issuesSubmitted: 2, reportsSubmitted: 1 },
  )
  assert.deepEqual(mapMeStats({ issuesSubmitted: 4 }), { works: 0, publishedVersions: 0, likesReceived: 0, bookmarks: 0, issuesSubmitted: 4, reportsSubmitted: 0 })
  const me = mapMeProfile({ user: { id: 'usr_member', username: 'mingjing', displayName: '明镜', role: 'member', status: 'active' }, stats: { issuesSubmitted: 2, reportsSubmitted: 3 } })
  assert.equal(me.displayName, '明镜')
  assert.deepEqual(me.stats, { works: 0, publishedVersions: 0, likesReceived: 0, bookmarks: 0, issuesSubmitted: 2, reportsSubmitted: 3 })
  assert.deepEqual(mapAdminOverview({ openReports: 1 }).openReports, 1)
})

test('P2 error codes are localized in both languages', () => {
  for (const code of ['issue_not_found', 'issue_locked', 'issues_disabled', 'report_not_open', 'report_not_found', 'comment_not_found', 'invalid_state', 'origin_unavailable', 'mirror_integrity_error']) {
    assert.equal(typeof englishApiErrorFor(code), 'string', `${code} needs an English message`)
    assert.equal(typeof chineseApiErrorFor(code), 'string', `${code} needs a Chinese message`)
  }
  assert.match(localizeApiErrorMessage({ code: 'issue_locked', message: 'server message' }, 'en-US'), /locked/i)
  assert.match(localizeApiErrorMessage({ code: 'issue_locked', message: '服务端消息' }, 'zh-CN'), /服务端消息/)
})

test('timeline/report labels render only whitelisted payload fields', () => {
  assert.equal(issueEventText(t, { type: 'opened', payload: {} }), '创建了 Issue')
  assert.equal(issueEventText(t, { type: 'labeled', payload: { labelName: 'bug', internalReason: '秘密' } }), '添加标签 bug')
  assert.equal(issueEventText(t, { type: 'labeled', payload: { internalReason: '秘密' } }), '添加了标签')
  assert.equal(issueEventText(t, { type: 'mystery', payload: {} }), '未知事件')
  assert.equal(reportStatusText(t, 'open'), '待处理')
  assert.equal(reportStatusText(t, 'reviewing'), '处理中')
  assert.equal(reportStatusText(t, 'resolved'), '已解决')
  assert.equal(reportStatusText(t, 'dismissed'), '已驳回')
  assert.equal(notificationTitleText(t, { type: 'takedown', issueNumber: null, payload: { versionId: 'ver_1' } }), '作品被下架')
})

test('community inbox maps only matching public fixed versions and drops private fields', () => {
  const work = { workId: 'wk_1', kind: 'doc', title: '随笔', author: '小林', authorId: 'usr_1', cover: 'city', versionId: 'ver_1', semver: '1.0.0' }
  const source = { ...work, workId: 'wk_2', versionId: 'ver_2', authorId: 'usr_2' }
  const payload = { versionId: work.versionId, sourceVersionId: source.versionId }
  const item = { type: 'first_reuse', id: 'ntf_1', work: { id: work.workId }, payload,
    community: { result: { ...work, internalReason: 'private' }, source: { ...source, sourceUrl: 'private' } } }
  const mapped = mapNotification(item)
  assert.deepEqual(mapped.community, { result: work, source })
  assert.deepEqual(mapNotification({ ...item, type: 'new_reuse' }).community, { result: work, source })
  assert.deepEqual(mapped.payload, payload)
  assert.deepEqual(mapNotification({ ...item, type: 'followed_release' }).community, { result: work })
  assert.equal(mapNotification({ ...item, type: 'issue_opened' }).community, undefined)
  assert.deepEqual(mapNotificationList({ items: [
    { ...item, community: { result: work } },
    { ...item, community: { result: { ...work, authorId: '../bad' }, source } },
    { ...item, payload: { ...payload, versionId: 'ver_new' } },
    { ...item, type: 'related_release', payload: { ...payload, sourceVersionId: 'ver_new' } },
  ] }).items, [])
})

test('curator recognition includes only the public note on its verified pair', () => {
  const result = { workId: 'wk_new', versionId: 'ver_new', authorId: 'usr_reader', author: '贺知', title: '手记' }
  const source = { ...result, workId: 'wk_old', versionId: 'ver_old', authorId: 'usr_original' }
  const item = { type:'creator_featured', work:{id:result.workId}, payload:{versionId:'ver_new',sourceVersionId:'ver_old'},
    community:{ result, source, note:'值得一读', internalReason:'private' } }
  const view=mapNotification(item)
  assert.equal(view.community?.note,'值得一读')
  assert.equal(JSON.stringify(view).includes('private'),false)
  assert.equal(mapNotification({...item,type:'first_reuse'}).community?.note,undefined)
  assert.equal(mapNotification({...item,payload:{versionId:'ver_new'}}).community,undefined)
})
