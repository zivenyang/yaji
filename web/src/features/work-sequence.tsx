import { createContext, useContext, useEffect, useRef, type ReactNode } from 'react'
import { Link, useRouterState } from '@tanstack/react-router'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { readFeedSnapshot } from '@/lib/feed-snapshot'
import { discoverySections, sequenceWorks, workPosition } from '@/lib/discovery'
import { canPreviewCard } from '@/lib/experience'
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
export function useFeedSequence() {
  return useContext(FromFeed)
}
export function useFeedLinkState() {
  const sequence = useFeedSequence()
  return <T extends object>(state: T) => ({ ...state, yajiFromFeed: true, yajiSequence: sequence })
}

export function usePosition(source: Sequence | null | undefined, id: string, preview = false) {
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
  return workPosition(sequenceWorks(items, preview ? canPreviewCard : undefined), id)
}

// Leave forms, horizontal scrollers, nested dialogs and embedded works alone.
export function useWorkKeys(enabled: boolean, preview: boolean, move: (step: -1 | 1) => void) {
  useEffect(() => {
    if (!enabled) return
    function key(event: KeyboardEvent) {
      if (
        event.defaultPrevented ||
        event.repeat ||
        event.isComposing ||
        event.altKey ||
        event.ctrlKey ||
        event.metaKey ||
        event.shiftKey ||
        document.fullscreenElement
      )
        return
      if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
      const active = document.activeElement
      if (
        active?.closest(
          'input,textarea,select,[contenteditable=true],[role=slider],[role=tablist],[role=combobox],[role=listbox],[role=menu],.exp-table,pre,iframe',
        )
      )
        return
      const dialogs = document.querySelectorAll('[role=dialog][data-state=open],[role=alertdialog]')
      if (preview ? dialogs.length !== 1 || !dialogs[0].classList.contains('quick-dialog') : dialogs.length > 0) return
      event.preventDefault()
      move(event.key === 'ArrowLeft' ? -1 : 1)
    }
    document.addEventListener('keydown', key)
    return () => document.removeEventListener('keydown', key)
  }, [enabled, preview, move])
}

export function WorkSequence({ id }: { id: string }) {
  const { t } = useI18n()
  const source = useRouterState({
    select: (state) => (state.location.state as { yajiSequence?: Sequence }).yajiSequence,
  })
  const position = usePosition(source, id)
  const nav = useRef<HTMLElement>(null)
  useWorkKeys(!!position, false, (step) =>
    nav.current?.querySelector<HTMLAnchorElement>(`a[data-step="${step}"]`)?.click(),
  )
  if (!position) return null
  return (
    <nav className="work-sequence" aria-label={t('exhibit.explore')} ref={nav}>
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
