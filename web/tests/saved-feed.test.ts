import assert from 'node:assert/strict'
import test from 'node:test'
import { mapWorkCard } from '../src/lib/api-mapping.ts'
import type { BookmarkView, WorkCard } from '../src/lib/api-types.ts'
import {
  discoveryFeedItems, feedCardVersionSearch, filterSavedFeedItems, isSavedItemUnavailable,
  savedFeedItems, savedUnavailableKind, savedUnavailableMessageKey,
} from '../src/lib/saved-feed.ts'

function rawWork(overrides: Record<string, unknown> = {}) {
  return {
    id: 'wk_1', title: '周报速写', kind: 'skill', summary: '整理周报。',
    owner: { id: 'usr_author', displayName: '林见' }, visibility: 'public', allowFork: true, featured: false,
    recommendedVersionId: 'ver_recommended', visibleVersionId: 'ver_recommended', tags: ['工作效率'], cover: 'notes',
    environment: 'client', network: '本地工作区', publishedAt: '2026-11-29T11:00:00Z',
    likes: 3, liked: false, bookmarked: true, previewAvailable: false,
    forkedFrom: null, capabilities: { canFork: true, canEdit: false, canPublish: false },
    ...overrides,
  }
}

function makeWork(overrides: Record<string, unknown> = {}): WorkCard {
  return mapWorkCard(rawWork(overrides))
}

function bookmark(overrides: Partial<BookmarkView> = {}): BookmarkView {
  const base: BookmarkView = { work: makeWork(), versionId: 'ver_saved', versionStatus: 'published', readable: true, unavailableReason: null }
  return { ...base, ...overrides, work: overrides.work ?? base.work }
}

test('saved cards link to their fixed version and never fall back to the recommendation', () => {
  const saved = savedFeedItems([
    bookmark({ versionId: 'ver_saved' }),
    bookmark({ work: makeWork({ id: 'wk_withdrawn' }), versionId: 'ver_withdrawn', versionStatus: 'withdrawn', readable: false, unavailableReason: '收藏版本已撤回或不可用' }),
  ])
  assert.deepEqual(feedCardVersionSearch(saved[0]), { version: 'ver_saved' })
  assert.notEqual(feedCardVersionSearch(saved[0])?.version, saved[0].work.recommendedVersionId, 'the recommendation must not win over the saved fixed version')
  assert.deepEqual(feedCardVersionSearch(saved[1]), { version: 'ver_withdrawn' }, 'an unavailable saved card still links to its explicit fixed version')
  assert.equal(feedCardVersionSearch(discoveryFeedItems([makeWork()])[0]), undefined, 'discovery cards keep the default recommended link')
  assert.deepEqual(
    feedCardVersionSearch({ work: makeWork(), bookmark: bookmark({ versionId: '' }) }),
    { version: '' },
    'a missing saved version id is still an explicit fixed-version request, never the recommendation',
  )
})

test('unreadable bookmarks are kept and classified instead of silently filtered', () => {
  const saved = savedFeedItems([
    bookmark({ work: makeWork({ id: 'wk_withdrawn' }), versionId: 'ver_withdrawn', versionStatus: 'withdrawn', readable: false, unavailableReason: '收藏版本已撤回或不可用' }),
    bookmark({ work: makeWork({ id: 'wk_missing' }), versionId: 'ver_missing', versionStatus: null, readable: false }),
    bookmark({ work: makeWork({ id: 'wk_draft' }), versionId: 'ver_draft', versionStatus: 'ready', readable: false }),
    bookmark({ work: makeWork({ id: 'wk_private' }), versionId: 'ver_published', versionStatus: 'published', readable: false, unavailableReason: '没有权限查看该收藏版本' }),
    bookmark({ work: makeWork({ id: 'wk_readable' }) }),
  ])
  const kept = filterSavedFeedItems(saved, {})
  assert.equal(kept.length, 5, 'invalid bookmarks stay in the feed; only explicit user filters remove cards')
  assert.deepEqual(kept.map(item => item.work.id), ['wk_withdrawn', 'wk_missing', 'wk_draft', 'wk_private', 'wk_readable'])
  assert.equal(isSavedItemUnavailable(kept[0]), true)
  assert.equal(savedUnavailableKind(kept[0].bookmark!), 'withdrawn')
  assert.equal(savedUnavailableMessageKey(kept[0].bookmark!), 'browse.saved.unavailable.withdrawn')
  assert.equal(savedUnavailableKind(kept[1].bookmark!), 'missing')
  assert.equal(savedUnavailableMessageKey(kept[1].bookmark!), 'browse.saved.unavailable.missing')
  assert.equal(savedUnavailableKind(kept[2].bookmark!), 'unpublished')
  assert.equal(savedUnavailableMessageKey(kept[2].bookmark!), 'browse.saved.unavailable.unpublished')
  assert.equal(savedUnavailableKind(kept[3].bookmark!), 'permission')
  assert.equal(savedUnavailableMessageKey(kept[3].bookmark!), 'browse.saved.unavailable.permission', 'an explicit permission reason is kept even for a published version')
  assert.equal(isSavedItemUnavailable(kept[4]), false)
  assert.equal(savedUnavailableKind(kept[4].bookmark!), null)
  assert.equal(savedUnavailableMessageKey(kept[4].bookmark!), null)
})

test('saved-feed filters apply only the requested q/kind/env/tags and keep unusable matching entries', () => {
  const works = [
    makeWork({ id: 'wk_skill', title: '周报速写', kind: 'skill', environment: 'client', tags: ['工作效率'] }),
    makeWork({ id: 'wk_doc', title: '发布清单', summary: '整理发布步骤。', kind: 'doc', environment: 'intranet', tags: ['发布'] }),
  ]
  const saved = savedFeedItems([
    bookmark({ work: works[0] }),
    bookmark({ work: works[1], versionId: 'ver_withdrawn', versionStatus: 'withdrawn', readable: false }),
  ])
  assert.deepEqual(filterSavedFeedItems(saved, {}).map(item => item.work.id), ['wk_skill', 'wk_doc'])
  assert.deepEqual(filterSavedFeedItems(saved, { q: '周报' }).map(item => item.work.id), ['wk_skill'])
  assert.deepEqual(filterSavedFeedItems(saved, { q: '林见' }).map(item => item.work.id), ['wk_skill', 'wk_doc'], 'author search matches like discovery')
  assert.deepEqual(filterSavedFeedItems(saved, { kind: 'doc' }).map(item => item.work.id), ['wk_doc'])
  assert.deepEqual(filterSavedFeedItems(saved, { env: 'client' }).map(item => item.work.id), ['wk_skill'])
  assert.deepEqual(filterSavedFeedItems(saved, { tags: ['发布'] }).map(item => item.work.id), ['wk_doc'])
  assert.deepEqual(filterSavedFeedItems(saved, { tags: ['发布'], q: '不存在' }), [])
  const withdrawn = filterSavedFeedItems(saved, { q: '发布清单' })[0]
  assert.equal(withdrawn.work.id, 'wk_doc')
  assert.equal(withdrawn.bookmark?.readable, false, 'a filter that matches an unusable bookmark still shows it')
})

test('saved order is the default and client-side sorting keeps the same items', () => {
  const saved = savedFeedItems([
    bookmark({ work: makeWork({ id: 'wk_older', publishedAt: '2026-11-27T11:00:00Z', likes: 30 }) }),
    bookmark({ work: makeWork({ id: 'wk_newer', publishedAt: '2026-11-29T11:00:00Z', likes: 1 }) }),
    bookmark({ work: makeWork({ id: 'wk_featured', publishedAt: '2026-11-28T11:00:00Z', likes: 2, featured: true }) }),
  ])
  assert.deepEqual(filterSavedFeedItems(saved, {}).map(item => item.work.id), ['wk_older', 'wk_newer', 'wk_featured'], 'default keeps the server bookmark order')
  assert.deepEqual(filterSavedFeedItems(saved, { sort: 'latest' }).map(item => item.work.id), ['wk_newer', 'wk_featured', 'wk_older'])
  assert.deepEqual(filterSavedFeedItems(saved, { sort: 'popular' }).map(item => item.work.id), ['wk_older', 'wk_featured', 'wk_newer'])
  assert.deepEqual(filterSavedFeedItems(saved, { sort: 'featured' }).map(item => item.work.id), ['wk_featured', 'wk_newer', 'wk_older'])
})
