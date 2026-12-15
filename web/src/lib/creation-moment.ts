import type { Notification, NotificationWork } from './api-types.ts'

type CardWork = Pick<NotificationWork, 'workId' | 'versionId' | 'title' | 'author' | 'kind' | 'cover'>
export type CreationMoment = { type: 'first_reuse' | 'creator_featured'; source: CardWork; result: CardWork }
function publicFields({ workId, versionId, title, author, kind, cover }: NotificationWork): CardWork {
  return { workId, versionId, title, author, kind, cover }
}

// Never send an inbox object to an export renderer. Only the public pair that
// survived the server's current credit and curation checks belongs on the print.
export function creationMoment(item: Notification, viewer: string): CreationMoment | null {
  const { type, community, payload } = item
  if ((type !== 'first_reuse' && type !== 'creator_featured') || !community?.source) return null
  const { source, result } = community
  if (
    source.authorId === result.authorId ||
    source.workId === result.workId ||
    source.versionId !== payload.sourceVersionId ||
    result.versionId !== payload.versionId ||
    item.workId !== result.workId
  )
    return null
  if (viewer !== (type === 'first_reuse' ? source.authorId : result.authorId)) return null
  return { type, source: publicFields(source), result: publicFields(result) }
}
export function momentLink(moment: CreationMoment, origin: string) {
  const url = new URL(`/works/${encodeURIComponent(moment.result.workId)}`, origin)
  url.searchParams.set('version', moment.result.versionId)
  return url.href
}
