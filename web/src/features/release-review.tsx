import { useState } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { api } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { ActionPreview, VersionSummary, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { useAction, useApiQuery } from '@/lib/use-api'

export function PreviewBlockers({ preview }: { preview: ActionPreview }) {
  const { language } = useI18n()
  const codes = preview.missingScopes.length ? [...preview.blockers, 'insufficient_scope'] : preview.blockers
  return <div role="alert" className="grid gap-1 text-sm text-destructive">
    {codes.map(code => <p key={code}>{localizeApiErrorMessage({ code }, language)}</p>)}
  </div>
}

export function ReleaseReview({ work, onChanged }: { work: WorkCard; onChanged: (message: string) => void }) {
  const { t } = useI18n()
  return <Dialog>
    <DialogTrigger asChild><Button variant="outline" size="sm">{t('review.title')}</Button></DialogTrigger>
    <DialogContent className="max-h-[90dvh] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t('review.title')}</DialogTitle>
        <DialogDescription className="wrap-anywhere">{work.title} · {work.owner.displayName}</DialogDescription>
      </DialogHeader>
      <ReleaseOptions work={work} onChanged={onChanged} />
    </DialogContent>
  </Dialog>
}

function ReleaseOptions({ work, onChanged }: { work: WorkCard; onChanged: (message: string) => void }) {
  const { t } = useI18n()
  const versions = useApiQuery(['release-versions', work.id], signal => api.listWorkVersions(work.id, signal))
  const [selected, setSelected] = useState('')
  const [pending, setPending] = useState(false)
  if (versions.loading) return <LoadingBlock />
  if (versions.error) return <ErrorBlock error={versions.error} onRetry={versions.reload} />
  const items = versions.data?.items ?? []
  const options = items.filter(v => v.status === 'ready' || (v.status === 'published' && work.visibility === 'private'))
  const choice = options.find(v => v.id === selected) ?? options[0]
  if (!choice) return <p className="text-sm text-muted-foreground">{t('review.none')}</p>
  return <>
    <Select value={choice.id} onValueChange={setSelected} disabled={pending}>
      <SelectTrigger className="w-full" aria-label={t('review.title')}><SelectValue /></SelectTrigger>
      <SelectContent>{options.map(v => <SelectItem key={v.id} value={v.id}>
        {v.semver} · {t(v.status === 'ready' ? 'review.publish' : 'review.share')}
      </SelectItem>)}</SelectContent>
    </Select>
    <ReleaseDecision key={choice.id} version={choice} versions={items} workId={work.id} onChanged={onChanged} setPending={setPending} />
  </>
}

function ReleaseDecision({ workId, version, versions, onChanged, setPending }: {
  workId: string; version: VersionSummary; versions: VersionSummary[]; onChanged: (message: string) => void; setPending: (pending: boolean) => void
}) {
  const { t } = useI18n()
  const action = version.status === 'ready' ? 'publish' : 'share'
  const query = useApiQuery(['release-preview', workId, version.id, action], signal => api.previewAction(workId, version.id, action, undefined, signal))
  const submit = useAction()
  const p = query.data
  if (query.loading) return <LoadingBlock />
  if (query.error || !p) return <ErrorBlock error={query.error} onRetry={query.reload} />
  if (!p.allowed || !p.ifApplied || !p.snapshot) return <PreviewBlockers preview={p} />
  if (p.effect === 'unchanged') return <p role="status">{t('review.unchanged')}</p>
  const after = p.ifApplied
  const names = new Map(versions.map(v => [v.id, v.semver]))
  const name = (id: string) => id === p.versionId ? p.semver : names.get(id) ?? id
  const label = action === 'publish' ? 'review.publish' : p.approvalRequired ? 'review.request' : 'review.share'
  async function apply(preview: ActionPreview) {
    if (!preview.snapshot || submit.pending) return
    const expectedSnapshot = preview.snapshot
    setPending(true)
    const done = await submit.run(async () => {
      if (action === 'publish') {
        await api.publishVersion(workId, version.id, expectedSnapshot)
        return t('review.published', { title: preview.workTitle, version: preview.semver })
      }
      const result = await api.setVisibility(workId, 'public', { versionId: version.id, expectedSnapshot })
      return t(result.approvalRequired ? 'review.pending' : 'review.shared', { title: preview.workTitle })
    })
    setPending(false)
    if (done) onChanged(done)
  }
  return <>
    <div className="grid gap-2 rounded-lg bg-muted/50 p-4 text-sm wrap-anywhere" aria-live="polite">
      <p>{p.workTitle} · {p.semver}</p>
      <strong>{t(action === 'share' ? p.approvalRequired ? 'review.wait' : 'review.whole'
        : after.publiclyVisible ? 'review.public' : after.visibility === 'private' ? 'review.private' : 'review.unavailable')}</strong>
      {p.replacesApprovalId && <p>{t('review.replace')}</p>}
      {p.current.issuesVisibility !== after.issuesVisibility && <p>{t('review.issues')}</p>}
      {after.publicVersionIds.length > 0 && <p>{t('review.versions', { versions: after.publicVersionIds.map(name).join(', ') })}</p>}
      <p>{after.defaultVersionId ? t('review.default', { version: name(after.defaultVersionId) }) : t('review.noDefault')}</p>
      <p className="text-xs text-muted-foreground">{p.semver} · {p.digest}</p>
    </div>
    <ActionStatus error={submit.error} />
    <DialogFooter>
      {submit.error?.code === 'target_changed'
        ? <Button onClick={() => { submit.reset(); query.reload() }}>{t('review.reload')}</Button>
        : <Button disabled={submit.pending} onClick={() => void apply(p)}>{submit.pending ? t('common.saving') : t(label)}</Button>}
    </DialogFooter>
  </>
}
