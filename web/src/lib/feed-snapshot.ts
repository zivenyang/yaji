// In-memory snapshots for the discovery and saved feeds.
//
// The feed itself is server-rendered on demand. When a reader opens a work and
// comes back, we want the same cards and the same reading position without a
// loading jump. A snapshot keeps only the current tab's feed data in memory: it
// is never written to localStorage, so private saved cards do not outlive the
// page session. Filter changes use a different key and therefore refetch.
import type { Recommendation } from './api-types.ts'
import type { FeedItem } from './saved-feed.ts'

export type FeedSnapshot = {
  items: FeedItem[]
  recommendations?: Recommendation[]
  nextCursor: string | null
  scrollY: number
  featuredVersion?: string
  focusId?: string
  savedAt: number
}

const maxSnapshots = 8
const maxAgeMs = 10 * 60 * 1000
const snapshots = new Map<string, FeedSnapshot>()

/** Stable key for one browse state, including the signed-in user (saved view). */
export function feedSnapshotKey(parts: readonly unknown[]): string {
  return JSON.stringify(parts)
}

export function readFeedSnapshot(key: string, now = Date.now()): FeedSnapshot | null {
  const snapshot = snapshots.get(key)
  if (!snapshot) return null
  if (now - snapshot.savedAt > maxAgeMs) {
    snapshots.delete(key)
    return null
  }
  return snapshot
}

export function writeFeedSnapshot(
  key: string,
  value: Pick<FeedSnapshot, 'items' | 'recommendations' | 'nextCursor' | 'scrollY'>,
  now = Date.now(),
): void {
  const { featuredVersion, focusId } = snapshots.get(key) ?? {}
  // Re-insert so the Map also works as a small LRU for filter states.
  snapshots.delete(key)
  snapshots.set(key, { ...value, featuredVersion, focusId, savedAt: now })
  while (snapshots.size > maxSnapshots) {
    const oldest = snapshots.keys().next().value
    if (oldest === undefined) break
    snapshots.delete(oldest)
  }
}

export function rememberFeedFocus(key: string, focusId?: string) {
  const snapshot = snapshots.get(key)
  if (snapshot) snapshot.focusId = focusId
}

export function rememberFeature(key: string, version: string) {
  const snapshot = snapshots.get(key)
  if (snapshot) snapshot.featuredVersion = version
}

/** Keep the last reading position without rebuilding the whole snapshot. */
export function patchFeedScroll(key: string, scrollY: number, now = Date.now()): void {
  const snapshot = snapshots.get(key)
  if (!snapshot) return
  snapshots.delete(key)
  snapshots.set(key, { ...snapshot, scrollY, savedAt: now })
}


/**
 * Guard for writing a feed response into the snapshot store. A response may
 * only be written for the request key it was actually loaded for, and only
 * once the current response has been resolved (not while loading, loading more
 * or failed). The response version, rather than a signature of item counts,
 * makes equal-sized category switches and refreshed card content write again.
 */
export function shouldWriteFeedSnapshot(args: {
  resolvedKey: string | null
  cacheKey: string
  responseVersion: number
  writtenVersion: number
  blocked: boolean
  loading: boolean
  loadingMore: boolean
  error: boolean
}): boolean {
  return !args.blocked
    && !args.loading
    && !args.loadingMore
    && !args.error
    && args.resolvedKey === args.cacheKey
    && args.responseVersion !== args.writtenVersion
}

/** Drop private list snapshots at the end of a signed-in session. */
export function clearFeedSnapshots(): void {
  snapshots.clear()
}
