import { Code2, FileArchive, FileText, Globe, Plug, Puzzle, Quote } from 'lucide-react'
import { useMemo, useState } from 'react'
import { coverSource, type CoverSource } from '@/lib/cover'
import { cn } from '@/lib/utils'

export const workKindIcons = { site: Globe, skill: Code2, doc: FileText, prompt: Quote, mcp: Plug, plugin: Puzzle, bundle: FileArchive } as const

export function WorkCover({ work, className, eager = false }: {
  work: CoverSource
  className?: string
  eager?: boolean
}) {
  const [failed, setFailed] = useState('')
  const { id, cover, title, kind } = work
  const src = useMemo(() => coverSource({ id, cover, title, kind }, failed === cover), [id, cover, title, kind, failed])
  return <div aria-hidden="true" className={cn('aspect-[16/10] overflow-hidden bg-muted', className)}>
    <img src={src} alt="" loading={eager ? 'eager' : 'lazy'} decoding="async" className="size-full object-cover"
      onError={cover?.startsWith('upload:') && failed !== cover ? () => setFailed(cover) : undefined} />
  </div>
}
