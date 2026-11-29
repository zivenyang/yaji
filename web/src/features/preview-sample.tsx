import { getRouteApi, Link } from '@tanstack/react-router'
import { ArrowLeft, ExternalLink, RefreshCw } from 'lucide-react'
import type { ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { api, ApiError } from '@/lib/api'
import { selectFixedVersion } from '@/lib/api-mapping'
import type { PreviewTicket, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'

const previewRoute = getRouteApi('/preview/$workId')

type PreviewActionProps = { work: WorkCard; version: VersionView; className?: string }

/** Detail-page entry to the dedicated ticket page; the version id stays fixed. */
export function ImmersivePreviewAction({ work, version, className }: PreviewActionProps) {
  return <Button asChild className={className}>
    <Link to="/preview/$workId" params={{ workId: work.id }} search={{ version: version.id }} target="_blank" rel="noopener noreferrer">
      <ExternalLink data-icon="inline-start" aria-hidden="true" />在新窗口打开预览
    </Link>
  </Button>
}

type TicketProblem = { title: string; detail: string; retry: boolean; login: boolean }

function describeTicketProblem(error: ApiError): TicketProblem {
  if (error.status === 401) return { title: '需要登录后才能预览', detail: '此预览票据绑定当前查看者。登录后重新申请票据；不会绕过版本权限。', retry: true, login: true }
  if (error.status === 403) return { title: '没有预览权限', detail: '当前账号无权查看这个版本的预览。私有作品需要所有者或获准查看的账号。', retry: false, login: false }
  if (error.code === 'csrf_invalid') return { title: '会话安全校验失败', detail: 'CSRF 校验未通过。刷新页面或重新登录后再申请预览票据；不会绕过版本权限。', retry: true, login: true }
  if (error.status === 404) {
    const closed = /预览.*(关闭|不可用|未启用)|preview.*(disabled|unavailable)/i.test(error.message)
    if (closed) return { title: '预览服务已关闭', detail: error.message || '实例通过 YAJI_PREVIEW_ENABLED=false 关闭了全部预览。', retry: true, login: false }
    return { title: '作品或版本不可见', detail: `${error.message || '作品可能已转私、版本可能已撤回，或你没有访问权限。'} 固定版预览不会自动回退到其他版本。`, retry: false, login: false }
  }
  if (error.status === 409 || error.status === 415) return { title: '此版本没有可用预览', detail: error.message || '服务端拒绝为该版本签发预览票据。可能是版本状态变化、文件类型不支持或预览已关闭。', retry: false, login: false }
  if (error.status === 503) return { title: '预览服务当前不可用', detail: '实例可能通过 YAJI_PREVIEW_ENABLED=false 临时关闭了全部预览。请联系管理员。', retry: true, login: false }
  if (error.code === 'preview_disabled' || error.code === 'preview_unavailable') return { title: '预览服务当前不可用', detail: error.message, retry: true, login: false }
  return { title: '无法申请预览票据', detail: error.message, retry: true, login: false }
}

function TicketFailure({ error, onRetry }: { error: ApiError; onRetry: () => void }) {
  const { openLogin } = useAuth()
  const problem = describeTicketProblem(error)
  return <Card><CardHeader><CardTitle>{problem.title}</CardTitle><CardDescription>{problem.detail}</CardDescription></CardHeader>
    <CardContent className="grid gap-3">
      <p className="text-xs text-muted-foreground">错误代码：{error.code || 'error'}{error.operationId ? ` · 操作编号：${error.operationId}` : ''}</p>
      <div className="flex flex-wrap gap-2">
        {problem.login ? <Button type="button" onClick={openLogin}>登录</Button> : null}
        {problem.retry ? <Button type="button" variant="outline" onClick={onRetry}><RefreshCw data-icon="inline-start" aria-hidden="true" />重新申请</Button> : null}
      </div>
    </CardContent>
  </Card>
}

function usePreviewTicket(work: WorkCard, version: VersionView) {
  const { user } = useAuth()
  return useApiQuery<PreviewTicket>(['preview-ticket', work.id, version.id, user?.id ?? 'guest'], () => api.previewTicket(work.id, version.id))
}

function TicketFrame({ work, version, immersive = false }: { work: WorkCard; version: VersionView; immersive?: boolean }) {
  const ticket = usePreviewTicket(work, version)
  if (ticket.loading) return <LoadingBlock label="正在申请独立预览票据…" />
  if (ticket.error) return <TicketFailure error={ticket.error} onRetry={ticket.reload} />
  if (!ticket.data) return null
  return <div className={cn('grid min-w-0 gap-2', immersive && 'min-h-0 flex-1 grid-rows-[minmax(0,1fr)_auto]')}>
    <iframe
      title={`${work.title}交互预览`}
      className={cn('w-full rounded-lg border bg-white', immersive ? 'h-full min-h-72' : 'h-64 sm:h-72')}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
      src={ticket.data.url}
    />
    <div className="flex flex-wrap items-center justify-between gap-2">
      <p className="text-xs text-muted-foreground wrap-anywhere">
        独立预览站：<code>{ticket.data.url}</code>{ticket.data.expiresAt ? ` · 票据到期 ${ticket.data.expiresAt}` : ''}
      </p>
      <Button asChild size="sm" variant="outline">
        <a href={ticket.data.url} target="_blank" rel="noopener noreferrer"><ExternalLink data-icon="inline-start" aria-hidden="true" />在新窗口打开独立预览站</a>
      </Button>
    </div>
  </div>
}

function ImmersiveLink({ work, version }: { work: WorkCard; version: VersionView }) {
  return <div className="flex justify-end">
    <Button asChild size="sm" variant="outline">
      <Link to="/preview/$workId" params={{ workId: work.id }} search={{ version: version.id }} target="_blank" rel="noopener noreferrer"><ExternalLink data-icon="inline-start" aria-hidden="true" />在新窗口打开独立预览站</Link>
    </Button>
  </div>
}

function FileEntryPreview({ work, version }: { work: WorkCard; version: VersionView }) {
  const entryPath = version.preview?.entryPath ?? ''
  const query = useApiQuery(['file-preview', work.id, version.id, entryPath], () => api.getFile(work.id, version.id, entryPath))
  if (query.loading) return <LoadingBlock label="正在读取文件预览…" />
  if (query.error) return <ErrorBlock error={query.error} title="无法读取文件预览" onRetry={query.reload} />
  return <div className="grid min-w-0 gap-2">
    <p className="text-xs text-muted-foreground wrap-anywhere">文件预览：<code>{entryPath}</code> · 只读文本，不执行 HTML/脚本</p>
    <pre tabIndex={0} aria-label="文件预览" className="min-h-0 max-h-96 min-w-0 overflow-auto rounded-md bg-muted p-3 text-sm whitespace-pre-wrap wrap-anywhere"><code>{query.data || '（空文件）'}</code></pre>
  </div>
}

function DocumentPreview({ work, version }: { work: WorkCard; version: VersionView }) {
  const entryPath = version.preview?.entryPath ?? ''
  const query = useApiQuery(['document-preview', work.id, version.id, entryPath], () => api.getFile(work.id, version.id, entryPath))
  if (query.loading) return <LoadingBlock label="正在读取文档内容…" />
  if (query.error) return <ErrorBlock error={query.error} title="无法读取文档" onRetry={query.reload} />
  const text = query.data ?? ''
  if (!text) return <p className="text-sm text-muted-foreground">文档为空或没有可读文本。</p>
  return <article aria-label="文档预览" className="grid min-w-0 gap-3 text-sm leading-relaxed wrap-anywhere">
    {text.split(/\n\n+/).map((block, index) => block.startsWith('# ') ? <h2 key={index} className="text-lg font-semibold">{block.slice(2)}</h2>
      : block.startsWith('## ') ? <h3 key={index} className="font-semibold">{block.slice(3)}</h3>
        : <p key={index} className="whitespace-pre-line">{block}</p>)}
  </article>
}

/** Inline preview on the work detail page. Web content only runs in the ticket iframe. */
export function WorkPreview({ work, version }: { work: WorkCard; version: VersionView }) {
  if (version.preview?.kind === 'web') return <TicketFrame work={work} version={version} />
  if (version.preview?.kind === 'document') return <div className="grid gap-3"><DocumentPreview work={work} version={version} /><ImmersiveLink work={work} version={version} /></div>
  if (version.preview?.kind === 'file') return <div className="grid gap-3"><FileEntryPreview work={work} version={version} /><ImmersiveLink work={work} version={version} /></div>
  return <p className="text-sm text-muted-foreground">此版本没有可预览的入口。可在下方目录读取只读文件，运行条件与来源见「依赖」。</p>
}

export function ImmersivePreviewRoute() {
  const { workId } = previewRoute.useParams()
  const { version: requested } = previewRoute.useSearch()
  const { user, openLogin } = useAuth()
  const query = useApiQuery(['preview-work', workId, requested, user?.id ?? 'guest'], async () => {
    if (requested !== undefined && requested.trim() === '') throw new ApiError(400, 'invalid_version_query', '版本参数格式不正确。')
    return api.getWork(workId, requested || undefined)
  })
  const view = query.data
  const selected = view ? selectFixedVersion(view, requested) : null

  let content: ReactNode
  if (query.loading) content = <LoadingBlock label="正在读取固定版本…" />
  else if (query.error) {
    if (query.error.code === 'version_not_found' || query.error.code === 'invalid_version_query') content = <NoResults title="找不到固定版本" detail="显式版本不存在、格式错误或已被移除。固定版预览不会自动回退到推荐版。" />
    else content = <div className="grid gap-3"><ErrorBlock error={query.error} title="无法打开预览" onRetry={query.reload} />{query.error.status === 401 ? <Button type="button" className="justify-self-start" onClick={openLogin}>登录</Button> : null}</div>
  } else if (!view) content = <LoadingBlock label="正在读取固定版本…" />
  else if (!selected?.version) content = <NoResults title={requested ? '找不到固定版本' : '当前没有推荐版本'} detail="固定版预览不会自动切换到其他版本。" />
  else if (selected.version.status !== 'published') content = <NoResults title="该版本不可预览" detail={`版本状态为「${selected.version.status}」；只有已发布版本可以申请预览票据。不会自动回退。`} />
  else if (!selected.version.preview) content = <NoResults title="此版本没有可预览的入口" detail="可在作品详情查看目录、依赖与版本状态。" />
  else content = <div className="grid min-w-0 flex-1 gap-3"><TicketFrame work={view.work} version={selected.version} immersive /></div>

  return <main className="mx-auto flex min-h-dvh w-full max-w-[100rem] flex-col gap-3 p-4 sm:px-6">
    <header className="flex flex-wrap items-center justify-between gap-2 border-b pb-3">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <h1 className="text-lg font-semibold wrap-anywhere">{view?.work.title ?? '作品预览'}</h1>
        {selected?.version ? <Badge variant="outline">{selected.version.id} · {selected.version.semver}</Badge> : null}
        {view?.work.visibility === 'private' ? <Badge variant="secondary">私有 · 票据绑定当前查看者</Badge> : null}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {view
          ? <Button asChild size="sm" variant="outline"><Link to="/works/$workId" params={{ workId: view.work.id }} search={selected?.version ? { version: selected.version.id } : {}}><ArrowLeft data-icon="inline-start" aria-hidden="true" />作品详情</Link></Button>
          : <Button asChild size="sm" variant="outline"><Link to="/">返回发现</Link></Button>}
      </div>
    </header>
    <p className="text-xs text-muted-foreground">独立预览站与主站不同源，只通过限时授权票据读取这一个固定版本；撤回、转私或禁用后新请求立即失效，已加载内容不追回。</p>
    {content}
  </main>
}
