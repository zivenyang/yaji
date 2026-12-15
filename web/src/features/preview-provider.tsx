import { createContext, lazy, Suspense, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { previewTargetFromSearch, withPreviewSearch, withoutPreviewSearch, type PreviewTarget } from '@/lib/preview-url'
import { LoadingBlock } from '@/components/async-state'

const PreviewDialog = lazy(() => import('./preview-dialog').then(module => ({ default: module.PreviewDialog })))

type PreviewContextValue = { openPreview: (workId: string, versionId?: string) => void }
const PreviewContext = createContext<PreviewContextValue | null>(null)

/** Global entry used by cards; the dialog owns data loading and keeps the current page mounted. */
export function usePreviewDialog(): PreviewContextValue | null {
  return useContext(PreviewContext)
}

export function PreviewDialogProvider({ children }: { children: ReactNode }) {
  const [target, setTarget] = useState<PreviewTarget | null>(() => typeof window === 'undefined' ? null : previewTargetFromSearch(window.location.search))
  const trigger = useRef<HTMLElement | null>(null)
  const restoreFocus = useCallback(() => {
    window.setTimeout(() => trigger.current?.focus({ preventScroll: true }), 0)
  }, [])
  const openPreview = useCallback((workId: string, versionId?: string) => {
    if (typeof document !== 'undefined') trigger.current = document.activeElement as HTMLElement | null
    const next = { workId, ...(versionId ? { versionId } : {}) }
    setTarget(next)
    if (typeof window === 'undefined') return
    const url = new URL(window.location.href)
    url.search = withPreviewSearch(url.search, next)
    window.history.pushState({ ...(window.history.state ?? {}), yajiPreview: true }, '', url)
  }, [])
  const close = useCallback(() => {
    setTarget(null)
    if (typeof window !== 'undefined') {
      const url = new URL(window.location.href)
      url.search = withoutPreviewSearch(url.search)
      window.history.replaceState({ ...(window.history.state ?? {}), yajiPreview: false }, '', url)
    }
    restoreFocus()
  }, [restoreFocus])
  useEffect(() => {
    const onPopState = () => {
      const next = previewTargetFromSearch(window.location.search)
      setTarget(next)
      if (!next) restoreFocus()
    }
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [restoreFocus])
  return <PreviewContext.Provider value={{ openPreview }}>
    {children}
    {target && <Suspense fallback={<LoadingBlock className="fixed bottom-20 left-1/2 z-50 -translate-x-1/2 bg-card" />}>
      <PreviewDialog key={`${target.workId}:${target.versionId ?? ''}`} target={target} onClose={close} />
    </Suspense>}
  </PreviewContext.Provider>
}

