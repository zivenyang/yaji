import { getRouteApi, Link } from '@tanstack/react-router'
import { useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { ConfirmReason, NoResults, Note, type Confirmation } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { api, type ApiError } from '@/lib/api'
import { approvalStatusLabels, feedbackStatusLabel, versionStatusLabel } from '@/lib/api-mapping'
import type { Approval, Feedback, MemberSummary, VersionSummary, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { workKinds } from '@/lib/domain'
import { useAction, useApiQuery } from '@/lib/use-api'

const contentRoute = getRouteApi('/admin/content')
const reportsRoute = getRouteApi('/admin/reports')

const approvalActionLabels: Record<string, string> = {
  'work.publish': '作品首次公开',
  'work.visibility': '修改作品可见性',
  'version.withdraw': '撤回公开作品推荐版',
}

export function AdminOverview() {
  const overview = useApiQuery(['admin-overview', 'overview'], () => api.adminOverview())
  const approvals = useApiQuery(['admin-approvals', 'overview'], () => api.approvals('pending'))
  if (overview.loading) return <LoadingBlock label="正在读取运营总览…" />
  if (overview.error) return <ErrorBlock error={overview.error} title="无法读取运营总览" onRetry={overview.reload} />
  const data = overview.data
  const stats = [
    { title: '待处理举报', count: data?.pendingReports ?? 0, to: '/admin/reports' as const, detail: '版权、安全或滥用，只进入治理队列。' },
    { title: '待跟进质量问题', count: data?.openQuality ?? 0, to: '/admin/reports' as const, queue: 'quality' as const, detail: '仅公开作品的只读概览，维护者负责处理。' },
    { title: '失败作业', count: data?.failedJobs ?? 0, to: '/admin/jobs' as const, detail: '第一批可查记录，但 Web 不提供重试执行。' },
    { title: '活跃成员', count: data?.activeMembers ?? 0, to: '/admin/members' as const, detail: '停用成员会立即撤销会话与委托。' },
    { title: '待审批', count: approvals.data?.items.length ?? 0, to: '/admin/approvals' as const, detail: '首次公开等高风险动作；发起人不能自批。' },
  ]
  return <section aria-label="运营总览" className="grid gap-4">
    <h2 className="text-xl font-semibold">运营总览</h2>
    <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">{stats.map(entry => <Card key={entry.title}><CardHeader><CardTitle>{entry.title}</CardTitle><CardDescription>{entry.detail}</CardDescription></CardHeader><CardContent><p className="text-3xl font-semibold tabular-nums">{entry.count}</p></CardContent><CardFooter><Button asChild variant="outline" size="sm"><Link to={entry.to} search={'queue' in entry && entry.queue ? { queue: entry.queue } : {}}>查看记录<span className="sr-only">：{entry.title}</span></Link></Button></CardFooter></Card>)}</div>
    {approvals.error ? <ErrorBlock error={approvals.error} title="无法读取审批队列" onRetry={approvals.reload} /> : null}
    <Note title="不生成质量总分">格式检查、场景验证、人工精选和内容可见性分开呈现。没有实际运行数据时，不推测成功率或成本；作业数量可以为 0。</Note>
  </section>
}

export function AdminContentPage() {
  const search = contentRoute.useSearch()
  const navigate = contentRoute.useNavigate()
  const [query, setQuery] = useState('')
  const worksQuery = useApiQuery(['admin-works'], () => api.adminWorks())
  const works = worksQuery.data?.items ?? []
  const selectedWork = search.work === undefined
    ? (search.version === undefined ? works[0] : undefined)
    : works.find(work => work.id === search.work)
  const versionsQuery = useApiQuery(['admin-versions', selectedWork?.id ?? 'none'], async () => selectedWork ? api.listWorkVersions(selectedWork.id) : { items: [], nextCursor: null })
  const versionMissing = search.version !== undefined && !!versionsQuery.data && !versionsQuery.data.items.some(version => version.id === search.version)
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  const keyword = query.trim().toLowerCase()
  const results = works.filter(item => !keyword || `${item.title} ${item.id} ${item.owner.displayName}`.toLowerCase().includes(keyword))

  function requireReason(config: Omit<Confirmation, 'commit'>, operation: (reason: string) => Promise<unknown>, success: string) {
    setConfirmation({ ...config, commit: reason => { void action.run(async () => { const result = await operation(reason); worksQuery.reload(); versionsQuery.reload(); return result }, success) } })
  }

  function setFeatured(work: WorkCard) {
    const next = !work.featured
    requireReason({ title: `${next ? '设为精选' : '取消精选'}：${work.title}`, description: '精选只是运营标记，不代表任务验证通过。只能对公开且有已发布推荐版的作品设置。', action: next ? '设为精选' : '取消精选' }, reason => api.featureWork(work.id, next, reason), next ? '已设为精选。' : '已取消精选。')
  }

  function withdraw(work: WorkCard, version: VersionSummary) {
    setConfirmation({
      title: `撤回 ${work.title} · ${version.semver}`,
      description: '只撤回指定版；若它是公开作品的推荐版，需要另一名管理员审批，批准前不会改变状态。推荐指针置空且不回退。操作写入审计。',
      action: '撤回版本',
      destructive: true,
      commit: reason => {
        void action.run(async () => {
          const outcome = await api.adminWithdrawVersion(work.id, version.id, reason)
          worksQuery.reload()
          versionsQuery.reload()
          return outcome
        }, outcome => outcome.approvalRequired
          ? `撤回推荐版需要另一名管理员审批，当前未撤回。审批编号：${outcome.approvalId ?? '未返回'}`
          : `已撤回 ${version.semver}。`)
      },
    })
  }

  return <div className="grid gap-4">
    <Card className="min-w-0">
      <CardHeader><CardTitle>公开内容与版本</CardTitle><CardDescription>日常管理仅列出公开作品。精选与单版撤回分别记录；不会回退推荐指针或覆盖历史文件。</CardDescription></CardHeader>
      <CardContent className="grid min-w-0 gap-3">
        <FieldGroup><Field><FieldLabel htmlFor="admin-work-query">查找作品</FieldLabel><Input id="admin-work-query" type="search" placeholder="作品、ID 或维护者" value={query} maxLength={100} onChange={event => setQuery(event.target.value)} /></Field></FieldGroup>
        {worksQuery.loading ? <LoadingBlock label="正在读取公开作品…" /> : worksQuery.error ? <ErrorBlock error={worksQuery.error} title="无法读取公开作品" onRetry={worksQuery.reload} />
          : results.length ? <div role="region" aria-label="公开作品列表" tabIndex={0} className="max-h-80 overflow-auto rounded-md border"><Table aria-label="作品管理"><TableHeader><TableRow><TableHead>作品</TableHead><TableHead className="hidden md:table-cell">维护者</TableHead><TableHead className="hidden md:table-cell">推荐版本</TableHead><TableHead className="hidden md:table-cell">精选</TableHead><TableHead className="text-right md:text-left">操作</TableHead></TableRow></TableHeader><TableBody>
            {results.map(item => <TableRow key={item.id} data-state={selectedWork?.id === item.id ? 'selected' : undefined}>
              <TableCell className="whitespace-normal"><div className="flex flex-wrap items-center gap-x-2 gap-y-1"><span className="max-w-56 wrap-anywhere">{item.title}</span><Badge variant="outline">{workKinds[item.kind]}</Badge></div><p className="mt-1 text-xs text-muted-foreground md:hidden">{item.owner.displayName} · {item.recommendedVersionId ?? '未设推荐版'}</p></TableCell>
              <TableCell className="hidden md:table-cell">{item.owner.displayName}</TableCell><TableCell className="hidden md:table-cell wrap-anywhere">{item.recommendedVersionId ?? '未设定'}</TableCell><TableCell className="hidden md:table-cell">{item.featured ? '精选' : '—'}</TableCell>
              <TableCell className="text-right md:text-left"><Button size="sm" variant="ghost" aria-pressed={selectedWork?.id === item.id} onClick={() => void navigate({ search: { work: item.id }, replace: true, resetScroll: false })}>查看版本<span className="sr-only">：{item.title}</span></Button></TableCell>
            </TableRow>)}
          </TableBody></Table></div> : <NoResults title="没有匹配的公开作品" detail="换个关键词后重试。" />}
      </CardContent>
    </Card>
    {(search.work !== undefined || search.version !== undefined) && !selectedWork ? <NoResults title="指定作品或版次不存在" detail="没有自动切换到其他作品；请从公开作品列表重新选择。" />
      : selectedWork ? <Card className="min-w-0">
        <CardHeader><CardTitle>{selectedWork.title} · 版本管理</CardTitle><CardDescription>{selectedWork.featured ? '当前为人工精选' : '未设精选'}{search.version !== undefined ? ` · 指定版次：${search.version}` : ''}</CardDescription></CardHeader>
        <CardContent>
          {versionsQuery.loading ? <LoadingBlock label="正在读取版本…" /> : versionsQuery.error ? <ErrorBlock error={versionsQuery.error} title="无法读取版本" onRetry={versionsQuery.reload} />
            : versionMissing ? <NoResults title="指定版次不存在" detail="未自动切换到其他版本；请重新选择版本。" />
              : versionsQuery.data?.items.length ? <Table aria-label={`${selectedWork.title}的版本`}><TableHeader><TableRow><TableHead>版本</TableHead><TableHead className="hidden md:table-cell">状态</TableHead><TableHead className="hidden md:table-cell">发布说明</TableHead><TableHead className="text-right md:text-left">操作</TableHead></TableRow></TableHeader><TableBody>
                {versionsQuery.data.items.map(version => <TableRow key={version.id} data-state={search.version === version.id ? 'selected' : undefined}>
                  <TableCell className="whitespace-normal wrap-anywhere">{version.semver}<code className="mt-1 block text-xs text-muted-foreground">{version.id}</code><div className="mt-1 grid justify-items-start gap-1 md:hidden"><Badge variant="outline">{versionStatusLabel(version.status)}</Badge><p className="text-xs text-muted-foreground">{version.notes}</p></div></TableCell>
                  <TableCell className="hidden md:table-cell"><Badge variant="outline">{versionStatusLabel(version.status)}</Badge></TableCell>
                  <TableCell className="hidden min-w-28 whitespace-normal wrap-anywhere md:table-cell">{version.notes || '未填写'}</TableCell>
                  <TableCell className="text-right md:text-left">{version.status === 'published' ? <div className="flex flex-col items-end gap-1 md:flex-row md:flex-wrap md:items-center"><Button size="sm" variant="ghost" onClick={() => withdraw(selectedWork, version)}>撤回<span className="sr-only">：{version.id}</span></Button></div> : '—'}</TableCell>
                </TableRow>)}
              </TableBody></Table> : <p className="text-sm text-muted-foreground">这件作品还没有版本。</p>}
        </CardContent>
        <CardFooter className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => setFeatured(selectedWork)} disabled={!selectedWork.featured && !selectedWork.recommendedVersionId}>{selectedWork.featured ? '取消精选' : '设为精选'}</Button>
          <Button size="sm" variant="ghost" asChild><Link to="/works/$workId" params={{ workId: selectedWork.id }} search={{ version: search.version }}>查看社区详情</Link></Button>
        </CardFooter>
      </Card> : null}
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

export function AdminApprovalsPage() {
  const { user } = useAuth()
  const query = useApiQuery(['admin-approvals', 'pending'], () => api.approvals('pending'))
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  function decide(approval: Approval, decision: 'approve' | 'deny') {
    const own = approval.requester.id === user?.id
    if (own) return
    setConfirmation({
      title: `${decision === 'approve' ? '批准' : '拒绝'}：${approvalActionLabels[approval.action] ?? approval.action}`,
      description: decision === 'approve' ? '批准后会执行绑定的动作并置为已执行；同一审批只能消费一次。' : '拒绝不改变目标状态；理由写入审计。',
      action: decision === 'approve' ? '批准并执行' : '拒绝',
      destructive: decision === 'deny',
      commit: reason => {
        void action.run(async () => {
          if (decision === 'approve') await api.approve(approval.id, reason)
          else await api.deny(approval.id, reason)
          query.reload()
          return true
        }, decision === 'approve' ? '审批已批准并执行，队列已刷新。' : '审批已拒绝，队列已刷新。')
      },
    })
  }
  return <div className="grid gap-4">
    <Card>
      <CardHeader><CardTitle>待审批队列</CardTitle><CardDescription>高风险动作在没有可信审批结果时不会改变状态。发起人不能自批；批准后服务端会重新检查授权、目标修订与有效期。</CardDescription></CardHeader>
      <CardContent className="grid gap-3">
        {query.loading ? <LoadingBlock label="正在读取待审批事项…" /> : query.error ? <ErrorBlock error={query.error} title="无法读取审批队列" onRetry={query.reload} />
          : query.data?.items.length ? query.data.items.map(approval => {
            const own = approval.requester.id === user?.id
            return <Card key={approval.id} className="min-w-0">
              <CardHeader><CardTitle>{approvalActionLabels[approval.action] ?? approval.action}</CardTitle><CardDescription>审批 {approval.id} · 发起人 {approval.requester.displayName || approval.requester.id} · 目标 {approval.targetId}</CardDescription></CardHeader>
              <CardContent className="grid gap-2 text-sm">
                <div className="flex flex-wrap items-center gap-2"><Badge variant="outline">{approvalStatusLabels[approval.status]}</Badge><span className="text-xs text-muted-foreground">创建 {approval.createdAt ?? '未知'} · 到期 {approval.expiresAt ?? '未知'}</span></div>
                {own ? <p className="text-destructive">你是发起人，不能批准或拒绝自己的审批。</p> : null}
                {Object.keys(approval.payload).length ? <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">查看绑定载荷</summary><pre className="mt-1 overflow-auto rounded bg-muted p-2 whitespace-pre-wrap wrap-anywhere">{JSON.stringify(approval.payload, null, 2)}</pre></details> : null}
              </CardContent>
              <CardFooter className="flex flex-wrap gap-2">
                <Button size="sm" disabled={own || action.pending} onClick={() => decide(approval, 'approve')}>批准并执行</Button>
                <Button size="sm" variant="outline" disabled={own || action.pending} onClick={() => decide(approval, 'deny')}>拒绝</Button>
              </CardFooter>
            </Card>
          }) : <NoResults title="没有待审批事项" detail="首次公开等高风险动作会出现在这里。" />}
      </CardContent>
    </Card>
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

export function AdminReportsPage() {
  const { queue } = reportsRoute.useSearch()
  const navigate = reportsRoute.useNavigate()
  const reports = useApiQuery(['admin-reports'], () => api.adminReports())
  const quality = useApiQuery(['admin-quality'], () => api.adminQuality())
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  function dismiss(item: Feedback) {
    setConfirmation({
      title: `处置举报：${item.title}`,
      description: '只更新举报记录，不等于撤回作品。内部理由进入管理员审计，不自动成为公开回复。',
      action: '记录已处置',
      commit: reason => { void action.run(async () => { await api.dismissFeedback(item.id, reason); reports.reload(); return true }, '举报已标记处置；未撤回任何内容。') },
    })
  }
  function list(loading: boolean, error: ApiError | null, retry: () => void, items: Feedback[], kind: Feedback['kind']) {
    if (loading) return <LoadingBlock label="正在读取队列…" />
    if (error) return <ErrorBlock error={error} title="无法读取队列" onRetry={retry} />
    if (!items.length) return <NoResults title="没有记录" detail={kind === 'report' ? '暂时没有举报记录。' : '暂无公开作品的质量概览。'} />
    return items.map(item => <Card key={item.id} className="min-w-0 wrap-anywhere">
      <CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{item.work.title} · {item.versionId} · 提交者 {item.reporter.displayName} · {item.createdAt ?? ''}</CardDescription></CardHeader>
      <CardContent className="grid gap-2 text-sm">
        <div><Badge variant="outline">{feedbackStatusLabel(item.status)}</Badge></div>
        {item.expected ? <p><strong>期望：</strong>{item.expected}</p> : null}
        <p><strong>{kind === 'report' ? '举报说明' : '实际结果'}：</strong>{item.actual}</p>
        {item.resolution ? <p><strong>处理记录：</strong>{item.resolution.explanation}</p> : null}
        <p className="text-xs text-muted-foreground">{kind === 'report' ? '内部处置理由不会自动公开。标记处置不自动撤回内容。' : '质量问题由作品维护者跟进；管理后台只提供公开作品的只读概览。'}</p>
      </CardContent>
      <CardFooter className="flex flex-wrap gap-2">
        <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: item.work.id }} search={{ version: item.versionId }}>查看版次</Link></Button>
        {kind === 'report' && (item.status === 'open' || item.status === 'tracking') ? <Button size="sm" onClick={() => dismiss(item)}>记录已处置</Button> : null}
      </CardFooter>
    </Card>)
  }
  return <div className="grid gap-4">
    <h2 className="text-xl font-semibold">反馈与举报</h2>
    <Tabs value={queue ?? 'report'} onValueChange={value => void navigate({ search: { queue: value === 'quality' ? 'quality' : undefined }, replace: true, resetScroll: false })}>
      <TabsList aria-label="问题分流"><TabsTrigger value="report">举报队列</TabsTrigger><TabsTrigger value="quality">质量问题</TabsTrigger></TabsList>
      <TabsContent value="report" className="grid gap-3">{list(reports.loading, reports.error, reports.reload, reports.data?.items ?? [], 'report')}</TabsContent>
      <TabsContent value="quality" className="grid gap-3">{list(quality.loading, quality.error, quality.reload, quality.data?.items ?? [], 'quality')}</TabsContent>
    </Tabs>
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

export function AdminMembersPage() {
  const query = useApiQuery(['admin-members'], () => api.members())
  const action = useAction()
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null)
  function toggle(member: MemberSummary) {
    if (member.emergencyAdmin) return
    const active = member.status === 'active'
    setConfirmation({
      title: `${active ? '停用' : '恢复'}成员：${member.displayName}`,
      description: active ? '停用会立即撤销其会话、委托与 OAuth 令牌；最后一名应急管理员不能停用。' : '只恢复成员访问状态，不改变角色与身份绑定。',
      action: active ? '停用成员' : '恢复成员',
      destructive: active,
      commit: reason => {
        void action.run(async () => {
          if (active) await api.disableMember(member.id, reason)
          else await api.enableMember(member.id, reason)
          query.reload()
          return true
        }, active ? '成员已停用。' : '成员已恢复。')
      },
    })
  }
  return <div className="grid gap-4">
    <Card className="min-w-0">
      <CardHeader><CardTitle>成员与身份</CardTitle><CardDescription>服务端保护最后一名应急管理员；停用失败会显示服务端原因，不会当成成功。管理员停用同样受该规则约束。</CardDescription></CardHeader>
      <CardContent>
        {query.loading ? <LoadingBlock label="正在读取成员…" /> : query.error ? <ErrorBlock error={query.error} title="无法读取成员" onRetry={query.reload} />
          : query.data?.items.length ? <Table aria-label="成员状态"><TableHeader><TableRow><TableHead>成员</TableHead><TableHead>角色</TableHead><TableHead>状态</TableHead><TableHead>操作</TableHead></TableRow></TableHeader><TableBody>
            {query.data.items.map(member => <TableRow key={member.id}>
              <TableCell><div className="wrap-anywhere">{member.displayName}{member.emergencyAdmin ? <Badge variant="secondary" className="ml-2">应急</Badge> : null}</div><code className="text-xs text-muted-foreground">{member.username}</code>{member.emergencyAdmin ? <p className="text-xs text-muted-foreground">应急管理员不参与普通停用流程</p> : null}</TableCell>
              <TableCell>{member.role === 'admin' ? '管理员' : '成员'}</TableCell>
              <TableCell><Badge variant="outline">{member.status === 'active' ? '正常' : '已停用'}</Badge></TableCell>
              <TableCell><Button variant="outline" size="sm" disabled={member.emergencyAdmin} title={member.emergencyAdmin ? '应急管理员不参与普通停用流程' : undefined} onClick={() => toggle(member)}>{member.emergencyAdmin ? '受保护' : member.status === 'active' ? '停用' : '恢复'}<span className="sr-only">：{member.displayName}</span></Button></TableCell>
            </TableRow>)}
          </TableBody></Table> : <NoResults title="没有成员记录" detail="服务端没有返回成员摘要。" />}
      </CardContent>
    </Card>
    <ActionStatus message={action.message} error={action.error} />
    <ConfirmReason pending={confirmation} onClose={() => setConfirmation(null)} />
  </div>
}

export function AdminJobsPage() {
  const query = useApiQuery(['admin-jobs'], () => api.jobs())
  return <div className="grid gap-4">
    <Note title="第一批未接入：作业重试与执行">服务端第一批 Git 导入为同步流程，没有独立 worker 或失败重试端点；Web 只展示服务端返回的最近作业记录，不提供“重试/取消”按钮，也不会显示假进度。对应能力的接入需等后端补齐。</Note>
    <Card className="min-w-0">
      <CardHeader><CardTitle>导入与检查作业</CardTitle><CardDescription>只读记录；数量可以为 0。</CardDescription></CardHeader>
      <CardContent>
        {query.loading ? <LoadingBlock label="正在读取作业记录…" /> : query.error ? <div className="grid gap-2"><ErrorBlock error={query.error} title="作业接口未就绪" onRetry={query.reload} /><p className="text-sm text-muted-foreground">如果服务端尚未实现 GET /api/jobs，这里会显示错误而不是伪造记录。</p></div>
          : query.data?.items.length ? <Table aria-label="后台作业"><TableHeader><TableRow><TableHead>目标 / 类型</TableHead><TableHead>状态</TableHead><TableHead>时间</TableHead><TableHead>信息</TableHead></TableRow></TableHeader><TableBody>{query.data.items.map(job => <TableRow key={job.id}><TableCell>{job.target || '未记录目标'}<br /><span className="text-muted-foreground">{job.type}{job.commit ? ` · ${job.commit}` : ''}</span></TableCell><TableCell><Badge variant="outline">{job.status}</Badge></TableCell><TableCell className="whitespace-nowrap">{job.startedAt ?? '—'}{job.finishedAt ? <><br /><span className="text-muted-foreground">完成 {job.finishedAt}</span></> : null}</TableCell><TableCell className="wrap-anywhere">{job.message || '—'}</TableCell></TableRow>)}</TableBody></Table> : <NoResults title="暂无作业记录" detail="第一批没有独立 worker；同步 Git 导入失败只影响该次导入。" />}
      </CardContent>
    </Card>
  </div>
}

export function AdminSettingsPage() {
  const { instance, user } = useAuth()
  const rows = [
    ['实例 ID', instance.id || '未知'],
    ['部署模式', instance.mode === 'public' ? '公网联网' : '内网离线'],
    ['自助注册', instance.registrationEnabled ? '已开启' : '已关闭'],
    ['独立预览站', instance.previewEnabled ? '已开启' : '已关闭'],
    ['LDAP 登录', instance.ldapEnabled ? '配置已开启' : '未开启'],
    ['OAuth2 / OIDC', instance.oidcEnabled ? '配置已开启' : '未开启'],
  ] as const
  return <div className="grid gap-4">
    <Note title="第一批未接入：实例策略、LDAP、OIDC">服务端保留身份绑定表与 501 端点，但第一批没有实现 LDAP/OAuth2/OIDC 登录，也没有实例策略写接口。本页只读展示当前会话返回的配置，不提供会显示“保存成功”的按钮；Git 允许主机由部署环境变量管理。</Note>
    <Card><CardHeader><CardTitle>实例设置</CardTitle><CardDescription>当前登录：{user?.displayName ?? '未知'}。以下值来自 GET /api/auth/session 的 instance 字段。</CardDescription></CardHeader>
      <CardContent><dl className="grid gap-2 text-sm">{rows.map(([label, value]) => <div key={label} className="grid grid-cols-[8rem_minmax(0,1fr)] gap-2"><dt className="font-medium">{label}</dt><dd className="wrap-anywhere">{value}</dd></div>)}</dl>
        <ul className="mt-4 grid gap-2 text-sm text-muted-foreground">
          <li>LDAP / OIDC 未接入：第一批仅本地账号；身份绑定端点返回 501，不得用演示登录代替。原因：目录服务与回调信任链需现场配置和单独验收。</li>
          <li>实例策略未接入：部署模式由环境变量决定，后台不能切换网络边界；没有注册开关写接口。</li>
          <li>预览应急停止：由部署配置 YAJI_PREVIEW_ENABLED 控制，Web 不提供“已关闭”的假开关。</li>
        </ul>
      </CardContent>
    </Card>
    <div className="grid gap-4 md:grid-cols-2">
      <Card><CardHeader><CardTitle>LDAP 登录</CardTitle><CardDescription>第一批未接入</CardDescription></CardHeader><CardContent className="text-sm text-muted-foreground">本地账号仍可用。服务端保留身份绑定表，但 LDAP 绑定/登录端点返回 501；原因：目录服务、证书与回调信任链需现场配置并单独验收，不能用前端演示代替。</CardContent></Card>
      <Card><CardHeader><CardTitle>OAuth2 / OIDC</CardTitle><CardDescription>第一批未接入</CardDescription></CardHeader><CardContent className="text-sm text-muted-foreground">第一批只支持本地用户名与密码；OIDC 绑定到雅集稳定账号 ID，不按邮箱合并。端点返回 501，需在真实身份提供商环境单独验收，Web 不显示可用的“绑定”按钮。</CardContent></Card>
    </div>
  </div>
}

export function AdminAuditPage() {
  const [input, setInput] = useState('')
  const [submitted, setSubmitted] = useState('')
  const query = useApiQuery(['admin-audit', submitted], () => api.audit(submitted, 50))
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setSubmitted(input.trim())
  }
  return <Card className="min-w-0">
    <CardHeader><CardTitle>操作审计</CardTitle><CardDescription>按操作编号、操作者、动作、对象或理由查询；服务端只返回脱敏审计，不含秘密。</CardDescription></CardHeader>
    <CardContent className="grid min-w-0 gap-4">
      <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
        <FieldGroup className="min-w-0 flex-1"><Field><FieldLabel htmlFor="audit-query">查找审计记录</FieldLabel><Input id="audit-query" type="search" placeholder="记录编号、操作者、对象或动作" value={input} maxLength={120} onChange={event => setInput(event.target.value)} /></Field></FieldGroup>
        <Button type="submit" variant="outline">查询</Button>
      </form>
      {query.loading ? <LoadingBlock label="正在查询审计…" /> : query.error ? <ErrorBlock error={query.error} title="无法查询审计" onRetry={query.reload} />
        : query.data?.items.length ? <Table aria-label="操作审计"><TableHeader><TableRow><TableHead>时间</TableHead><TableHead>操作者</TableHead><TableHead>动作</TableHead><TableHead>对象</TableHead><TableHead>理由</TableHead></TableRow></TableHeader><TableBody>{query.data.items.map(record => <TableRow key={record.id}><TableCell className="whitespace-nowrap">{record.at ?? '未知'}</TableCell><TableCell>{record.actor}</TableCell><TableCell className="min-w-24 whitespace-normal">{record.action}<code className="mt-1 block max-w-42 text-xs text-muted-foreground wrap-anywhere">{record.id}</code></TableCell><TableCell className="min-w-28 whitespace-normal wrap-anywhere">{record.target}</TableCell><TableCell className="min-w-32 whitespace-normal wrap-anywhere">{record.reason || '—'}</TableCell></TableRow>)}</TableBody></Table> : <NoResults title="没有匹配的审计记录" detail="试试缩短关键词或清空查询。" />}
    </CardContent>
  </Card>
}
