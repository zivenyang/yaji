import { Link, Outlet, useRouterState } from '@tanstack/react-router'
import { LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { Note, PageHeading } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { useAuth } from '@/lib/auth'
import { canAccessAdmin } from '@/lib/api-mapping'
import { cn } from '@/lib/utils'

const sections = [
  { to: '/admin', text: '总览' },
  { to: '/admin/content', text: '内容与版本' },
  { to: '/admin/approvals', text: '审批' },
  { to: '/admin/reports', text: '反馈与举报' },
  { to: '/admin/members', text: '成员' },
  { to: '/admin/jobs', text: '作业' },
  { to: '/admin/settings', text: '实例设置' },
  { to: '/admin/audit', text: '审计' },
] as const

export function AdminLayout() {
  const { status, user } = useAuth()
  const pathname = useRouterState({ select: state => state.location.pathname })
  if (status === 'loading') return <LoadingBlock label="正在核对管理权限…" />
  if (!user) return <div className="grid gap-4"><PageHeading title="管理后台" description="仅管理角色可以访问。" /><LoginRequired title="登录后进入管理后台" detail="管理操作由服务端逐请求鉴权；Web 只根据当前会话展示入口。" /></div>
  if (!canAccessAdmin(user)) return <div className="grid gap-4">
    <PageHeading title="管理后台" description="仅管理角色可以访问。" />
    <Note title="当前账号没有管理权限" destructive>当前登录账号「{user.displayName}」是成员角色。管理入口只对管理员显示；服务端仍会逐请求校验权限。</Note>
    <Button asChild variant="outline" className="justify-self-start"><Link to="/" search={{}}>返回发现</Link></Button>
  </div>
  return <div className="grid gap-5">
    <PageHeading category="雅集 / 实例运营" title="管理后台" description="管理公开作品与版次、审批首次公开、处置举报、查询审计。所有状态来自服务端；未接入能力单独标注。" />
    <nav aria-label="后台栏目" className="flex flex-wrap items-center gap-1 rounded-lg border p-1">
      {sections.map(({ to, text }) => <Link key={to} to={to} aria-current={pathname.replace(/\/$/, '') === to ? 'page' : undefined} className={cn('rounded-md px-3 py-2 text-sm hover:bg-accent hover:text-accent-foreground', pathname.replace(/\/$/, '') === to ? 'bg-muted font-medium' : 'text-muted-foreground')}>{text}</Link>)}
    </nav>
    <Outlet />
  </div>
}
