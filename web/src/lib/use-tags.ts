import { api } from './api'
import type { WorkCard } from './api-types'
import { workTagKey } from './domain'
import { useApiQuery } from './use-api'

/** Deduplicated tag labels in a stable order, from already-loaded work cards. */
export function collectWorkTags(works: readonly WorkCard[]): string[] {
  const labels = new Map<string, string>()
  for (const work of works) {
    for (const tag of work.tags) {
      const label = tag.normalize('NFC').trim()
      const key = workTagKey(label)
      if (key && !labels.has(key)) labels.set(key, label)
    }
  }
  return Array.from(labels.values()).sort((a, b) => a.localeCompare(b, 'zh-Hans'))
}

/**
 * The contract has no tag-taxonomy endpoint. The sidebar and filter menus still
 * need options, so this reads the first page of the same public discovery feed.
 * It only ever exposes tags that public cards already expose.
 */
export function usePublicTagOptions() {
  const query = useApiQuery(['public-tag-options'], () => api.listWorks({ limit: 50, view: 'public' }))
  return { ...query, options: query.data ? collectWorkTags(query.data.items) : [] }
}
