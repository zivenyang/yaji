import type { GalleryEntry } from './api-types.ts'

export function citedSourceForTopicRecommendation(
  viewerId: string | undefined,
  hostWorkId: string,
  hostWorkOwnerId: string,
  sources: readonly Pick<GalleryEntry, 'workId' | 'versionId' | 'title'>[],
): Pick<GalleryEntry, 'workId' | 'versionId' | 'title'> | undefined {
  if (!viewerId || viewerId !== hostWorkOwnerId) return undefined
  return sources.find(source => source.workId === hostWorkId)
}
