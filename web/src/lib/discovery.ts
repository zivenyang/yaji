import type { Recommendation, WorkCard, WorksQuery } from './api-types.ts'
import type { FeedItem } from './saved-feed.ts'

export function publicCreationMode({ view, creation }: Record<string, unknown>): WorksQuery['creation'] {
  if (view === 'saved' || view === 'following') return undefined
  return creation === 'result' || creation === 'method' ? creation : undefined
}

export function creationCaption(work: WorkCard, mode: WorksQuery['creation']) {
  if (!mode) return undefined
  const description = mode === 'result' ? work.showcase?.headline : work.methodTask
  return [description, work.summary].find(value => value && value !== work.title)
}

function canFeature({ work, bookmark }: FeedItem) {
  return (
    !bookmark && work.state === 'active' && work.visibility === 'public' && !!work.defaultVersionId && !!work.showcase
  )
}

export const discoveryBatchSize = 24

// Keep one of each illustration in the opening rows, then show the others.
// Never reorder personalized picks or later pages.
function openingGrid(items: FeedItem[], firstPage: Set<string>) {
  const front: FeedItem[] = []
  const rest: FeedItem[] = []
  const covers = new Set<string>()
  for (const item of items) {
    const { id, cover, title, kind } = item.work
    const key = !cover || cover === 'title' ? `${kind}:${title}` : cover
    if (front.length < 10 && firstPage.has(id) && !covers.has(key)) {
      front.push(item)
      covers.add(key)
    } else rest.push(item)
  }
  return [...front, ...rest]
}

// Pick from the first page only. Loading more should never move the exhibition
// or change the order visitors saw when they started browsing.
export function discoverySections(items: FeedItem[], recommendations: Recommendation[] = [], selectedVersion?: string) {
  const unique = [...new Map(items.map((item) => [item.work.id, item])).values()]
  const firstPage = unique.slice(0, discoveryBatchSize)
  const eligible = firstPage.filter(canFeature)
  const featured = eligible.filter(({ work }) => work.featured)
  const playable = ({ work }: FeedItem) => work.kind === 'site' && work.previewAvailable
  const example = ({ work }: FeedItem) => !!work.showcase?.examples?.length
  const lead: FeedItem | undefined =
    featured.find(playable) ??
    featured[0] ??
    (unique.length >= 4 ? (eligible.find(playable) ?? eligible.find(example)) : undefined)
  const choices: FeedItem[] = []
  if (lead) {
    const add = (item?: FeedItem) => {
      if (item && !choices.includes(item) && choices.length < 5) choices.push(item)
    }
    add(lead)
    add([...featured, ...eligible].find((item) => item !== lead && example(item)))
    add(eligible.find((item) => item !== lead && playable(item)))
    for (const item of eligible) if (!choices.some((other) => other.work.owner.id === item.work.owner.id)) add(item)
    for (const item of eligible) add(item)
  }
  const picked: FeedItem[] = []
  const used = new Set([lead?.work.id])
  for (const { work, reason, sourceTitle } of recommendations) {
    if (used.has(work.id) || work.state !== 'active' || !work.defaultVersionId || work.visibility !== 'public') continue
    used.add(work.id)
    picked.push({ work, bookmark: null, recommendation: { reason, sourceTitle } })
  }
  const personal = picked.some((item) => item.recommendation?.reason !== 'explore')
  const unranked = unique.filter((item) => item !== lead && (!personal || !used.has(item.work.id)))
  const cards = [...(personal ? picked : []), ...openingGrid(unranked, new Set(firstPage.map((item) => item.work.id)))]
  // Swap the selected work and lead in place. Every other tile stays put.
  const selected = choices.find((item) => item.work.defaultVersionId === selectedVersion)
  const index = selected
    ? cards.findIndex((item) => item.work.id === selected.work.id && item.work.defaultVersionId === selectedVersion)
    : -1
  let current = lead
  if (lead && index >= 0) {
    current = cards[index]
    cards[index] = lead
  }
  const versions = new Set([current?.work.defaultVersionId, ...cards.map((item) => item.work.defaultVersionId)])
  return {
    current,
    choices: choices.map((item) => item.work).filter((work) => versions.has(work.defaultVersionId)),
    cards,
    personal,
  }
}

export function sequenceWorks(items: FeedItem[]) {
  const seen = new Set<string>()
  return items.flatMap(({ work, bookmark }) => {
    if (
      !work.defaultVersionId ||
      work.state === 'taken_down' ||
      (bookmark && !bookmark.readable) ||
      seen.has(work.id)
    )
      return []
    seen.add(work.id)
    return [work]
  })
}

export function workPosition(works: WorkCard[], id: string) {
  const index = works.findIndex((work) => work.id === id)
  return index < 0 || works.length < 2
    ? null
    : { index, total: works.length, previous: works[index - 1], next: works[index + 1] }
}
