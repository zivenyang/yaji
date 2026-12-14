import { useEffect, useState } from 'react'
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

export function PreviewDialog({ target, onClose }: { target: PreviewTarget; onClose: () => void }) {
  const { user, openLogin } = useAuth()
  const { t, language } = useI18n()
  const [requestedVersion, setRequestedVersion] = useState<string | undefined>(target.versionId)
  const workQuery = useApiQuery(['preview-work', target.workId, requestedVersion, user?.id ?? 'guest'], () => api.getWork(target.workId, requestedVersion))
  const statsQuery = useApiQuery(['preview-stats', target.workId, user?.id ?? 'guest'], () => api.workStats(target.workId))
  const versionsQuery = useApiQuery(['preview-versions', target.workId, user?.id ?? 'guest'], () => api.listWorkVersions(target.workId))
  const [exampleIndex, setExampleIndex] = useState(0)
  const [selectedFile, setSelectedFile] = useState('')
  const [reloadKey, setReloadKey] = useState(0)
  const [shareMessage, setShareMessage] = useState<string | null>(null)
  const action = useAction()
  const view = workQuery.data
  const selected = view ? selectFixedVersion(view, requestedVersion) : null
  const work = view?.work ?? null
  const version = selected?.version ?? null

  useEffect(() => { setSelectedFile(''); setExampleIndex(0) }, [version?.id])

  const exampleNumber = !selectedFile && version?.showcase?.examples?.[exampleIndex] ? exampleIndex + 1 : undefined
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
    const url = new URL(`/works/${encodeURIComponent(work.id)}`, window.location.origin)
    url.searchParams.set('version', version.id)
    if (exampleNumber && exampleNumber > 1) url.searchParams.set('example', String(exampleNumber))
    try {
      await navigator.clipboard.writeText(url.href)
      setShareMessage(t('preview.modal.shareCopied'))
      window.setTimeout(() => setShareMessage(null), 1600)
    } catch {
      setShareMessage(t('preview.modal.shareFailed'))
    }
  }

  const title = work?.title ?? t('preview.modal.aria')
  const stage = work && version
    ? <PreviewStage work={work} version={version} exampleIndex={exampleIndex} onExample={setExampleIndex} selectedFile={selectedFile} reloadKey={reloadKey} onReload={() => setReloadKey(value => value + 1)} />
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
