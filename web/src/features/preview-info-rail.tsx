import { lazy, Suspense, useState } from 'react'
import { useI18n } from '@/lib/i18n-context'
import { useFeedLinkState, useFeedSequence } from './work-sequence'
import { handoffActionLabel } from '@/lib/handoff'
import { normalizeSemver } from '@/lib/package-ref'
import { CreationPanel, useRecipe } from './creation'
import { Link } from '@tanstack/react-router'
import { ArrowRight, Bookmark, Copy, ExternalLink, Heart, MessageSquare, Share2, Terminal } from 'lucide-react'
import { ActionStatus } from '@/components/async-state'
import { WorkCover } from '@/components/work-cover'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import type { ApiError } from '@/lib/api'
import type { VersionView, WorkCard } from '@/lib/api-types'
import { workTypeLabel } from '@/lib/labels'
import { cn } from '@/lib/utils'
import { experienceSearch } from '@/lib/experience'
import { showsIssuesEntry } from '@/lib/work-actions'

const PreviewMetadata = lazy(() => import('./preview-metadata'))

export function PreviewInfoRail({
  work,
  version,
  exampleNumber,
  canWeb,
  handoff,
  promptFile,
  actionPending,
  actionError,
  actionMessage,
  shareMessage,
  manualLink,
  selectedFile,
  onSelectVersion,
  onSelectFile,
  onLike,
  onBookmark,
  onCopyPrompt,
  onCopyAgent,
  onShare,
  onClose,
}: {
  work: WorkCard
  version: VersionView
  exampleNumber?: number
  canWeb: boolean
  handoff: boolean
  promptFile: boolean
  actionPending: boolean
  actionError: ApiError | null
  actionMessage: string | null
  shareMessage: string | null
  manualLink: string | null
  selectedFile: string
  onSelectVersion: (versionId: string) => void
  onSelectFile: (path: string) => void
  onLike: () => void
  onBookmark: () => void
  onCopyPrompt: () => void
  onCopyAgent: () => void
  onShare: () => void
  onClose: () => void
}) {
  const { t } = useI18n()
  const [expanded, setExpanded] = useState(false)
  const linkState = useFeedLinkState()
  const sequence = useFeedSequence()
  const recipe = useRecipe(work.id, version.id)
  const detailSearch = experienceSearch(version, selectedFile, exampleNumber)
  const likeLabel = t(work.liked ? 'preview.modal.liked' : 'preview.modal.like')
  const bookmarkLabel = t(work.bookmarked ? 'preview.modal.bookmarked' : 'preview.modal.bookmark')
  return (
    <aside className="quick-info flex min-h-0 min-w-0 flex-col overflow-hidden border-t bg-card lg:border-t-0 lg:border-l">
      <div className="quick-body flex min-h-0 min-w-0 flex-1 flex-col gap-4 overflow-y-auto p-5">
        <div className="flex items-center gap-3">
          <WorkCover work={work} className="quick-cover size-14 shrink-0 rounded-xl" />
          <div className="min-w-0">
            <h2 className="line-clamp-2 text-xl font-semibold leading-tight tracking-tight wrap-anywhere">
              {work.title}
            </h2>
            <div className="mt-2 flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
              <Avatar className="size-5">
                <AvatarFallback className="text-[9px]">{work.owner.displayName.slice(0, 1)}</AvatarFallback>
              </Avatar>
              <Link
                to="/users/$userId"
                params={{ userId: work.owner.id }}
                onClick={onClose}
                className="truncate font-medium text-foreground hover:underline"
              >
                {work.owner.displayName}
              </Link>
              <span>·</span>
              <span className="shrink-0">{workTypeLabel(t, work.kind, work.docSubtype)}</span>
            </div>
          </div>
        </div>
        {work.summary && (
          <p className="quick-summary line-clamp-3 shrink-0 text-sm leading-6 text-muted-foreground wrap-anywhere">{work.summary}</p>
        )}
        <CreationPanel
          key={version.id}
          recipe={recipe}
          work={work}
          version={version}
          selectedFile={selectedFile}
          exampleNumber={exampleNumber}
          onNavigate={onClose}
        />
        {canWeb ? (
          <Button asChild variant="outline" size="sm">
            <Link
              to="/preview/$workId"
              params={{ workId: work.id }}
              search={{ version: version.id }}
              target="_blank"
              rel="noopener noreferrer"
            >
              <ExternalLink />
              {t('preview.openNewWindow')}
            </Link>
          </Button>
        ) : promptFile && !handoff ? (
          <Button variant="outline" size="sm" disabled={actionPending} onClick={onCopyPrompt}>
            <Copy />
            {t('detail.action.copyPrompt')}
          </Button>
        ) : null}
        <details
          className="quick-metadata mt-auto border-t pt-4 text-sm"
          onToggle={(event) => setExpanded(event.currentTarget.open)}
        >
          <summary className="text-muted-foreground">
            {t('exhibit.technical')} · v{normalizeSemver(version.semver)}
          </summary>
          {expanded && (
            <>
              {handoff && (
                <Button
                  type="button"
                  variant="outline"
                  className="mt-3 w-full"
                  disabled={actionPending}
                  onClick={onCopyAgent}
                >
                  <Terminal />
                  {handoffActionLabel(t, work)}
                </Button>
              )}
              <Suspense fallback={<p role="status">{t('common.loading')}</p>}>
                <PreviewMetadata
                  work={work}
                  version={version}
                  exampleNumber={exampleNumber}
                  selectedFile={selectedFile}
                  onSelectVersion={onSelectVersion}
                  onSelectFile={onSelectFile}
                />
              </Suspense>
            </>
          )}
        </details>
      </div>
      <div className="quick-footer shrink-0 border-t p-3">
        <ActionStatus error={actionError} message={shareMessage ?? actionMessage} className="mb-2" />
        {manualLink && (
          <input
            className="mb-2 w-full rounded-md border px-2 py-1 text-xs"
            aria-label={t('detail.share.label')}
            readOnly
            value={manualLink}
            onFocus={(event) => event.target.select()}
          />
        )}
        <div className="flex items-center gap-1.5" role="group" aria-label={t('detail.action.aria')}>
          <Button asChild className="min-w-0 flex-1">
            <Link
              to="/works/$workId"
              params={{ workId: work.id }}
              search={detailSearch}
              state={sequence ? linkState : undefined}
              replace={!!sequence}
              onClick={onClose}
            >
              {t('preview.modal.openDetail')}
              <ArrowRight />
            </Link>
          </Button>
          <Button
            size="icon"
            variant="secondary"
            title={likeLabel}
            aria-label={likeLabel}
            aria-pressed={work.liked}
            disabled={actionPending}
            onClick={onLike}
          >
            <Heart className={cn(work.liked && 'fill-current text-rose-400')} />
          </Button>
          <Button
            size="icon"
            variant="secondary"
            title={bookmarkLabel}
            aria-label={bookmarkLabel}
            aria-pressed={work.bookmarked}
            disabled={actionPending}
            onClick={onBookmark}
          >
            <Bookmark className={cn(work.bookmarked && 'fill-current')} />
          </Button>
          {showsIssuesEntry(work) && (
            <Button asChild size="icon" variant="secondary">
              <Link
                to="/works/$workId/issues"
                params={{ workId: work.id }}
                onClick={onClose}
                aria-label={t('preview.modal.discuss')}
                title={t('preview.modal.discuss')}
              >
                <MessageSquare />
              </Link>
            </Button>
          )}
          <Button
            size="icon"
            variant="secondary"
            title={t('preview.modal.share')}
            aria-label={t('preview.modal.share')}
            onClick={onShare}
          >
            <Share2 />
          </Button>
        </div>
      </div>
    </aside>
  )
}
