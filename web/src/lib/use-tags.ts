import { useMemo } from 'react'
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

const noCards: WorkCard[] = []

// Only the filter sheet or a direct tag link needs the public taxonomy.
// Keep the display case: the API matches original labels, not URL keys.
export function usePublicTagOptions(enabled: boolean) {
  const query = useApiQuery(['public-tag-options', enabled], async signal => {
    if (!enabled) return noCards
    return (await api.listWorks({ limit: 50, view: 'public' }, signal)).items
  })
  const items = query.data ?? noCards
  return { items, options: useMemo(() => collectWorkTags(items), [items]) }
}
