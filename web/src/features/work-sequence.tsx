import { createContext, useContext, useEffect, useEffectEvent, useRef, type ReactNode } from 'react'
import { Link, useRouterState } from '@tanstack/react-router'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { readFeedSnapshot } from '@/lib/feed-snapshot'
import { discoverySections, sequenceWorks, workPosition } from '@/lib/discovery'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'

// Keep cards and private bookmark data in memory. History only identifies the
// feed, its ordering and the displayed feature, scoped to the current viewer.
export type Sequence = {
  key: string
  viewer: string | null
  home: boolean
  personal: boolean
  featuredVersion?: string
}
const FromFeed = createContext<Sequence | null>(null)
export function FeedSequence({ sequence, children }: { sequence: Sequence | null; children: ReactNode }) {
  return <FromFeed.Provider value={sequence}>{children}</FromFeed.Provider>
}
export function useFeedLinkState() {
  const sequence = useContext(FromFeed)
  return <T extends object>(state: T) => ({ ...state, yajiFromFeed: true, yajiSequence: sequence })
}

function usePosition(source: Sequence | null | undefined, id: string) {
  const { user } = useAuth()
  if (!source || source.viewer !== (user?.id ?? null)) return null
  const snapshot = readFeedSnapshot(source.key)
  if (!snapshot) return null
  let items = snapshot.items
  if (source.home) {
    const { current, cards } = discoverySections(
      items,
      source.personal ? snapshot.recommendations : [],
      source.featuredVersion,
    )
    items = current ? [current, ...cards] : cards
  }
  return workPosition(sequenceWorks(items), id)
}

// Do not take gestures away from an embedded work, a scrolling table or a dialog.
const editing =
  'input,textarea,select,[contenteditable=true],[role=slider],[role=tablist],[role=combobox],[role=listbox],[role=menu],.exp-table,.exp-files,pre,iframe'
const blocked = () =>
  document.fullscreenElement || document.querySelector('[role=dialog],[role=alertdialog],[role=menu],[role=listbox]')

export function WorkSequence({ id }: { id: string }) {
  const { t } = useI18n()
  const source = useRouterState({
    select: (state) => (state.location.state as { yajiSequence?: Sequence }).yajiSequence,
  })
  const position = usePosition(source, id)
  const nav = useRef<HTMLElement>(null)
  const move = useEffectEvent((step: -1 | 1) => {
    const link = nav.current?.querySelector<HTMLAnchorElement>(`a[data-step="${step}"]`)
    if (link) {
      link.focus({ preventScroll: true })
      link.click()
    }
  })
  const enabled = !!position
  useEffect(() => {
    if (!enabled) return
    let touch: Touch | undefined
    function key(event: KeyboardEvent) {
      if (
        event.defaultPrevented ||
        event.repeat ||
        event.isComposing ||
        event.altKey ||
        event.ctrlKey ||
        event.metaKey ||
        event.shiftKey ||
        blocked() ||
        document.activeElement?.closest(editing)
      )
        return
      if (event.key === 'Escape') {
        nav.current?.closest('header')?.querySelector<HTMLAnchorElement>('[data-back-to-feed]')?.click()
        return
      }
      if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
      event.preventDefault()
      move(event.key === 'ArrowLeft' ? -1 : 1)
    }
    function start(event: TouchEvent) {
      touch = undefined
      const target = event.target
      if (
        event.touches.length !== 1 ||
        blocked() ||
        !(target instanceof Element) ||
        !target.closest('.work-layout') ||
        target.closest(`${editing},a,button,summary,.exp-bar,.exp-scroll,[role=button]`)
      )
        return
      touch = event.touches[0]
    }
    function end(event: TouchEvent) {
      const initial = touch
      touch = undefined
      const last = event.changedTouches[0]
      if (
        !initial ||
        !last ||
        last.identifier !== initial.identifier ||
        event.touches.length ||
        blocked() ||
        window.getSelection()?.toString()
      )
        return
      const x = last.clientX - initial.clientX,
        y = last.clientY - initial.clientY
      if (Math.abs(x) > 70 && Math.abs(x) > Math.abs(y) * 2) move(x > 0 ? -1 : 1)
    }
    const controller = new AbortController()
    const { signal } = controller
    document.addEventListener('keydown', key, { signal })
    document.addEventListener('touchstart', start, { signal, passive: true })
    document.addEventListener('touchend', end, { signal, passive: true })
    document.addEventListener(
      'touchcancel',
      () => {
        touch = undefined
      },
      { signal, passive: true },
    )
    return () => controller.abort()
  }, [enabled, id])
  if (!position) return null
  return (
    <nav className="work-sequence" aria-label={t('exhibit.explore')} ref={nav}>
      <span aria-live="polite">
        {position.index + 1} / {position.total}
      </span>
      {[position.previous, position.next].map((work, i) => {
        const Icon = i === 0 ? ChevronLeft : ChevronRight
        const label = t(i === 0 ? 'exhibit.prevWork' : 'exhibit.nextWork')
        return work ? (
          <Link
            key={label}
            to="/works/$workId"
            params={{ workId: work.id }}
            search={{ version: work.defaultVersionId ?? undefined }}
            data-step={i ? 1 : -1}
            state={(state) => state}
            replace
            title={work.title}
            aria-keyshortcuts={i ? 'ArrowRight' : 'ArrowLeft'}
            aria-label={`${label} · ${work.title}`}
          >
            <Icon />
          </Link>
        ) : (
          <button key={label} type="button" disabled aria-label={label}>
            <Icon />
          </button>
        )
      })}
    </nav>
  )
}
