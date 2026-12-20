import { Link } from '@tanstack/react-router'
import { ArrowUpRight, CircleCheck, CircleDot, Link2, Unlink } from 'lucide-react'
import { useState } from 'react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import type { LinkedIssue, TopicIssueInput, VersionView, WorkTopicDetail } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { issueStateText } from '@/lib/labels'
import { issueTextLimits } from '@/lib/issue-text'
import { prepareTopicIssue, publicIssueChoices, topicIssueRecovery } from '@/lib/topic-issues'
import { useAction, useApiQuery } from '@/lib/use-api'

type Props = {
  detail: WorkTopicDetail
  workTitle: string
  version?: VersionView
  onChanged: () => void
}

type Review = {
  key: string
  input: TopicIssueInput
  issue?: LinkedIssue
}

function reviewKey() {
  // crypto.randomUUID is unavailable on some intranet HTTP origins.
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return 'topic-' + Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('')
}

function IssueLabel({ issue }: { issue: LinkedIssue }) {
  const { t } = useI18n()
  const Icon = issue.state === 'closed' ? CircleCheck : CircleDot
  return <>
    <Icon className="mt-0.5 size-4 shrink-0" aria-hidden />
    <span className="min-w-0 wrap-anywhere">
      <span className="block text-xs text-muted-foreground">#{issue.number} · {issueStateText(t, issue.state)}</span>
      <span className="font-medium">{issue.title}</span>
    </span>
  </>
}

export function TopicIssues({ detail, refreshing, ...props }: Props & { refreshing: boolean }) {
  const { t } = useI18n()
  const { topic, linkedIssues, canManageIssues } = detail
  const [dialog, setDialog] = useState<'choose' | LinkedIssue | null>(null)
  // Don't reopen stale links during refresh, or discard a draft if a reply just finished.
  if ((refreshing && !dialog) || topic.hidden || (!canManageIssues && !linkedIssues.length)) return null
  return <section className="grid min-w-0 gap-2 text-sm" aria-label={t('topics.linkedIssues')}>
    <div className="flex flex-wrap items-center justify-between gap-1">
      {linkedIssues.length > 0 && <h3 className="text-xs font-medium text-muted-foreground">{t('topics.linkedIssues')}</h3>}
      {canManageIssues && <Button size="sm" variant="outline" type="button" onClick={() => setDialog('choose')}>
        <Link2 aria-hidden />{t('topics.followUp')}
      </Button>}
    </div>
    {linkedIssues.map(issue => <div key={issue.id} className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-start gap-1 rounded-xl border bg-background/70 p-2.5">
      <Link to="/works/$workId/issues/$number" params={{ workId: topic.workId, number: String(issue.number) }}
        state={state => ({ ...state, yajiSourceTopic: topic.id })}
        className="flex min-w-0 gap-2 text-[0.8rem] hover:underline"><IssueLabel issue={issue} /></Link>
      {canManageIssues && <Button size="icon-sm" type="button" variant="ghost" title={t('topics.unlink')}
        aria-label={t('topics.unlinkNamed', { number: issue.number })} onClick={() => setDialog(issue)}><Unlink aria-hidden /></Button>}
      {issue.fixedVersionId && <Link className="col-span-full ml-6 inline-flex min-h-7 w-fit items-center gap-1 text-xs text-[var(--focus-color)] hover:underline"
        to="/works/$workId" params={{ workId: topic.workId }} search={{ version: issue.fixedVersionId }}>
        {t('topics.viewFix')}<ArrowUpRight aria-hidden className="size-3" />
      </Link>}
    </div>)}
    {dialog && canManageIssues && <FollowUpDialog {...props} detail={detail} unlink={dialog === 'choose' ? null : dialog} onClose={() => setDialog(null)} />}
  </section>
}

function FollowUpDialog({ detail, workTitle, version, unlink, onChanged, onClose }: Props & { unlink: LinkedIssue | null; onClose: () => void }) {
  const { t } = useI18n()
  const { topic } = detail
  const [tab, setTab] = useState('create')
  const [title, setTitle] = useState('')
  const [body, setBody] = useState('')
  const [pinned, setPinned] = useState(false)
  const [review, setReview] = useState<Review | null>(() => unlink && ({
    key: reviewKey(), input: { action: 'unlink', issueId: unlink.id, number: unlink.number, confirmed: true }, issue: unlink,
  }))
  const action = useAction()
  const current = version?.workId === topic.workId && version.status === 'published' ? version : undefined
  const { input: prepared, titleTooLong, bodyTooLong } = prepareTopicIssue(title, body, pinned ? current?.id : undefined)
  const recovery = action.error && topicIssueRecovery(action.error)
  const mustReload = recovery === 'refresh'
  const uncertain = recovery === 'retry'

  function dismiss() {
    if (action.pending) return
    onClose()
    if (uncertain || mustReload) onChanged()
  }

  async function submit() {
    if (!review || action.pending || mustReload) return
    const result = await action.run(() => api.manageTopicIssue(topic.workId, topic.id, review.input, review.key))
    if (result) {
      onClose()
      onChanged()
    }
  }

  return <Dialog open onOpenChange={open => { if (!open) dismiss() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] grid-cols-1 overflow-y-auto rounded-2xl" showCloseButton={!action.pending}>
      <DialogHeader>
        <DialogTitle>{t(unlink ? 'topics.unlink' : review ? 'topics.review' : 'topics.followUp')}</DialogTitle>
        <DialogDescription className="wrap-anywhere">{workTitle} · {t(unlink ? 'topics.unlinkHint' : 'topics.publicIssueHint')}</DialogDescription>
      </DialogHeader>
      <blockquote className="line-clamp-2 border-l-2 border-muted-foreground/30 pl-3 text-sm text-muted-foreground wrap-anywhere">
        {topic.author.displayName} · {topic.body}
      </blockquote>
      {review ? <>
        {review.issue ? <div className="flex items-start gap-2 text-sm"><IssueLabel issue={review.issue} /></div> : null}
        {review.input.action === 'create' && <div className="grid gap-2 text-sm wrap-anywhere">
          <strong>{review.input.title}</strong>
          {review.input.body && <p className="max-h-48 overflow-auto whitespace-pre-wrap">{review.input.body}</p>}
          <p className="text-xs text-muted-foreground">{review.input.versionContextId
            ? t('topics.currentVersion', { version: current?.semver }) : t('issues.versionContext.none')}</p>
        </div>}
        <ActionStatus error={action.error} />
        {uncertain && <p className="text-sm text-muted-foreground">{t('topics.checkReceipt')}</p>}
        <DialogFooter>
          <Button type="button" variant="outline" disabled={action.pending} onClick={() => {
            if (unlink || uncertain || mustReload) dismiss()
            else { setReview(null); action.reset() }
          }}>{t(uncertain || mustReload ? 'topics.refresh' : unlink ? 'common.cancel' : 'brief.back')}</Button>
          {!mustReload && <Button type="button" variant={unlink ? 'destructive' : 'default'} disabled={action.pending} onClick={() => void submit()}>
            {t(action.pending ? 'common.saving' : uncertain ? 'common.retry' : unlink ? 'topics.unlink' : review.issue ? 'topics.confirmLink' : 'topics.confirmCreate')}
          </Button>}
        </DialogFooter>
      </> : <Tabs value={tab} onValueChange={setTab} className="gap-4">
        <TabsList className="w-full" aria-label={t('topics.followUp')}>
          <TabsTrigger value="create">{t('topics.newIssue')}</TabsTrigger>
          <TabsTrigger value="link">{t('topics.existingIssue')}</TabsTrigger>
        </TabsList>
        <TabsContent value="create" className="grid min-w-0 gap-4">
          <Field>
            <FieldLabel htmlFor="follow-up-title">{t('issues.titleLabel')}</FieldLabel>
            <Input id="follow-up-title" value={title} onChange={event => setTitle(event.target.value)} required
              aria-invalid={titleTooLong} aria-describedby={titleTooLong ? 'follow-up-title-error' : 'follow-up-title-hint'} />
            {titleTooLong ? <FieldError id="follow-up-title-error">{t('topics.titleTooLong', { max: issueTextLimits.titleMax })}</FieldError>
              : <FieldDescription id="follow-up-title-hint">{t('issues.titleHint', { min: issueTextLimits.titleMin, max: issueTextLimits.titleMax })}</FieldDescription>}
          </Field>
          <Field>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <FieldLabel htmlFor="follow-up-body">{t('work.feedbackNote')}</FieldLabel>
              {!body && <Button type="button" variant="link" size="xs" onClick={() => setBody(topic.body)}>{t('topics.quote')}</Button>}
            </div>
            <Textarea id="follow-up-body" rows={4} className="max-h-56 overflow-y-auto" value={body} onChange={event => setBody(event.target.value)}
              aria-invalid={bodyTooLong} aria-describedby={bodyTooLong ? 'follow-up-body-error' : undefined} />
            {bodyTooLong && <FieldError id="follow-up-body-error">{t('topics.bodyTooLong', { max: issueTextLimits.bodyMax })}</FieldError>}
            <FieldDescription>{t('topics.quoteHint')}</FieldDescription>
          </Field>
          {current && <label className="flex cursor-pointer items-center gap-2 text-sm wrap-anywhere">
            <input className="size-4 shrink-0" type="checkbox" checked={pinned} onChange={event => setPinned(event.target.checked)} />
            {t('topics.currentVersion', { version: current.semver })}
          </label>}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
            <Button type="button" disabled={!prepared} onClick={() => prepared && setReview({ key: reviewKey(), input: prepared })}>{t('topics.review')}</Button>
          </DialogFooter>
        </TabsContent>
        <TabsContent value="link">
          <PublicIssuePicker detail={detail} onPick={issue => setReview({
            key: reviewKey(), issue, input: { action: 'link', issueId: issue.id, number: issue.number, confirmed: true },
          })} />
        </TabsContent>
      </Tabs>}
    </DialogContent>
  </Dialog>
}

function PublicIssuePicker({ detail, onPick }: { detail: WorkTopicDetail; onPick: (issue: LinkedIssue) => void }) {
  const { t } = useI18n()
  const workId = detail.topic.workId
  const [query, setQuery] = useState('')
  const page = useApiQuery(['topic-issue-options', workId], () => api.listWorkIssues(workId))
  const more = useAction()
  const search = query.trim().toLowerCase()
  const choices = publicIssueChoices(workId, detail.linkedIssues, page.data?.items ?? [])
    .filter(issue => issue.title.toLowerCase().includes(search) || String(issue.number) === search.replace(/^#/, ''))

  async function loadMore() {
    const cursor = page.data?.nextCursor
    if (!cursor || more.pending) return
    const next = await more.run(() => api.listWorkIssues(workId, { cursor }))
    if (next) page.setData(previous => ({ ...next, items: previous.items.concat(next.items) }))
  }

  return <div className="grid gap-3">
    <Input value={query} onChange={event => setQuery(event.target.value)} placeholder={t('topics.searchIssues')} aria-label={t('topics.searchIssues')} />
    {page.loading ? <LoadingBlock /> : page.error ? <ErrorBlock error={page.error} onRetry={page.reload} /> : <>
      <div className="grid max-h-64 gap-1 overflow-auto">
        {choices.map(issue => <button key={issue.id} type="button" className="flex min-w-0 cursor-pointer items-start gap-2 rounded-lg p-2 text-left text-sm hover:bg-muted" onClick={() => onPick(issue)}>
          <IssueLabel issue={issue} />
        </button>)}
        {!choices.length && <p className="text-sm text-muted-foreground">{t('topics.noMatchingIssues')}</p>}
      </div>
      {page.data?.nextCursor && <Button type="button" variant="outline" onClick={() => void loadMore()} disabled={more.pending}>{t(more.pending ? 'issues.loadingMore' : 'issues.loadMore')}</Button>}
      <ActionStatus error={more.error} />
    </>}
  </div>
}
