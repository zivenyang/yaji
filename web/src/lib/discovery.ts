import type { Recommendation } from './api-types.ts'
import type { FeedItem } from './saved-feed.ts'

/** Preserve the feed order within each group. Keep every item reachable exactly once. */
export function discoverySections(items: FeedItem[], recommendations: Recommendation[] = []) {
  const featured = items.filter(({ work }) => work.featured && work.showcase && work.defaultVersionId && work.state === 'active')
  const lead = featured.find(({work}) => !work.showcase?.examples?.length) ?? featured[0]
  const sample = featured.find(item => item !== lead && item.work.showcase?.examples?.length)
  const highlights = lead ? [lead, ...(sample ? [sample] : [])] : []
  const rest = items.filter(item => !highlights.includes(item))
  if (recommendations.length) {
    // The public feed owns its own cursor. A recommendation can be older than
    // page one, and must not reappear when a later page catches up with it.
    const used = new Set(highlights.map(item => item.work.id))
    const shelf: FeedItem[] = []
    for (const { work, reason, sourceTitle } of recommendations) {
      if (used.has(work.id) || work.state !== 'active' || !work.defaultVersionId || work.visibility !== 'public') continue
      used.add(work.id)
      shelf.push({ work, bookmark: null, recommendation: { reason, sourceTitle } })
    }
    if (shelf.some(item => item.recommendation?.reason !== 'explore')) {
      return { highlights, shelf, remaining: items.filter(item => !used.has(item.work.id)) }
    }
  }
  const covers = new Set<string>()
  const shelf = rest.length > 6 ? rest.filter(({work}) => {
    if (work.state !== 'active' || !work.defaultVersionId || !work.cover) return false
    const family = work.cover === 'title' ? `${work.kind}:${work.title}` : work.cover
    if (covers.has(family)) return false
    covers.add(family)
    return true
  }).slice(0, 7) : []
  if (shelf.length < 3) shelf.length = 0
  const remaining = rest.filter(item => !shelf.includes(item))
  return { highlights, shelf, remaining }
}

/** Skip unreadable bookmarks and works without a playable default version. */
export function neighboringWorks(items: FeedItem[], current: string) {
  const works = items.filter(({ work, bookmark }) => work.defaultVersionId && work.state !== 'taken_down' && (!bookmark || bookmark.readable)).map(item => item.work)
  const index = works.findIndex(work => work.id === current)
  if (index < 0 || works.length < 2) return null
  return [works[index - 1], works[index + 1]]
}

// A new batch of publications can fill the whole shelf with documents. Leave
// room in the hero for two works with examples, including ones in the grid.
export function spotlightAlternatives(shelf: FeedItem[], remaining: FeedItem[]) {
  const examples = [...shelf, ...remaining].filter(({ work, bookmark }) =>
    !bookmark && work.state === 'active' && work.defaultVersionId && work.showcase?.examples?.length,
  ).slice(0, 2)
  const recent = shelf.filter(item => !examples.includes(item)).slice(0, 4 - examples.length)
  return [...recent, ...examples].map(item => item.work)
}
