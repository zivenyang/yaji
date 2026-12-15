import { Link } from '@tanstack/react-router'
import { ArrowUpRight, Maximize2, Play, X } from 'lucide-react'
import { useRef, useState } from 'react'
import { WorkCover } from '@/components/work-cover'
import type { WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { ReuseAction } from './creation'
import { TicketFrame } from './preview-sample'
import { Example } from './showcase'
import { useFeedLinkState } from './work-sequence'

type Open = { onOpen: () => void }

function useWorkLink(work: WorkCard, onClick: () => void, index: number) {
  const state = useFeedLinkState()
  return { to: '/works/$workId' as const, params: { workId: work.id }, search: { version: work.defaultVersionId || undefined, example: index ? index + 1 : undefined }, state, onClick }
}

function SampleCard({ work, onOpen, index, onSelect }: Open & { work: WorkCard; index: number; onSelect: (index: number) => void }) {
  const { t } = useI18n()
  const link = useWorkLink(work, onOpen, index)
  const sample = work.showcase
  if (!work.defaultVersionId || !sample?.examples?.length) return null
  return <article className="hero-sample">
    <Example sample={sample} index={index} onSelect={onSelect} card={work} />
    <div className="sample-caption">
      <Link {...link} className="min-w-0"><h2 className="truncate">{work.title}<ArrowUpRight aria-hidden="true" /></h2><span>{work.owner.displayName}</span></Link>
      {work.hasCapability && work.allowDownload
        ? <ReuseAction target={{ workId: work.id, versionId: work.defaultVersionId, title: work.title, exampleNumber: index + 1 }} className="rounded-full" />
        : <Link {...link} className="hero-open">{t('creation.open')}</Link>}
    </div>
  </article>
}

function FeaturedWork({ work, onOpen, choices, select, index }: Open & {
  work: WorkCard; choices: WorkCard[]; index: number; select: (workId: string) => void
}) {
  const { t } = useI18n()
  const link = useWorkLink(work, onOpen, index)
  const [playing, setPlaying] = useState(false)
  const stage = useRef<HTMLDivElement>(null)
  const versionId = work.defaultVersionId
  if (!versionId) return null
  const playable = work.kind === 'site' && work.previewAvailable
  if (playing && playable) return <article className="hero-work hero-live">
    <div className="min-h-0 bg-background" ref={stage}><TicketFrame work={work} version={{ id: versionId }} /></div>
    <div className="live-actions">
      <Link {...link} title={t('experience.details')}><span className="truncate">{work.title}</span><ArrowUpRight aria-hidden="true" /></Link>
      {work.hasCapability && work.allowDownload && <ReuseAction target={{ workId: work.id, versionId, title: work.title }} className="live-reuse" />}
      {document.fullscreenEnabled && <button type="button" aria-label={t('preview.modal.fullscreen')} title={t('preview.modal.fullscreen')} onClick={() => void stage.current?.requestFullscreen().catch(() => stage.current?.focus())}><Maximize2 /></button>}
      <button type="button" title={t('experience.end')} onClick={() => setPlaying(false)}><X aria-hidden="true" /><span className="max-[360px]:sr-only">{t('experience.end')}</span></button>
    </div>
  </article>
  return <article className="hero-work">
    <WorkCover work={work} className="hero-image" eager />
    <div className="hero-caption" aria-live="polite">
      <Link className="hero-byline" to="/users/$userId" params={{ userId: work.owner.id }} onClick={onOpen}>
        <span>{work.owner.displayName.slice(0,1)}</span>{work.owner.displayName}
      </Link>
      <h2><Link {...link}>{work.title}</Link></h2>
      <p>{work.showcase?.headline || work.summary}</p>
      <div className="flex items-center gap-2">
        {playable ? <button className="hero-open" type="button" onClick={() => setPlaying(true)}><Play aria-hidden="true" className="size-3.5 fill-current" />{t('experience.try')}</button>
          : <Link {...link} className="hero-open"><ArrowUpRight aria-hidden="true" className="size-4" />{t('creation.open')}</Link>}
        {!work.showcase?.examples?.length && work.hasCapability && work.allowDownload && <ReuseAction target={{ workId: work.id, versionId, title: work.title }} className="hero-reuse" />}
      </div>
    </div>
    {choices.length > 1 && <div className="hero-choices" role="group" aria-label={t('creation.spotlight')}>
      {choices.map(item => <button key={item.id} type="button" title={item.title} aria-label={item.title} aria-pressed={item.id === work.id} onClick={() => select(item.id)}>
        <WorkCover work={item} className="size-full" />
      </button>)}
    </div>}
  </article>
}

export function Spotlight({ works, alternatives, onOpen }: Open & { works: WorkCard[]; alternatives: WorkCard[] }) {
  const { t } = useI18n()
  const [page, setPage] = useState<{version: string; index: number} | null>(null)
  const [selected, setSelected] = useState('')
  const [lead, companion] = works
  const work = alternatives.find(item => item.id === selected) ?? lead
  const second = work.showcase?.examples?.length ? work : companion
  const index = page && page.version === second?.defaultVersionId ? page.index : 0
  return <section aria-label={t('creation.spotlight')} className={`spotlight${second ? ' has-sample' : ''}`}>
    <FeaturedWork key={`featured:${work.defaultVersionId}`} work={work} onOpen={onOpen} choices={[lead, ...alternatives]} index={work === second ? index : 0} select={id => { if (id !== work.id) { setSelected(id); setPage(null) } }} />
    {second && <SampleCard key={`sample:${second.defaultVersionId}`} work={second} onOpen={onOpen} index={index} onSelect={index => setPage({ version: second.defaultVersionId!, index })} />}
  </section>
}
