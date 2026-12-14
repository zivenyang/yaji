import type { FeedItem } from './saved-feed.ts'

/** Preserve the feed order within each group. Keep every item reachable exactly once. */
export function discoverySections(items: FeedItem[]) {
  const featured = items.filter(({ work }) => work.featured && work.showcase && work.defaultVersionId && work.state === 'active')
  const lead = featured.find(({work}) => !work.showcase?.examples?.length) ?? featured[0]
  const sample = featured.find(item => item !== lead && item.work.showcase?.examples?.length)
  const highlights = lead ? [lead, ...(sample ? [sample] : [])] : []
  const rest = items.filter(item => !highlights.includes(item))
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
