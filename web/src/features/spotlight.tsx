import { useFeedLinkState } from './work-sequence'
import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, Play } from 'lucide-react'
import { WorkCover } from '@/components/work-cover'
import type { WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { Example, ReuseAction } from './creation'

export function Spotlight({ works, alternatives, onOpen }: { works: WorkCard[]; alternatives: WorkCard[]; onOpen: () => void }) {
  const { t } = useI18n()
  const linkState = useFeedLinkState()
  const [selected, setSelected] = useState('')
  const [lead, second] = works
  const work = alternatives.find(item => item.id === selected) ?? lead
  if (!work?.defaultVersionId) return null
  const sample = second?.showcase
  const toWork = (item: WorkCard) => ({
    to: '/works/$workId' as const, params: { workId: item.id }, search: { version: item.defaultVersionId || undefined },
    state: linkState, onClick: onOpen,
  })
  return <section aria-label={t('creation.spotlight')} className={`spotlight${second ? ' has-sample' : ''}`}>
    <article className="hero-work">
      <WorkCover kind={work.kind} title={work.title} cover={work.cover} src={work.coverUrl} className="hero-image" eager />
      <div className="hero-caption" aria-live="polite">
        <Link className="hero-byline" to="/users/$userId" params={{ userId: work.owner.id }} onClick={onOpen}>
          <span>{work.owner.displayName.slice(0,1)}</span>{work.owner.displayName}
        </Link>
        <h2><Link {...toWork(work)}>{work.title}</Link></h2>
        <p>{work.showcase?.headline || work.summary}</p>
        <div className="flex items-center gap-2">
          <Link {...toWork(work)} className="hero-open"><Play aria-hidden="true" className="size-3.5 fill-current" />{t('creation.open')}</Link>
          {work.hasCapability && work.allowDownload && <ReuseAction target={{ workId: work.id, versionId: work.defaultVersionId, title: work.title }} className="hero-reuse" />}
        </div>
      </div>
      {alternatives.length > 0 && <div className="hero-choices" role="group" aria-label={t('creation.spotlight')}>
        {[lead, ...alternatives].map(item => <button key={item.id} type="button" title={item.title} aria-label={item.title} aria-pressed={item.id === work.id} onClick={() => setSelected(item.id)}>
          <WorkCover kind={item.kind} title={item.title} cover={item.cover} src={item.coverUrl} className="size-full" />
        </button>)}
      </div>}
    </article>
    {second && <article className="hero-sample">
      {sample?.before && sample.after ? <Example key={second.id} sample={sample} compact /> : <WorkCover kind={second.kind} title={second.title} cover={second.cover} src={second.coverUrl} className="hero-image" eager />}
      <div className="sample-caption">
        <Link {...toWork(second)} className="min-w-0"><h2 className="truncate">{second.title}<ArrowUpRight aria-hidden="true" /></h2><span>{second.owner.displayName}</span></Link>
        {second.hasCapability && second.allowDownload && second.defaultVersionId
          ? <ReuseAction target={{ workId: second.id, versionId: second.defaultVersionId, title: second.title }} className="rounded-full" />
          : <Link {...toWork(second)} className="hero-open">{t('creation.open')}</Link>}
      </div>
    </article>}
  </section>
}
