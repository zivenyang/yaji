import {
  createContext,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { previewTargetFromSearch, withPreviewSearch, withoutPreviewSearch, type PreviewTarget } from '@/lib/preview-url'
import { LoadingBlock } from '@/components/async-state'
import { FeedSequence, type Sequence } from './work-sequence'

const PreviewDialog = lazy(() => import('./preview-dialog').then((module) => ({ default: module.PreviewDialog })))
type PreviewContextValue = { openPreview: (workId: string, versionId?: string, source?: Sequence | null) => void }
const PreviewContext = createContext<PreviewContextValue | null>(null)
export function usePreviewDialog() {
  return useContext(PreviewContext)
}

function locationTarget() {
  if (typeof window === 'undefined') return null
  const target = previewTargetFromSearch(window.location.search)
  return target && { ...target, source: window.history.state?.yajiPreviewSource as Sequence | undefined }
}

export function PreviewDialogProvider({ children }: { children: ReactNode }) {
  const [target, setTarget] = useState(locationTarget)
  const trigger = useRef<HTMLElement | null>(null)
  const restoreFocus = useCallback(() => {
    const node = trigger.current
    window.setTimeout(() => node?.focus({ preventScroll: true }), 0)
  }, [])
  const openPreview = useCallback((workId: string, versionId?: string, source?: Sequence | null) => {
    trigger.current = document.activeElement as HTMLElement | null
    const url = new URL(window.location.href)
    url.search = withPreviewSearch(url.search, { workId, versionId })
    window.history.pushState({ ...window.history.state, yajiPreview: true, yajiPreviewSource: source }, '', url)
    setTarget(locationTarget())
  }, [])
  // A whole viewing session owns one entry. Back closes the viewer, forward
  // reopens the most recent work without replaying all the intermediate ones.
  function change(next: PreviewTarget) {
    const url = new URL(window.location.href)
    url.search = withPreviewSearch(url.search, next)
    window.history.replaceState(window.history.state, '', url)
    setTarget(locationTarget())
  }
  function leave() {
    trigger.current = null
    setTarget(null)
    const url = new URL(window.location.href)
    url.search = withoutPreviewSearch(url.search)
    const { yajiPreview, yajiPreviewSource, ...rest } = window.history.state ?? {}
    window.history.replaceState(rest, '', url)
  }
  function close() {
    if (window.history.state?.yajiPreview) {
      window.history.back()
      return
    }
    restoreFocus()
    leave()
  }
  useEffect(() => {
    const onPopState = () => {
      const next = locationTarget()
      setTarget(next)
      if (!next && trigger.current) {
        restoreFocus()
        trigger.current = null
      }
    }
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [restoreFocus])
  return (
    <PreviewContext.Provider value={{ openPreview }}>
      {children}
      {target && (
        <Suspense fallback={<LoadingBlock className="fixed bottom-20 left-1/2 z-50 -translate-x-1/2 bg-card" />}>
          <FeedSequence sequence={target.source ?? null}>
            <PreviewDialog target={target} onChange={change} onClose={close} onNavigate={leave} />
          </FeedSequence>
        </Suspense>
      )}
    </PreviewContext.Provider>
  )
}
