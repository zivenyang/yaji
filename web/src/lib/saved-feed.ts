// Pure feed logic for the saved-works view (and for FeedCard's link target).
//
// The saved feed is built from `GET /api/me/bookmarks`, which returns the fixed
// version saved by the user plus the server's readability verdict. Nothing in
// this module performs I/O: pages and the Node test runner can exercise the
// fixed-version and unavailable-item rules directly.
import type { BookmarkView, WorkCard, WorkEnvironment, WorkKind } from './api-types.ts'
import { workTagKey } from './domain.ts'
import type { MessageKey } from './i18n.ts'

export type FeedSort = 'latest' | 'popular' | 'featured'

/**
 * One card in a feed. Discovery cards have `bookmark: null`; saved cards keep
 * the full BookmarkView so the fixed version and readability survive rendering.
 */
export type FeedItem = {
  work: WorkCard
  bookmark: BookmarkView | null
}

export type SavedFeedFilter = {
  q?: string
  kind?: WorkKind
  env?: WorkEnvironment
  tags?: readonly string[]
  sort?: FeedSort
}

export type SavedUnavailableKind = 'withdrawn' | 'unpublished' | 'missing' | 'permission' | 'unknown'

const unavailableMessageKeys: Record<SavedUnavailableKind, MessageKey> = {
  withdrawn: 'browse.saved.unavailable.withdrawn',
  unpublished: 'browse.saved.unavailable.unpublished',
  missing: 'browse.saved.unavailable.missing',
  permission: 'browse.saved.unavailable.permission',
  unknown: 'browse.saved.unavailable.generic',
}

export function discoveryFeedItems(works: readonly WorkCard[]): FeedItem[] {
  return works.map(work => ({ work, bookmark: null }))
}

export function savedFeedItems(bookmarks: readonly BookmarkView[]): FeedItem[] {
  return bookmarks.map(bookmark => ({ work: bookmark.work, bookmark }))
}

/**
 * Client-side filtering for the saved feed. Invalid/unreadable bookmarks are
 * never dropped here: only the user's own q/kind/env/tags choices filter the
 * list, so a withdrawn version stays visible with its status.
 */
export function filterSavedFeedItems(items: readonly FeedItem[], filter: SavedFeedFilter): FeedItem[] {
  const query = filter.q?.trim().toLowerCase() ?? ''
  const tagKeys = (filter.tags ?? []).map(workTagKey).filter(Boolean)
  const filtered = items.filter(item => {
    const work = item.work
    if (query) {
      const haystack = `${work.title}\n${work.summary}\n${work.owner.displayName}`.toLowerCase()
      if (!haystack.includes(query)) return false
    }
    if (filter.kind && work.kind !== filter.kind) return false
    if (filter.env && work.environment !== filter.env) return false
    if (tagKeys.length && !work.tags.some(tag => tagKeys.includes(workTagKey(tag)))) return false
    return true
  })
  return sortSavedFeedItems(filtered, filter.sort)
}

function publishedTime(item: FeedItem): number {
  if (!item.work.publishedAt) return 0
  const time = Date.parse(item.work.publishedAt)
  return Number.isFinite(time) ? time : 0
}

function sortSavedFeedItems(items: readonly FeedItem[], sort?: FeedSort): FeedItem[] {
  // No sort means the server's bookmark order (newest saved first).
  if (!sort) return [...items]
  const byPublishedDesc = (a: FeedItem, b: FeedItem) => publishedTime(b) - publishedTime(a)
  const sorted = [...items]
  switch (sort) {
    case 'latest': return sorted.sort(byPublishedDesc)
    case 'popular': return sorted.sort((a, b) => b.work.likes - a.work.likes || byPublishedDesc(a, b))
    case 'featured': return sorted.sort((a, b) => Number(b.work.featured) - Number(a.work.featured) || byPublishedDesc(a, b))
  }
}

export function isSavedItemUnavailable(item: FeedItem): boolean {
  return !!item.bookmark && !item.bookmark.readable
}

/**
 * The version parameter for a FeedCard link. A saved card ALWAYS links to its
 * fixed version, readable or not; it never falls back to the recommended
 * version. Discovery cards keep the default (recommended) link.
 */
export function feedCardVersionSearch(item: FeedItem): { version: string } | undefined {
  if (!item.bookmark) return undefined
  // 收藏条目一律使用服务端返回的固定版参数；即使 versionId 缺失也返回显式
  // 空参数，让详情页报“固定版无效”，绝不回退到当前推荐版。
  return { version: item.bookmark.versionId ?? '' }
}

/**
 * Classify why a saved bookmark is unreadable. The server only guarantees a
 * boolean plus a free-form reason, so withdrawn/unpublished/missing are read
 * from the version status and an explicit permission reason wins when present.
 */
export function savedUnavailableKind(bookmark: BookmarkView): SavedUnavailableKind | null {
  if (bookmark.readable) return null
  const reason = bookmark.unavailableReason?.toLowerCase() ?? ''
  if (reason.includes('权限') || reason.includes('permission') || reason.includes('forbidden')) return 'permission'
  if (!bookmark.versionId || bookmark.versionStatus === null) return 'missing'
  switch (bookmark.versionStatus) {
    case 'withdrawn': return 'withdrawn'
    case 'draft':
    case 'validating':
    case 'ready': return 'unpublished'
    case 'published': return 'permission'
    default: return 'unknown'
  }
}

export function savedUnavailableMessageKey(bookmark: BookmarkView): MessageKey | null {
  const kind = savedUnavailableKind(bookmark)
  return kind ? unavailableMessageKeys[kind] : null
}
