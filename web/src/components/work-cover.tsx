import { BookOpen, Code2, FileArchive, FileText, Globe, Plug, Puzzle, Quote } from 'lucide-react'
import type { WorkKind } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { workKindLabel } from '@/lib/labels'
import { cn } from '@/lib/utils'

export const workKindIcons = { site: Globe, skill: Code2, doc: FileText, prompt: Quote, mcp: Plug, plugin: Puzzle, bundle: FileArchive } as const

const packagedCovers = new Set(['notes', 'ridge', 'city', 'atlas', 'letters', 'mapkit', 'connector', 'tide', 'spectrum'])
// The Go service may name a default design by artifact kind instead of a cover
// key. Map those names onto instance-packaged covers so no card loads a
// missing/third-party image.
const coverAliases: Record<string, string> = { web: 'ridge', document: 'atlas', prompt: 'letters', mcp: 'connector', plugin: 'spectrum', site: 'ridge', doc: 'atlas' }

function safeCover(cover?: string | null) {
  if (!cover || !/^[a-z0-9_-]+$/i.test(cover)) return null
  const key = coverAliases[cover] ?? cover
  return packagedCovers.has(key) ? `/covers/${key}.svg` : null
}

/**
 * The 16:10 cover frame used by every work card. Covers are decorative: the
 * card link carries the work title, so the image has an empty alternative. A
 * missing cover becomes a quiet typographic plate instead of a broken image.
 */
export function WorkCover({ kind, cover, sampleText, className, eager = false }: {
  kind: WorkKind | null
  cover?: string | null
  sampleText?: string
  className?: string
  eager?: boolean
}) {
  const { t } = useI18n()
  const Icon = kind ? workKindIcons[kind] : BookOpen
  const source = safeCover(cover)
  if (source) return <div className={cn('aspect-[16/10] overflow-hidden bg-muted', className)}>
    <img src={source} alt="" loading={eager ? 'eager' : 'lazy'} decoding="async" className="size-full object-cover" />
  </div>
  return <div aria-hidden="true" className={cn('flex aspect-[16/10] min-h-0 items-center justify-center overflow-hidden bg-muted px-[10%] py-5', className)}>
    {kind === 'prompt' && sampleText
      ? <div className="flex w-full max-w-72 flex-col gap-2"><Quote className="size-5 text-muted-foreground" /><p className="line-clamp-3 text-xs leading-relaxed sm:text-sm">{sampleText}</p></div>
      : <div className="grid justify-items-center gap-2 text-xs text-muted-foreground"><Icon className="size-7" />{workKindLabel(t, kind)}</div>}
  </div>
}
