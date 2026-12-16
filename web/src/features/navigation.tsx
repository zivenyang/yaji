import { Link, useRouterState } from '@tanstack/react-router'
import {
  Bell,
  Bookmark,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleUserRound,
  Compass,
  FolderKanban,
  Languages,
  Loader2,
  LogIn,
  LogOut,
  Moon,
  Plug,
  ShieldCheck,
  Sun,
  Users,
} from 'lucide-react'
import { lazy, Suspense, useState } from 'react'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Sheet, SheetContent, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { toApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { useAuth } from '@/lib/auth'
import { isLanguage, languages, languageNames } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { useNotificationBadge } from '@/lib/notification-badge'
import { useTheme } from '@/lib/theme-context'
import { cn } from '@/lib/utils'
import './navigation.css'

const AccountIdentitiesDialog = lazy(() =>
  import('./account-identities').then((module) => ({ default: module.AccountIdentitiesDialog })),
)

function Flower({ small = false }: { small?: boolean }) {
  return (
    <svg aria-hidden="true" className={small ? 'size-7' : 'size-9'} viewBox="0 0 120 120" fill="currentColor">
      <use href={`/brand/mark-${small ? 'small' : 'compact'}.svg#artwork`} />
    </svg>
  )
}

export function Wordmark() {
  const { language } = useI18n()
  const zh = language === 'zh-CN'
  return (
    <svg aria-hidden="true" className="brand-wordmark" viewBox={`142 0 ${zh ? 180 : 206} 120`} fill="currentColor">
      <use href={`/brand/yaji-${zh ? 'zh' : 'en'}.svg#wordmark`} />
    </svg>
  )
}

export function MainNavigation({ expanded, toggle }: { expanded: boolean; toggle: () => void }) {
  const { t } = useI18n()
  const action = t(expanded ? 'nav.collapseSidebar' : 'nav.expandSidebar')
  return (
    <nav className="site-nav" aria-label={t('nav.primary')} data-expanded={expanded}>
      <button
        type="button"
        className="rail-mark"
        title={action}
        aria-label={action}
        aria-expanded={expanded}
        aria-controls="site-navigation"
        onClick={toggle}
      >
        <Flower />
        {expanded ? (
          <>
            <Wordmark />
            <ChevronLeft className="ml-auto size-4" aria-hidden="true" />
          </>
        ) : (
          <ChevronRight className="rail-hint" aria-hidden="true" />
        )}
      </button>
      <div className="rail-content" id="site-navigation">
        <NavigationLinks />
        <NavigationTools />
      </div>
    </nav>
  )
}

// Narrow screens keep the bottom shortcuts. The immersive work page has no permanent rail.
export function NavigationDrawer({ compact = false }: { compact?: boolean }) {
  const [open, setOpen] = useState(false)
  const { t } = useI18n()
  const close = () => setOpen(false)
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger asChild>
        <button className="nav-trigger" type="button" aria-label={t('nav.openNav')} title={t('nav.openNav')}>
          <Flower small />
          {!compact && (
            <>
              <Wordmark />
              <ChevronDown className="size-3.5" aria-hidden="true" />
            </>
          )}
        </button>
      </SheetTrigger>
      <SheetContent side="left" className="nav-drawer" aria-describedby={undefined}>
        <SheetTitle className="sr-only">{t('app.navTitle')}</SheetTitle>
        <Link className="drawer-home" to="/" search={{}} aria-label={t('app.homeLabel')} onClick={close}>
          <Flower />
          <Wordmark />
        </Link>
        <nav className="rail-content" aria-label={t('nav.primary')}>
          <NavigationLinks onNavigate={close} />
          <NavigationTools onNavigate={close} />
        </nav>
      </SheetContent>
    </Sheet>
  )
}

type NavigationProps = { onNavigate?: () => void }

function NavigationLinks({ onNavigate }: NavigationProps) {
  const { t } = useI18n()
  const { pathname, search } = useRouterState({ select: (state) => state.location })
  const { unreadCount } = useNotificationBadge()
  const home = pathname === '/'
  const items = [
    { to: '/', search: {}, icon: Compass, name: t('nav.discover'), active: home && !search.view },
    {
      to: '/',
      search: { view: 'following' },
      icon: Users,
      name: t('nav.following'),
      active: home && search.view === 'following',
    },
    {
      to: '/',
      search: { view: 'saved' },
      icon: Bookmark,
      name: t('nav.saved'),
      active: home && search.view === 'saved',
    },
    {
      to: '/notifications',
      icon: Bell,
      name: t('nav.notifications'),
      short: t('nav.inboxShort'),
      active: pathname.startsWith('/notifications'),
    },
    {
      to: '/studio',
      icon: CircleUserRound,
      name: t('nav.studio'),
      short: t('nav.studioShort'),
      active: pathname.startsWith('/studio'),
    },
    { to: '/connect', icon: Plug, name: t('nav.connect'), short: 'Agent', active: pathname === '/connect' },
  ] as const
  return (
    <div className="rail-links">
      {items.map(({ to, icon: Icon, name, active, ...item }) => (
        <Link
          key={name}
          to={to}
          onClick={onNavigate}
          search={'search' in item ? item.search : {}}
          className={cn('rail-link', active && 'is-active')}
          activeOptions={{ exact: true, includeSearch: true, explicitUndefined: true }}
          aria-current={active ? 'page' : undefined}
          aria-label={
            to === '/notifications' && unreadCount > 0 ? t('nav.notificationsWithUnread', { count: unreadCount }) : name
          }
        >
          <Icon aria-hidden="true" />
          <span className="rail-label">{name}</span>
          {'short' in item && <span className="rail-short">{item.short}</span>}
          {to === '/notifications' && unreadCount > 0 && (
            <b aria-hidden="true">{unreadCount > 99 ? '99+' : unreadCount}</b>
          )}
        </Link>
      ))}
    </div>
  )
}

function NavigationTools({ onNavigate }: NavigationProps) {
  const { user } = useAuth()
  const { t } = useI18n()
  const { theme, toggleTheme } = useTheme()
  const label = t(theme === 'dark' ? 'theme.switchToLight' : 'theme.switchToDark')
  return (
    <div className="rail-tools">
      {user?.role === 'admin' && (
        <Link to="/admin" aria-label={t('nav.adminConsole')} className="rail-link" onClick={onNavigate}>
          <ShieldCheck aria-hidden="true" />
          <span className="rail-label">{t('nav.adminConsole')}</span>
        </Link>
      )}
      <button type="button" className="rail-link" aria-label={label} onClick={toggleTheme}>
        {theme === 'dark' ? <Sun aria-hidden="true" /> : <Moon aria-hidden="true" />}
        <span className="rail-label">{label}</span>
      </button>
      <LanguageMenu />
      <AccountMenu onNavigate={onNavigate} />
    </div>
  )
}

function LanguageMenu() {
  const { language, setLanguage, t } = useI18n()
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          className="rail-link"
          aria-label={t('language.menuLabel', { language: languageNames[language] })}
        >
          <Languages aria-hidden="true" />
          <span className="rail-label">{languageNames[language]}</span>
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" side="top" className="min-w-40" collisionPadding={8}>
        <DropdownMenuLabel>{t('language.label')}</DropdownMenuLabel>
        <DropdownMenuRadioGroup
          value={language}
          onValueChange={(value) => {
            if (isLanguage(value)) setLanguage(value)
          }}
        >
          {languages.map((value) => (
            <DropdownMenuRadioItem key={value} value={value}>
              {languageNames[value]}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function AccountMenu({ onNavigate }: NavigationProps) {
  const { status, user, openLogin, logout } = useAuth()
  const { language, t } = useI18n()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [accountOpen, setAccountOpen] = useState(false)
  if (status === 'loading')
    return (
      <button className="rail-link" type="button" disabled aria-label={t('account.loading')}>
        <Loader2 className="animate-spin" aria-hidden="true" />
        <span className="rail-label">{t('account.loading')}</span>
      </button>
    )
  if (!user)
    return (
      <button
        type="button"
        className="rail-link rail-login"
        aria-label={t('common.login')}
        onClick={() => {
          onNavigate?.()
          openLogin()
        }}
      >
        <LogIn aria-hidden="true" />
        <span className="rail-label">{t('common.login')}</span>
      </button>
    )
  async function doLogout() {
    if (pending) return
    setPending(true)
    setError(null)
    try {
      await logout()
      onNavigate?.()
    } catch (cause) {
      setError(localizeApiErrorMessage(toApiError(cause), language))
    } finally {
      setPending(false)
    }
  }
  const role = user.role === 'admin' ? t('account.role.admin') : t('account.role.member')
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button
            type="button"
            className="rail-link rail-account"
            aria-label={t('account.menuLabel', { name: user.displayName, role })}
          >
            <Avatar>
              <AvatarFallback>{user.displayName.slice(0, 1)}</AvatarFallback>
            </Avatar>
            <span className="rail-label">{user.displayName}</span>
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" side="top" collisionPadding={8} className="min-w-48 max-w-64">
          <DropdownMenuLabel className="wrap-anywhere">
            {user.displayName} · {role}
          </DropdownMenuLabel>
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            <DropdownMenuItem asChild>
              <Link to="/studio" search={{}} onClick={onNavigate}>
                <FolderKanban aria-hidden="true" />
                {t('nav.workspace')}
              </Link>
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => setAccountOpen(true)}>
              <ShieldCheck aria-hidden="true" />
              {t('account.identities.menu')}
            </DropdownMenuItem>
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            disabled={pending}
            onSelect={(event) => {
              event.preventDefault()
              void doLogout()
            }}
          >
            <LogOut aria-hidden="true" />
            {pending ? t('account.logoutPending') : t('account.logout')}
          </DropdownMenuItem>
          {error && (
            <p role="alert" className="px-2 py-1 text-xs text-destructive wrap-break-word">
              {error}
            </p>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {accountOpen && (
        <Suspense fallback={null}>
          <AccountIdentitiesDialog open onOpenChange={setAccountOpen} />
        </Suspense>
      )}
    </>
  )
}
