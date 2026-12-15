import assert from 'node:assert/strict'
import test from 'node:test'
import { creationMoment, momentLink } from '../src/lib/creation-moment.ts'
import type { Notification, NotificationWork } from '../src/lib/api-types.ts'

const source: NotificationWork = {
  workId: 'wk_a',
  versionId: 'ver_a',
  title: '花影',
  kind: 'site',
  cover: 'atlas',
  authorId: 'usr_a',
  author: '原作者',
  semver: '1.0.0',
}
const result: NotificationWork = {
  ...source,
  authorId: 'usr_b',
  author: '新作者',
  versionId: 'ver_b',
  workId: 'wk_b',
  title: '萤火',
}
const first: Notification = {
  id: 'private-id',
  type: 'first_reuse',
  workId: result.workId,
  workTitle: result.title,
  actorDisplayName: 'private actor',
  issueId: null,
  issueNumber: null,
  readAt: null,
  createdAt: '2026-12-01T00:00:00Z',
  payload: { versionId: 'ver_b', sourceVersionId: 'ver_a', stateReason: 'private reason' },
  community: { source, result, note: 'private note' },
}

test('only the two public works go into an export, with a fixed link rather than an inbox URL', () => {
  const moment = creationMoment(first, source.authorId)!
  assert.equal(moment.source.title, '花影')
  assert.equal(moment.result.title, '萤火')
  assert.doesNotMatch(JSON.stringify(moment), /private|usr_|2026/)
  assert.equal(
    momentLink(moment, 'https://example.org/notifications?unread=true'),
    'https://example.org/works/wk_b?version=ver_b',
  )
})
test('first reuse belongs to the source creator and curation belongs to the result creator', () => {
  assert.equal(creationMoment(first, result.authorId), null)
  const curated = { ...first, type: 'creator_featured' }
  assert.equal(creationMoment(curated, source.authorId), null)
  assert.equal(creationMoment(curated, result.authorId)?.type, 'creator_featured')
  for (const type of ['new_reuse', 'related_release', 'followed_release', 'issue_opened'])
    assert.equal(creationMoment({ ...first, type }, source.authorId), null)
})
test('missing, mismatched, or self-referencing pairs are not shareable', () => {
  for (const item of [
    { ...first, community: undefined },
    { ...first, community: { result } },
    { ...first, workId: 'wk_other' },
    { ...first, payload: { ...first.payload, versionId: 'ver_other' } },
    { ...first, community: { source, result: { ...result, authorId: source.authorId } } },
  ])
    assert.equal(creationMoment(item, source.authorId), null)
})
