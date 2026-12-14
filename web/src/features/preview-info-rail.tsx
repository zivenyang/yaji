import { normalizeSemver } from '@/lib/package-ref'
import { CreationPanel } from './creation'
import { Link } from '@tanstack/react-router'
import {
  ArrowRight, Bookmark, Copy, Download, Eye, ExternalLink, Heart, MessageSquare, Scale, Share2, Terminal,
} from 'lucide-react'
import { FileKindIcon } from '@/components/file-kind-icon'
import { ActionStatus } from '@/components/async-state'
import { WorkCover } from '@/components/work-cover'
import { WorkTagBadges } from '@/components/work-tags'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import type { ApiError } from '@/lib/api'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { formatFileSize } from '@/lib/file-size'
import { formatDateTime, type Language } from '@/lib/i18n'
import type { Translate } from '@/lib/i18n'
import { licenseSummary, workTypeLabel } from '@/lib/labels'
import { cn } from '@/lib/utils'
import { pickDocumentEntry, pickFileEntry } from '@/lib/version-file'
import { showsIssuesEntry } from '@/lib/work-actions'

export function PreviewInfoRail({ work, version, exampleNumber, language, t, likes, bookmarks, installs, installsVisible, views, comments, canWeb, handoff, promptFile, actionPending, actionError, actionMessage, shareMessage, selectedFile, versions, onSelectVersion, onSelectFile, onLike, onBookmark, onCopyPrompt, onCopyAgent, onShare, onClose }: {
  work: WorkCard
  version: VersionView
  exampleNumber?: number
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
  const detailSearch = { version: version.id, example: exampleNumber }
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
    <div className="flex min-h-0 flex-col gap-4 overflow-y-auto p-5 pb-0 max-lg:shrink-0">
      <div className="flex items-start gap-3 pr-8">
        <div className="size-16 shrink-0 overflow-hidden rounded-lg border bg-muted"><WorkCover work={work} className="size-full" /></div>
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
      <CreationPanel key={version.id} work={work} version={version} exampleNumber={exampleNumber} onNavigate={onClose} />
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
              <SelectContent><SelectGroup>{versions.map(item => <SelectItem key={item.id} value={item.id} className="font-mono">v{normalizeSemver(item.semver)}</SelectItem>)}</SelectGroup></SelectContent>
            </Select> : <Badge variant="outline" className="font-mono">v{normalizeSemver(version.semver)}</Badge>}
            {published ? <span className="text-[10px] text-muted-foreground">{published}</span> : null}
          </div>
          {work.packageName ? <p className="truncate font-mono text-[10px] text-muted-foreground" title={work.packageName}>{work.packageName}</p> : null}
        </section>
        <section className="grid gap-2" aria-label={t('preview.modal.contents')}>
          <h3 className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">{t('preview.modal.contents')}</h3>
          {!!version.showcase?.examples?.length && selectedFile && <Button variant="outline" size="sm" onClick={() => onSelectFile('')}>{t('creation.example')}</Button>}
          {files.length ? <ul className="grid gap-0.5">{files.map(file => {
            const active = file.path === activeFile
            const selectable = work.kind === 'prompt' || version.preview?.kind === 'document' || version.preview?.kind === 'collection' || version.preview?.kind === 'file'
            return <li key={file.path}><button type="button" disabled={!selectable} onClick={() => onSelectFile(file.path)} className={cn('flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs', selectable && 'hover:bg-accent', active && 'bg-accent text-accent-foreground', !selectable && 'cursor-default')}>
              <FileKindIcon path={file.path} /><span className="min-w-0 flex-1 truncate">{file.path}</span><span className="shrink-0 font-mono text-[10px] text-muted-foreground">{formatFileSize(file.size)}</span>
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

