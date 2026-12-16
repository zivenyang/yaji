// Pure feed logic for the saved-works view (and for FeedCard's link target).
//
// P1 收藏是作品级：`GET /api/me/bookmarks` 返回作品当前状态，不再保存固定版本，
// 所以收藏卡片链接到作品默认版本；归档/下架/转私/不可读都作为作品状态展示。
// Nothing in this module performs I/O: pages and the Node test runner can
// exercise the status rules directly.
import type { BookmarkView, Recommendation, WorkCard, WorkEnvironment, WorkKind } from './api-types.ts'
import { workTagKey } from './domain.ts'
import type { MessageKey } from './i18n.ts'

export type FeedSort = 'latest' | 'popular' | 'featured'

/**
 * One card in a feed. Discovery cards have `bookmark: null`; saved cards keep
 * the full BookmarkView so the work status and readability survive rendering.
 */
export type FeedItem = {
  work: WorkCard
  bookmark: BookmarkView | null
  recommendation?: Pick<Recommendation, 'reason' | 'sourceTitle'>
}

export type SavedFeedFilter = {
  q?: string
  kind?: WorkKind
  env?: WorkEnvironment
  tags?: readonly string[]
  sort?: FeedSort
  includeArchived?: boolean
}

export type SavedUnavailableKind = 'archived' | 'takenDown' | 'private' | 'unreadable'

const unavailableMessageKeys: Record<SavedUnavailableKind, MessageKey> = {
  archived: 'browse.saved.unavailable.archived',
  takenDown: 'browse.saved.unavailable.takenDown',
  private: 'browse.saved.unavailable.private',
  unreadable: 'browse.saved.unavailable.generic',
}

export function discoveryFeedItems(works: readonly WorkCard[]): FeedItem[] {
  return works.map(work => ({ work, bookmark: null }))
}

export function savedFeedItems(bookmarks: readonly BookmarkView[]): FeedItem[] {
  return bookmarks.map(bookmark => ({ work: bookmark.work, bookmark }))
}

/**
 * Client-side filtering for the saved feed. Unreadable bookmarks are never
 * dropped here: only the user's own q/kind/env/tags choices filter the list,
 * so a taken-down work stays visible with its status.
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
    if (filter.includeArchived === false && (work.state === 'archived' || work.archived)) return false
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
 * 收藏卡片链接到作品当前默认版本；P1 不再保存固定版本，因此不再生成
 * `?version=` 参数。归档/下架/转私由作品状态徽标表达。
 */
export function feedCardVersionSearch(): undefined {
  return undefined
}

/**
 * Classify why a saved work is unreadable. Takedown wins over archive; a
 * private work is only shown as such when the server says it is unreadable.
 */
export function savedUnavailableKind(bookmark: BookmarkView): SavedUnavailableKind | null {
  if (bookmark.readable) return null
  const work = bookmark.work
  if (work.state === 'taken_down' || work.moderation.state === 'taken_down') return 'takenDown'
  if (work.visibility === 'private') return 'private'
  if (work.state === 'archived') return 'archived'
  return 'unreadable'
}

export function savedUnavailableMessageKey(bookmark: BookmarkView): MessageKey | null {
  const kind = savedUnavailableKind(bookmark)
  return kind ? unavailableMessageKeys[kind] : null
}
