import assert from 'node:assert/strict'
import test from 'node:test'
import { api } from '../src/lib/api.ts'
import { mapIssue, mapWorkTopicDetail } from '../src/lib/api-mapping.ts'
import { prepareTopicIssue, publicIssueChoices, topicIssueRecovery } from '../src/lib/topic-issues.ts'

const topic = { id: 'top_1', workId: 'wk_original', body: '请问能否保留负责人？' }
const reference = { id: 'iss_7', number: 7, state: 'closed' as const, title: '保留负责人' }

test('topic detail exposes only the public link and an available fixed target, never private Issue fields', () => {
  const detail = mapWorkTopicDetail({ topic, canManageIssues: true, linkedIssues: [
    { ...reference, fixedVersionId: 'ver_101', body: 'discussion', authorVerification: { outcome: 'passed' } },
    { ...reference, id: 'iss_8', number: 8, state: 'open', fixedVersionId: 'ver_101' },
    { ...reference, id: 'iss_9', number: 9, fixedVersionId: 'latest' },
    { ...reference, workId: 'wk_other' }, { ...reference, visibility: 'internal' },
    { ...reference, hidden: true }, { ...reference, state: 'unknown' }, { ...reference, number: 0 },
  ] })
  assert.deepEqual(detail.linkedIssues, [
    { ...reference, fixedVersionId: 'ver_101' }, { ...reference, id: 'iss_8', number: 8, state: 'open' },
    { ...reference, id: 'iss_9', number: 9 },
  ])
  assert.equal(detail.canManageIssues, true)
  const hidden = mapWorkTopicDetail({ topic: { ...topic, hidden: true }, canManageIssues: true, linkedIssues: [reference] })
  assert.deepEqual(hidden.linkedIssues, [])
  assert.equal(hidden.canManageIssues, false)
  assert.equal(mapWorkTopicDetail({ topic, canManageIssues: 'true' }).canManageIssues, false)
  assert.deepEqual(mapWorkTopicDetail({ topic }).linkedIssues, [])
})

test('owner picker excludes internal, hidden, mismatched and already linked Issues, including duplicate pages', () => {
  const raw = { ...reference, workId: topic.workId, visibility: 'public', hidden: false, body: 'not needed' }
  const issues = [raw, { ...raw, visibility: 'internal', number: 1 }, { ...raw, hidden: true, number: 2 },
    { ...raw, workId: 'wk_other', number: 3 }, { ...raw, visibility: undefined, number: 4 }, raw].map(mapIssue)
  assert.deepEqual(publicIssueChoices(topic.workId, [], issues), [reference])
  assert.deepEqual(publicIssueChoices(topic.workId, [reference], issues), [])
})

test('new issue carries only reviewed text and an opt-in fixed version', () => {
  assert.equal(prepareTopicIssue('  标 ', '').input, null)
  assert.equal(prepareTopicIssue('标'.repeat(121), '').input, null)
  assert.equal(prepareTopicIssue('标题', 'x'.repeat(8001)).input, null)
  assert.deepEqual(prepareTopicIssue('  修正周报  ', '').input, { action: 'create', title: '修正周报', confirmed: true })
  assert.deepEqual(prepareTopicIssue('修正周报', '脱敏后的文字', 'ver_initial').input, {
    action: 'create', title: '修正周报', body: '脱敏后的文字', versionContextId: 'ver_initial', confirmed: true,
  })
})

test('review preserves non-BMP characters at both limits and flags each overflow separately', () => {
  const title = '😀' + '题'.repeat(119)
  const body = '文'.repeat(7999) + '𠮷'
  assert.deepEqual(prepareTopicIssue(title, body), {
    input: { action: 'create', title, body, confirmed: true }, titleTooLong: false, bodyTooLong: false,
  })
  assert.equal(prepareTopicIssue('😀', body).input, null)
  assert.deepEqual(prepareTopicIssue(title + '字', body), { input: null, titleTooLong: true, bodyTooLong: false })
  assert.deepEqual(prepareTopicIssue(title, body + '字'), { input: null, titleTooLong: false, bodyTooLong: true })
  assert.deepEqual(prepareTopicIssue(title + '字', body + '字'), { input: null, titleTooLong: true, bodyTooLong: true })
})

test('stale topic decisions require a refresh while unconfirmed writes can retry the original request', () => {
  for (const [status, code] of [
    [409, 'conflict'], [409, 'target_changed'], [409, 'idempotency_conflict'], [409, 'outcome_unknown'],
    [404, 'not_found'], [404, 'topic_not_found'], [403, 'forbidden'], [410, 'work_taken_down'], [409, 'work_archived'],
  ] as const) assert.equal(topicIssueRecovery({ status, code }), 'refresh', code)
  for (const [status, code] of [
    [0, 'network_error'], [500, 'retry_same_key'], [502, 'error'], [409, 'processing'],
  ] as const) assert.equal(topicIssueRecovery({ status, code }), 'retry', code)
  assert.equal(topicIssueRecovery({ status: 400, code: 'invalid' }), 'edit')
})

test('topic writes use an explicit confirmation, a stable retry key and the same reviewed work, issue ID and number', async t => {
  const calls: RequestInit[] = []
  const link = { action: 'link' as const, issueId: reference.id, number: reference.number, confirmed: true as const }
  const receipt = { action: 'link', topicId: topic.id, workId: topic.workId, issueId: link.issueId, number: link.number, operationId: 'op_1' }
  let response = receipt
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    calls.push(init)
    if (init.method === 'GET') {
      assert.equal(url, '/api/topics/top_1')
      assert.equal(init.cache, 'no-store')
      return Response.json({ topic, canManageIssues: true, linkedIssues: [reference] })
    }
    assert.equal(url, '/api/topics/top_1/issues')
    assert.equal(init.method, 'POST')
    if (calls.length === 2) throw new Error('receipt lost')
    return Response.json(response)
  })
  const change = (key: string) => api.manageTopicIssue(topic.workId, topic.id, link, key)
  await assert.rejects(change(''), { code: 'invalid' })
  await assert.rejects(api.manageTopicIssue(topic.workId, topic.id, { ...link, confirmed: false as never }, 'review-link'), { code: 'invalid' })
  assert.equal(calls.length, 0)
  const detail = await api.getTopic(topic.id)
  assert.deepEqual(detail.linkedIssues, [reference])
  await assert.rejects(change('review-link'), { code: 'network_error' })
  assert.deepEqual(await change('review-link'), receipt)
  assert.equal(calls.length, 3)
  for (const call of calls.slice(1)) {
    assert.equal(new Headers(call.headers).get('Idempotency-Key'), 'review-link')
    assert.deepEqual(JSON.parse(String(call.body)), link)
  }
  for (const drift of [{ workId: 'wk_changed' }, { topicId: 'top_2' }, { issueId: 'iss_same_number' }, { number: 8 }]) {
    response = { ...receipt, ...drift }
    await assert.rejects(change('review-changed'), { code: 'target_changed' })
  }
  response = { ...receipt, action: 'create' }
  const input = { action: 'create' as const, title: '修正周报', confirmed: true as const, topicBody: topic.body }
  await api.manageTopicIssue(topic.workId, topic.id, input, 'review-create')
  assert.deepEqual(JSON.parse(String(calls.at(-1)?.body)), { action: 'create', title: input.title, confirmed: true })
  response = { ...receipt, action: 'unlink' }
  await api.manageTopicIssue(topic.workId, topic.id, { ...link, action: 'unlink' }, 'review-unlink')
  assert.deepEqual(JSON.parse(String(calls.at(-1)?.body)), { ...link, action: 'unlink' })
})
