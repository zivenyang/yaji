import { getRouteApi, Link } from '@tanstack/react-router'
import { ExternalLink, GitBranch, Plus, RefreshCw, Upload } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'
import { ActionStatus, ErrorBlock, ErrorDetails, FormError, LoadingBlock } from '@/components/async-state'
import { LoginRequired } from '@/features/auth-dialog'
import { NoResults, Note, PageHeading } from '@/components/review-ui'
import { WorkTagBadges, WorkTagInput } from '@/components/work-tags'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import {
  approvalStatusLabels, describeVersionTime, feedbackStatusLabel, versionStatusLabel,
} from '@/lib/api-mapping'
import type { Approval, Feedback, User, VersionSummary, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { parseWorkTags, validateWorkTags, workKinds, type WorkKind } from '@/lib/domain'
import { useAction, useApiQuery } from '@/lib/use-api'

const studioRoute = getRouteApi('/studio')
const studioWorkRoute = getRouteApi('/studio/works/$workId')

export function StudioPage() {
  const { status, user } = useAuth()
  if (status === 'loading') return <LoadingBlock label="正在读取登录状态…" />
  if (!user) return <div className="grid gap-4">
    <PageHeading category="创作者工作台" title="我的作品与改进" description="登录后管理自己的作品、待发布版本、维护者质量问题和提交的反馈。" />
    <LoginRequired title="登录后查看我的作品" detail="草稿、私有作品、待发布版本和 Fork 副本只在你的账号下显示。" />
  </div>
  return <StudioContent user={user} />
}

function StudioContent({ user }: { user: User }) {
  const search = studioRoute.useSearch()
  const navigate = studioRoute.useNavigate()
  const [createOpen, setCreateOpen] = useState(search.create === '1')
  useEffect(() => { if (search.create === '1') setCreateOpen(true) }, [search.create])
  const worksQuery = useApiQuery(['me-works', user.id], () => api.meWorks())
  const approvalsQuery = useApiQuery(['my-approvals', user.id], () => api.approvals('pending'))
  const qualityQuery = useApiQuery(['me-feedback-todo', user.id], () => api.meFeedbackTodo())
  const submittedQuery = useApiQuery(['me-feedback', user.id], () => api.meFeedback())

  function closeCreate() {
    setCreateOpen(false)
    if (search.create === '1') void navigate({ search: {}, replace: true })
  }

  return <div className="grid gap-6">
    <PageHeading category="创作者工作台" title="我的作品与改进" description="管理自己的作品与待发布版本；把版本反馈对应到真实修复版。所有状态均来自服务端。" action={<Button type="button" onClick={() => setCreateOpen(true)}><Plus data-icon="inline-start" aria-hidden="true" />新建作品</Button>} />
    {approvalsQuery.data?.items.filter(approval => approval.requester.id === user.id).length ? <Card>
      <CardHeader><CardTitle>待批准的公开申请</CardTitle><CardDescription>首次公开需要管理员批准；未批准前作品保持私有，不会出现在发现流。发起人不能自批。<Button type="button" size="xs" variant="outline" className="ml-2" onClick={() => { approvalsQuery.reload(); worksQuery.reload() }}>刷新状态</Button></CardDescription></CardHeader>
      <CardContent className="grid gap-2">
        {approvalsQuery.data.items.filter(approval => approval.requester.id === user.id).map(approval => {
          const work = worksQuery.data?.items.find(item => item.id === approval.targetId)
          return <div key={approval.id} className="grid gap-1 rounded-md border p-3 text-sm">
            <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{approval.action === 'work.publish' ? '作品首次公开' : approval.action}</span><Badge variant="outline">{approvalStatusLabels[approval.status]}</Badge>{work ? <span className="text-muted-foreground">{work.title}</span> : null}</div>
            <p className="text-xs text-muted-foreground wrap-anywhere">approvalId: {approval.id} · 创建 {approval.createdAt ?? '未知'} · 到期 {approval.expiresAt ?? '未知'}</p>
          </div>
        })}
      </CardContent>
    </Card> : null}
    <Tabs defaultValue="works">
      <TabsList aria-label="工作台分类" className="h-auto max-w-full flex-wrap justify-start">
        <TabsTrigger value="works">我的作品与发版</TabsTrigger>
        <TabsTrigger value="quality">待我处理</TabsTrigger>
        <TabsTrigger value="submitted">我提交的</TabsTrigger>
      </TabsList>
      <TabsContent value="works" className="grid gap-3">
        {worksQuery.loading ? <LoadingBlock label="正在读取我的作品…" />
          : worksQuery.error ? <ErrorBlock error={worksQuery.error} title="无法读取我的作品" onRetry={worksQuery.reload} />
            : worksQuery.data?.items.length ? worksQuery.data.items.map(work => <MyWorkCard key={work.id} work={work} onChanged={worksQuery.reload} onApprovalChanged={approvalsQuery.reload} />)
              : <NoResults title="还没有作品" detail="先创建私有作品，再上传单文件或 ZIP 作为第一个版本。" />}
      </TabsContent>
      <TabsContent value="quality" className="grid gap-3">
        {qualityQuery.loading ? <LoadingBlock label="正在读取维护者队列…" />
          : qualityQuery.error ? <ErrorBlock error={qualityQuery.error} title="无法读取质量问题队列" onRetry={qualityQuery.reload} />
            : qualityQuery.data?.items.length ? qualityQuery.data.items.map(item => <QualityTodoCard key={item.id} item={item} onChanged={qualityQuery.reload} />)
              : <NoResults title="没有维护者可见的问题" detail="版本级质量问题会在这里汇总；举报在管理后台单独处理。" />}
      </TabsContent>
      <TabsContent value="submitted" className="grid gap-3">
        {submittedQuery.loading ? <LoadingBlock label="正在读取我提交的记录…" />
          : submittedQuery.error ? <ErrorBlock error={submittedQuery.error} title="无法读取我提交的反馈" onRetry={submittedQuery.reload} />
            : submittedQuery.data?.items.length ? submittedQuery.data.items.map(item => <SubmissionCard key={item.id} item={item} />)
              : <NoResults title="还没有反馈或举报" detail="可以从作品详情提交固定版本的问题，之后在这里查看处理状态。" />}
      </TabsContent>
    </Tabs>
    <CreateWorkDialog open={createOpen} onClose={closeCreate} />
  </div>
}

function MyWorkCard({ work, onChanged, onApprovalChanged }: { work: WorkCard; onChanged: () => void; onApprovalChanged: () => void }) {
  return <Card className="min-w-0">
    <CardHeader>
      <CardTitle><Link to="/works/$workId" params={{ workId: work.id }} className="hover:underline">{work.title}</Link></CardTitle>
      <CardDescription>{workKinds[work.kind]} · {work.visibility === 'public' ? '公开' : '私有'} · 推荐版本 {work.recommendedVersionId ?? '未设置'}{work.featured ? ' · 精选' : ''}</CardDescription>
    </CardHeader>
    <CardContent className="grid gap-2">
      {work.tags.length ? <WorkTagBadges tags={work.tags} /> : null}
      <MyWorkVersions work={work} />
      <VisibilityActions work={work} onChanged={onChanged} onApprovalChanged={onApprovalChanged} />
    </CardContent>
    <CardFooter className="flex flex-wrap gap-2">
      <Button asChild size="sm"><Link to="/studio/works/$workId" params={{ workId: work.id }}><Upload data-icon="inline-start" aria-hidden="true" />上传与发版</Link></Button>
      <Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{ workId: work.id }}><ExternalLink data-icon="inline-start" aria-hidden="true" />查看作品</Link></Button>
    </CardFooter>
  </Card>
}

function MyWorkVersions({ work }: { work: WorkCard }) {
  const query = useApiQuery(['my-work-versions', work.id], () => api.listWorkVersions(work.id))
  if (query.loading) return <p className="text-xs text-muted-foreground">正在读取版本…</p>
  if (query.error) return <p className="text-xs text-muted-foreground">版本读取失败：{query.error.message}</p>
  const versions = query.data?.items ?? []
  if (!versions.length) return <p className="text-xs text-muted-foreground">尚无版本；可进入「上传与发版」创建第一个版本。</p>
  return <div className="grid gap-1 text-xs text-muted-foreground">
    {versions.slice(0, 4).map(version => <div key={version.id} className="flex flex-wrap items-center gap-2">
      <span className="wrap-anywhere">{version.semver} · {version.notes || '无说明'}</span>
      <Badge variant="outline">{versionStatusLabel(version.status)}</Badge>
      {work.recommendedVersionId === version.id ? <Badge variant="secondary">推荐</Badge> : null}
    </div>)}
    {versions.length > 4 ? <p>另有 {versions.length - 4} 个版本；进入「上传与发版」查看。</p> : null}
  </div>
}

function VisibilityActions({ work, onChanged, onApprovalChanged }: { work: WorkCard; onChanged: () => void; onApprovalChanged: () => void }) {
  const action = useAction()
  const [approval, setApproval] = useState<{ id: string | null; status: Approval['status'] } | null>(null)
  const [checking, setChecking] = useState(false)
  const [confirmPrivate, setConfirmPrivate] = useState(false)

  async function change(visibility: 'public' | 'private') {
    const result = await action.run(() => api.setVisibility(work.id, visibility))
    if (!result) return
    if (result.approvalRequired) {
      setApproval({ id: result.approvalId, status: result.approval?.status ?? 'pending' })
      onApprovalChanged()
      action.setMessage(`首次公开需要管理员审批，当前仍未公开。审批编号：${result.approvalId ?? '未返回'}`)
      return
    }
    setApproval(null)
    action.setMessage(visibility === 'public' ? '作品已公开。' : '作品已转为私有。')
    onChanged()
  }

  async function checkApproval() {
    if (!approval?.id) return
    setChecking(true)
    try {
      const current = await api.approval(approval.id)
      setApproval({ id: current.id, status: current.status })
      if (current.status === 'approved' || current.status === 'consumed') { onChanged(); onApprovalChanged() }
    } catch (cause) {
      action.setMessage(cause instanceof Error ? cause.message : '无法查询审批状态。')
    } finally {
      setChecking(false)
    }
  }

  return <div className="grid gap-2">
    <div className="flex flex-wrap items-center gap-2">
      <Badge variant="outline">{work.visibility === 'public' ? '公开作品' : '私有作品'}</Badge>
      {work.visibility === 'private'
        ? <Button type="button" size="sm" variant="outline" disabled={action.pending || work.recommendedVersionId === null} onClick={() => void change('public')}>申请公开{work.recommendedVersionId === null ? '（需先发布版本）' : ''}</Button>
        : <Button type="button" size="sm" variant="ghost" disabled={action.pending} onClick={() => setConfirmPrivate(true)}>转为私有</Button>}
    </div>
    {approval ? <div className="grid gap-2 rounded-md border p-3">
      <p className="text-sm">公开审批：<Badge variant="outline">{approvalStatusLabels[approval.status]}</Badge>{approval.id ? <span className="ml-2 text-xs text-muted-foreground wrap-anywhere">approvalId: {approval.id}</span> : null}</p>
      <p className="text-xs text-muted-foreground">未获得批准前，作品保持私有，不会出现在发现流。管理员在「管理后台 → 审批」处理；发起人不能自批。</p>
      {approval.id ? <Button type="button" size="xs" variant="outline" className="justify-self-start" disabled={checking} onClick={() => void checkApproval()}><RefreshCw data-icon="inline-start" aria-hidden="true" />{checking ? '正在查询…' : '查询审批状态'}</Button> : null}
    </div> : null}
    <ActionStatus message={action.message} error={action.error} />
    <Dialog open={confirmPrivate} onOpenChange={setConfirmPrivate}>
      <DialogContent>
        <DialogHeader><DialogTitle>转为私有？</DialogTitle><DialogDescription>转私立即生效：作品从发现流移除，已有 Fork 副本不受影响。不会撤回任何版本。</DialogDescription></DialogHeader>
        <DialogFooter><Button variant="outline" onClick={() => setConfirmPrivate(false)}>取消</Button><Button variant="destructive" disabled={action.pending} onClick={() => { setConfirmPrivate(false); void change('private') }}>转为私有</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
}

function CreateWorkDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const navigate = useNavigateSafe()
  const action = useAction()
  const [tagInput, setTagInput] = useState('')
  const [fieldError, setFieldError] = useState('')
  const tags = parseWorkTags(tagInput)
  const tagError = validateWorkTags(tags)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const title = String(form.get('title') ?? '').trim()
    const kind = String(form.get('kind') ?? 'skill')
    const summary = String(form.get('summary') ?? '').trim()
    if (!title) { setFieldError('请填写作品标题。'); return }
    if (!Object.hasOwn(workKinds, kind)) return
    const work = await action.run(() => api.createWork({ title, kind: kind as WorkKind, summary, tags, allowFork: false }))
    if (!work) return
    setTagInput('')
    setFieldError('')
    onClose()
    navigate({ to: '/studio/works/$workId', params: { workId: work.id } })
  }
  return <Dialog open={open} onOpenChange={value => { if (!value) { setTagInput(''); setFieldError(''); action.reset(); onClose() } }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader><DialogTitle>新建作品</DialogTitle><DialogDescription>新作品默认私有、禁止 Fork、没有推荐版本。创建后再上传单文件或 ZIP，并显式发布。</DialogDescription></DialogHeader>
      <form onSubmit={submit} className="grid gap-4">
        <FieldGroup>
          <FieldGroup className="grid gap-4 sm:grid-cols-2">
            <Field><FieldLabel htmlFor="new-title">作品标题</FieldLabel><Input id="new-title" name="title" maxLength={80} required /></Field>
            <Field><FieldLabel htmlFor="new-kind">作品类型</FieldLabel><Select name="kind" defaultValue="skill"><SelectTrigger id="new-kind" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup>{Object.entries(workKinds).map(([value, label]) => <SelectItem key={value} value={value}>{label}</SelectItem>)}</SelectGroup></SelectContent></Select></Field>
          </FieldGroup>
          <Field><FieldLabel htmlFor="new-summary">作品说明</FieldLabel><Textarea id="new-summary" name="summary" maxLength={400} /></Field>
          <WorkTagInput value={tagInput} count={tags.length} error={tagError} onChange={setTagInput} />
        </FieldGroup>
        <ActionStatus message={action.message} error={action.error} />
        <FormError message={fieldError} />
        <DialogFooter><Button type="button" variant="outline" onClick={onClose}>取消</Button><Button type="submit" disabled={action.pending || !!tagError}>{action.pending ? '正在创建…' : '创建私有作品'}</Button></DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
}

function useNavigateSafe() {
  // Route API hook keeps the typed destination without importing the router.
  return studioRoute.useNavigate()
}

export function StudioWorkRoute() {
  const { workId } = studioWorkRoute.useParams()
  const { status, user } = useAuth()
  if (status === 'loading') return <LoadingBlock label="正在读取登录状态…" />
  if (!user) return <LoginRequired title="登录后管理作品" detail="只有作品所有者或有发布权限的账号可以上传与发版。" />
  return <WorkStudioContent workId={workId} user={user} />
}

function WorkStudioContent({ workId, user }: { workId: string; user: User }) {
  const workQuery = useApiQuery(['studio-work', workId, user.id], () => api.getWork(workId))
  const versionsQuery = useApiQuery(['studio-versions', workId], () => api.listWorkVersions(workId))
  const approvalsQuery = useApiQuery(['studio-approvals', workId, user.id], () => api.approvals('pending'))
  const [file, setFile] = useState<File | null>(null)
  const [semver, setSemver] = useState('v1.0.0')
  const [notes, setNotes] = useState('')
  const [previewEntry, setPreviewEntry] = useState('')
  const [fieldError, setFieldError] = useState('')
  const [uploadKey, setUploadKey] = useState(0)
  const uploadAction = useAction()
  const [withdrawTarget, setWithdrawTarget] = useState<VersionSummary | null>(null)
  const [withdrawReason, setWithdrawReason] = useState('')
  const withdrawAction = useAction()

  if (workQuery.loading) return <div className="grid gap-4"><LoadingBlock label="正在读取作品…" /></div>
  if (workQuery.error) {
    if (workQuery.error.status === 404) return <NoResults title="作品不存在或无权管理" detail="只有作品所有者或获授权账号可以上传版本。" />
    return <div className="grid gap-4"><ErrorBlock error={workQuery.error} title="无法读取作品" onRetry={workQuery.reload} /></div>
  }
  const work = workQuery.data?.work
  if (!work) return <LoadingBlock />
  const currentWork = work
  if (!work.capabilities.canEdit) return <div className="grid gap-4"><NoResults title="没有维护权限" detail="当前账号不能为这件作品上传或发布版本。" /><Button asChild variant="outline" className="justify-self-start"><Link to="/studio" search={{}}>返回工作台</Link></Button></div>

  async function upload(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!file) { setFieldError('请选择单文件或 ZIP 制品。'); return }
    if (!/^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(semver.trim())) { setFieldError('版本号格式应如 v1.0.0。'); return }
    if (file.size > 10 * 1024 * 1024) { setFieldError('第一批上传上限为 10 MiB。'); return }
    if (!notes.trim()) { setFieldError('请填写发版说明。'); return }
    setFieldError('')
    const version = await uploadAction.run(() => api.createVersion(currentWork.id, {
      semver: semver.trim(), notes: notes.trim(), artifact: file,
      previewEntry: previewEntry.trim() || undefined,
    }), result => `版本 ${result.semver}（${result.id}）已上传并通过校验，状态：${versionStatusLabel(result.status)}。尚未发布。`)
    if (version) {
      setFile(null)
      setNotes('')
      setPreviewEntry('')
      setUploadKey(value => value + 1)
      versionsQuery.reload()
      workQuery.reload()
    }
  }

  async function publish(version: VersionSummary) {
    const result = await uploadAction.run(() => api.publishVersion(currentWork.id, version.id), `版本 ${version.semver} 已发布。`)
    if (result !== undefined) {
      versionsQuery.reload()
      workQuery.reload()
    }
  }

  async function withdraw() {
    const target = withdrawTarget
    if (!target) return
    const reason = withdrawReason.trim()
    if (reason.length < 2) return
    const result = await withdrawAction.run(() => api.withdrawVersion(currentWork.id, target.id, reason), `版本 ${target.semver} 已撤回；固定链接不会回退，其他版本不受影响。`)
    if (result !== undefined) {
      setWithdrawTarget(null)
      setWithdrawReason('')
      versionsQuery.reload()
      workQuery.reload()
    }
  }

  return <div className="grid gap-5">
    <PageHeading category="创作者工作台 / 发版" title={work.title} description={`${workKinds[work.kind]} · ${work.visibility === 'public' ? '公开' : '私有'} · 推荐版本 ${work.recommendedVersionId ?? '未设置'}`} action={<Button asChild variant="outline"><Link to="/studio" search={{}}>返回工作台</Link></Button>} />
    <div className="flex flex-wrap items-center gap-2"><Badge variant="outline">{work.visibility === 'public' ? '公开' : '私有'}</Badge>{work.tags.length ? <WorkTagBadges tags={work.tags} /> : null}</div>

    <Card>
      <CardHeader><CardTitle>上传新版本</CardTitle><CardDescription>支持单文件或 ZIP（≤10 MiB）。服务端同步校验；成功返回 ready 版本，仍须显式发布。已发布版本不可覆盖。</CardDescription></CardHeader>
      <CardContent>
        <form onSubmit={upload} className="grid gap-4" noValidate>
          <FieldGroup>
            <Field><FieldLabel htmlFor="artifact-file">制品文件（单文件或 ZIP）</FieldLabel><Input key={uploadKey} id="artifact-file" type="file" onChange={event => setFile(event.target.files?.[0] ?? null)} /><FieldDescription>{file ? `${file.name} · ${(file.size / 1024).toFixed(1)} KiB` : '第一批上限 10 MiB；不执行上传内容。'}</FieldDescription></Field>
            <FieldGroup className="grid gap-4 sm:grid-cols-2">
              <Field><FieldLabel htmlFor="artifact-semver">版本号</FieldLabel><Input id="artifact-semver" value={semver} maxLength={40} onChange={event => setSemver(event.target.value)} /></Field>
              <Field><FieldLabel htmlFor="artifact-entry">预览入口（选填）</FieldLabel><Input id="artifact-entry" value={previewEntry} maxLength={200} placeholder="例如 index.html" onChange={event => setPreviewEntry(event.target.value)} /><FieldDescription>服务端按清单校验该路径。</FieldDescription></Field>
            </FieldGroup>
            <Field><FieldLabel htmlFor="artifact-notes">发版说明</FieldLabel><Textarea id="artifact-notes" value={notes} maxLength={400} onChange={event => setNotes(event.target.value)} /><FieldDescription>说明本次改了什么；发布后此版本不可覆盖。</FieldDescription></Field>
          </FieldGroup>
          {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
          <ActionStatus message={uploadAction.message} error={uploadAction.error} />
          <ErrorDetails error={uploadAction.error} />
          <Button type="submit" className="justify-self-start" disabled={uploadAction.pending}><Upload data-icon="inline-start" aria-hidden="true" />{uploadAction.pending ? '正在上传并校验…' : '上传并校验'}</Button>
        </form>
      </CardContent>
    </Card>

    <WorkSettingsCard work={work} versions={versionsQuery.data?.items ?? []} onChanged={() => { workQuery.reload(); versionsQuery.reload() }} />

    <Card>
      <CardHeader><CardTitle>版本与发布状态</CardTitle><CardDescription>ready 版本可发布；published 版本可撤回指定版。撤回推荐版会把推荐指针置空，不回退。</CardDescription></CardHeader>
      <CardContent className="grid gap-3">
        {versionsQuery.loading ? <LoadingBlock label="正在读取版本…" />
          : versionsQuery.error ? <ErrorBlock error={versionsQuery.error} title="无法读取版本列表" onRetry={versionsQuery.reload} />
            : versionsQuery.data?.items.length ? <ul className="grid gap-2">{versionsQuery.data.items.map(version => <li key={version.id} className="grid gap-2 rounded-md border p-3">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="font-medium wrap-anywhere">{version.semver}</span><code className="text-xs text-muted-foreground wrap-anywhere">{version.id}</code>
                <Badge variant="outline">{versionStatusLabel(version.status)}</Badge>
                {work.recommendedVersionId === version.id ? <Badge variant="secondary">推荐</Badge> : null}
              </div>
              <p className="text-sm text-muted-foreground wrap-anywhere">{version.notes || '未填写发版说明'}</p>
              <p className="text-xs text-muted-foreground wrap-anywhere">{describeVersionTime(version)}{version.digest ? ` · ${version.digest.slice(0, 23)}…` : ''}</p>
              <div className="flex flex-wrap gap-2">
                {version.status === 'ready' ? <Button type="button" size="sm" disabled={uploadAction.pending} onClick={() => void publish(version)}>发布</Button> : null}
                {version.status === 'published' ? <Button type="button" size="sm" variant="ghost" onClick={() => { setWithdrawTarget(version); setWithdrawReason('') }}>撤回此版</Button> : null}
                <Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{ workId: work.id }} search={{ version: version.id }}>查看固定版</Link></Button>
              </div>
            </li>)}</ul>
              : <p className="text-sm text-muted-foreground">还没有版本。上传第一个单文件或 ZIP 后即可发布。</p>}
        <ActionStatus message={uploadAction.message} error={uploadAction.error} />
      </CardContent>
    </Card>

    <div className="grid gap-4 sm:grid-cols-2">
      <Card><CardHeader><CardTitle><h2>Git 导入</h2></CardTitle><CardDescription>第一批未在 Web 接通</CardDescription></CardHeader><CardContent className="text-sm text-muted-foreground"><Note title="Git 导入显示为未接入">服务端契约包含 `POST /api/works/{'{workId}'}/git-import`，但 Web 第一批不提供导入表单，也不会假装完成。请使用本地单文件/ZIP 上传，或等待后续接入并单独验收内网 Gitea。</Note></CardContent></Card>
      <Card><CardHeader><CardTitle><h2>可见性与审批</h2></CardTitle><CardDescription>首次公开由管理员审批，未批准不会出现在发现流。</CardDescription></CardHeader><CardContent><VisibilityActions work={work} onChanged={workQuery.reload} onApprovalChanged={() => { workQuery.reload(); approvalsQuery.reload() }} />
        {(() => {
          const pendingApproval = approvalsQuery.data?.items.find(approval => approval.targetId === work.id && approval.requester.id === user.id)
          return pendingApproval ? <p className="mt-2 rounded-md border p-3 text-sm">公开审批等待中 · <Badge variant="outline">{approvalStatusLabels[pendingApproval.status]}</Badge><span className="mt-1 block text-xs text-muted-foreground wrap-anywhere">approvalId: {pendingApproval.id} · 到期 {pendingApproval.expiresAt ?? '未知'}</span></p> : null
        })()}
        <p className="mt-2 text-sm text-muted-foreground"><GitBranch className="mr-1 inline size-4" aria-hidden="true" />Fork 副本是独立私有作品，不复制原作权限或历史。</p>
      </CardContent></Card>
    </div>

    <Dialog open={withdrawTarget !== null} onOpenChange={open => { if (!open) setWithdrawTarget(null) }}>
      <DialogContent>
        <DialogHeader><DialogTitle>撤回版本 {withdrawTarget?.semver}</DialogTitle><DialogDescription>只会撤回这一个版本；若它是推荐版，推荐指针会置空且不会回退。旧固定链接不会悄悄跳到其他版本。</DialogDescription></DialogHeader>
        <FieldGroup><Field><FieldLabel htmlFor="withdraw-reason">撤回理由（2–400 字）</FieldLabel><Textarea id="withdraw-reason" value={withdrawReason} maxLength={400} onChange={event => setWithdrawReason(event.target.value)} /></Field></FieldGroup>
        <ActionStatus error={withdrawAction.error} />
        <DialogFooter><Button variant="outline" onClick={() => setWithdrawTarget(null)}>取消</Button><Button variant="destructive" disabled={withdrawAction.pending || withdrawReason.trim().length < 2} onClick={() => void withdraw()}>{withdrawAction.pending ? '正在撤回…' : '确认撤回'}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
}

function WorkSettingsCard({ work, versions, onChanged }: { work: WorkCard; versions: VersionSummary[]; onChanged: () => void }) {
  const action = useAction()
  const [summary, setSummary] = useState(work.summary)
  const [allowFork, setAllowFork] = useState(work.allowFork)
  const [recommended, setRecommended] = useState(work.recommendedVersionId ?? 'none')
  useEffect(() => {
    setSummary(work.summary)
    setAllowFork(work.allowFork)
    setRecommended(work.recommendedVersionId ?? 'none')
  }, [work.summary, work.allowFork, work.recommendedVersionId])
  const published = versions.filter(version => version.status === 'published')

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const nextRecommended = recommended === 'none' ? null : recommended
    const result = await action.run(() => api.updateWork(work.id, {
      summary: summary.trim(),
      ...(work.visibility === 'public' && allowFork !== work.allowFork ? { allowFork } : {}),
      ...(nextRecommended !== work.recommendedVersionId ? { recommendedVersionId: nextRecommended } : {}),
    }), '作品设置已保存；未创建新版本，修改标签/摘要不会改变版本身份。')
    if (result) onChanged()
  }

  return <Card>
    <CardHeader><CardTitle>作品设置</CardTitle><CardDescription>摘要、允许 Fork 与推荐版本是可变作品状态，不属于版本身份。允许 Fork 只在公开作品上生效；推荐版本必须是已发布版本，可置空但不会自动回退。</CardDescription></CardHeader>
    <CardContent>
      <form onSubmit={save} className="grid gap-4">
        <FieldGroup>
          <Field><FieldLabel htmlFor="work-summary">作品摘要</FieldLabel><Textarea id="work-summary" value={summary} maxLength={400} onChange={event => setSummary(event.target.value)} /><FieldDescription>不创建新版本。修改标签请回到作品详情由维护者编辑。</FieldDescription></Field>
          <FieldGroup className="grid gap-4 sm:grid-cols-2">
            <Field><FieldLabel htmlFor="work-fork">允许 Fork</FieldLabel><Select value={allowFork ? 'yes' : 'no'} onValueChange={value => setAllowFork(value === 'yes')} disabled={work.visibility !== 'public'}><SelectTrigger id="work-fork" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="no">不允许</SelectItem><SelectItem value="yes">公开后允许 Fork</SelectItem></SelectGroup></SelectContent></Select><FieldDescription>{work.visibility === 'public' ? 'Fork 只复制所选已发布版本的快照。' : '作品私有，先完成公开审批后才能允许 Fork。'}</FieldDescription></Field>
            <Field><FieldLabel htmlFor="work-recommended">推荐版本</FieldLabel><Select value={recommended} onValueChange={setRecommended}><SelectTrigger id="work-recommended" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="none">不设置推荐版</SelectItem>{published.map(version => <SelectItem key={version.id} value={version.id}>{version.semver} · {version.id}</SelectItem>)}</SelectGroup></SelectContent></Select><FieldDescription>只列出已发布版本；发布新版本不会自动覆盖已有推荐指针。</FieldDescription></Field></FieldGroup>
        </FieldGroup>
        <ActionStatus message={action.message} error={action.error} />
        <Button type="submit" className="justify-self-start" variant="outline" disabled={action.pending}>{action.pending ? '正在保存…' : '保存作品设置'}</Button>
      </form>
    </CardContent>
  </Card>
}

function QualityTodoCard({ item, onChanged }: { item: Feedback; onChanged: () => void }) {
  const track = useAction()
  const versionQuery = useApiQuery(['quality-versions', item.work.id], () => api.listWorkVersions(item.work.id))
  const [explanation, setExplanation] = useState('')
  const [fixedVersionId, setFixedVersionId] = useState('')
  const [fieldError, setFieldError] = useState('')
  const resolve = useAction()
  const versions = versionQuery.data?.items ?? []
  const reported = versions.find(version => version.id === item.versionId)
  // 与服务端规则一致：只允许关联同作品、已发布、未撤回且发布时间晚于被反馈版本的修复版。
  const fixes = versions.filter(version => version.status === 'published' && version.id !== item.versionId &&
    (!reported?.publishedAt || (version.publishedAt != null && version.publishedAt > reported.publishedAt)))

  async function startTracking() {
    const result = await track.run(() => api.trackFeedback(item.id), '已标记为跟进中。')
    if (result !== undefined) onChanged()
  }

  async function resolveItem() {
    const clean = explanation.trim()
    if (!clean) { setFieldError('请填写提交者可见的处理说明。'); return }
    if (fixes.length && fixedVersionId && !fixes.some(version => version.id === fixedVersionId)) { setFieldError('所选修复版已不可用，请重新选择。'); return }
    setFieldError('')
    const result = await resolve.run(() => api.resolveFeedback(item.id, { explanation: clean, fixedVersionId: fixedVersionId || undefined }), '已解决；提交者可在「我提交的」看到回复并打开关联修复版。')
    if (result !== undefined) onChanged()
  }

  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{item.work.title} · {item.versionId} · {item.reporter.displayName} · {item.createdAt ?? ''}</CardDescription></CardHeader>
    <CardContent className="grid gap-3 text-sm">
      <div><Badge variant="outline">{feedbackStatusLabel(item.status)}</Badge></div>
      <p><strong>期望：</strong>{item.expected || '未填写'}</p>
      <p><strong>实际：</strong>{item.actual}</p>
      {item.environment ? <p className="text-muted-foreground">运行条件：{item.environment}</p> : null}
      {item.resolution ? <p><strong>处理记录：</strong>{item.resolution.explanation}{item.resolution.fixedVersion ? ` · 修复版 ${item.resolution.fixedVersion}` : ''}</p> : null}
      {item.status === 'tracking' ? <div className="grid gap-3">
        <FieldGroup>
          <Field><FieldLabel htmlFor={`${item.id}-fix`}>关联修复版本（选填）</FieldLabel>
            <Select value={fixedVersionId || 'none'} onValueChange={value => setFixedVersionId(value === 'none' ? '' : value)}><SelectTrigger id={`${item.id}-fix`}><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="none">不关联版本</SelectItem>{fixes.map(version => <SelectItem key={version.id} value={version.id}>{version.semver} · {versionStatusLabel(version.status)}{item.resolution?.fixedVersionId === version.id ? ' · 已关联' : ''}</SelectItem>)}</SelectGroup></SelectContent></Select>
            <FieldDescription>只可关联同作品、已发布、未撤回且晚于被反馈版本的版本；服务端会再次校验。关联不代表验证通过。</FieldDescription>
          </Field>
          <Field><FieldLabel htmlFor={`${item.id}-explanation`}>处理说明（提交者可见）</FieldLabel><Textarea id={`${item.id}-explanation`} value={explanation} maxLength={400} onChange={event => setExplanation(event.target.value)} /></Field>
        </FieldGroup>
        {versionQuery.error ? <p className="text-xs text-muted-foreground">版本列表读取失败，可能无法选择修复版：{versionQuery.error.message}</p> : null}
        {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
        <ActionStatus error={resolve.error} />
      </div> : null}
    </CardContent>
    {item.status === 'open' || item.status === 'tracking' ? <CardFooter className="flex-wrap gap-2">
      {item.status === 'open' ? <Button type="button" size="sm" variant="outline" disabled={track.pending} onClick={() => void startTracking()}>{track.pending ? '正在更新…' : '开始跟进'}</Button> : null}
      {item.status === 'tracking' ? <Button type="button" size="sm" disabled={resolve.pending} onClick={() => void resolveItem()}>{resolve.pending ? '正在提交…' : '标记已解决'}</Button> : null}
    </CardFooter> : null}
  </Card>
}

function SubmissionCard({ item }: { item: Feedback }) {
  const fixed = item.resolution?.fixedVersionId
  return <Card className="min-w-0 wrap-anywhere">
    <CardHeader><CardTitle>{item.title}</CardTitle><CardDescription>{item.kind === 'report' ? '举报' : '质量反馈'} · {item.work.title} · 固定版 {item.versionId} · {item.createdAt ?? ''}</CardDescription></CardHeader>
    <CardContent className="grid gap-2 text-sm">
      <div><Badge variant="outline">{item.kind === 'report' && item.status === 'resolved' ? '已处置' : feedbackStatusLabel(item.status)}</Badge></div>
      <p>{item.actual}</p>
      {item.resolution ? <p><strong>维护者回复：</strong>{item.resolution.explanation}</p> : null}
      {item.resolution?.fixedVersion ? <p className="text-muted-foreground">关联修复版：{item.resolution.fixedVersion}</p> : null}
      <p className="text-xs text-muted-foreground">{item.kind === 'report' ? '举报由治理人员处置；内部理由不会自动公开。' : '维护者处理与修复版信息来自服务端。'}</p>
    </CardContent>
    <CardFooter className="flex flex-wrap gap-2">
      <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: item.work.id }} search={{ version: item.versionId }}>查看对应版次</Link></Button>
      {fixed ? <Button asChild variant="outline" size="sm"><Link to="/works/$workId" params={{ workId: item.work.id }} search={{ version: fixed }}>查看修复版</Link></Button> : null}
    </CardFooter>
  </Card>
}
