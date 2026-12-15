import assert from 'node:assert/strict'
import test from 'node:test'
import type { WorkCard } from '../src/lib/api-types.ts'
import {
  clearFeedSnapshots, feedSnapshotKey, patchFeedScroll, readFeedSnapshot, rememberFeature, rememberFeedFocus, shouldWriteFeedSnapshot, writeFeedSnapshot,
} from '../src/lib/feed-snapshot.ts'
import type { FeedItem } from '../src/lib/saved-feed.ts'

function item(id: string): FeedItem {
  return { work: { id } as WorkCard, bookmark: null }
}

test('feed snapshot keys are stable and include the browse state', () => {
  assert.equal(
    feedSnapshotKey([undefined, 'skill', ['地图'], 'saved', 'usr_1']),
    feedSnapshotKey([undefined, 'skill', ['地图'], 'saved', 'usr_1']),
  )
  assert.notEqual(
    feedSnapshotKey([undefined, 'skill', ['地图'], 'saved', 'usr_1']),
    feedSnapshotKey([undefined, 'skill', ['地图'], 'saved', 'usr_2']),
    'saved feeds from different users must never share a snapshot',
  )
})

test('feed snapshots keep cards, cursor and reading position, then expire', () => {
  clearFeedSnapshots()
  writeFeedSnapshot('browse:1', { items: [item('wk_1')], nextCursor: 'cursor-2', scrollY: 480 }, 1_000)
  assert.deepEqual(readFeedSnapshot('browse:1', 2_000)?.items.map(entry => entry.work.id), ['wk_1'])
  assert.equal(readFeedSnapshot('browse:1', 2_000)?.nextCursor, 'cursor-2')
  assert.equal(readFeedSnapshot('browse:1', 2_000)?.scrollY, 480)

  patchFeedScroll('browse:1', 960, 3_000)
  assert.equal(readFeedSnapshot('browse:1', 3_000)?.scrollY, 960)

  const afterExpiry = 1_000 + 11 * 60 * 1000
  assert.equal(readFeedSnapshot('browse:1', afterExpiry), null)
  assert.equal(readFeedSnapshot('browse:1', afterExpiry), null, 'an expired snapshot is dropped, not returned stale')
})

test('feed snapshots keep only the eight most recently used filter states', () => {
  clearFeedSnapshots()
  for (let index = 0; index < 9; index += 1) {
    writeFeedSnapshot(`browse:${index}`, { items: [item(`wk_${index}`)], nextCursor: null, scrollY: 0 }, 1_000 + index)
  }
  assert.equal(readFeedSnapshot('browse:0', 2_000), null, 'the oldest filter state is evicted')
  assert.ok(readFeedSnapshot('browse:8', 2_000), 'the newest snapshot is kept')
})

test('patching scroll for an unknown or evicted filter state is a no-op', () => {
  clearFeedSnapshots()
  patchFeedScroll('browse:missing', 200)
  assert.equal(readFeedSnapshot('browse:missing'), null)
})

test('snapshot writes belong only to the resolved request key and a newer response', () => {
  const base = {
    resolvedKey: 'browse:skill',
    cacheKey: 'browse:skill',
    responseVersion: 1,
    writtenVersion: 0,
    blocked: false,
    loading: false,
    loadingMore: false,
    error: false,
  }
  assert.equal(shouldWriteFeedSnapshot(base), true, 'a fresh response for the resolved key is written')
  assert.equal(
    shouldWriteFeedSnapshot({ ...base, cacheKey: 'browse:prompt' }),
    false,
    'the previous category response must not be written under the next category key',
  )
  assert.equal(
    shouldWriteFeedSnapshot({ ...base, resolvedKey: 'browse:prompt', cacheKey: 'browse:prompt', responseVersion: 2, writtenVersion: 1 }),
    true,
    'an equal-sized but newer category response is still written',
  )
  assert.equal(shouldWriteFeedSnapshot({ ...base, responseVersion: 0 }), false, 'restored cache data is not rewritten before refresh')
  assert.equal(shouldWriteFeedSnapshot({ ...base, loading: true }), false)
  assert.equal(shouldWriteFeedSnapshot({ ...base, loadingMore: true }), false)
  assert.equal(shouldWriteFeedSnapshot({ ...base, error: true }), false)
  assert.equal(shouldWriteFeedSnapshot({ ...base, blocked: true }), false)
})


test('remember the selected work only for the same viewer and retain it through revalidation', () => {
  clearFeedSnapshots()
  const data = { items: [item('wk_1')], nextCursor: null, scrollY: 80 }
  writeFeedSnapshot('viewer-a',data)
  rememberFeature('viewer-a','ver_1')
  writeFeedSnapshot('viewer-a',data)
  writeFeedSnapshot('viewer-b',data)
  assert.deepEqual(readFeedSnapshot('viewer-a')?.featuredVersion, 'ver_1')
  assert.equal(readFeedSnapshot('viewer-b')?.featuredVersion, undefined)
})

test('the original card survives a background refresh only until focus has been restored', () => {
  clearFeedSnapshots()
  const page = {items: [item('wk_1')], nextCursor:null, scrollY:400}
  writeFeedSnapshot('feed',page)
  rememberFeedFocus('feed','feed-work-wk_1')
  writeFeedSnapshot('feed',page)
  assert.equal(readFeedSnapshot('feed')?.focusId, 'feed-work-wk_1')
  rememberFeedFocus('feed')
  assert.equal(readFeedSnapshot('feed')?.focusId, undefined)
  rememberFeedFocus('feed','feed-work-wk_1')
  clearFeedSnapshots()
  assert.equal(readFeedSnapshot('feed'),null)
})
