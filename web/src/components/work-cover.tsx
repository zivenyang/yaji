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

export function coverImage(cover?: string | null) {
  if (!cover || !/^[a-z0-9_-]+$/i.test(cover)) return null
  const key = coverAliases[cover] ?? cover
  return packagedCovers.has(key) ? `/covers/${key}.svg` : null
}

function titleHue(title: string): number {
  let hash = 0
  for (const char of title) hash = (hash * 31 + char.codePointAt(0)!) % 360
  return hash
}

function TitleCover({ title }: { title: string }) {
  const hue = titleHue(title)
  return <div className="relative flex aspect-[16/10] items-end overflow-hidden p-5" style={{ background: `linear-gradient(135deg, hsl(${hue} 45% 18%), hsl(${(hue + 36) % 360} 52% 38%))` }}>
    <div aria-hidden="true" className="absolute -right-6 -top-10 size-36 rounded-full border border-white/20" />
    <div aria-hidden="true" className="absolute -right-16 top-8 size-40 rounded-full border border-white/10" />
    <p className="relative line-clamp-3 text-lg font-semibold leading-tight text-white/95">{title}</p>
  </div>
}

/**
 * The 16:10 cover frame used by every work card. Covers are decorative: the
 * card link carries the work title, so the image has an empty alternative. A
 * missing cover becomes a quiet typographic plate instead of a broken image.
 */
export function WorkCover({ kind, cover, src, title, sampleText, className, eager = false }: {
  kind: WorkKind | null
  cover?: string | null
  src?: string | null
  title?: string
  sampleText?: string
  className?: string
  eager?: boolean
}) {
  const { t } = useI18n()
  const Icon = kind ? workKindIcons[kind] : BookOpen
  if (cover?.startsWith('upload:') && src) return <div className={cn('aspect-[16/10] overflow-hidden bg-muted', className)}>
    <img src={src} alt="" loading={eager ? 'eager' : 'lazy'} decoding="async" className="size-full object-cover" />
  </div>
  if (cover === 'title' && title) return <div className={cn('overflow-hidden', className)}><TitleCover title={title} /></div>
  const source = coverImage(cover)
  if (source) return <div className={cn('aspect-[16/10] overflow-hidden bg-muted', className)}>
    <img src={source} alt="" loading={eager ? 'eager' : 'lazy'} decoding="async" className="size-full object-cover" />
  </div>
  return <div aria-hidden="true" className={cn('flex aspect-[16/10] min-h-0 items-center justify-center overflow-hidden bg-muted px-[10%] py-5', className)}>
    {kind === 'prompt' && sampleText
      ? <div className="flex w-full max-w-72 flex-col gap-2"><Quote className="size-5 text-muted-foreground" /><p className="line-clamp-3 text-xs leading-relaxed sm:text-sm">{sampleText}</p></div>
      : <div className="grid justify-items-center gap-2 text-xs text-muted-foreground"><Icon className="size-7" />{workKindLabel(t, kind)}</div>}
  </div>
}
