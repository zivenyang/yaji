import { Link, Outlet, useNavigate, useRouterState } from '@tanstack/react-router'
import { Bell, Bookmark, Check, ChevronDown, Compass, FolderKanban, Languages, LayoutGrid, LogIn, LogOut, Menu, Moon, Plug, Plus, Search, ShieldCheck, Sun, Tags, Users } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from '@/components/ui/input-group'
import { Separator } from '@/components/ui/separator'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Note } from '@/components/review-ui'
import { AccountIdentitiesDialog } from '@/features/account-identities'
import { AuthDialog } from '@/features/auth-dialog'
import { toApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { useAuth } from '@/lib/auth'
import { normalizeTagSearch, toggleWorkTag, workKinds, workTagKey, type WorkKind } from '@/lib/domain'
import { languages, languageNames } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { workKindLabel } from '@/lib/labels'
import { useTheme } from '@/lib/theme-context'
import { useNotificationBadge, NotificationBadgeProvider } from '@/lib/notification-badge'
import { usePublicTagOptions } from '@/lib/use-tags'
import { cn } from '@/lib/utils'

const kinds = Object.keys(workKinds) as WorkKind[]

/** Compact language picker in the header; also reused in the mobile drawer. */
function LanguageMenu() {
  const { language, setLanguage, t } = useI18n()
  return <DropdownMenu>
    <DropdownMenuTrigger asChild>
      <Button type="button" size="sm" variant="ghost" className="gap-1 px-1.5 sm:px-2" aria-label={t('language.menuLabel', { language: languageNames[language] })} title={t('language.switchHint')}>
        <Languages aria-hidden="true" />
        <span className="text-xs font-medium">{language === 'zh-CN' ? '中文' : 'EN'}</span>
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
  const { user, openLogin, sessionError, sessionExpired, clearExpired, refreshSession } = useAuth()
  const { t, language } = useI18n()
  const navigate = useNavigate()
  const location = useRouterState({ select: state => state.location })
  const [collapsed, setCollapsed] = useState(false)
  const [mobileOpen, setMobileOpen] = useState(false)
  const [categoriesOpen, setCategoriesOpen] = useState(true)
  const [tagsOpen, setTagsOpen] = useState(false)
  const onBrowse = location.pathname === '/' && location.search.view !== 'saved'
  const query = location.pathname === '/' && typeof location.search.q === 'string' ? location.search.q : ''

  function createWork() {
    if (!user) { openLogin(); return }
    void navigate({ to: '/studio', search: { create: '1' } })
  }

  return <NotificationBadgeProvider><div className="min-h-dvh">
    <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-background focus:p-3">{t('app.skipToContent')}</a>
    <header className="sticky top-0 z-30 border-b bg-background">
      <div className="mx-auto grid h-[var(--yaji-header-height)] max-w-[112rem] grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-2 px-3 pt-1 pb-2 sm:px-5 md:gap-x-5 md:py-0">
        <div className="col-start-1 row-start-1 flex items-center gap-1.5 sm:gap-3">
          <Button type="button" size="icon" variant="ghost" className="hidden lg:inline-flex" aria-label={collapsed ? t('nav.expandSidebar') : t('nav.collapseSidebar')} title={collapsed ? t('nav.expandSidebar') : t('nav.collapseSidebar')} aria-controls="desktop-navigation" aria-expanded={!collapsed} onClick={() => setCollapsed(value => !value)}><Menu aria-hidden="true" /></Button>
          <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
            <SheetTrigger asChild><Button type="button" size="icon" variant="ghost" className="lg:hidden" aria-label={t('nav.openNav')}><Menu aria-hidden="true" /></Button></SheetTrigger>
            <SheetContent side="left" className="w-68 max-w-[calc(100%-2rem)] overflow-y-auto">
              <SheetHeader><SheetTitle>{t('app.navTitle')}</SheetTitle><SheetDescription className="sr-only">{t('app.navDescription')}</SheetDescription></SheetHeader>
              <MainNavigation categoriesOpen={categoriesOpen} onCategories={() => setCategoriesOpen(value => !value)} tagsOpen={tagsOpen} onTags={() => setTagsOpen(value => !value)} onNavigate={() => setMobileOpen(false)} />
              <div className="mt-4 flex items-center justify-between gap-2 border-t px-3 pt-3">
                <LanguageMenu />
                <ThemeToggle />
              </div>
            </SheetContent>
          </Sheet>
          <Link to="/" search={{}} aria-label={t('app.homeLabel')} className="inline-flex shrink-0 items-center rounded-md p-1 text-[var(--yaji-signature)] focus-visible:outline-2 focus-visible:outline-ring">
            <svg aria-hidden="true" focusable="false" viewBox="0 0 120 120" className="hidden size-7 fill-current max-[23rem]:block">
              <use href="/brand/mark-small.svg#artwork" />
            </svg>
            <svg aria-hidden="true" focusable="false" viewBox={language === 'zh-CN' ? '0 0 322 120' : '0 0 348 120'} className="h-7 w-auto fill-current max-[23rem]:hidden">
              <use href="/brand/mark-small.svg#artwork" />
              <use href={language === 'zh-CN' ? '/brand/yaji-zh.svg#wordmark' : '/brand/yaji-en.svg#wordmark'} />
            </svg>
          </Link>
        </div>
        <GlobalSearch key={query} query={query} keepFilters={onBrowse} />
        <div className="col-start-3 row-start-1 flex items-center justify-self-end gap-0.5 sm:gap-2">
          <Button type="button" variant="default" size="sm" onClick={createWork} aria-label={t('nav.create')}><Plus data-icon="inline-start" aria-hidden="true" /><span className="hidden sm:inline">{t('nav.create')}</span></Button>
          <AccountMenu />
        </div>
      </div>
    </header>
    <div className={cn('mx-auto grid max-w-[112rem] grid-cols-[minmax(0,1fr)]', collapsed ? 'lg:grid-cols-[4.25rem_minmax(0,1fr)]' : 'lg:grid-cols-[12.5rem_minmax(0,1fr)]')}>
      <aside id="desktop-navigation" className="sticky top-[var(--yaji-header-height)] hidden h-[calc(100dvh-var(--yaji-header-height))] self-start overflow-y-auto border-r py-4 lg:block">
        <MainNavigation collapsed={collapsed} categoriesOpen={categoriesOpen} onCategories={() => {
          if (collapsed) { setCollapsed(false); setCategoriesOpen(true) }
          else setCategoriesOpen(value => !value)
        }} tagsOpen={tagsOpen} onTags={() => {
          if (collapsed) { setCollapsed(false); setTagsOpen(true) }
          else setTagsOpen(value => !value)
        }} />
      </aside>
      <div className="min-w-0 px-4 pt-4 pb-6 sm:px-5 lg:px-5 lg:pt-4">
        {sessionExpired ? <div className="mb-4"><Note title={t('session.expiredTitle')} destructive>{t('session.expiredDetail')}<Button type="button" size="sm" className="ml-2" onClick={openLogin}>{t('session.relogin')}</Button><Button type="button" size="sm" variant="ghost" onClick={clearExpired}>{t('session.dismiss')}</Button></Note></div> : null}
        {sessionError ? <div className="mb-4"><Note title={t('session.errorTitle')} destructive>{localizeApiErrorMessage(sessionError, language)}<Button type="button" size="sm" variant="outline" className="ml-2" onClick={() => void refreshSession()}>{t('session.retry')}</Button></Note></div> : null}
        <main id="main" tabIndex={-1} className="min-w-0"><Outlet /></main>
        {location.pathname !== '/' && !location.pathname.startsWith('/works/') && !location.pathname.startsWith('/users/') && !location.pathname.startsWith('/studio') ? <footer className="mt-8 text-xs text-muted-foreground"><Separator className="mb-4" /><p>{t('app.footer')}</p></footer> : null}
      </div>
    </div>
    <AuthDialog />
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
  return <form role="search" onSubmit={submit} className="col-span-3 col-start-1 row-start-2 w-full md:col-span-1 md:col-start-2 md:row-start-1 md:max-w-xl md:justify-self-center">
    <InputGroup>
      <InputGroupInput type="search" aria-label={t('search.label')} placeholder={t('search.placeholder')} maxLength={100} value={value} onChange={event => setValue(event.target.value)} />
      <InputGroupAddon align="inline-end"><InputGroupButton type="submit" aria-label={t('search.submit')} title={t('search.title')} size="icon-sm"><Search aria-hidden="true" /></InputGroupButton></InputGroupAddon>
    </InputGroup>
  </form>
}

function MainNavigation({ collapsed = false, categoriesOpen, onCategories, tagsOpen, onTags, onNavigate }: { collapsed?: boolean; categoriesOpen: boolean; onCategories: () => void; tagsOpen: boolean; onTags: () => void; onNavigate?: () => void }) {
  const { user } = useAuth()
  const { t } = useI18n()
  const navigate = useNavigate()
  const { pathname, search } = useRouterState({ select: state => state.location })
  const { unreadCount, refresh } = useNotificationBadge()
  useEffect(() => { if (user) void refresh() }, [pathname, user, refresh])
  const onNotifications = pathname.startsWith('/notifications')
  const onSaved = pathname === '/' && search.view === 'saved'
  const onFollowing = pathname === '/' && search.view === 'following'
  const onBrowse = pathname === '/' && search.view !== 'saved' && search.view !== 'following'
  const onFilterableFeed = pathname === '/' && search.view !== 'saved'
  const onDiscover = onBrowse || pathname.startsWith('/works/')
  const onStudio = pathname.startsWith('/studio')
  const onConnect = pathname.startsWith('/connect')
  const onAdmin = pathname.startsWith('/admin')
  const buttonSize = collapsed ? 'icon' : 'default'
  const placement = collapsed ? 'self-center' : 'w-full justify-start'
  const labelClass = collapsed ? 'sr-only' : undefined
  const selectedTags = onFilterableFeed ? normalizeTagSearch(search.tags) : undefined
  function selectTag(tag: string) {
    void navigate({ to: '/', search: previous => onFilterableFeed ? { ...previous, tags: toggleWorkTag(normalizeTagSearch(previous.tags), tag) } : { tags: [tag] }, replace: onFilterableFeed, resetScroll: true })
    onNavigate?.()
  }
  return <nav aria-label={t('nav.primary')} className="flex flex-col gap-1 px-3">
    <Button asChild variant={onDiscover ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/" search={{}} activeOptions={{ exact: true, includeSearch: true }} title={collapsed ? t('nav.discover') : undefined} aria-current={onDiscover ? 'page' : undefined} onClick={onNavigate}><Compass aria-hidden="true" /><span className={labelClass}>{t('nav.discover')}</span></Link></Button>
    <Button asChild variant={onFollowing ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/" search={{ view: 'following' }} activeOptions={{ exact: true, includeSearch: true }} title={collapsed ? t('nav.following') : undefined} aria-current={onFollowing ? 'page' : undefined} onClick={onNavigate}><Users aria-hidden="true" /><span className={labelClass}>{t('nav.following')}</span></Link></Button>
    <Button asChild variant={onSaved ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/" search={{ view: 'saved' }} activeOptions={{ exact: true, includeSearch: true }} title={collapsed ? t('nav.saved') : undefined} aria-current={onSaved ? 'page' : undefined} onClick={onNavigate}><Bookmark aria-hidden="true" /><span className={labelClass}>{t('nav.saved')}</span></Link></Button>
    <Button asChild variant={onNotifications ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/notifications" className="relative" title={unreadCount > 0 ? t('nav.unreadCount', { count: unreadCount }) : t('nav.notifications')} aria-current={onNotifications ? 'page' : undefined} aria-label={unreadCount > 0 ? t('nav.notificationsWithUnread', { count: unreadCount }) : t('nav.notifications')} onClick={onNavigate}><Bell aria-hidden="true" /><span className={labelClass}>{t('nav.notifications')}</span>{unreadCount > 0 ? <span aria-hidden="true" className={cn('grid place-items-center rounded-full bg-destructive text-[10px] leading-none font-semibold text-white', collapsed ? 'absolute -top-1 -right-1 size-4' : 'ml-auto h-5 min-w-5 px-1')}>{unreadCount > 99 ? '99+' : unreadCount}</span> : null}</Link></Button>
    <Button asChild variant={onStudio ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/studio" search={{}} title={collapsed ? t('nav.studio') : undefined} aria-current={onStudio ? 'page' : undefined} onClick={onNavigate}><FolderKanban aria-hidden="true" /><span className={labelClass}>{t('nav.studio')}</span></Link></Button>
    <Button asChild variant={onConnect ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/connect" title={collapsed ? t('nav.connect') : undefined} aria-current={onConnect ? 'page' : undefined} onClick={onNavigate}><Plug aria-hidden="true" /><span className={labelClass}>{t('nav.connect')}</span></Link></Button>
    <Separator className="my-2" />
    <Button type="button" variant="ghost" size={buttonSize} className={placement} title={collapsed ? t('nav.categories') : undefined} aria-expanded={!collapsed && categoriesOpen} onClick={onCategories}><LayoutGrid aria-hidden="true" /><span className={labelClass}>{t('nav.categories')}</span>{!collapsed ? <ChevronDown aria-hidden="true" className={cn('ml-auto', !categoriesOpen && '-rotate-90')} /> : null}</Button>
    {!collapsed && categoriesOpen ? <div className="ml-4 flex flex-col gap-0.5 border-l pl-2">
      {kinds.map(id => {
        const active = onBrowse && search.kind === id
        return <Button asChild key={id} variant={active ? 'secondary' : 'ghost'} size="sm" className="w-full justify-start"><Link to="/" search={previous => ({ ...(onBrowse ? previous : {}), kind: id })} activeOptions={{ exact: true, includeSearch: true }} aria-current={active ? 'true' : undefined} onClick={onNavigate}>{workKindLabel(t, id)}</Link></Button>
      })}
    </div> : null}
    <Button type="button" variant={selectedTags?.length ? 'secondary' : 'ghost'} size={buttonSize} className={placement} title={collapsed ? t('nav.tags') : undefined} aria-expanded={!collapsed && tagsOpen} onClick={onTags}><Tags aria-hidden="true" /><span className={labelClass}>{t('nav.tags')}</span>{!collapsed ? <>{selectedTags?.length ? <span className="ml-auto tabular-nums" aria-label={t('nav.selectedTagCount', { count: selectedTags.length })}>{selectedTags.length}</span> : null}<ChevronDown aria-hidden="true" className={cn(!selectedTags?.length && 'ml-auto', !tagsOpen && '-rotate-90')} /></> : null}</Button>
    {!collapsed && tagsOpen ? <SidebarTags selected={selectedTags} onSelect={selectTag} /> : null}
    {user?.role === 'admin' ? <><Separator className="my-2" /><Button asChild variant={onAdmin ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/admin" title={collapsed ? t('nav.admin') : undefined} aria-current={onAdmin ? 'page' : undefined} onClick={onNavigate}><ShieldCheck aria-hidden="true" /><span className={labelClass}>{t('nav.admin')}</span></Link></Button></> : null}
  </nav>
}

function SidebarTags({ selected, onSelect }: { selected?: string[]; onSelect: (key: string) => void }) {
  const { t } = useI18n()
  const { options, loading, error, reload } = usePublicTagOptions()
  if (loading) return <p className="px-2 py-1 text-xs text-muted-foreground">{t('nav.publicTagsLoading')}</p>
  if (error) return <div className="px-2 py-1 text-xs text-muted-foreground"><p>{t('nav.publicTagsFailed')}</p><Button type="button" size="xs" variant="ghost" onClick={reload}>{t('common.retry')}</Button></div>
  if (!options.length) return <p className="px-2 py-1 text-xs text-muted-foreground">{t('nav.noPublicTags')}</p>
  return <div aria-label={t('nav.browseByTag')} className="ml-4 flex flex-col gap-0.5 border-l pl-2">
    {options.map(label => {
      const key = workTagKey(label)
      const active = selected?.includes(key) ?? false
      return <Button key={key} type="button" variant={active ? 'secondary' : 'ghost'} size="sm" className="w-full justify-start" aria-pressed={active} title={label} onClick={() => onSelect(key)}><span className="min-w-0 truncate">{label}</span>{active ? <Check data-icon="inline-end" className="ml-auto" aria-hidden="true" /> : null}</Button>
    })}
  </div>
}

function AccountMenu() {
  const { status, user, openLogin, logout } = useAuth()
  const { language, setLanguage, t } = useI18n()
  const { theme, toggleTheme } = useTheme()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [accountOpen, setAccountOpen] = useState(false)
  if (status === 'loading') return <Button type="button" size="sm" variant="ghost" disabled>{t('account.loading')}</Button>
  if (!user) return <Button type="button" size="sm" variant="ghost" aria-label={t('common.login')} onClick={openLogin}><LogIn data-icon="inline-start" aria-hidden="true" /><span className="hidden sm:inline">{t('common.login')}</span></Button>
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
    <AccountIdentitiesDialog open={accountOpen} onOpenChange={setAccountOpen} />
  </DropdownMenu>
}
