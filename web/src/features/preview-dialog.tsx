import { Link } from '@tanstack/react-router'
import {
  ArrowRight, Bookmark, Copy, Download, ExternalLink, Eye, FileArchive, FileCode, FileText,
  Heart, Image as ImageIcon, Maximize2, MessageSquare, Monitor, RefreshCw, Scale, Shield, Share2, Terminal,
} from 'lucide-react'
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { WorkCover } from '@/components/work-cover'
import { WorkTagBadges } from '@/components/work-tags'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { api, type ApiError } from '@/lib/api'
import { canViewWorkInstalls, selectFixedVersion } from '@/lib/api-mapping'
import type { User, VersionSummary, VersionView, WorkCard, WorkStatsResponse } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { formatDateTime, type Language } from '@/lib/i18n'
import { handoffActionText, handoffKind, promptFileForVersion } from '@/lib/handoff'
import type { Translate } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { licenseSummary, workTypeLabel } from '@/lib/labels'
import { useAction, useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'
import { canOpenImmersivePreview, officeEntryPath, pdfEntryPath, pickDocumentEntry, pickFileEntry } from '@/lib/version-file'
import { isCodeFilePath, isMarkdownFilePath } from '@/lib/code-highlight'
import { previewTargetFromSearch, withPreviewSearch, withoutPreviewSearch, type PreviewTarget } from '@/lib/preview-url'
import { showsIssuesEntry } from '@/lib/work-actions'
import { CodeFilePreview } from './code-file-preview'
import { DocumentPreview, FileEntryPreview, PdfFrame, TicketFrame } from './preview-sample'

type PreviewContextValue = { openPreview: (workId: string, versionId?: string) => void }
const PreviewContext = createContext<PreviewContextValue | null>(null)

/** Global entry used by cards; the dialog owns data loading and keeps the current page mounted. */
export function usePreviewDialog(): PreviewContextValue | null {
  return useContext(PreviewContext)
}

export function PreviewDialogProvider({ children }: { children: ReactNode }) {
  const [target, setTarget] = useState<PreviewTarget | null>(() => typeof window === 'undefined' ? null : previewTargetFromSearch(window.location.search))
  const trigger = useRef<HTMLElement | null>(null)
  const restoreFocus = useCallback(() => {
    window.setTimeout(() => trigger.current?.focus({ preventScroll: true }), 0)
  }, [])
  const openPreview = useCallback((workId: string, versionId?: string) => {
    if (typeof document !== 'undefined') trigger.current = document.activeElement as HTMLElement | null
    const next = { workId, ...(versionId ? { versionId } : {}) }
    setTarget(next)
    if (typeof window === 'undefined') return
    const url = new URL(window.location.href)
    url.search = withPreviewSearch(url.search, next)
    window.history.pushState({ ...(window.history.state ?? {}), yajiPreview: true }, '', url)
  }, [])
  const close = useCallback(() => {
    setTarget(null)
    if (typeof window !== 'undefined') {
      const url = new URL(window.location.href)
      url.search = withoutPreviewSearch(url.search)
      window.history.replaceState({ ...(window.history.state ?? {}), yajiPreview: false }, '', url)
    }
    restoreFocus()
  }, [restoreFocus])
  useEffect(() => {
    const onPopState = () => {
      const next = previewTargetFromSearch(window.location.search)
      setTarget(next)
      if (!next) restoreFocus()
    }
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [restoreFocus])
  return <PreviewContext.Provider value={{ openPreview }}>
    {children}
    {target ? <PreviewDialog key={`${target.workId}:${target.versionId ?? ''}`} target={target} onClose={close} /> : null}
  </PreviewContext.Provider>
}

function PreviewDialog({ target, onClose }: { target: PreviewTarget; onClose: () => void }) {
  const { user, openLogin } = useAuth()
  const { t, language } = useI18n()
  const [requestedVersion, setRequestedVersion] = useState<string | undefined>(target.versionId)
  const workQuery = useApiQuery(['preview-work', target.workId, requestedVersion, user?.id ?? 'guest'], () => api.getWork(target.workId, requestedVersion))
  const statsQuery = useApiQuery(['preview-stats', target.workId, user?.id ?? 'guest'], () => api.workStats(target.workId))
  const versionsQuery = useApiQuery(['preview-versions', target.workId, user?.id ?? 'guest'], () => api.listWorkVersions(target.workId))
  const [selectedFile, setSelectedFile] = useState('')
  const [reloadKey, setReloadKey] = useState(0)
  const [shareMessage, setShareMessage] = useState<string | null>(null)
  const action = useAction()
  const view = workQuery.data
  const selected = view ? selectFixedVersion(view, requestedVersion) : null
  const work = view?.work ?? null
  const version = selected?.version ?? null

  useEffect(() => { setSelectedFile('') }, [version?.id])

  const stats = statsQuery.data
  const likes = stats?.likes ?? work?.likes ?? 0
  const bookmarks = stats?.bookmarks ?? work?.stats.bookmarks ?? 0
  const installs = stats ? stats.installs : work?.stats.installs ?? null
  const views = stats?.views ?? work?.stats.views ?? null
  const comments = stats?.comments ?? null
  const installsVisible = work ? canViewWorkInstalls(work, user) : false
  const canWeb = !!version && canOpenImmersivePreview(version)
  const promptFile = version ? promptFileForVersion(version) : undefined
  const handoff = work ? handoffKind(work) : null

  async function toggleLike() {
    if (!work) return
    if (!user) { openLogin(); return }
    void action.run(async () => {
      const result = await api.like(work.id)
      workQuery.setData(current => current ? { ...current, work: { ...current.work, liked: result.liked, likes: result.count } } : current)
      statsQuery.setData(current => current ? { ...current, likes: result.count } : current)
      return result
    })
  }

  async function toggleBookmark() {
    if (!work) return
    if (!user) { openLogin(); return }
    const wasBookmarked = work.bookmarked
    void action.run(async () => {
      if (wasBookmarked) await api.unbookmark(work.id)
      else await api.bookmark(work.id)
      workQuery.setData(current => current ? { ...current, work: { ...current.work, bookmarked: !wasBookmarked } } : current)
      statsQuery.setData(current => current ? { ...current, bookmarks: Math.max(0, current.bookmarks + (wasBookmarked ? -1 : 1)) } : current)
      return !wasBookmarked
    })
  }

  async function copyPrompt() {
    if (!work || !version || !promptFile) return
    void action.run(async () => {
      const text = promptFile.text ?? await api.getFile(work.id, version.id, promptFile.path)
      await navigator.clipboard.writeText(text)
    }, t('detail.copy.success'))
  }

  async function copyAgent() {
    if (!work || !version) return
    const fixedLink = new URL(`/works/${encodeURIComponent(work.id)}?version=${encodeURIComponent(version.id)}`, window.location.origin).href
    void action.run(async () => {
      await navigator.clipboard.writeText(handoffActionText(t, work, version, fixedLink))
    }, t('preview.modal.agentCopied'))
  }

  async function share() {
    if (!work || !version) return
    const url = `${window.location.origin}/works/${encodeURIComponent(work.id)}?version=${encodeURIComponent(version.id)}`
    try {
      await navigator.clipboard.writeText(url)
      setShareMessage(t('preview.modal.shareCopied'))
      window.setTimeout(() => setShareMessage(null), 1600)
    } catch {
      setShareMessage(t('preview.modal.shareFailed'))
    }
  }

  const title = work?.title ?? t('preview.modal.aria')
  const stage = work && version
    ? <PreviewStage work={work} version={version} selectedFile={selectedFile} reloadKey={reloadKey} onReload={() => setReloadKey(value => value + 1)} />
    : null

  return <Dialog open onOpenChange={open => { if (!open) onClose() }}>
    <DialogContent
      showCloseButton
      className="grid h-[min(860px,calc(100dvh-3.5rem))] w-[min(1320px,calc(100vw-3.5rem))] max-w-none grid-rows-[minmax(0,45dvh)_minmax(0,1fr)] gap-0 overflow-hidden rounded-xl p-0 sm:max-w-none lg:grid-cols-[minmax(0,1fr)_400px] lg:grid-rows-1 max-lg:top-0 max-lg:left-0 max-lg:h-dvh max-lg:w-screen max-lg:max-w-none max-lg:translate-x-0 max-lg:translate-y-0 max-lg:rounded-none max-lg:border-0"
    >
      <DialogTitle className="sr-only">{title}</DialogTitle>
      <DialogDescription className="sr-only">{t('preview.modal.description')}</DialogDescription>
      {workQuery.loading ? <div className="col-span-full grid h-full place-items-center p-6"><LoadingBlock label={t('preview.modal.loading')} /></div>
        : workQuery.error ? <div className="col-span-full grid h-full place-items-center overflow-auto p-6"><ErrorBlock error={workQuery.error} title={t('common.loadFailed')} onRetry={workQuery.reload} /></div>
        : !work || !version ? <div className="col-span-full grid h-full place-items-center p-6"><NoResults title={t('preview.modal.noVersion')} detail={t('preview.modal.noPreview')} /></div>
        : <>
          {stage}
          <PreviewInfoRail
            work={work}
            version={version}
            user={user}
            language={language}
            t={t}
            likes={likes}
            bookmarks={bookmarks}
            installs={installs}
            installsVisible={installsVisible}
            views={views}
            comments={comments}
            canWeb={canWeb}
            handoff={handoff !== null}
            promptFile={!!promptFile}
            actionPending={action.pending}
            actionError={action.error}
            actionMessage={action.message}
            shareMessage={shareMessage}
            selectedFile={selectedFile}
            versions={versionsQuery.data?.items.filter(item => item.status === 'published') ?? []}
            onSelectVersion={setRequestedVersion}
            onSelectFile={setSelectedFile}
            onLike={() => void toggleLike()}
            onBookmark={() => void toggleBookmark()}
            onCopyPrompt={() => void copyPrompt()}
            onCopyAgent={() => void copyAgent()}
            onShare={() => void share()}
            onClose={onClose}
          />
        </>}
    </DialogContent>
  </Dialog>
}

function PreviewStage({ work, version, selectedFile, reloadKey, onReload }: {
  work: WorkCard
  version: VersionView
  selectedFile: string
  reloadKey: number
  onReload: () => void
}) {
  const { t } = useI18n()
  const stageRef = useRef<HTMLDivElement>(null)
  const canWeb = canOpenImmersivePreview(version)
  const canPdf = !!pdfEntryPath(version) || !!officeEntryPath(version)
  const documentKind = version.preview?.kind === 'document' || version.preview?.kind === 'collection'
  const fileKind = version.preview?.kind === 'file'
  const entry = work.kind === 'prompt' ? pickFileEntry(version) : pickDocumentEntry(version)
  const activePath = selectedFile || entry
  const activeIsCode = isCodeFilePath(activePath)
  const activeIsMarkdown = isMarkdownFilePath(activePath)
  const [markdownMode, setMarkdownMode] = useState<'preview' | 'source'>('preview')
  useEffect(() => { setMarkdownMode('preview') }, [version.id, activePath])
  const ratio = canWeb ? t('preview.modal.adaptive') : canPdf ? 'PDF' : activeIsCode ? 'CODE' : activeIsMarkdown ? 'MD' : work.kind === 'prompt' ? 'Markdown' : 'A4'

  function toggleFullscreen() {
    if (document.fullscreenElement) { void document.exitFullscreen?.(); return }
    void stageRef.current?.requestFullscreen?.()
  }

  let content: ReactNode
  if (canWeb) content = <TicketFrame key={reloadKey} work={work} version={version} />
  else if (canPdf) content = <PdfFrame key={reloadKey} work={work} version={version} />
  else if (activeIsMarkdown && markdownMode === 'source') content = <div className="h-full min-h-0 overflow-hidden bg-muted/30 p-2.5 pb-16 sm:p-3 sm:pb-16"><CodeFilePreview work={work} version={version} path={activePath} fill languageLabel="MD" /></div>
  else if (activeIsCode) content = <div className="h-full min-h-0 overflow-hidden bg-muted/30 p-2.5 pb-16 sm:p-3 sm:pb-16"><CodeFilePreview work={work} version={version} path={activePath} fill /></div>
  else if (documentKind || work.kind === 'prompt') content = <div className="h-full overflow-auto bg-muted/30 px-4 py-4 pb-20 sm:px-12">
    <div className="mx-auto min-h-full w-full max-w-3xl rounded-lg border bg-background p-5 shadow-sm sm:p-8">
      {activePath ? <DocumentPreview work={work} version={version} entryPath={activePath} /> : <p className="text-sm text-muted-foreground">{t('preview.modal.entryMissing')}</p>}
    </div>
  </div>
  else if (fileKind) content = <div className="h-full overflow-auto bg-muted/30 px-4 py-4 pb-20 sm:px-12">
    <div className="mx-auto h-full min-h-80 w-full max-w-3xl overflow-hidden rounded-lg border bg-background p-4 shadow-sm sm:p-6">
      {activePath ? <FileEntryPreview work={work} version={version} entryPath={activePath} /> : <p className="text-sm text-muted-foreground">{t('preview.modal.entryMissing')}</p>}
    </div>
  </div>
  else content = <div className="grid h-full place-items-center p-6"><NoResults title={t('preview.modal.noPreview')} detail={t('preview.modal.entryMissing')} /></div>

  return <div ref={stageRef} className="relative min-h-0 min-w-0 overflow-hidden bg-muted/40">
    <div key={`${reloadKey}:${activePath}`} className="size-full">{content}</div>
    <div className="absolute bottom-3 left-1/2 z-20 flex max-w-[calc(100%-1.5rem)] -translate-x-1/2 items-center gap-1 rounded-xl border border-background/15 bg-foreground/75 px-1.5 py-1 text-background shadow-lg backdrop-blur-md">
      <span className="inline-flex h-6 items-center gap-1 rounded-md bg-background/15 px-1.5 font-mono text-[10px]"><Monitor className="size-3" aria-hidden="true" /><span className="max-[20rem]:hidden">{ratio}</span></span>
      <span className="inline-flex h-6 items-center gap-1 rounded-md bg-background/15 px-1.5 font-mono text-[10px] max-sm:hidden"><Shield className="size-3" aria-hidden="true" />{t('preview.modal.sandbox')}</span>
      {activeIsMarkdown ? <div className="flex items-center rounded-md bg-background/15 p-0.5" role="group" aria-label={t('preview.markdown.mode')}>
        <button type="button" className={cn('rounded px-1.5 py-0.5 text-[10px] transition-colors', markdownMode === 'preview' ? 'bg-background text-foreground' : 'text-background/75 hover:text-background')} aria-pressed={markdownMode === 'preview'} onClick={() => setMarkdownMode('preview')}>{t('preview.markdown.preview')}</button>
        <button type="button" className={cn('rounded px-1.5 py-0.5 text-[10px] transition-colors', markdownMode === 'source' ? 'bg-background text-foreground' : 'text-background/75 hover:text-background')} aria-pressed={markdownMode === 'source'} onClick={() => setMarkdownMode('source')}>{t('preview.markdown.source')}</button>
      </div> : null}
      <Separator orientation="vertical" className="mx-1 h-4 bg-background/20" />
      <Button type="button" size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background" title={t('preview.modal.reload')} aria-label={t('preview.modal.reload')} onClick={onReload}><RefreshCw aria-hidden="true" /></Button>
      <Button type="button" size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background" title={t('preview.modal.fullscreen')} aria-label={t('preview.modal.fullscreen')} onClick={toggleFullscreen}><Maximize2 aria-hidden="true" /></Button>
      {canWeb ? <Button asChild size="icon-xs" variant="ghost" className="text-background hover:bg-background/15 hover:text-background">
        <Link to="/preview/$workId" params={{ workId: work.id }} search={{ version: version.id }} target="_blank" rel="noopener noreferrer" title={t('preview.openNewWindow')} aria-label={t('preview.openNewWindow')}><ExternalLink aria-hidden="true" /></Link>
      </Button> : null}
    </div>
  </div>
}

function PreviewInfoRail({ work, version, user, language, t, likes, bookmarks, installs, installsVisible, views, comments, canWeb, handoff, promptFile, actionPending, actionError, actionMessage, shareMessage, selectedFile, versions, onSelectVersion, onSelectFile, onLike, onBookmark, onCopyPrompt, onCopyAgent, onShare, onClose }: {
  work: WorkCard
  version: VersionView
  user: User | null
  language: Language
  t: Translate
  likes: number
  bookmarks: number
  installs: number | null
  installsVisible: boolean
  views: number | null
  comments: number | null
  canWeb: boolean
  handoff: boolean
  promptFile: boolean
  actionPending: boolean
  actionError: ApiError | null
  actionMessage: string | null
  shareMessage: string | null
  selectedFile: string
  versions: VersionSummary[]
  onSelectVersion: (versionId: string) => void
  onSelectFile: (path: string) => void
  onLike: () => void
  onBookmark: () => void
  onCopyPrompt: () => void
  onCopyAgent: () => void
  onShare: () => void
  onClose: () => void
}) {
  const detailSearch = { version: version.id }
  const published = formatDateTime(version.publishedAt, language, { dateStyle: 'medium' })
  const number = (value: number | null) => value === null ? '—' : new Intl.NumberFormat(language).format(value)
  const tiles = [
    { key: 'views', icon: Eye, label: t('preview.modal.stats.views'), value: views },
    ...(installsVisible && installs !== null ? [{ key: 'installs', icon: Download, label: t('preview.modal.stats.installs'), value: installs }] : []),
    { key: 'likes', icon: Heart, label: t('preview.modal.stats.likes'), value: likes },
    { key: 'bookmarks', icon: Bookmark, label: t('preview.modal.stats.bookmarks'), value: bookmarks },
    { key: 'comments', icon: MessageSquare, label: t('preview.modal.stats.comments'), value: comments },
  ]
  const actionColumns = showsIssuesEntry(work) ? 'grid-cols-3' : 'grid-cols-2'
  const files = version.files.slice(0, 120)
  const entry = work.kind === 'prompt' ? pickFileEntry(version) : pickDocumentEntry(version)
  const activeFile = selectedFile || entry

  const primaryIsDetail = !canWeb && !handoff && !promptFile
  const primary = canWeb
    ? <Button asChild size="lg" className="w-full"><Link to="/preview/$workId" params={{ workId: work.id }} search={{ version: version.id }} target="_blank" rel="noopener noreferrer"><ExternalLink data-icon="inline-start" aria-hidden="true" />{t('preview.openNewWindow')}</Link></Button>
    : handoff
      ? <Button type="button" size="lg" className="w-full" disabled={actionPending} onClick={onCopyAgent}><Terminal data-icon="inline-start" aria-hidden="true" />{t('preview.modal.copyAgent')}</Button>
      : promptFile
        ? <Button type="button" size="lg" className="w-full" disabled={actionPending} onClick={onCopyPrompt}><Copy data-icon="inline-start" aria-hidden="true" />{t('detail.action.copyPrompt')}</Button>
        : <Button asChild size="lg" className="w-full"><Link to="/works/$workId" params={{ workId: work.id }} search={detailSearch} onClick={onClose}><ArrowRight data-icon="inline-start" aria-hidden="true" />{t('preview.modal.openDetail')}</Link></Button>

  return <aside className="flex min-h-0 min-w-0 flex-col overflow-hidden border-t bg-card max-lg:overflow-y-auto lg:border-t-0 lg:border-l">
    <div className="flex min-h-0 flex-col gap-4 overflow-hidden p-5 pb-0 max-lg:shrink-0">
      <div className="flex items-start gap-3 pr-8">
        <div className="size-16 shrink-0 overflow-hidden rounded-lg border bg-muted"><WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} className="size-full" /></div>
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-muted-foreground">
            <span className="inline-flex items-center gap-1 font-medium text-foreground/80">{workTypeLabel(t, work.kind, work.docSubtype)}</span>
            {published ? <><span aria-hidden="true">·</span><span>{published}</span></> : null}
          </div>
          <h2 className="mt-1 line-clamp-2 text-xl font-semibold leading-tight tracking-tight">{work.title}</h2>
          <div className="mt-2 flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
            <Avatar className="size-5"><AvatarFallback className="text-[8px]">{work.owner.displayName.slice(0, 1)}</AvatarFallback></Avatar>
            <Link to="/users/$userId" params={{ userId: work.owner.id }} className="truncate font-medium text-foreground hover:underline">{work.owner.displayName}</Link>
          </div>
        </div>
      </div>
      {work.summary ? <p className="line-clamp-2 text-xs leading-5 text-muted-foreground">{work.summary}</p> : null}
      <div className="grid gap-1.5" style={{ gridTemplateColumns: `repeat(${tiles.length}, minmax(0, 1fr))` }} role="group" aria-label={t('preview.modal.aria')}>
        {tiles.map(tile => {
          const Icon = tile.icon
          return <div key={tile.key} className="flex min-w-0 flex-col items-start justify-center gap-1 rounded-lg border bg-background px-2 py-2" title={`${tile.label}：${number(tile.value)}`} aria-label={`${tile.label}：${number(tile.value)}`}>
            <Icon className="size-3.5 text-muted-foreground" aria-hidden="true" />
            <span className="truncate text-sm font-semibold tabular-nums">{number(tile.value)}</span>
          </div>
        })}
      </div>
      <div className={cn('grid gap-1.5 max-lg:hidden', actionColumns)}>
        <Button type="button" size="sm" variant={work.liked ? 'secondary' : 'outline'} aria-pressed={work.liked} disabled={actionPending} onClick={onLike}><Heart className={cn('size-3.5', work.liked && 'fill-current')} aria-hidden="true" />{work.liked ? t('preview.modal.liked') : t('preview.modal.like')}</Button>
        <Button type="button" size="sm" variant={work.bookmarked ? 'secondary' : 'outline'} aria-pressed={work.bookmarked} disabled={actionPending} onClick={onBookmark}><Bookmark className={cn('size-3.5', work.bookmarked && 'fill-current')} aria-hidden="true" />{work.bookmarked ? t('preview.modal.bookmarked') : t('preview.modal.bookmark')}</Button>
        {showsIssuesEntry(work) ? <Button asChild size="sm" variant="outline"><Link to="/works/$workId/issues" params={{ workId: work.id }} onClick={onClose}><MessageSquare className="size-3.5" aria-hidden="true" />{t('preview.modal.discuss')}</Link></Button> : null}
      </div>
      <div className="max-lg:hidden">{primary}</div>
      <div className="flex gap-1.5">
        {!primaryIsDetail ? <Button asChild variant="outline" size="sm" className="flex-1 justify-between"><Link to="/works/$workId" params={{ workId: work.id }} search={detailSearch} onClick={onClose}>{t('preview.modal.openDetail')}<ArrowRight className="size-3.5" aria-hidden="true" /></Link></Button> : null}
        <Button type="button" variant={primaryIsDetail ? 'outline' : 'outline'} size="sm" className={primaryIsDetail ? 'flex-1' : undefined} title={t('preview.modal.share')} aria-label={t('preview.modal.share')} onClick={onShare}><Share2 className="size-3.5" aria-hidden="true" />{primaryIsDetail ? t('preview.modal.share') : null}</Button>
      </div>
      <ActionStatus error={actionError} message={actionMessage ?? shareMessage} />
    </div>
    <div className="min-h-0 flex-1 overflow-y-auto p-5 pt-4 [scrollbar-width:thin] max-lg:flex-none max-lg:overflow-visible">
      <div className="grid gap-4">
        <section className="grid gap-2" aria-label={t('preview.modal.version')}>
          <h3 className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">{t('preview.modal.version')}</h3>
          <div className="flex flex-wrap items-center gap-1.5">
            {versions.length > 1 ? <Select value={version.id} onValueChange={onSelectVersion}>
              <SelectTrigger size="sm" className="h-7 min-w-24 font-mono text-xs" aria-label={t('preview.modal.versionSelect')}><SelectValue /></SelectTrigger>
              <SelectContent><SelectGroup>{versions.map(item => <SelectItem key={item.id} value={item.id} className="font-mono">v{item.semver}</SelectItem>)}</SelectGroup></SelectContent>
            </Select> : <Badge variant="outline" className="font-mono">v{version.semver}</Badge>}
            {published ? <span className="text-[10px] text-muted-foreground">{published}</span> : null}
          </div>
          {work.packageName ? <p className="truncate font-mono text-[10px] text-muted-foreground" title={work.packageName}>{work.packageName}</p> : null}
        </section>
        <section className="grid gap-2" aria-label={t('preview.modal.contents')}>
          <h3 className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">{t('preview.modal.contents')}</h3>
          {files.length ? <ul className="grid gap-0.5">{files.map(file => {
            const active = file.path === activeFile
            const selectable = work.kind === 'prompt' || version.preview?.kind === 'document' || version.preview?.kind === 'collection' || version.preview?.kind === 'file'
            return <li key={file.path}><button type="button" disabled={!selectable} onClick={() => onSelectFile(file.path)} className={cn('flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs', selectable && 'hover:bg-accent', active && 'bg-accent text-accent-foreground', !selectable && 'cursor-default')}>
              <FileIcon path={file.path} /><span className="min-w-0 flex-1 truncate">{file.path}</span><span className="shrink-0 font-mono text-[10px] text-muted-foreground">{fileSize(file.size)}</span>
            </button></li>
          })}</ul> : <p className="text-xs text-muted-foreground">{t('preview.modal.noFiles')}</p>}
        </section>
        {work.tags.length ? <section className="grid gap-2"><h3 className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">{t('preview.modal.tags')}</h3><WorkTagBadges tags={work.tags} limit={8} compact /></section> : null}
        <section className="grid gap-2" aria-label={t('preview.modal.license')}>
          <h3 className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">{t('preview.modal.license')}</h3>
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground"><Scale className="size-3.5" aria-hidden="true" />{licenseSummary(t, version.license)}</div>
          <div className="flex items-center gap-1 text-[10px] text-muted-foreground">{work.allowFork ? t('preview.modal.forkAllowed') : t('preview.modal.forkForbidden')}</div>
        </section>
      </div>
    </div>
    <div className="sticky bottom-0 z-20 border-t bg-card/95 p-2 backdrop-blur-sm lg:hidden" role="group" aria-label={t('detail.action.aria')}>
      <div className="flex items-center gap-1.5">
        <div className="min-w-0 flex-1">{primary}</div>
        <Button type="button" size="icon-sm" variant={work.liked ? 'secondary' : 'outline'} aria-label={work.liked ? t('preview.modal.liked') : t('preview.modal.like')} aria-pressed={work.liked} disabled={actionPending} onClick={onLike}><Heart className={cn('size-4', work.liked && 'fill-current')} aria-hidden="true" /></Button>
        <Button type="button" size="icon-sm" variant={work.bookmarked ? 'secondary' : 'outline'} aria-label={work.bookmarked ? t('preview.modal.bookmarked') : t('preview.modal.bookmark')} aria-pressed={work.bookmarked} disabled={actionPending} onClick={onBookmark}><Bookmark className={cn('size-4', work.bookmarked && 'fill-current')} aria-hidden="true" /></Button>
        {showsIssuesEntry(work) ? <Button asChild size="icon-sm" variant="outline"><Link to="/works/$workId/issues" params={{ workId: work.id }} onClick={onClose} aria-label={t('preview.modal.discuss')}><MessageSquare className="size-4" aria-hidden="true" /></Link></Button> : null}
      </div>
    </div>
  </aside>
}

function FileIcon({ path }: { path: string }) {
  const lower = path.toLowerCase()
  if (/\.(png|jpe?g|gif|webp|svg)$/.test(lower)) return <ImageIcon className="size-3.5 text-muted-foreground" aria-hidden="true" />
  if (/\.(js|mjs|cjs|ts|tsx|jsx|py|go|rs|java|css|html?|json|ya?ml|sh)$/.test(lower)) return <FileCode className="size-3.5 text-muted-foreground" aria-hidden="true" />
  if (/\.(md|markdown|txt|pdf|docx?|xlsx?|pptx?)$/.test(lower)) return <FileText className="size-3.5 text-muted-foreground" aria-hidden="true" />
  return <FileArchive className="size-3.5 text-muted-foreground" aria-hidden="true" />
}

function fileSize(size: number): string {
  if (!Number.isFinite(size) || size < 0) return '—'
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`
}
