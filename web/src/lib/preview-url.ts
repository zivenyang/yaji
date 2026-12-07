export type PreviewTarget = { workId: string; versionId?: string }

/** Read the preview modal target from a URL search string. */
export function previewTargetFromSearch(search: string): PreviewTarget | null {
  const params = new URLSearchParams(search)
  const workId = params.get('preview')?.trim()
  if (!workId) return null
  const versionId = params.get('previewVersion')?.trim()
  return { workId, ...(versionId ? { versionId } : {}) }
}

/** Return a query string with the preview target added, preserving filters. */
export function withPreviewSearch(search: string, target: PreviewTarget): string {
  const params = new URLSearchParams(search)
  params.set('preview', target.workId)
  if (target.versionId) params.set('previewVersion', target.versionId)
  else params.delete('previewVersion')
  return params.toString()
}

/** Return a query string with preview state removed, preserving filters. */
export function withoutPreviewSearch(search: string): string {
  const params = new URLSearchParams(search)
  params.delete('preview')
  params.delete('previewVersion')
  return params.toString()
}
