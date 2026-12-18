import { BookHeart, Check, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogTrigger,
  DialogFooter,
} from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { api } from '@/lib/api'
import type { CurationState } from '@/lib/exhibition'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { useAction, useApiQuery } from '@/lib/use-api'

export function Curate({
  version,
  title,
  source,
  editing,
  onChange,
}: {
  version: string
  title: string
  source?: string
  editing?: boolean
  onChange?: () => void
}) {
  const { user } = useAuth()
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [saved, setSaved] = useState(!!editing)
  if (!user) return null
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" size="sm" variant="secondary" className="rounded-full">
          {saved ? <Check /> : <BookHeart />}
          {t(editing ? 'exhibit.editPick' : saved ? 'exhibit.curated' : 'exhibit.curate')}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[90dvh] overflow-y-auto rounded-2xl">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere">{title}</DialogTitle>
          <DialogDescription>{t('exhibit.curationHint')}</DialogDescription>
        </DialogHeader>
        {open && (
          <CurationEditor
            key={`${user.id}:${version}`}
            version={version}
            source={source}
            done={(active) => {
              setSaved(active)
              setOpen(false)
              onChange?.()
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

export function CurationEditor({
  version,
  source,
  sourceTitle,
  fixedSource = false,
  done,
}: {
  version: string
  source?: string
  sourceTitle?: string
  fixedSource?: boolean
  done: (active: boolean) => void
}) {
  const query = useApiQuery(['curate', version], (signal) => api.curation(version, signal))
  if (query.error) return <ErrorBlock error={query.error} onRetry={query.reload} />
  if (!query.data) return <LoadingBlock />
  return <CurationForm version={version} state={query.data} source={source} sourceTitle={sourceTitle} fixedSource={fixedSource} done={done} />
}

function CurationForm({
  version,
  state,
  source,
  sourceTitle,
  fixedSource,
  done,
}: {
  version: string
  state: CurationState
  source?: string
  sourceTitle?: string
  fixedSource: boolean
  done: (active: boolean) => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const initialItem = state.item
  const [note, setNote] = useState(initialItem && initialItem.source?.versionId === source ? initialItem.note : '')
  const [anchor, setAnchor] = useState(
    fixedSource ? (source ?? '') : state.item
      ? (state.item.source?.versionId ?? '')
      : (state.sources.find((s) => s.versionId === source)?.versionId ?? state.sources[0]?.versionId ?? ''),
  )
  async function save(enabled: boolean) {
    const result = await action.run(() =>
      api.setCuration(version, enabled ? { enabled, note, sourceVersionId: anchor || undefined } : { enabled }),
    )
    if (result) done(result.enabled)
  }
  return (
    <form
      className="grid min-w-0 gap-4"
      onSubmit={(event) => {
        event.preventDefault()
        void save(true)
      }}
    >
      {state.sources.length > 0 && fixedSource ? <div className="grid gap-1 text-sm">
        <span>{t('exhibit.collection')}</span>
        <span>{t('exhibit.inspiredBy', { title: sourceTitle ?? state.sources.find(item => item.versionId === anchor)?.title ?? '' })}</span>
        {anchor ? <span className="text-xs text-muted-foreground">{t('exhibit.notify')}</span> : null}
      </div> : null}
      {state.sources.length > 0 && !fixedSource && (
        <label className="grid gap-1.5 text-sm">
          {t('exhibit.collection')}
          <select
            className="h-10 min-w-0 rounded-lg border bg-background px-2"
            value={anchor}
            onChange={(event) => setAnchor(event.target.value)}
          >
            {state.sources.map((item) => (
              <option key={item.versionId} value={item.versionId}>
                {t('exhibit.inspiredBy', { title: item.title })}
              </option>
            ))}
            <option value="">{t('exhibit.favorites')}</option>
          </select>
          {anchor && <span className="text-xs text-muted-foreground">{t('exhibit.notify')}</span>}
        </label>
      )}
      <label className="grid gap-2 text-sm">
        {t('exhibit.note')}
        <Textarea
          maxLength={120}
          value={note}
          onChange={(e) => setNote(e.target.value)}
          placeholder={t('exhibit.noteHint')}
        />
      </label>
      {(state.replaces || (fixedSource && state.item && state.item.source?.versionId !== source)) && <p className="text-sm text-muted-foreground">{t('exhibit.replaces')}</p>}
      <ActionStatus error={action.error} />
      <DialogFooter>
        {state.item && (
          <Button
            type="button"
            variant="ghost"
            className="text-destructive sm:mr-auto"
            disabled={action.pending}
            onClick={() => void save(false)}
          >
            <Trash2 />
            {t('exhibit.remove')}
          </Button>
        )}
        <Button type="submit" disabled={action.pending}>
          {t(state.item ? 'exhibit.updateRecommendation' : 'exhibit.confirmRecommendation')}
        </Button>
      </DialogFooter>
    </form>
  )
}
