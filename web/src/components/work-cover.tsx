import { BookOpen, Code2, FileText, Globe, Plug, Puzzle, Quote } from 'lucide-react'
import { workKinds, type Work } from '@/lib/domain'
import { cn } from '@/lib/utils'

const kindIcons = { site:Globe, skill:Code2, doc:FileText, prompt:Quote, mcp:Plug, plugin:Puzzle }

export function WorkCover({work, className, eager=false}: {work:Work; className?:string; eager?:boolean}) {
  const Icon=kindIcons[work.kind] ?? BookOpen
  if (work.cover) return <div className={cn('aspect-[16/10] overflow-hidden bg-muted',className)}>
    <img src={`/covers/${work.cover}.svg`} alt="" loading={eager?'eager':'lazy'} className="size-full object-cover" />
  </div>
  return <div aria-hidden="true" className={cn('flex aspect-[16/10] min-h-0 items-center justify-center overflow-hidden bg-muted px-[10%] py-5',className)}>
    {work.kind==='prompt' && work.sampleText ? <div className="flex w-full max-w-72 flex-col gap-2"><Quote className="size-5 text-muted-foreground" /><p className="line-clamp-3 text-xs leading-relaxed sm:text-sm">{work.sampleText}</p></div> : <div className="grid justify-items-center gap-2 text-xs text-muted-foreground"><Icon className="size-7" />{workKinds[work.kind]}</div>}
  </div>
}
