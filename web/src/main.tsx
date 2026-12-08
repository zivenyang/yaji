import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { Link, Outlet, RouterProvider, createRootRoute, createRoute, createRouter, lazyRouteComponent, useMatch } from '@tanstack/react-router'
import { AppShell } from '@/features/app-shell'
import { Button } from '@/components/ui/button'
import { NoResults } from '@/components/review-ui'
import { BrowsePage, type BrowseSearch } from '@/features/community'
import { PreviewDialogProvider } from '@/features/preview-provider'
import { AdminLayout } from '@/features/admin-layout'
import { validateAdminContentSearch } from '@/lib/admin-actions'
import { isAnalyticsRange } from '@/lib/analytics'
import type { AnalyticsRange } from '@/lib/api-types'
import { AuthProvider } from '@/lib/auth'
import { I18nProvider, useI18n } from '@/lib/i18n-context'
import { installViewSourceTracking } from '@/lib/view-source'
import { ThemeProvider } from '@/lib/theme-context'
import { normalizeTagSearch, validateVersionSearch, workEnvironments, workKinds, type WorkEnvironment, type WorkKind } from '@/lib/domain'
import './index.css'

const rootRoute = createRootRoute({ component: RootLayout, notFoundComponent: NotFound })
const browseRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/',
  validateSearch: (search: Record<string, unknown>): BrowseSearch => ({
    q: typeof search.q === 'string' ? search.q.slice(0, 100) : undefined,
    kind: typeof search.kind === 'string' && Object.hasOwn(workKinds, search.kind) ? search.kind as WorkKind : undefined,
    view: search.view === 'saved' ? 'saved' : search.view === 'following' ? 'following' : undefined,
    sort: search.sort === 'latest' || search.sort === 'popular' || search.sort === 'featured' ? search.sort : undefined,
    env: typeof search.env === 'string' && Object.hasOwn(workEnvironments, search.env) ? search.env as WorkEnvironment : undefined,
    tags: normalizeTagSearch(search.tags),
    includeArchived: search.includeArchived === '0' || search.includeArchived === 'false' || search.includeArchived === 0 || search.includeArchived === false ? false : undefined,
  }),
  component: BrowseRoute,
})
const workRoute = createRoute({ getParentRoute: () => rootRoute, path: '/works/$workId', validateSearch: validateVersionSearch, component: lazyRouteComponent(() => import('@/features/work-detail'), 'WorkRoute') })
const issueListRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/works/$workId/issues',
  validateSearch: (search: Record<string, unknown>): { state?: 'open' | 'closed'; label?: string; author?: string } => ({
    state: search.state === 'open' || search.state === 'closed' ? search.state : undefined,
    label: typeof search.label === 'string' && search.label.trim() ? search.label.trim().slice(0, 80) : undefined,
    author: typeof search.author === 'string' && search.author.trim() ? search.author.trim().slice(0, 80) : undefined,
  }),
  component: lazyRouteComponent(() => import('@/features/issues'), 'IssueListRoute'),
})
const issueDetailRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/works/$workId/issues/$number',
  component: lazyRouteComponent(() => import('@/features/issues'), 'IssueDetailRoute'),
})
const notificationsRoute = createRoute({ getParentRoute: () => rootRoute, path: '/notifications', component: lazyRouteComponent(() => import('@/features/notifications'), 'NotificationsPage') })
const previewRoute = createRoute({ getParentRoute: () => rootRoute, path: '/preview/$workId', validateSearch: validateVersionSearch, component: lazyRouteComponent(() => import('@/features/preview-sample'), 'ImmersivePreviewRoute') })
const userRoute = createRoute({ getParentRoute: () => rootRoute, path: '/users/$userId', component: lazyRouteComponent(() => import('@/features/user-space'), 'UserSpaceRoute') })
const studioRoute = createRoute({ getParentRoute: () => rootRoute, path: '/studio', validateSearch: (search: Record<string, unknown>): { create?: '1' } => ({ create: search.create === '1' || search.create === 1 ? '1' : undefined }), component: lazyRouteComponent(() => import('@/features/studio'), 'StudioPage') })
const studioWorkRoute = createRoute({ getParentRoute: () => rootRoute, path: '/studio/works/$workId', component: lazyRouteComponent(() => import('@/features/studio'), 'StudioWorkRoute') })
const studioNewVersionRoute = createRoute({ getParentRoute: () => rootRoute, path: '/studio/works/$workId/versions/new', component: lazyRouteComponent(() => import('@/features/studio'), 'StudioNewVersionRoute') })
const studioVersionRoute = createRoute({ getParentRoute: () => rootRoute, path: '/studio/works/$workId/versions/$versionId', component: lazyRouteComponent(() => import('@/features/studio'), 'StudioVersionRoute') })
// P3：账号级/作品级统计看板。range 只接受 7d/30d/90d，其他值从 URL 中丢弃。
function validateAnalyticsSearch(search: Record<string, unknown>): { range?: AnalyticsRange } {
  return { range: isAnalyticsRange(search.range) ? search.range : undefined }
}
const studioAnalyticsRoute = createRoute({ getParentRoute: () => rootRoute, path: '/studio/analytics', validateSearch: validateAnalyticsSearch, component: lazyRouteComponent(() => import('@/features/analytics'), 'StudioAnalyticsPage') })
const studioWorkAnalyticsRoute = createRoute({ getParentRoute: () => rootRoute, path: '/studio/works/$workId/analytics', validateSearch: validateAnalyticsSearch, component: lazyRouteComponent(() => import('@/features/analytics'), 'StudioWorkAnalyticsPage') })
const agentConnectRoute = createRoute({ getParentRoute: () => rootRoute, path: '/connect', component: lazyRouteComponent(() => import('@/features/agent-connect'), 'AgentConnectPage') })
const adminRoute = createRoute({ getParentRoute: () => rootRoute, path: '/admin', component: AdminLayout })
const adminOverviewRoute = createRoute({ getParentRoute: () => adminRoute, path: '/', component: lazyRouteComponent(() => import('@/features/admin'), 'AdminOverview') })
const adminContentRoute = createRoute({ getParentRoute: () => adminRoute, path: 'content', validateSearch: validateAdminContentSearch, component: lazyRouteComponent(() => import('@/features/admin'), 'AdminContentPage') })
const adminApprovalsRoute = createRoute({ getParentRoute: () => adminRoute, path: 'approvals', component: lazyRouteComponent(() => import('@/features/admin'), 'AdminApprovalsPage') })
const adminModerationRoute = createRoute({ getParentRoute: () => adminRoute, path: 'moderation', validateSearch: (search: Record<string, unknown>): { tab?: 'quarantine' | 'appeals' } => ({ tab: search.tab === 'quarantine' ? 'quarantine' : search.tab === 'appeals' ? 'appeals' : undefined }), component: lazyRouteComponent(() => import('@/features/admin'), 'AdminModerationPage') })
const adminReportsRoute = createRoute({ getParentRoute: () => adminRoute, path: 'reports', validateSearch: (): Record<string, never> => ({}), component: lazyRouteComponent(() => import('@/features/admin'), 'AdminReportsPage') })
const adminMembersRoute = createRoute({ getParentRoute: () => adminRoute, path: 'members', component: lazyRouteComponent(() => import('@/features/admin'), 'AdminMembersPage') })
const adminJobsRoute = createRoute({ getParentRoute: () => adminRoute, path: 'jobs', component: lazyRouteComponent(() => import('@/features/admin'), 'AdminJobsPage') })
const adminSettingsRoute = createRoute({ getParentRoute: () => adminRoute, path: 'settings', component: lazyRouteComponent(() => import('@/features/admin'), 'AdminSettingsPage') })
const adminAuditRoute = createRoute({ getParentRoute: () => adminRoute, path: 'audit', component: lazyRouteComponent(() => import('@/features/admin'), 'AdminAuditPage') })

const routeTree = rootRoute.addChildren([browseRoute, workRoute, issueListRoute, issueDetailRoute, notificationsRoute, userRoute, previewRoute, studioRoute, studioAnalyticsRoute, studioWorkRoute, studioNewVersionRoute, studioVersionRoute, studioWorkAnalyticsRoute, agentConnectRoute, adminRoute.addChildren([adminOverviewRoute, adminContentRoute, adminModerationRoute, adminApprovalsRoute, adminReportsRoute, adminMembersRoute, adminJobsRoute, adminSettingsRoute, adminAuditRoute])])
installViewSourceTracking()

const router = createRouter({ routeTree, scrollRestoration: true, defaultPreload: 'intent' })

declare module '@tanstack/react-router' { interface Register { router: typeof router } }

function RootLayout() {
  const immersive = useMatch({ from: '/preview/$workId', shouldThrow: false, select: () => true })
  return immersive ? <Outlet /> : <PreviewDialogProvider><AppShell /></PreviewDialogProvider>
}

function BrowseRoute() {
  const search = browseRoute.useSearch()
  const navigate = browseRoute.useNavigate()
  return <BrowsePage search={search} onSearch={value => { void navigate({ search: value, replace: true, resetScroll: false }) }} />
}

function NotFound() {
  const { t } = useI18n()
  return <div className="grid gap-3"><NoResults title={t('notFound.title')} detail={t('notFound.detail')} /><Button className="justify-self-start" asChild variant="outline"><Link to="/">{t('notFound.back')}</Link></Button></div>
}

const container = document.getElementById('root')
if (!container) throw new Error('Missing app root')
createRoot(container).render(
  <StrictMode>
    <I18nProvider>
      <ThemeProvider>
        <AuthProvider><RouterProvider router={router} /></AuthProvider>
      </ThemeProvider>
    </I18nProvider>
  </StrictMode>,
)
