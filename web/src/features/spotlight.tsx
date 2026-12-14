import { Link } from '@tanstack/react-router'
import { Bookmark, Play } from 'lucide-react'
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { WorkCover } from '@/components/work-cover'
import { api } from '@/lib/api'
import type { WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { useAction } from '@/lib/use-api'
import { ActionStatus } from '@/components/async-state'
import { Example, ReuseAction } from './creation'
import { usePreviewDialog } from './preview-provider'

export function Spotlight({ work, onOpen }: { work: WorkCard; onOpen: () => void }) {
  const { t } = useI18n()
  const { user, openLogin } = useAuth()
  const preview = usePreviewDialog()
  const action = useAction()
  const [saved, setSaved] = useState(work.bookmarked)
  const sample = work.showcase
  const versionId = work.defaultVersionId
  if (!sample || !versionId) return null
  function bookmark() {
    if (!user) { openLogin(); return }
    void action.run(async () => {
      if (saved) await api.unbookmark(work.id)
      else await api.bookmark(work.id)
      setSaved(!saved)
      return !saved
    })
  }
  return <article className="grid min-w-0 grid-rows-[1fr_auto] gap-3">
    <div className="relative min-w-0 overflow-hidden rounded-xl bg-muted md:h-[clamp(18rem,28vw,26rem)]">
      {sample.before && sample.after ? <Example sample={sample} compact /> : <>
        <WorkCover kind={work.kind} cover={work.cover} src={work.coverUrl} title={work.title} className="size-full max-md:aspect-[16/10] md:aspect-auto" eager />
        {preview && work.previewAvailable ? <button type="button" className="absolute inset-0 flex cursor-pointer items-end justify-end p-4 focus-visible:ring-2 focus-visible:ring-inset" onClick={() => { onOpen(); preview.openPreview(work.id, versionId) }}>
          <span className="inline-flex items-center gap-2 rounded-full bg-black/65 px-4 py-2 text-sm text-white backdrop-blur-md"><Play className="size-3 fill-current" aria-hidden="true" />{t('creation.open')}</span>
        </button> : <Link to="/works/$workId" params={{ workId: work.id }} search={{ version: versionId }} onClick={onOpen} className="absolute inset-0" aria-label={work.title} />}
      </>}
    </div>
    <div className="grid gap-2">
      <h2 className="text-lg leading-snug font-semibold tracking-tight wrap-anywhere"><Link to="/works/$workId" params={{ workId: work.id }} search={{ version: versionId }} onClick={onOpen} className="hover:underline">{sample.headline}</Link></h2>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Link to="/users/$userId" params={{ userId: work.owner.id }} onClick={onOpen} className="inline-flex min-w-0 items-center gap-2 text-sm text-muted-foreground hover:text-foreground"><span className="grid size-7 shrink-0 place-items-center rounded-full bg-[var(--yaji-signature)]/10 font-serif font-bold text-[var(--yaji-signature)]">{work.owner.displayName.slice(0,1)}</span><span className="truncate">{work.owner.displayName}</span></Link>
        <div className="flex flex-wrap items-center gap-1">
          <Button variant="ghost" size="sm" disabled={action.pending} aria-pressed={saved} onClick={bookmark}><Bookmark className={saved ? 'fill-current' : ''} aria-hidden="true" />{t(saved ? 'creation.saved' : 'creation.save')}</Button>
          {work.hasCapability && work.allowDownload ? <ReuseAction target={{ workId: work.id, versionId, title: work.title }} /> : <Button asChild variant="outline"><Link to="/works/$workId" params={{ workId: work.id }} search={{ version: versionId }} onClick={onOpen}>{t('creation.permalink')}</Link></Button>}
        </div>
      </div>
      {action.error && <ActionStatus error={action.error} />}
    </div>
  </article>
}
