import { WorkSequence } from './work-sequence'
import { BackToFeed } from './back-to-feed'
import { PublishAction } from './creation'
import { Link, Outlet, useMatch, useNavigate, useRouterState } from '@tanstack/react-router'
import { Bell, Bookmark, Check, CircleUserRound, Compass, FolderKanban, Languages, LogOut, Moon, Plug, Search, ShieldCheck, Sun, Users } from 'lucide-react'
import { lazy, Suspense, useState, type FormEvent } from 'react'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Separator } from '@/components/ui/separator'
import { Note } from '@/components/review-ui'
import { toApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { useAuth } from '@/lib/auth'
import { languages, languageNames } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { useTheme } from '@/lib/theme-context'
import { useNotificationBadge, NotificationBadgeProvider } from '@/lib/notification-badge'
import { cn } from '@/lib/utils'

const AuthDialog = lazy(() => import('./auth-dialog').then(module => ({ default: module.AuthDialog })))
const AccountIdentitiesDialog = lazy(() => import('./account-identities').then(module => ({ default: module.AccountIdentitiesDialog })))

function GuestPreferences() {
  const { language, setLanguage, t } = useI18n()
  const { theme, toggleTheme } = useTheme()
  return <DropdownMenu>
    <DropdownMenuTrigger asChild>
      <Button type="button" size="sm" variant="ghost" className="gap-1 px-1.5 sm:px-2 guest-preferences" aria-label={t('language.menuLabel', { language: languageNames[language] })} title={t('language.switchHint')}>
        <Languages aria-hidden="true" />
        <span className="hidden text-xs font-medium sm:inline">{language === 'zh-CN' ? '中文' : 'EN'}</span>
      </Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="end" className="min-w-36">
      <DropdownMenuLabel>{t('language.label')}</DropdownMenuLabel>
      <DropdownMenuGroup>
        {languages.map(value => <DropdownMenuItem key={value} onSelect={() => setLanguage(value)}>
          <span>{languageNames[value]}</span>
          {language === value ? <Check data-icon="inline-end" className="ml-auto" aria-hidden="true" /> : null}
        </DropdownMenuItem>)}
      </DropdownMenuGroup>
      <DropdownMenuSeparator />
      <DropdownMenuItem onSelect={toggleTheme}>
        {theme === 'dark' ? <Sun aria-hidden="true" /> : <Moon aria-hidden="true" />}
        {t(theme === 'dark' ? 'theme.switchToLight' : 'theme.switchToDark')}
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
}

/** Sun in dark mode / Moon in light mode; the label describes the action. */
function ThemeToggle() {
  const { theme, toggleTheme } = useTheme()
  const { t } = useI18n()
  const label = theme === 'dark' ? t('theme.switchToLight') : t('theme.switchToDark')
  return <Button type="button" size="icon" variant="ghost" aria-label={label} title={label} onClick={toggleTheme}>
    {theme === 'dark' ? <Sun aria-hidden="true" /> : <Moon aria-hidden="true" />}
  </Button>
}

export function AppShell() {
  const { user, openLogin, loginOpen, sessionError, sessionExpired, clearExpired, refreshSession } = useAuth()
  const { t, language } = useI18n()
  const location = useRouterState({ select: state => state.location })
  const inWork = useMatch({ from: '/works/$workId', shouldThrow: false, select: match => match.params.workId })
  const onBrowse = location.pathname === '/' && location.search.view !== 'saved'
  const query = location.pathname === '/' && typeof location.search.q === 'string' ? location.search.q : ''

  return <NotificationBadgeProvider><div className={cn('yaji-shell', !!inWork && 'work-shell')}>
    <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-background focus:p-3">{t('app.skipToContent')}</a>
    {!inWork && <MainNavigation />}
    <header className="site-header">
      <div className="site-header-inner">
        {inWork ? <BackToFeed /> : <Link to="/" search={{}} aria-label={t('app.homeLabel')} className="flex shrink-0 items-center gap-2 text-[var(--yaji-signature)]">
          <Mark className="size-7 md:hidden" />
          <span className="font-[family-name:var(--yaji-serif)] text-[23px] font-bold tracking-wider max-[410px]:hidden">{t('app.name')}</span>
        </Link>}
        {inWork && <WorkSequence id={inWork} />}
        <GlobalSearch key={query} query={query} keepFilters={onBrowse} />
        {!user && <GuestPreferences />}
        {!inWork && <PublishAction />}
        <AccountMenu />
      </div>
    </header>
    <div className="site-content">
      <div className="min-w-0">
        {sessionExpired ? <div className="mb-4"><Note title={t('session.expiredTitle')} destructive>{t('session.expiredDetail')}<Button type="button" size="sm" className="ml-2" onClick={openLogin}>{t('session.relogin')}</Button><Button type="button" size="sm" variant="ghost" onClick={clearExpired}>{t('session.dismiss')}</Button></Note></div> : null}
        {sessionError ? <div className="mb-4"><Note title={t('session.errorTitle')} destructive>{localizeApiErrorMessage(sessionError, language)}<Button type="button" size="sm" variant="outline" className="ml-2" onClick={() => void refreshSession()}>{t('session.retry')}</Button></Note></div> : null}
        <main id="main" tabIndex={-1} className="min-w-0"><Outlet /></main>
        {location.pathname !== '/' && !location.pathname.startsWith('/works/') && !location.pathname.startsWith('/users/') && !location.pathname.startsWith('/studio') ? <footer className="mt-8 text-xs text-muted-foreground"><Separator className="mb-4" /><p>{t('app.footer')}</p></footer> : null}
      </div>
    </div>
    {loginOpen && <Suspense fallback={null}><AuthDialog /></Suspense>}
  </div></NotificationBadgeProvider>
}

function GlobalSearch({ query, keepFilters }: { query: string; keepFilters: boolean }) {
  const { t } = useI18n()
  const [value, setValue] = useState(query)
  const navigate = useNavigate()
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const next = value.trim()
    setValue(next)
    void navigate({ to: '/', search: previous => ({ ...(keepFilters ? previous : {}), q: next || undefined }) })
  }
  return <form role="search" onSubmit={submit} className="site-search">
    <button type="submit" aria-label={t('search.submit')} title={t('search.title')}><Search className="size-4" aria-hidden="true" /></button>
    <input type="search" aria-label={t('search.label')} placeholder={t('exhibit.search')} maxLength={100} value={value} onChange={event => setValue(event.target.value)} />
  </form>
}

function Mark({ className }: { className: string }) {
  return <svg aria-hidden="true" focusable="false" viewBox="0 0 120 120" className={cn('fill-current', className)}><use href="/brand/mark-small.svg#artwork" /></svg>
}

function MainNavigation() {
  const { user } = useAuth()
  const { t } = useI18n()
  const { pathname, search } = useRouterState({ select: state => state.location })
  const { unreadCount } = useNotificationBadge()
  const home = pathname === '/'
  const items = [
    { to: '/', search: {}, icon: Compass, name: t('nav.discover'), active: home && !search.view },
    { to: '/', search: { view: 'following' }, icon: Users, name: t('nav.following'), active: home && search.view === 'following' },
    { to: '/', search: { view: 'saved' }, icon: Bookmark, name: t('nav.saved'), active: home && search.view === 'saved' },
    { to: '/notifications', icon: Bell, name: t('nav.notifications'), active: pathname.startsWith('/notifications') },
    { to: '/studio', icon: CircleUserRound, name: t('nav.studio'), active: pathname.startsWith('/studio') },
    { to: '/connect', icon: Plug, name: t('nav.connect'), active: pathname === '/connect' },
  ] as const
  return <nav className="site-nav" aria-label={t('nav.primary')}>
    <Link className="rail-mark" to="/" search={{}} aria-label={t('app.homeLabel')}><Mark className="size-9" /></Link>
    {items.map(({ to, icon: Icon, name, active, ...item }) => <Link key={name} to={to} search={'search' in item ? item.search : {}} className={cn('rail-link',active && 'is-active')} activeOptions={{exact:true,includeSearch:true}} title={name}
      aria-label={to === '/notifications' && unreadCount > 0 ? t('nav.notificationsWithUnread', { count: unreadCount }) : name}>
      <Icon aria-hidden="true" />
      <span>{name}</span>
      {to === '/notifications' && unreadCount > 0 && <b aria-hidden="true">{unreadCount > 99 ? '99+' : unreadCount}</b>}
    </Link>)}
    <div className="mt-auto hidden flex-col items-center gap-1 md:flex">
      {user?.role === 'admin' && <Link to="/admin" title={t('nav.adminConsole')} aria-label={t('nav.adminConsole')} className="rail-link"><ShieldCheck aria-hidden="true" /></Link>}
      <ThemeToggle />
    </div>
  </nav>
}

function AccountMenu() {
  const { status, user, openLogin, logout } = useAuth()
  const { language, setLanguage, t } = useI18n()
  const { theme, toggleTheme } = useTheme()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [accountOpen, setAccountOpen] = useState(false)
  if (status === 'loading') return <Button type="button" size="sm" variant="ghost" disabled>{t('account.loading')}</Button>
  if (!user) return <Button type="button" size="sm" className="rounded-full bg-[var(--focus-color)] px-4 text-[var(--on-focus)] hover:bg-[var(--focus-color)]/90" onClick={openLogin}>{t('common.login')}</Button>
  async function doLogout() {
    if (pending) return
    setPending(true)
    setError(null)
    try {
      await logout()
    } catch (cause) {
      setError(localizeApiErrorMessage(toApiError(cause), language))
    } finally {
      setPending(false)
    }
  }
  const role = user.role === 'admin' ? t('account.role.admin') : t('account.role.member')
  return <DropdownMenu>
    <DropdownMenuTrigger asChild>
      <Button type="button" size="icon-lg" variant="ghost" aria-label={t('account.menuLabel', { name: user.displayName, role })} title={t('account.menuLabel', { name: user.displayName, role })} className="group/button rounded-full p-0.5 data-[state=open]:bg-accent">
        <Avatar size="sm" className="size-9 shadow-sm ring-2 ring-foreground/25 transition-[box-shadow,background-color] group-hover/button:ring-foreground/40 group-data-[state=open]/button:ring-foreground/45">
          <AvatarFallback className="bg-secondary text-[13px] font-semibold text-secondary-foreground">{user.displayName.slice(0, 1)}</AvatarFallback>
        </Avatar>
      </Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="end" className="min-w-48">
      <DropdownMenuLabel>{user.displayName} · {role}</DropdownMenuLabel>
      <DropdownMenuSeparator />
      <DropdownMenuGroup>
        <DropdownMenuItem asChild><Link to="/studio" search={{}}><FolderKanban aria-hidden="true" />{t('nav.workspace')}</Link></DropdownMenuItem>
        {user.role === 'admin' ? <DropdownMenuItem asChild><Link to="/admin"><ShieldCheck aria-hidden="true" />{t('nav.adminConsole')}</Link></DropdownMenuItem> : null}
        <DropdownMenuItem onSelect={event => { event.preventDefault(); setAccountOpen(true) }}><ShieldCheck aria-hidden="true" />{t('account.identities.menu')}</DropdownMenuItem>
      </DropdownMenuGroup>
      <DropdownMenuSeparator />
      <DropdownMenuLabel>{t('language.label')}</DropdownMenuLabel>
      <DropdownMenuGroup>
        {languages.map(value => <DropdownMenuCheckboxItem key={value} checked={language === value} onSelect={event => event.preventDefault()} onCheckedChange={() => setLanguage(value)}>{languageNames[value]}</DropdownMenuCheckboxItem>)}
      </DropdownMenuGroup>
      <DropdownMenuGroup>
        <DropdownMenuItem onSelect={event => { event.preventDefault(); toggleTheme() }}>
          {theme === 'dark' ? <Sun aria-hidden="true" /> : <Moon aria-hidden="true" />}
          {theme === 'dark' ? t('theme.switchToLight') : t('theme.switchToDark')}
        </DropdownMenuItem>
      </DropdownMenuGroup>
      <DropdownMenuSeparator />
      <DropdownMenuGroup><DropdownMenuItem disabled={pending} onSelect={event => { event.preventDefault(); void doLogout() }}><LogOut aria-hidden="true" />{pending ? t('account.logoutPending') : t('account.logout')}</DropdownMenuItem></DropdownMenuGroup>
      {error ? <p role="alert" className="px-2 py-1 text-xs text-destructive wrap-break-word">{error}</p> : null}
    </DropdownMenuContent>
    {accountOpen && <Suspense fallback={null}><AccountIdentitiesDialog open onOpenChange={setAccountOpen} /></Suspense>}
  </DropdownMenu>
}
