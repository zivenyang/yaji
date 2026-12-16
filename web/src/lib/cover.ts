import { coverArt } from '../../public/agent-kit/yaji/cover-art.mjs'
import type { WorkKind } from './api-types.ts'

export type CoverSource = {
  id: string
  kind: WorkKind | null
  cover: string | null
  title: string
}

// All surfaces, including canvas export, go through the same selection. The
// service checks visibility on every request. Never load a URL from a work.
export function coverSource(work: CoverSource, fallback = false): string {
  if (!fallback && work.cover?.startsWith('upload:')) {
    return `/api/works/${encodeURIComponent(work.id)}/cover`
  }
  const svg = coverArt(work.cover, work.title, work.kind)
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`
}
