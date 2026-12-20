import type { Issue, Page, VersionSummary } from './api-types.ts'
import type { QueryResult } from './use-api.ts'

export function reportedVersion(
  { workId, versionContextId: id }: Pick<Issue, 'workId' | 'versionContextId'>,
  { loading, error, data }: Pick<QueryResult<Page<VersionSummary>>, 'loading' | 'error' | 'data'>,
) {
  if (!id) return { state: 'missing' } as const
  if (!/^ver_[a-zA-Z0-9_-]+$/.test(id)) return { state: 'unavailable' } as const
  if (loading) return { state: 'loading' } as const
  const from = data?.items.find(v => v.id === id && v.workId === workId && v.status === 'published' && !v.withdrawnAt)
  if (error) {
    // A transient list failure leaves the exact work link usable. Never compare
    // against stale data or restore a link already known to be unavailable.
    const transient = error.status === 0 || error.status >= 500 || error.status === 429
    return { state: 'failed', linkId: transient && (!data || from) ? id : undefined } as const
  }
  return from ? { state: 'available', linkId: id, from } as const : { state: 'unavailable' } as const
}
