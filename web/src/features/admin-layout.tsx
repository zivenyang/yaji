import { Link, Outlet, useRouterState } from '@tanstack/react-router'
import { LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { Note, PageHeading } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { useAuth } from '@/lib/auth'
import { canAccessAdmin } from '@/lib/api-mapping'
import { showsApprovalQueue } from '@/lib/approval-visibility'
import type { MessageKey } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'

const sections: readonly { to: string; labelKey: MessageKey; manualApprovalOnly?: boolean }[] = [
  { to: '/admin', labelKey: 'admin.nav.overview' },
  { to: '/admin/content', labelKey: 'admin.nav.content' },
  { to: '/admin/moderation', labelKey: 'admin.nav.moderation' },
  { to: '/admin/approvals', labelKey: 'admin.nav.approvals', manualApprovalOnly: true },
  { to: '/admin/reports', labelKey: 'admin.nav.reports' },
  { to: '/admin/members', labelKey: 'admin.nav.members' },
  { to: '/admin/jobs', labelKey: 'admin.nav.jobs' },
  { to: '/admin/settings', labelKey: 'admin.nav.settings' },
  { to: '/admin/audit', labelKey: 'admin.nav.audit' },
]

export function AdminLayout() {
  const { status, user, instance } = useAuth()
  const { t } = useI18n()
  const pathname = useRouterState({ select: state => state.location.pathname })
  if (status === 'loading') return <LoadingBlock label={t('admin.layout.checking')} />
  if (!user) return <div className="grid gap-4"><PageHeading title={t('admin.layout.title')} description={t('admin.layout.description')} /><LoginRequired title={t('admin.layout.loginTitle')} detail={t('admin.layout.loginDetail')} /></div>
  if (!canAccessAdmin(user)) return <div className="grid gap-4">
    <PageHeading title={t('admin.layout.title')} description={t('admin.layout.description')} />
    <Note title={t('admin.layout.noAccessTitle')} destructive>{t('admin.layout.noAccessDetail', { name: user.displayName })}</Note>
    <Button asChild variant="outline" className="justify-self-start"><Link to="/" search={{}}>{t('admin.layout.back')}</Link></Button>
  </div>
  return <div className="grid gap-5">
    <PageHeading category={t('admin.layout.category')} title={t('admin.layout.title')} description={t('admin.layout.headingDescription')} />
    <nav aria-label={t('admin.layout.navLabel')} className="flex flex-wrap items-center gap-1 rounded-lg border p-1">
      {sections.filter(section => !section.manualApprovalOnly || showsApprovalQueue(instance.publishReview)).map(({ to, labelKey }) => <Link key={to} to={to} aria-current={pathname.replace(/\/$/, '') === to ? 'page' : undefined} className={cn('rounded-md px-3 py-2 text-sm hover:bg-accent hover:text-accent-foreground', pathname.replace(/\/$/, '') === to ? 'bg-muted font-medium' : 'text-muted-foreground')}>{t(labelKey)}</Link>)}
    </nav>
    <Outlet />
  </div>
}
