import type { GalleryEntry, RelationKind } from './api-types.ts'
import type { Language } from './i18n.ts'

export const periods = ['all', '30d', '7d'] as const
export type ImpactRange = typeof periods[number]
export type ImpactSearch = { range?: ImpactRange; workId?: string; page?: number }
export type ImpactSummary = { thankers: number; thanks: number; creators: number; works: number }
export type ImpactVersion = GalleryEntry & { semver: string }
export type Credit = {
  day: string
  creatorId: string
  kind: Exclude<RelationKind, 'depends_on'>
  source: ImpactVersion
  result: ImpactVersion
}
export type ImpactEvent = Credit | { day: string; kind: 'thanks'; source: ImpactVersion; thanks: number }
export type ImpactReport = {
  summary: ImpactSummary
  items: ImpactEvent[]
  range: ImpactRange
  page: number
  pages: number
  sources?: { workId: string; title: string }[]
  workTitle?: string
}

export function validateImpactSearch(raw: Record<string, unknown>): ImpactSearch {
  const { range, workId, page } = raw
  return {
    range: range === '7d' || range === '30d' ? range : undefined,
    workId: typeof workId === 'string' && workId.length > 0 && workId.length <= 128 ? workId : undefined,
    page: typeof page === 'number' && Number.isInteger(page) && page > 1 && page <= 1000000 ? page : undefined,
  }
}

// Server days are UTC buckets. Never convert them into a viewer-local instant.
export function impactDay(day: string, language: Language) {
  return new Intl.DateTimeFormat(language, { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' }).format(new Date(`${day}T00:00:00Z`))
}

export function impactDays(events: ImpactEvent[]) {
  const days = new Map<string, ImpactEvent[]>()
  for (const event of events) {
    const group = days.get(event.day)
    if (group) group.push(event)
    else days.set(event.day, [event])
  }
  return Array.from(days, ([day, items]) => ({ day, items }))
}
