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
    id: 'wk_1', title: '周报速写', packageName: '@linjian/weekly-notes', kind: 'skill', kindStatus: 'resolved', kindSource: 'auto',
    docSubtype: null, summary: '整理周报。', owner: { id: 'usr_author', displayName: '林见' },
    visibility: 'public', state: 'active', archived: false, archivedAt: null, moderation: { state: 'clear' },
    allowFork: true, featured: false, defaultVersionId: 'ver_default',
    latestVersion: { id: 'ver_default', semver: 'v1.0.0', prerelease: false },
    tags: ['工作效率'], cover: 'notes', environment: 'client', network: '本地工作区', publishedAt: '2026-11-29T11:00:00Z',
    likes: 3, liked: false, bookmarked: true, previewAvailable: false,
    license: null, copyright: null, licenseConflict: false, licenseSource: null,
    stats: { views: null, installs: 0, likes: 3, bookmarks: 0, forks: 0 }, forkedFrom: null,
    capabilities: { canFork: true, canEdit: false, canPublish: false, canArchive: false, canManageIssues: false },
    ...overrides,
  }
}

function makeWork(overrides: Record<string, unknown> = {}): WorkCard {
  return mapWorkCard(rawWork(overrides))
}

function bookmark(overrides: Partial<BookmarkView> = {}): BookmarkView {
  const base: BookmarkView = { work: makeWork(), bookmarkedAt: '2026-11-30T10:00:00Z', readable: true, unavailableReason: null }
  return { ...base, ...overrides, work: overrides.work ?? base.work }
}

test('saved cards link to the work default version, never a fixed version', () => {
  const saved = savedFeedItems([
    bookmark(),
    bookmark({ work: makeWork({ id: 'wk_private', visibility: 'private' }), readable: false }),
  ])
  assert.equal(feedCardVersionSearch(), undefined, 'P1 bookmarks are work-level; no ?version= parameter is generated')
  assert.equal(feedCardVersionSearch(), undefined)
  assert.equal(saved[0].work.defaultVersionId, 'ver_default')
  assert.equal(isSavedItemUnavailable(saved[0]), false)
  assert.equal(isSavedItemUnavailable(saved[1]), true)
})

test('unreadable bookmarks are classified by work state, not by version withdrawal', () => {
  const saved = savedFeedItems([
    bookmark({ work: makeWork({ id: 'wk_archived', state: 'archived', archived: true, archivedAt: '2026-11-30T10:00:00Z' }), readable: false }),
    bookmark({ work: makeWork({ id: 'wk_taken', state: 'taken_down', moderation: { state: 'taken_down' } }), readable: false }),
    bookmark({ work: makeWork({ id: 'wk_private', visibility: 'private' }), readable: false }),
    bookmark({ work: makeWork({ id: 'wk_unknown' }), readable: false, unavailableReason: '没有权限查看' }),
    bookmark({ work: makeWork({ id: 'wk_readable' }) }),
  ])
  const kept = filterSavedFeedItems(saved, {})
  assert.equal(kept.length, 5, 'invalid bookmarks stay in the feed; only explicit user filters remove cards')
  assert.deepEqual(kept.map(item => item.work.id), ['wk_archived', 'wk_taken', 'wk_private', 'wk_unknown', 'wk_readable'])
  assert.equal(savedUnavailableKind(kept[0].bookmark!), 'archived')
  assert.equal(savedUnavailableMessageKey(kept[0].bookmark!), 'browse.saved.unavailable.archived')
  assert.equal(savedUnavailableKind(kept[1].bookmark!), 'takenDown')
  assert.equal(savedUnavailableMessageKey(kept[1].bookmark!), 'browse.saved.unavailable.takenDown')
  assert.equal(savedUnavailableKind(kept[2].bookmark!), 'private')
  assert.equal(savedUnavailableMessageKey(kept[2].bookmark!), 'browse.saved.unavailable.private')
  assert.equal(savedUnavailableKind(kept[3].bookmark!), 'unreadable')
  assert.equal(savedUnavailableMessageKey(kept[3].bookmark!), 'browse.saved.unavailable.generic')
  assert.equal(isSavedItemUnavailable(kept[4]), false)
  assert.equal(savedUnavailableKind(kept[4].bookmark!), null)
  assert.equal(savedUnavailableMessageKey(kept[4].bookmark!), null)
})

test('saved-feed filters apply only the requested q/kind/env/tags and keep unusable matching entries', () => {
  const works = [
    makeWork({ id: 'wk_skill', title: '周报速写', kind: 'skill', environment: 'client', tags: ['工作效率'] }),
    makeWork({ id: 'wk_doc', title: '发布清单', summary: '整理发布步骤。', kind: 'doc', docSubtype: 'collection', environment: 'intranet', tags: ['发布'] }),
  ]
  const saved = savedFeedItems([
    bookmark({ work: works[0] }),
    bookmark({ work: works[1], readable: false }),
  ])
  assert.deepEqual(filterSavedFeedItems(saved, {}).map(item => item.work.id), ['wk_skill', 'wk_doc'])
  assert.deepEqual(filterSavedFeedItems(saved, { q: '周报' }).map(item => item.work.id), ['wk_skill'])
  assert.deepEqual(filterSavedFeedItems(saved, { q: '林见' }).map(item => item.work.id), ['wk_skill', 'wk_doc'], 'author search matches like discovery')
  assert.deepEqual(filterSavedFeedItems(saved, { kind: 'doc' }).map(item => item.work.id), ['wk_doc'])
  assert.deepEqual(filterSavedFeedItems(saved, { env: 'client' }).map(item => item.work.id), ['wk_skill'])
  assert.deepEqual(filterSavedFeedItems(saved, { tags: ['发布'] }).map(item => item.work.id), ['wk_doc'])
  assert.deepEqual(filterSavedFeedItems(saved, { tags: ['发布'], q: '不存在' }), [])
  const unreadable = filterSavedFeedItems(saved, { kind: 'doc' })[0]
  assert.equal(unreadable.work.id, 'wk_doc')
  assert.equal(unreadable.bookmark?.readable, false, 'a filter that matches an unusable bookmark still shows it')
})

test('hiding archived works also filters the saved feed client-side', () => {
  const saved = savedFeedItems([
    bookmark({ work: makeWork({ id: 'wk_active' }) }),
    bookmark({ work: makeWork({ id: 'wk_archived', state: 'archived', archived: true, archivedAt: '2026-11-30T10:00:00Z' }) }),
  ])
  assert.deepEqual(filterSavedFeedItems(saved, {}).map(item => item.work.id), ['wk_active', 'wk_archived'], 'archived works are shown by default')
  assert.deepEqual(filterSavedFeedItems(saved, { includeArchived: false }).map(item => item.work.id), ['wk_active'])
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

test('discovery items never carry bookmark state', () => {
  const items = discoveryFeedItems([makeWork()])
  assert.equal(items[0].bookmark, null)
  assert.equal(feedCardVersionSearch(), undefined)
})
