import { Link } from '@tanstack/react-router'
import { ArrowUpRight, ChevronLeft, ChevronRight, Maximize2, Pause, Play, X } from 'lucide-react'
import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { WorkCover } from '@/components/work-cover'
import type { WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { TicketFrame } from './preview-sample'
import { Example } from './showcase'
import { useFeedLinkState } from './work-sequence'
import './spotlight.css'

type Props = {
  work: WorkCard
  choices: WorkCard[]
  select: (version: string) => void
  onOpen: (event: { currentTarget: HTMLElement }) => void
}

const rotationDelay = 6000
const reducedMotion = '(prefers-reduced-motion: reduce)'

function useRotation(version: WorkCard['defaultVersionId'], enabled: boolean, advance: () => void) {
  const region = useRef<HTMLElement>(null)
  const [autoplay, setAutoplay] = useState(() => !window.matchMedia(reducedMotion).matches)
  const [hovered, setHovered] = useState(false)
  const [keyboard, setKeyboard] = useState(false)
  const [visible, setVisible] = useState(() => !document.hidden)
  const [inView, setInView] = useState(true)
  const rotating = enabled && autoplay && !hovered && !keyboard && visible && inView

  useEffect(() => {
    const motion = window.matchMedia(reducedMotion)
    const updateMotion = () => setAutoplay(!motion.matches)
    const updateVisibility = () => setVisible(!document.hidden)
    motion.addEventListener('change', updateMotion)
    document.addEventListener('visibilitychange', updateVisibility)
    const observer =
      'IntersectionObserver' in window
        ? new IntersectionObserver(([entry]) => setInView(entry.intersectionRatio >= 0.5), { threshold: 0.5 })
        : null
    if (region.current) observer?.observe(region.current)
    return () => {
      motion.removeEventListener('change', updateMotion)
      document.removeEventListener('visibilitychange', updateVisibility)
      observer?.disconnect()
    }
  }, [])

  // Each selection and each resume gets a full reading interval. Feed refreshes
  // can replace the callback without restarting the clock or queuing a slide.
  const next = useEffectEvent(() => {
    // Changing the hero also swaps a tile in the grid. Keep that tile under the
    // visitor's pointer or keyboard focus and leave modal interactions alone.
    if (!rotating || document.hidden || document.querySelector('[role=dialog], [role=menu], .art-grid :focus-visible'))
      return
    if (window.matchMedia('(hover: hover)').matches && document.querySelector('.art-grid .art-tile:hover')) return
    advance()
  })
  useEffect(() => {
    if (!rotating) return
    const timer = window.setInterval(next, rotationDelay)
    return () => window.clearInterval(timer)
  }, [rotating, version])

  return { region, autoplay, setAutoplay, setHovered, setKeyboard, rotating }
}

export function Spotlight({ work, choices, select, onOpen }: Props) {
  const { t } = useI18n()
  const [liveVersion, setLiveVersion] = useState<string | null>(null)
  const playing = !!liveVersion && liveVersion === work.defaultVersionId
  const index = choices.findIndex((item) => item.id === work.id)
  const change = (step: number) => select(choices[(index + step + choices.length) % choices.length].defaultVersionId!)
  const showControls = choices.length > 1 && !playing
  const { region, autoplay, setAutoplay, setHovered, setKeyboard, rotating } = useRotation(
    work.defaultVersionId,
    showControls,
    () => change(1),
  )
  const toggleLabel = t(autoplay ? 'creation.pauseRotation' : 'creation.startRotation')
  return (
    <section
      className="spotlight"
      aria-label={t('creation.spotlight')}
      ref={region}
      onPointerEnter={() => setHovered(true)}
      onPointerLeave={() => setHovered(false)}
      onPointerCancel={() => setHovered(false)}
      onFocus={(event) => setKeyboard(event.target.matches(':focus-visible'))}
      onBlur={() => setKeyboard(false)}
    >
      <FeaturedWork
        key={work.defaultVersionId}
        work={work}
        onOpen={onOpen}
        playing={playing}
        onPlay={setLiveVersion}
        rotating={rotating}
      />
      {showControls && (
        <nav className="hero-choices" aria-label={t('creation.spotlight')}>
          <button
            type="button"
            className="hero-rotation"
            aria-label={toggleLabel}
            title={toggleLabel}
            onClick={() => setAutoplay(!autoplay)}
          >
            {autoplay ? <Pause aria-hidden="true" /> : <Play aria-hidden="true" />}
          </button>
          <button type="button" aria-label={t('exhibit.prevWork')} onClick={() => change(-1)}>
            <ChevronLeft />
          </button>
          <span className="hero-position">
            {index + 1} / {choices.length}
          </span>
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

function FeaturedWork({
  work,
  onOpen,
  playing,
  onPlay,
  rotating,
}: Pick<Props, 'work' | 'onOpen'> & {
  playing: boolean
  onPlay: (version: string | null) => void
  rotating: boolean
}) {
  const { t } = useI18n()
  const state = useFeedLinkState()
  const [index, setIndex] = useState(0)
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
  if (playing && playable)
    return (
      <article className="hero-work hero-live">
        <div className="min-h-0 bg-background" ref={stage}>
          <TicketFrame work={work} version={{ id: versionId }} />
        </div>
        <div className="live-actions">
          <Link {...link} id={`hero-title-${work.id}`} title={t('experience.details')}>
            <span className="truncate">{work.title}</span>
            <ArrowUpRight aria-hidden="true" />
          </Link>
          {document.fullscreenEnabled && (
            <button
              type="button"
              aria-label={t('view.fullscreen')}
              title={t('view.fullscreen')}
              onClick={() => void stage.current?.requestFullscreen().catch(() => stage.current?.focus())}
            >
              <Maximize2 />
            </button>
          )}
          <button type="button" title={t('experience.end')} onClick={() => onPlay(null)}>
            <X aria-hidden="true" />
            <span className="max-[360px]:sr-only">{t('experience.end')}</span>
          </button>
        </div>
      </article>
    )
  return (
    <article className="hero-work" data-sample={!!sample}>
      <WorkCover work={work} className="hero-image" eager />
      <div className="hero-caption" aria-live={rotating ? 'off' : 'polite'}>
        <Link className="hero-byline" to="/users/$userId" params={{ userId: work.owner.id }} onClick={onOpen}>
          <span>{work.owner.displayName.slice(0, 1)}</span>
          <bdi>{work.owner.displayName}</bdi>
        </Link>
        <h2>
          <Link {...link} id={`hero-title-${work.id}`}>
            {work.title}
          </Link>
        </h2>
        <p>{work.showcase?.headline || work.summary}</p>
        <div className="hero-actions">
          {playable ? (
            <button className="hero-open" type="button" onClick={() => onPlay(versionId)}>
              <Play aria-hidden="true" className="size-3.5 fill-current" />
              {t('experience.try')}
            </button>
          ) : (
            <Link {...link} id={`feature-${work.id}`} className="hero-open">
              <ArrowUpRight aria-hidden="true" className="size-4" />
              {t('creation.open')}
            </Link>
          )}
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
