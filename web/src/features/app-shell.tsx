import { WorkSequence } from './work-sequence'
import { BackToFeed } from './back-to-feed'
import { PublishAction } from './creation'
import { Link, Outlet, useMatch, useNavigate, useRouterState } from '@tanstack/react-router'
import { Search } from 'lucide-react'
import { MainNavigation, NavigationDrawer, Wordmark } from './navigation'
import { lazy, Suspense, useState, useSyncExternalStore, type FormEvent, type ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'
import { Note } from '@/components/review-ui'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { NotificationBadgeProvider } from '@/lib/notification-badge'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { publicCreationMode } from '@/lib/discovery'
import { cn } from '@/lib/utils'

const AuthDialog = lazy(() => import('./auth-dialog').then((module) => ({ default: module.AuthDialog })))

function subscribeToScroll(notify: () => void) {
  window.addEventListener('scroll', notify, { passive: true })
  return () => window.removeEventListener('scroll', notify)
}

function SiteHeader({ clearAtTop, children }: { clearAtTop: boolean; children: ReactNode }) {
  // Read the actual page position, including when the router restores a feed.
  const transparent = useSyncExternalStore(subscribeToScroll, () => clearAtTop && window.scrollY <= 0)
  return (
    <header className="site-header" data-transparent={transparent}>
      {children}
    </header>
  )
}

export function AppShell() {
  const [expanded, setExpanded] = useState(false)
  const { openLogin, loginOpen, sessionError, sessionExpired, clearExpired, refreshSession } = useAuth()
  const { t, language } = useI18n()
  const location = useRouterState({ select: (state) => state.location })
  const inWork = useMatch({ from: '/works/$workId', shouldThrow: false, select: (match) => match.params.workId })
  const onBrowse = location.pathname === '/' && location.search.view !== 'saved'
  const query = location.pathname === '/' && typeof location.search.q === 'string' ? location.search.q : ''

  return (
    <NotificationBadgeProvider>
      <div className={cn('yaji-shell', !!inWork && 'work-shell')}>
        <a
          href="#main"
          className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-background focus:p-3"
        >
          {t('app.skipToContent')}
        </a>
        {!inWork && <MainNavigation expanded={expanded} toggle={() => setExpanded((value) => !value)} />}
        <SiteHeader clearAtTop={location.pathname === '/' || !!inWork}>
          <div className="site-header-inner">
            {inWork ? (
              <BackToFeed />
            ) : (
              <>
                <NavigationDrawer />
                <Link to="/" search={{}} aria-label={t('app.homeLabel')} className="site-home">
                  <Wordmark />
                </Link>
              </>
            )}
            {inWork && <WorkSequence id={inWork} />}
            <GlobalSearch key={query} query={query} keepFilters={onBrowse} mode={onBrowse ? publicCreationMode(location.search) : undefined} />
            {inWork ? <NavigationDrawer compact /> : <PublishAction />}
          </div>
        </SiteHeader>
        <div className="site-content">
          <div className="min-w-0">
            {sessionExpired ? (
              <div className="mb-4">
                <Note title={t('session.expiredTitle')} destructive>
                  {t('session.expiredDetail')}
                  <Button type="button" size="sm" className="ml-2" onClick={openLogin}>
                    {t('session.relogin')}
                  </Button>
                  <Button type="button" size="sm" variant="ghost" onClick={clearExpired}>
                    {t('session.dismiss')}
                  </Button>
                </Note>
              </div>
            ) : null}
            {sessionError ? (
              <div className="mb-4">
                <Note title={t('session.errorTitle')} destructive>
                  {localizeApiErrorMessage(sessionError, language)}
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    className="ml-2"
                    onClick={() => void refreshSession()}
                  >
                    {t('session.retry')}
                  </Button>
                </Note>
              </div>
            ) : null}
            <main id="main" tabIndex={-1} className="min-w-0">
              <Outlet />
            </main>
            {location.pathname !== '/' &&
            !location.pathname.startsWith('/works/') &&
            !location.pathname.startsWith('/users/') &&
            !location.pathname.startsWith('/studio') ? (
              <footer className="mt-8 text-xs text-muted-foreground">
                <Separator className="mb-4" />
                <p>{t('app.footer')}</p>
              </footer>
            ) : null}
          </div>
        </div>
        {loginOpen && (
          <Suspense fallback={null}>
            <AuthDialog />
          </Suspense>
        )}
      </div>
    </NotificationBadgeProvider>
  )
}

function GlobalSearch({ query, keepFilters, mode }: { query: string; keepFilters: boolean; mode?: 'result' | 'method' }) {
  const { t } = useI18n()
  const [value, setValue] = useState(query)
  const navigate = useNavigate()
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const next = value.trim()
    setValue(next)
    void navigate({ to: '/', search: (previous) => ({ ...(keepFilters ? previous : {}), q: next || undefined }) })
  }
  return (
    <form role="search" onSubmit={submit} className="site-search">
      <button type="submit" aria-label={t('search.submit')} title={t('search.title')}>
        <Search className="size-4" aria-hidden="true" />
      </button>
      <input
        type="search"
        aria-label={t('search.label')}
        placeholder={t(mode === 'method' ? 'browse.search.method' : mode === 'result' ? 'browse.search.result' : 'exhibit.search')}
        maxLength={100}
        value={value}
        onChange={(event) => setValue(event.target.value)}
      />
    </form>
  )
}
