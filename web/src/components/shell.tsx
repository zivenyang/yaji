import { Link, Outlet, useNavigate, useRouterState } from '@tanstack/react-router'
import { Bookmark, Check, ChevronDown, Compass, FolderKanban, LayoutGrid, LogIn, LogOut, Menu, Mountain, Plus, Search, ShieldCheck, Tags } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from '@/components/ui/input-group'
import { Separator } from '@/components/ui/separator'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Note } from '@/components/review-ui'
import { AuthDialog } from '@/features/auth-dialog'
import { toApiError } from '@/lib/api'
import { useAuth } from '@/lib/auth'
import { normalizeTagSearch, toggleWorkTag, workKinds, workTagKey, type WorkKind } from '@/lib/domain'
import { usePublicTagOptions } from '@/lib/use-tags'
import { cn } from '@/lib/utils'

const kinds = Object.entries(workKinds) as [WorkKind, string][]

export function AppShell() {
  const { user, openLogin, sessionError, sessionExpired, clearExpired, refreshSession } = useAuth()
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

  return <div className="min-h-dvh">
    <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-background focus:p-3">跳到主体</a>
    <header className="sticky top-0 z-30 border-b bg-background">
      <div className="mx-auto grid h-[var(--yaji-header-height)] max-w-[112rem] grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-2 px-3 pt-1 pb-2 sm:px-5 md:gap-x-5 md:py-0">
        <div className="col-start-1 row-start-1 flex items-center gap-1.5 sm:gap-3">
          <Button type="button" size="icon" variant="ghost" className="hidden lg:inline-flex" aria-label={collapsed ? '展开侧栏' : '折叠侧栏'} title={collapsed ? '展开侧栏' : '折叠侧栏'} aria-controls="desktop-navigation" aria-expanded={!collapsed} onClick={() => setCollapsed(value => !value)}><Menu aria-hidden="true" /></Button>
          <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
            <SheetTrigger asChild><Button type="button" size="icon" variant="ghost" className="lg:hidden" aria-label="展开导航"><Menu aria-hidden="true" /></Button></SheetTrigger>
            <SheetContent side="left" className="w-68 max-w-[calc(100%-2rem)] overflow-y-auto">
              <SheetHeader><SheetTitle>雅集导航</SheetTitle><SheetDescription className="sr-only">前往发现、我的作品和收藏，或按分类和标签浏览。</SheetDescription></SheetHeader>
              <MainNavigation categoriesOpen={categoriesOpen} onCategories={() => setCategoriesOpen(value => !value)} tagsOpen={tagsOpen} onTags={() => setTagsOpen(value => !value)} onNavigate={() => setMobileOpen(false)} />
            </SheetContent>
          </Sheet>
          <Link to="/" search={{}} aria-label="雅集首页" className="inline-flex min-w-0 items-center gap-1.5 rounded-md px-1 py-1.5 text-lg font-semibold whitespace-nowrap focus-visible:outline-2 focus-visible:outline-ring"><Mountain className="size-5" aria-hidden="true" />雅集 <span className="hidden text-xs font-normal text-muted-foreground xl:inline">yaji</span></Link>
        </div>
        <GlobalSearch key={query} query={query} keepFilters={onBrowse} />
        <div className="col-start-3 row-start-1 flex items-center justify-self-end gap-1 sm:gap-2">
          <Button type="button" variant="outline" size="sm" onClick={createWork}><Plus data-icon="inline-start" aria-hidden="true" />创建</Button>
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
      <div className="min-w-0 px-4 pt-5 pb-8 sm:px-6 lg:px-7 lg:pt-6">
        {sessionExpired ? <div className="mb-4"><Note title="登录已过期" destructive>服务端返回未授权，当前会话已清空。<Button type="button" size="sm" className="ml-2" onClick={openLogin}>重新登录</Button><Button type="button" size="sm" variant="ghost" onClick={clearExpired}>忽略</Button></Note></div> : null}
        {sessionError ? <div className="mb-4"><Note title="无法读取登录状态" destructive>{sessionError}<Button type="button" size="sm" variant="outline" className="ml-2" onClick={() => void refreshSession()}>重试</Button></Note></div> : null}
        <main id="main" tabIndex={-1} className="min-w-0"><Outlet /></main>
        <footer className="mt-8 text-xs text-muted-foreground"><Separator className="mb-4" /><p>雅集 · 数据来自当前实例的服务端 API；未接入能力会明确标注，不在前端伪造结果。</p></footer>
      </div>
    </div>
    <AuthDialog />
  </div>
}

function GlobalSearch({ query, keepFilters }: { query: string; keepFilters: boolean }) {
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
      <InputGroupInput type="search" aria-label="搜索作品" placeholder="搜索作品、说明或作者" maxLength={100} value={value} onChange={event => setValue(event.target.value)} />
      <InputGroupAddon align="inline-end"><InputGroupButton type="submit" aria-label="提交搜索" title="搜索" size="icon-sm"><Search aria-hidden="true" /></InputGroupButton></InputGroupAddon>
    </InputGroup>
  </form>
}

function MainNavigation({ collapsed = false, categoriesOpen, onCategories, tagsOpen, onTags, onNavigate }: { collapsed?: boolean; categoriesOpen: boolean; onCategories: () => void; tagsOpen: boolean; onTags: () => void; onNavigate?: () => void }) {
  const { user } = useAuth()
  const navigate = useNavigate()
  const { pathname, search } = useRouterState({ select: state => state.location })
  const onBrowse = pathname === '/' && search.view !== 'saved'
  const onDiscover = onBrowse || pathname.startsWith('/works/')
  const onStudio = pathname.startsWith('/studio')
  const onSaved = pathname === '/' && search.view === 'saved'
  const onAdmin = pathname.startsWith('/admin')
  const buttonSize = collapsed ? 'icon' : 'default'
  const placement = collapsed ? 'self-center' : 'w-full justify-start'
  const labelClass = collapsed ? 'sr-only' : undefined
  const selectedTags = onBrowse ? normalizeTagSearch(search.tags) : undefined
  function selectTag(tag: string) {
    void navigate({ to: '/', search: previous => onBrowse ? { ...previous, tags: toggleWorkTag(normalizeTagSearch(previous.tags), tag) } : { tags: [tag] }, replace: onBrowse, resetScroll: !onBrowse })
    onNavigate?.()
  }
  return <nav aria-label="主要导航" className="flex flex-col gap-1 px-3">
    <Button asChild variant={onDiscover ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/" search={{}} title={collapsed ? '发现' : undefined} aria-current={onDiscover ? 'page' : undefined} onClick={onNavigate}><Compass aria-hidden="true" /><span className={labelClass}>发现</span></Link></Button>
    <Button asChild variant={onStudio ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/studio" search={{}} title={collapsed ? '我的' : undefined} aria-current={onStudio ? 'page' : undefined} onClick={onNavigate}><FolderKanban aria-hidden="true" /><span className={labelClass}>我的</span></Link></Button>
    <Button asChild variant={onSaved ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/" search={{ view: 'saved' }} title={collapsed ? '收藏' : undefined} aria-current={onSaved ? 'page' : undefined} onClick={onNavigate}><Bookmark aria-hidden="true" /><span className={labelClass}>收藏</span></Link></Button>
    <Separator className="my-2" />
    <Button type="button" variant="ghost" size={buttonSize} className={placement} title={collapsed ? '分类' : undefined} aria-expanded={!collapsed && categoriesOpen} onClick={onCategories}><LayoutGrid aria-hidden="true" /><span className={labelClass}>分类</span>{!collapsed ? <ChevronDown aria-hidden="true" className={cn('ml-auto', !categoriesOpen && '-rotate-90')} /> : null}</Button>
    {!collapsed && categoriesOpen ? <div className="ml-4 flex flex-col gap-0.5 border-l pl-2">
      {kinds.map(([id, label]) => {
        const active = onBrowse && search.kind === id
        return <Button asChild key={id} variant={active ? 'secondary' : 'ghost'} size="sm" className="w-full justify-start"><Link to="/" search={previous => ({ ...(onBrowse ? previous : {}), kind: id })} aria-current={active ? 'page' : undefined} onClick={onNavigate}>{label}</Link></Button>
      })}
    </div> : null}
    <Button type="button" variant={selectedTags?.length ? 'secondary' : 'ghost'} size={buttonSize} className={placement} title={collapsed ? '标签' : undefined} aria-expanded={!collapsed && tagsOpen} onClick={onTags}><Tags aria-hidden="true" /><span className={labelClass}>标签</span>{!collapsed ? <>{selectedTags?.length ? <span className="ml-auto tabular-nums" aria-label={`${selectedTags.length} 个已选标签`}>{selectedTags.length}</span> : null}<ChevronDown aria-hidden="true" className={cn(!selectedTags?.length && 'ml-auto', !tagsOpen && '-rotate-90')} /></> : null}</Button>
    {!collapsed && tagsOpen ? <SidebarTags selected={selectedTags} onSelect={selectTag} /> : null}
    {user?.role === 'admin' ? <><Separator className="my-2" /><Button asChild variant={onAdmin ? 'secondary' : 'ghost'} size={buttonSize} className={placement}><Link to="/admin" title={collapsed ? '管理' : undefined} aria-current={onAdmin ? 'page' : undefined} onClick={onNavigate}><ShieldCheck aria-hidden="true" /><span className={labelClass}>管理</span></Link></Button></> : null}
  </nav>
}

function SidebarTags({ selected, onSelect }: { selected?: string[]; onSelect: (key: string) => void }) {
  const { options, loading, error, reload } = usePublicTagOptions()
  if (loading) return <p className="px-2 py-1 text-xs text-muted-foreground">正在读取公开标签…</p>
  if (error) return <div className="px-2 py-1 text-xs text-muted-foreground"><p>标签读取失败。</p><Button type="button" size="xs" variant="ghost" onClick={reload}>重试</Button></div>
  if (!options.length) return <p className="px-2 py-1 text-xs text-muted-foreground">暂无公开标签</p>
  return <div aria-label="按标签浏览" className="ml-4 flex flex-col gap-0.5 border-l pl-2">
    {options.map(label => {
      const key = workTagKey(label)
      const active = selected?.includes(key) ?? false
      return <Button key={key} type="button" variant={active ? 'secondary' : 'ghost'} size="sm" className="w-full justify-start" aria-pressed={active} title={label} onClick={() => onSelect(key)}><span className="min-w-0 truncate">{label}</span>{active ? <Check data-icon="inline-end" className="ml-auto" aria-hidden="true" /> : null}</Button>
    })}
  </div>
}

function AccountMenu() {
  const { status, user, openLogin, logout } = useAuth()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  if (status === 'loading') return <Button type="button" size="sm" variant="ghost" disabled>读取会话…</Button>
  if (!user) return <Button type="button" size="sm" variant="ghost" onClick={openLogin}><LogIn data-icon="inline-start" aria-hidden="true" />登录</Button>
  async function doLogout() {
    if (pending) return
    setPending(true)
    setError(null)
    try {
      await logout()
    } catch (cause) {
      setError(toApiError(cause).message)
    } finally {
      setPending(false)
    }
  }
  return <DropdownMenu>
    <DropdownMenuTrigger asChild><Button type="button" size="sm" variant="ghost" aria-label={`账号菜单 · ${user.displayName} · ${user.role === 'admin' ? '管理员' : '成员'}`} className="gap-2 px-1.5 sm:px-2"><Avatar size="sm"><AvatarFallback>{user.displayName.slice(0, 1)}</AvatarFallback></Avatar><span className="hidden sm:inline">{user.displayName}</span><span className="hidden text-xs text-muted-foreground md:inline">{user.role === 'admin' ? '管理员' : '成员'}</span><ChevronDown aria-hidden="true" className="hidden sm:block" /></Button></DropdownMenuTrigger>
    <DropdownMenuContent align="end" className="min-w-48">
      <DropdownMenuLabel>{user.displayName} · {user.role === 'admin' ? '管理员' : '成员'}</DropdownMenuLabel>
      <DropdownMenuSeparator />
      <DropdownMenuGroup>
        <DropdownMenuItem asChild><Link to="/studio" search={{}}><FolderKanban aria-hidden="true" />我的工作台</Link></DropdownMenuItem>
        {user.role === 'admin' ? <DropdownMenuItem asChild><Link to="/admin"><ShieldCheck aria-hidden="true" />管理后台</Link></DropdownMenuItem> : null}
      </DropdownMenuGroup>
      <DropdownMenuSeparator />
      <DropdownMenuGroup><DropdownMenuItem disabled={pending} onSelect={event => { event.preventDefault(); void doLogout() }}><LogOut aria-hidden="true" />{pending ? '正在退出…' : '退出登录'}</DropdownMenuItem></DropdownMenuGroup>
      {error ? <p role="alert" className="px-2 py-1 text-xs text-destructive wrap-break-word">{error}</p> : null}
    </DropdownMenuContent>
  </DropdownMenu>
}
