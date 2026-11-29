import { Link, Outlet, useRouterState } from '@tanstack/react-router'
import { Note, PageHeading } from '@/components/review-ui'
import { useDemo } from '@/lib/demo-store'
import { cn } from '@/lib/utils'

const sections = [
  { to:'/admin',text:'总览' }, { to:'/admin/content',text:'内容与版本' }, { to:'/admin/reports',text:'反馈与举报' },
  { to:'/admin/members',text:'成员' }, { to:'/admin/jobs',text:'作业' }, { to:'/admin/settings',text:'实例设置' }, { to:'/admin/audit',text:'审计' },
] as const

export function AdminLayout() {
  const {role}=useDemo()
  const pathname=useRouterState({select:state=>state.location.pathname})
  if (role!=='admin') return <div className="grid gap-4"><PageHeading title="管理后台" description="仅管理角色可以访问。" /><Note title="当前演示身份没有管理权限">可切换到「演示 · 管理员」查看骨架。此边界只用于评审，正式服务必须由后端逐请求鉴权。</Note></div>
  return <div className="grid gap-5">
    <PageHeading category="雅集 / 实例运营" title="管理后台" description="管理作品和版次、处理举报、核对实例策略。这里的一切操作仅变更当前页面会话中的示例数据。" />
    <nav aria-label="后台栏目" className="flex flex-wrap items-center gap-1 rounded-lg border p-1">
      {sections.map(({to,text})=><Link key={to} to={to} aria-current={pathname.replace(/\/$/,'')===to ? 'page' : undefined} className={cn('rounded-md px-3 py-2 text-sm hover:bg-accent hover:text-accent-foreground',pathname.replace(/\/$/,'')===to?'bg-muted font-medium':'text-muted-foreground')}>{text}</Link>)}
    </nav>
    <Outlet />
  </div>
}

