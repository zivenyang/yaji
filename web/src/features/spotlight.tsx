import { Link } from '@tanstack/react-router'
import { ArrowUpRight, ChevronLeft, ChevronRight, Maximize2, Play, X } from 'lucide-react'
import { useRef, useState } from 'react'
import { WorkCover } from '@/components/work-cover'
import type { WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { ReuseAction } from './creation'
import { TicketFrame } from './preview-sample'
import { Example } from './showcase'
import { useFeedLinkState } from './work-sequence'
import './spotlight.css'

type Props = { work: WorkCard; choices: WorkCard[]; select: (version: string) => void; onOpen: () => void }

export function Spotlight({ work, choices, select, onOpen }: Props) {
  const { t } = useI18n()
  const index = choices.findIndex((item) => item.id === work.id)
  const change = (step: number) => select(choices[(index + step + choices.length) % choices.length].defaultVersionId!)
  return (
    <section className="spotlight" aria-label={t('creation.spotlight')}>
      <FeaturedWork key={work.defaultVersionId} work={work} onOpen={onOpen} />
      {choices.length > 1 && (
        <nav className="hero-choices" aria-label={t('creation.spotlight')}>
          <button type="button" aria-label={t('exhibit.prevWork')} onClick={() => change(-1)}>
            <ChevronLeft />
          </button>
          {choices.map((item) => (
            <button
              className="hero-stop"
              key={item.id}
              type="button"
              title={item.title}
              aria-label={item.title}
              aria-pressed={item.id === work.id}
              onClick={() => select(item.defaultVersionId!)}
            />
          ))}
          <button type="button" aria-label={t('exhibit.nextWork')} onClick={() => change(1)}>
            <ChevronRight />
          </button>
        </nav>
      )}
    </section>
  )
}

function FeaturedWork({ work, onOpen }: Pick<Props, 'work' | 'onOpen'>) {
  const { t } = useI18n()
  const state = useFeedLinkState()
  const [index, setIndex] = useState(0)
  const [playing, setPlaying] = useState(false)
  const stage = useRef<HTMLDivElement>(null)
  const versionId = work.defaultVersionId
  if (!versionId) return null
  const link = {
    to: '/works/$workId' as const,
    params: { workId: work.id },
    search: { version: versionId, example: index ? index + 1 : undefined },
    state,
    onClick: onOpen,
  }
  const playable = work.kind === 'site' && work.previewAvailable
  const sample = work.showcase?.examples?.length ? work.showcase : null
  const reuse = work.hasCapability && work.allowDownload && (
    <ReuseAction
      target={{ workId: work.id, versionId, title: work.title, exampleNumber: sample ? index + 1 : undefined }}
      className={playing ? 'live-reuse' : 'hero-reuse'}
    />
  )
  if (playing && playable)
    return (
      <article className="hero-work hero-live">
        <div className="min-h-0 bg-background" ref={stage}>
          <TicketFrame work={work} version={{ id: versionId }} />
        </div>
        <div className="live-actions">
          <Link {...link} title={t('experience.details')}>
            <span className="truncate">{work.title}</span>
            <ArrowUpRight aria-hidden="true" />
          </Link>
          {reuse}
          {document.fullscreenEnabled && (
            <button
              type="button"
              aria-label={t('preview.modal.fullscreen')}
              title={t('preview.modal.fullscreen')}
              onClick={() => void stage.current?.requestFullscreen().catch(() => stage.current?.focus())}
            >
              <Maximize2 />
            </button>
          )}
          <button type="button" title={t('experience.end')} onClick={() => setPlaying(false)}>
            <X aria-hidden="true" />
            <span className="max-[360px]:sr-only">{t('experience.end')}</span>
          </button>
        </div>
      </article>
    )
  return (
    <article className="hero-work" data-sample={!!sample}>
      <WorkCover work={work} className="hero-image" eager />
      <div className="hero-caption" aria-live="polite">
        <Link className="hero-byline" to="/users/$userId" params={{ userId: work.owner.id }} onClick={onOpen}>
          <span>{work.owner.displayName.slice(0, 1)}</span>
          <bdi>{work.owner.displayName}</bdi>
        </Link>
        <h2>
          <Link {...link}>{work.title}</Link>
        </h2>
        <p>{work.showcase?.headline || work.summary}</p>
        <div className="hero-actions">
          {playable ? (
            <button className="hero-open" type="button" onClick={() => setPlaying(true)}>
              <Play aria-hidden="true" className="size-3.5 fill-current" />
              {t('experience.try')}
            </button>
          ) : (
            <Link {...link} className="hero-open">
              <ArrowUpRight aria-hidden="true" className="size-4" />
              {t('creation.open')}
            </Link>
          )}
          {reuse}
        </div>
      </div>
      {sample && (
        <div className="hero-sample">
          <Example sample={sample} index={index} onSelect={setIndex} card={work} />
        </div>
      )}
    </article>
  )
}
