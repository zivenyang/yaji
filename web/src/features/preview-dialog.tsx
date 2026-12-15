import { ChevronLeft, ChevronRight } from 'lucide-react'
import { useFeedSequence, useWorkKeys, usePosition } from './work-sequence'
import './preview-dialog.css'
import { useEffect, useRef, useState } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import { canViewWorkInstalls, selectFixedVersion } from '@/lib/api-mapping'
import { useAuth } from '@/lib/auth'
import { handoffActionText, handoffKind, promptFileForVersion } from '@/lib/handoff'
import { useI18n } from '@/lib/i18n-context'
import { canOpenImmersivePreview } from '@/lib/version-file'
import type { PreviewTarget } from '@/lib/preview-url'
import { useAction, useApiQuery } from '@/lib/use-api'
import { PreviewInfoRail } from './preview-info-rail'
import { PreviewStage } from './preview-stage'
import { experienceSearch } from '@/lib/experience'

type PreviewProps = { target: PreviewTarget; onClose: () => void }

export function PreviewDialog({
  target,
  onClose,
  onChange,
  onNavigate,
}: PreviewProps & { onChange: (target: PreviewTarget) => void; onNavigate: () => void }) {
  const { t } = useI18n()
  const [tools, setTools] = useState<HTMLDivElement | null>(null)
  const source = useFeedSequence()
  const position = usePosition(source, target.workId, true)
  const touch = useRef<{ x: number; y: number } | null>(null)
  function move(step: -1 | 1) {
    const item = step === -1 ? position?.previous : position?.next
    if (item?.defaultVersionId) onChange({ workId: item.id, versionId: item.defaultVersionId })
  }
  useWorkKeys(!!position, true, move)
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent
        className="quick-dialog"
        onOpenAutoFocus={(e) => {
          e.preventDefault()
          if (e.currentTarget instanceof HTMLElement) e.currentTarget.focus()
        }}
        onTouchStart={(event) => {
          touch.current = null
          if (
            !position ||
            event.touches.length !== 1 ||
            !(event.target instanceof Element) ||
            event.target.closest('input,textarea,button,select,a,pre,.exp-table,.exp-files,.exp-bar,[role=slider]')
          )
            return
          if (event.target.closest('[role=dialog]') !== event.currentTarget) return
          touch.current = { x: event.touches[0].clientX, y: event.touches[0].clientY }
        }}
        onTouchCancel={() => {
          touch.current = null
        }}
        onTouchEnd={(event) => {
          const start = touch.current
          touch.current = null
          if (!start || !event.changedTouches.length || window.getSelection()?.toString()) return
          const x = event.changedTouches[0].clientX - start.x,
            y = event.changedTouches[0].clientY - start.y
          if (Math.abs(x) > 70 && Math.abs(x) > Math.abs(y) * 2) move(x > 0 ? -1 : 1)
        }}
      >
        <DialogDescription className="sr-only">{t('preview.modal.description')}</DialogDescription>
        <div className="quick-head">
          {position && (
            <nav className="quick-travel" aria-label={t('exhibit.explore')}>
              <button
                type="button"
                onClick={() => move(-1)}
                disabled={!position.previous}
                aria-keyshortcuts="ArrowLeft"
                aria-label={t('exhibit.prevWork')}
                title={position.previous?.title}
              >
                <ChevronLeft />
              </button>
              <span aria-live="polite">
                {position.index + 1} / {position.total}
              </span>
              <button
                type="button"
                onClick={() => move(1)}
                disabled={!position.next}
                aria-keyshortcuts="ArrowRight"
                aria-label={t('exhibit.nextWork')}
                title={position.next?.title}
              >
                <ChevronRight />
              </button>
            </nav>
          )}
          <div className="quick-tools" ref={setTools} />
        </div>
        <PreviewBody tools={tools} key={`${target.workId}:${target.versionId}`} target={target} onClose={onNavigate} />
      </DialogContent>
    </Dialog>
  )
}

function PreviewBody({ target, onClose, tools }: PreviewProps & { tools: HTMLDivElement | null }) {
  const { user, openLogin } = useAuth()
  const { t, language } = useI18n()
  const [requestedVersion, setRequestedVersion] = useState<string | undefined>(target.versionId)
  const workQuery = useApiQuery(['preview-work', target.workId, requestedVersion, user?.id ?? 'guest'], (signal) =>
    api.getWork(target.workId, requestedVersion, { signal }),
  )
  const statsQuery = useApiQuery(['preview-stats', target.workId, user?.id ?? 'guest'], (signal) =>
    api.workStats(target.workId, signal),
  )
  const versionsQuery = useApiQuery(['preview-versions', target.workId, user?.id ?? 'guest'], (signal) =>
    api.listWorkVersions(target.workId, signal),
  )
  const [exampleIndex, setExampleIndex] = useState(0)
  const [selectedFile, setSelectedFile] = useState('')
  const [shareMessage, setShareMessage] = useState<string | null>(null)
  const action = useAction()
  const view = workQuery.data
  const selected = view ? selectFixedVersion(view, requestedVersion) : null
  const work = view?.work ?? null
  const version = selected?.version ?? null

  useEffect(() => {
    setSelectedFile('')
    setExampleIndex(0)
  }, [version?.id])

  const exampleNumber = !selectedFile && version?.showcase?.examples?.[exampleIndex] ? exampleIndex + 1 : undefined
  const stats = statsQuery.data
  const likes = stats?.likes ?? work?.likes ?? 0
  const bookmarks = stats?.bookmarks ?? work?.stats.bookmarks ?? 0
  const installs = stats ? stats.installs : (work?.stats.installs ?? null)
  const views = stats?.views ?? work?.stats.views ?? null
  const comments = stats?.comments ?? null
  const installsVisible = work ? canViewWorkInstalls(work, user) : false
  const canWeb = !!version && canOpenImmersivePreview(version)
  const promptFile = version ? promptFileForVersion(version) : undefined
  const handoff = work ? handoffKind(work) : null

  async function toggleLike() {
    if (!work) return
    if (!user) {
      openLogin()
      return
    }
    void action.run(async () => {
      const result = await api.like(work.id)
      workQuery.setData((current) =>
        current ? { ...current, work: { ...current.work, liked: result.liked, likes: result.count } } : current,
      )
      statsQuery.setData((current) => (current ? { ...current, likes: result.count } : current))
      return result
    })
  }

  async function toggleBookmark() {
    if (!work) return
    if (!user) {
      openLogin()
      return
    }
    const wasBookmarked = work.bookmarked
    void action.run(async () => {
      if (wasBookmarked) await api.unbookmark(work.id)
      else await api.bookmark(work.id)
      workQuery.setData((current) =>
        current ? { ...current, work: { ...current.work, bookmarked: !wasBookmarked } } : current,
      )
      statsQuery.setData((current) =>
        current ? { ...current, bookmarks: Math.max(0, current.bookmarks + (wasBookmarked ? -1 : 1)) } : current,
      )
      return !wasBookmarked
    })
  }

  async function copyPrompt() {
    if (!work || !version || !promptFile) return
    void action.run(async () => {
      const text = promptFile.text ?? (await api.getFile(work.id, version.id, promptFile.path))
      await navigator.clipboard.writeText(text)
    }, t('detail.copy.success'))
  }

  async function copyAgent() {
    if (!work || !version) return
    const fixedLink = new URL(
      `/works/${encodeURIComponent(work.id)}?version=${encodeURIComponent(version.id)}`,
      window.location.origin,
    ).href
    void action.run(async () => {
      await navigator.clipboard.writeText(handoffActionText(t, work, version, fixedLink))
    }, t('preview.modal.agentCopied'))
  }

  async function share() {
    if (!work || !version) return
    const url = new URL(`/works/${encodeURIComponent(work.id)}`, window.location.origin)
    const search = experienceSearch(version, selectedFile, exampleNumber)
    for (const [key, value] of Object.entries(search)) url.searchParams.set(key, String(value))
    try {
      await navigator.clipboard.writeText(url.href)
      setShareMessage(t('preview.modal.shareCopied'))
      window.setTimeout(() => setShareMessage(null), 1600)
    } catch {
      setShareMessage(t('preview.modal.shareFailed'))
    }
  }

  const title = work?.title ?? t('preview.modal.aria')
  const stage =
    work && version ? (
      <PreviewStage
        work={work}
        version={version}
        exampleIndex={exampleIndex}
        onExample={setExampleIndex}
        selectedFile={selectedFile}
        modal
        tools={tools}
        onFile={setSelectedFile}
      />
    ) : null

  return (
    <>
      <DialogTitle className="sr-only" aria-live="polite">
        {title}
      </DialogTitle>
      {workQuery.loading ? (
        <div className="quick-status grid h-full place-items-center p-6">
          <LoadingBlock label={t('preview.modal.loading')} />
        </div>
      ) : workQuery.error ? (
        <div className="quick-status grid h-full place-items-center overflow-auto p-6">
          <ErrorBlock error={workQuery.error} title={t('common.loadFailed')} onRetry={workQuery.reload} />
        </div>
      ) : !work || !version ? (
        <div className="quick-status grid h-full place-items-center p-6">
          <NoResults title={t('preview.modal.noVersion')} detail={t('preview.modal.noPreview')} />
        </div>
      ) : (
        <>
          <div className="quick-stage">{stage}</div>
          <PreviewInfoRail
            work={work}
            version={version}
            exampleNumber={exampleNumber}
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
            versions={versionsQuery.data?.items.filter((item) => item.status === 'published') ?? []}
            onSelectVersion={setRequestedVersion}
            onSelectFile={setSelectedFile}
            onLike={() => void toggleLike()}
            onBookmark={() => void toggleBookmark()}
            onCopyPrompt={() => void copyPrompt()}
            onCopyAgent={() => void copyAgent()}
            onShare={() => void share()}
            onClose={onClose}
          />
        </>
      )}
    </>
  )
}
