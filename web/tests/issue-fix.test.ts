import assert from 'node:assert/strict'
import test from 'node:test'
import { api, ApiError } from '../src/lib/api.ts'
import { mapIssueDetail, mapNotificationList, mapVersionSummary } from '../src/lib/api-mapping.ts'
import { reportedVersion } from '../src/lib/issue-fix.ts'
import { communityTypes } from '../src/lib/api-types.ts'
import { createTranslator } from '../src/lib/i18n.ts'
import { enUS } from '../src/lib/i18n-en.ts'
import { notificationTypeText } from '../src/lib/labels.ts'

const workId = 'wk_alpha'
const issue = { id: 'iss_one', workId, number: 1, title: 'Handle missing data', visibility: 'public', hidden: false,
  state: 'closed', stateReason: 'completed', versionContextId: 'ver_1', fixedVersionId: 'ver_2' }
const fix = { versionId: 'ver_2', semver: '1.1.0-beta.1', notes: 'Added a new field', prerelease: true, publishedAt: '2026-12-20T14:00:00Z' }

test('a transient version list failure preserves only the fixed link until the reported version is verified', () => {
  const from = mapVersionSummary({ workId, id: issue.versionContextId, status: 'published', semver: '1.0.0' })
  const data = { items: [from], nextCursor: null }
  const failed = { loading: false, error: new ApiError(500, 'internal', 'unavailable'), data: null }
  assert.deepEqual(reportedVersion(issue, failed), { state: 'failed', linkId: from.id })
  assert.deepEqual(reportedVersion(issue, { ...failed, data }), { state: 'failed', linkId: from.id })
  assert.deepEqual(reportedVersion(issue, { loading: true, error: null, data }), { state: 'loading' })
  assert.deepEqual(reportedVersion(issue, { loading: false, error: null, data }), { state: 'available', linkId: from.id, from })
  assert.deepEqual(reportedVersion({ ...issue, versionContextId: null }, failed), { state: 'missing' })
  assert.deepEqual(reportedVersion({ ...issue, versionContextId: 'latest' }, failed), { state: 'unavailable' })
  assert.equal(reportedVersion(issue, { ...failed, error: new ApiError(404, 'not_found', '') }).linkId, undefined)
  for (const change of [{ id: fix.versionId }, { status: 'withdrawn' }, { withdrawnAt: fix.publishedAt }, { status: 'quarantined' }, { workId: 'wk_other' }]) {
    const other = { items: [mapVersionSummary({ ...from, ...change })], nextCursor: null }
    assert.deepEqual(reportedVersion(issue, { loading: false, error: null, data: other }), { state: 'unavailable' })
    assert.equal(reportedVersion(issue, { ...failed, data: other }).linkId, undefined)
  }
})

test('a rejected close snapshot leaves the issue open and refresh reads the current audience without another write', async t => {
  const methods: string[] = []
  const snapshot = 'c'.repeat(64)
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.equal(url, '/api/works/wk_alpha/issues/1')
    methods.push(init.method!)
    if (init.method === 'PATCH') {
      assert.equal(JSON.parse(String(init.body)).expectedSnapshot, snapshot)
      return Response.json({ error: { code: 'target_changed', message: 'Topic removed' } }, { status: 409 })
    }
    return Response.json({ issue: { ...issue, state: 'open', stateReason: null, fixedVersionId: null } })
  })
  await assert.rejects(api.updateIssue(workId, issue.number, {
    state: 'closed', stateReason: 'completed', fixedVersionId: fix.versionId, expectedSnapshot: snapshot,
  }), { status: 409, code: 'target_changed' })
  const detail = await api.getWorkIssue(workId, issue.number)
  assert.equal(detail.issue.state, 'open')
  assert.deepEqual(detail.sourceTopics, [])
  assert.equal(detail.fix, undefined)
  assert.deepEqual(methods, ['PATCH', 'GET'])
})

test('issue detail pins the fix and only presents public source IDs', () => {
  const sourceTopics = [{ id: 'top_1', body: 'private' }, { id: 'top_1' }, { id: '../escape' }, { id: 'top_hidden', hidden: true }, { id: 'top_other', workId: 'wk_other' }, { id: 'top_2' }]
  const detail = mapIssueDetail({ data: { issue, fix: { ...fix, sourceUrl: 'private' }, sourceTopics } })
  assert.deepEqual(detail.sourceTopics, [{ id: 'top_1' }, { id: 'top_2' }])
  assert.deepEqual(detail.fix, fix)
  assert.equal(detail.issue.authorVerification, null)
  for (const change of [{ visibility: 'internal' }, { hidden: true }]) {
    assert.deepEqual(mapIssueDetail({ issue: { ...issue, ...change }, sourceTopics }).sourceTopics, [])
  }
  for (const change of [{ fixedVersionId: 'ver_3' }, { state: 'open' }, { stateReason: 'duplicate' }]) {
    assert.equal(mapIssueDetail({ issue: { ...issue, ...change }, fix }).fix, undefined)
  }
  assert.equal(mapIssueDetail({ issue }).fix, undefined)
  const authorVerification = { versionId: fix.versionId, verificationKind: 'file_check', outcome: 'passed', recordedAt: fix.publishedAt }
  const verified = { ...issue, authorVerification }
  assert.deepEqual(mapIssueDetail({ issue: verified, fix }).issue.authorVerification, authorVerification)
  assert.equal(mapIssueDetail({ issue: verified }).issue.authorVerification, null)
  assert.equal(mapIssueDetail({ issue: verified, fix: { ...fix, workId: 'wk_other' } }).fix, undefined)
})

test('reply and fix events are not creation cards, expose only current links and have distinct preferences', () => {
  const work = { id: workId, title: 'Budget' }
  const payload = { topicId: 'top_a', replyId: 'trp_b', actorDisplayName: 'Li', body: 'private', title: 'private', reporterId: 'private' }
  const reply = { work, id: 'ntf_reply', type: 'topic_reply', payload }
  const fixed = { work, id: 'ntf_fix', type: 'topic_resolved', issueId: issue.id,
    payload: { ...payload, issueNumber: 1, versionId: 'ver_2', semver: fix.semver, internalReason: 'private' } }
  const items = mapNotificationList({ items: [reply, fixed, { ...fixed, type: 'issue_fixed' }], unreadCount: 3 }).items
  assert.equal(items.length, 3)
  assert.deepEqual(items[0].payload, { topicId: 'top_a', replyId: 'trp_b', actorDisplayName: 'Li' })
  assert.deepEqual(items[1].payload, { topicId: 'top_a', issueNumber: 1, versionId: 'ver_2', semver: fix.semver })
  assert.deepEqual(items[2].payload, { issueNumber: 1, versionId: 'ver_2', semver: fix.semver })
  assert.equal(JSON.stringify(items).includes('private'), false)
  assert.deepEqual(items.map(item => communityTypes.some(kind => kind === item.type)), [true, true, false])
  for (const t of [createTranslator(), createTranslator(enUS)]) {
    for (const item of items) assert.notEqual(notificationTypeText(t, item.type), t('notificationType.unknown'))
  }
  const invalid = [{ ...reply, payload: { ...payload, topicId: 'wrong/id' } }, { ...reply, payload: { ...payload, replyId: '' } },
    { ...fixed, payload: { ...fixed.payload, versionId: 'latest' } }, { ...fixed, issueId: null }, { ...reply, workId: 'wk_other' }]
  assert.deepEqual(mapNotificationList({ items: invalid }).items, [])
  const [closed] = mapNotificationList({ items: [{ ...fixed, type: 'issue_closed', payload: { issueNumber: 1, versionId: 'ver_2', semver: fix.semver } }] }).items
  assert.equal(closed.payload.versionId, 'ver_2')
  assert.equal(closed.payload.semver, fix.semver)
})

test('changing topic preferences keeps earlier community mutes and excludes mandatory issue notifications', async t => {
  let saved = ['first_reuse', 'creator_featured', 'topic_reply', 'issue_fixed']
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.equal(url, '/api/me/notifications/preferences')
    if (init.method === 'PUT') saved = JSON.parse(String(init.body)).muted
    return Response.json({ muted: saved })
  })
  const muted = await api.notificationPreferences(new AbortController().signal)
  assert.deepEqual(muted, ['first_reuse', 'creator_featured', 'topic_reply'])
  await api.setNotificationPreferences([...muted, 'topic_resolved'])
  assert.deepEqual(saved, ['first_reuse', 'creator_featured', 'topic_reply', 'topic_resolved'])
  const current = await api.notificationPreferences(new AbortController().signal)
  await api.setNotificationPreferences(current.filter(kind => kind !== 'topic_reply'))
  assert.deepEqual(saved, ['first_reuse', 'creator_featured', 'topic_resolved'])
})

const a = 'a'.repeat(64), b = 'b'.repeat(64)
const before = { workId, versionId: 'ver_1', status: 'published', items: [{ path: 'report.md', sha256: a }, { path: 'old.txt', sha256: b }, { path: 'notes', sha256: a }] }
const after = { workId, versionId: 'ver_2', status: 'published', items: [{ path: 'notes', sha256: 'sha256:' + a }, { path: 'report.md', sha256: b }, { path: 'new.txt', sha256: b }] }

test('comparison reads just the pinned manifests, never default versions, file bytes or ticket endpoints', async t => {
  const calls: string[] = []
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    calls.push(url)
    assert.equal(init.method, 'GET')
    assert.equal(init.cache, 'no-store')
    return Response.json(url.includes('/ver_1/') ? before : after)
  })
  assert.deepEqual(await api.compareVersionFiles(workId, 'ver_1', 'ver_2'), {
    added: ['new.txt'], modified: ['report.md'], removed: ['old.txt'],
  })
  assert.deepEqual(calls, ['/api/works/wk_alpha/versions/ver_1/files', '/api/works/wk_alpha/versions/ver_2/files'])
})

test('an incomplete list or invalid reference cannot be interpreted as a removal or an unchanged file', async t => {
  let response = Response.json({})
  t.mock.method(globalThis, 'fetch', async (url: string) => url.includes('/ver_1/') ? Response.json(before) : response)
  for (const change of [{ workId: 'wk_other' }, { versionId: 'ver_default' }, { items: null },
    { status: 'withdrawn' }, { status: 'quarantined' }, { status: 'draft' }, { status: undefined },
    { items: [...after.items, after.items[0]] }, { items: [{ path: 'report.md', sha256: '' }] }]) {
    response = Response.json({ ...after, ...change })
    await assert.rejects(api.compareVersionFiles(workId, 'ver_1', 'ver_2'), { code: 'target_changed' })
  }
  response = Response.json({ error: { code: 'version_not_found' } }, { status: 404 })
  await assert.rejects(api.compareVersionFiles(workId, 'ver_1', 'ver_2'), { code: 'version_not_found' })
  response = Response.json({ ...after, items: before.items })
  assert.deepEqual(await api.compareVersionFiles(workId, 'ver_1', 'ver_2'), { added: [], modified: [], removed: [] })
})
