import { createContext, useContext, type ReactNode } from 'react'
import { Link, useRouterState } from '@tanstack/react-router'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { readFeedSnapshot } from '@/lib/feed-snapshot'
import { discoverySections, neighboringWorks } from '@/lib/discovery'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'

// A history entry holds a reference, never the cards or their private metadata.
// A shared URL, expired snapshot or account switch simply has no sequence.
type Sequence = { key: string; viewer: string | null; home: boolean; personal: boolean }
const FromFeed = createContext<Sequence | null>(null)

export function FeedSequence({ sequence, children }: { sequence: Sequence; children: ReactNode }) {
  return <FromFeed.Provider value={sequence}>{children}</FromFeed.Provider>
}

export function useFeedLinkState() {
  const sequence = useContext(FromFeed)
  return <T extends object>(state: T) => ({ ...state, yajiFromFeed: true, yajiSequence: sequence })
}

export function WorkSequence({ id }: { id: string }) {
  const { user } = useAuth()
  const { t } = useI18n()
  const source = useRouterState({ select: state => (state.location.state as { yajiSequence?: Sequence }).yajiSequence })
  if (!source || source.viewer !== (user?.id ?? null)) return null
  const snapshot = readFeedSnapshot(source.key)
  if (!snapshot) return null
  const { highlights, shelf, remaining } = source.home ? discoverySections(snapshot.items, source.personal ? snapshot.recommendations : undefined) : { highlights: [], shelf: [], remaining: snapshot.items }
  const adjacent = neighboringWorks([...highlights, ...shelf, ...remaining], id)
  if (!adjacent) return null
  return <nav className="work-sequence" aria-label={t('exhibit.explore')}>
    {adjacent.map((work, i) => {
      const Icon = i === 0 ? ChevronLeft : ChevronRight
      const label = t(i === 0 ? 'exhibit.prevWork' : 'exhibit.nextWork')
      return work ? <Link key={label} to="/works/$workId" params={{ workId: work.id }} search={shelf.some(item => item.recommendation && item.work.id === work.id) ? { version: work.defaultVersionId ?? undefined } : {}} state={state => state} replace title={work.title} aria-label={`${label} · ${work.title}`}><Icon /></Link>
        : <button type="button" disabled key={label} aria-label={label}><Icon /></button>
    })}
  </nav>
}
