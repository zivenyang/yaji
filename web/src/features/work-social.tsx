import { Link, getRouteApi, useLocation } from '@tanstack/react-router'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowUpRight, Flag, MessageCircle, Plus, X } from 'lucide-react'
import { ActionStatus, ErrorBlock, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { useAuth } from '@/lib/auth'
import { api, ApiError } from '@/lib/api'
import { artUrl } from '@/lib/exhibition'
import { displayDateTime } from '@/lib/labels'
import type { TopicWorkCard as TopicWorkCardType, WorkCard, VersionView, WorkTopic } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { useAction, useApiQuery } from '@/lib/use-api'
import { ReportDialog } from './report-dialog'
import { TopicCardPicker, TopicWorkCard } from './topic-work-card'
import { TopicIssues } from './topic-issues'

const workRoute = getRouteApi('/works/$workId')

export function WorkAuthor({ work }: { work: WorkCard }) {
  const { t } = useI18n()
  const { user, openLogin } = useAuth()
  const { id, displayName } = work.owner
  const profile = useApiQuery(['work-author', id, user?.id], () => api.getUserProfile(id))
  const follow = useAction()
  const active = profile.data?.followedByMe
  async function toggle() {
    if (!user) {
      openLogin()
      return
    }
    if (!profile.data || profile.data.isSelf) return
    const result = await follow.run(() => (active ? api.unfollowUser(id) : api.followUser(id)))
    if (result) profile.setData({ ...profile.data, followedByMe: result.followed, followers: result.followers })
  }
  return (
    <div className="work-author">
      <Link
        to="/users/$userId"
        params={{ userId: id }}
        className="inline-flex min-w-0 items-center gap-2 font-medium hover:underline"
        aria-label={t('user.viewProfile', { name: displayName })}
      >
        <span
          data-style={profile.data?.avatar}
          className="work-author-avatar grid size-8 shrink-0 place-items-center overflow-hidden rounded-full bg-[#cce5da] font-serif font-bold text-[#183f36]"
        >
          {profile.data?.avatar === 'custom' ? (
            <img className="size-full object-cover" alt="" src={artUrl(id, 'avatar', profile.data.artRevision ?? 0)} />
          ) : (
            Array.from(displayName)[0]
          )}
        </span>
        <span className="truncate">{displayName}</span>
      </Link>
      {user?.id !== id && (
        <Button
          type="button"
          size="sm"
          className="follow-button"
          variant="secondary"
          aria-pressed={!!active}
          aria-label={t(active ? 'user.unfollowAria' : 'user.followAria', { name: displayName })}
          onClick={toggle}
          disabled={follow.pending || (!!user && !profile.data)}
        >
          {!active && <Plus aria-hidden="true" />}
          {t(active ? 'user.followingAction' : 'user.follow')}
        </Button>
      )}
      {profile.error && (
        <Button variant="ghost" size="sm" onClick={profile.reload}>
          {t('common.retry')}
        </Button>
      )}
      <ActionStatus error={follow.error} />
    </div>
  )
}

export function WorkDiscussion({ work, version }: { work: WorkCard; version?: VersionView }) {
  const { t, language } = useI18n()
  const { user, openLogin } = useAuth()
  const search = workRoute.useSearch()
  const navigate = workRoute.useNavigate()
  const viewerKey = `${work.id}:${user?.id ?? 'guest'}`
  const query = useApiQuery(['work-topics', work.id, user?.id ?? 'guest'], signal => api.listWorkTopics(work.id, {}, signal))
  const topicId = search.topic
  const detail = useApiQuery(['work-topic-detail', work.id, topicId ?? '', user?.id ?? 'guest'], async signal => {
    if (!topicId) return null
    const result = await api.getTopic(topicId, signal)
    if (result.topic.workId !== work.id) throw new ApiError(404, 'topic_not_found', t('topics.failed'))
    return result
  })
  const thread = useRef<HTMLDivElement>(null)
  // Deep links can arrive from notifications, moderation or an Issue. Keep
  // the reader in place on subsequent reloads of an already open thread.
  const loadedTopic = detail.data?.topic.id
  const hash = useLocation({ select: location => location.hash })
  useEffect(() => {
    if (!loadedTopic || !thread.current) return
    const reply = /^reply-trp_[A-Za-z0-9_-]+$/.test(hash) ? document.getElementById(hash) : null
    const target = reply && thread.current.contains(reply) ? reply : thread.current
    target.scrollIntoView({ block: 'nearest' })
  }, [loadedTopic, hash])
  const [showAll, setShowAll] = useState(false)
  const [extraPage, setExtraPage] = useState<{key:string;items:WorkTopic[];cursor?:string}>({key:'',items:[]})
  const moreTopics = useAction()
  const [composeOpen, setComposeOpen] = useState(false)
  const [draft, setDraft] = useState('')
  const [replyDraft, setReplyDraft] = useState('')
  const [topicCard, setTopicCard] = useState<TopicWorkCardType | null>(null)
  const [replyCard, setReplyCard] = useState<TopicWorkCardType | null>(null)
  const [reportTarget, setReportTarget] = useState<{type:'topic'|'topic_reply';id:string}|null>(null)
  const [moderation, setModeration] = useState<{type:'topic'|'reply';id:string;action:'hide'|'unhide'|'delete'}|null>(null)
  const [moderationReason, setModerationReason] = useState('')
  const [fieldError, setFieldError] = useState('')
  const post = useAction()
  const reply = useAction()
  const moderate = useAction()
  const expandedFrom = useRef<HTMLButtonElement | null>(null)
  const previousTopic = useRef(topicId)
  const canWrite = work.visibility === 'public' && work.state === 'active' && work.issues.enabled && work.issues.visibility === 'public'
  const isAdmin = user?.role === 'admin'
  const extraItems = extraPage.key === viewerKey ? extraPage.items : []
  const entries = [...(query.data?.items ?? []), ...extraItems.filter(item => !query.data?.items.some(base => base.id === item.id))]
  const nextTopicCursor = extraPage.key === viewerKey && extraPage.cursor !== undefined ? extraPage.cursor : query.data?.nextCursor
  const shownEntries = showAll ? entries : entries.slice(0, 2)

  useEffect(() => {
    setExtraPage({key:viewerKey,items:[]})
    setShowAll(false)
  }, [viewerKey])

  useEffect(() => {
    if (previousTopic.current && !topicId) expandedFrom.current?.focus()
    previousTopic.current = topicId
  }, [topicId])

  function setOpenTopic(id?: string, trigger?: HTMLButtonElement) {
    if (trigger) expandedFrom.current = trigger
    void navigate({ search: previous => ({ ...previous, topic: id }), resetScroll: false, replace: true })
  }

  async function publishTopic(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const body = draft.trim()
    if (!body || Array.from(body).length > 4000) return
    if (!user) { openLogin(); return }
    const created = await post.run(() => api.createWorkTopic(work.id, body, topicCard ?? undefined), t('topics.post'))
    if (created) {
      setDraft('')
      setTopicCard(null)
      setComposeOpen(false)
      setExtraPage({key:viewerKey,items:[]})
      query.reload()
      setOpenTopic(created.id)
    }
  }

  async function publishReply(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const clean = replyDraft.trim()
    if (!detail.data || !clean || Array.from(clean).length > 4000) return
    if (!user) { openLogin(); return }
    const created = await reply.run(() => api.replyToTopic(detail.data!.topic.id, clean, replyCard ?? undefined), t('topics.reply'))
    if (created) {
      setReplyDraft('')
      setReplyCard(null)
      detail.reload()
      setExtraPage({key:viewerKey,items:[]})
      query.reload()
    }
  }

  async function loadMoreTopics() {
    if (!nextTopicCursor || moreTopics.pending) return
    const page = await moreTopics.run(() => api.listWorkTopics(work.id, {cursor:nextTopicCursor}), t('topics.loadedMore'))
    if (!page) return
    setExtraPage(current => ({
      key: viewerKey,
      items: [...(current.key===viewerKey?current.items:[]), ...page.items],
      cursor: page.nextCursor ?? '',
    }))
  }

  async function submitModeration(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const reason = moderationReason.trim()
    if (!moderation || Array.from(reason).length < 1 || Array.from(reason).length > 400) {
      setFieldError(t('topics.reasonRequired'))
      return
    }
    setFieldError('')
    const result = await moderate.run(async () => {
      if (moderation.type === 'topic') {
        await api.moderateTopic(moderation.id, moderation.action === 'hide' ? 'hide' : 'unhide', reason)
      } else if (detail.data) {
        await api.adminDeleteTopicReply(detail.data.topic.id, moderation.id, reason)
      }
      return true
    }, t('topics.moderated'))
    if (result) {
      setModeration(null)
      setModerationReason('')
      detail.reload()
      setExtraPage({key:viewerKey,items:[]})
      query.reload()
    }
  }

  return <section className="work-discussion" id="work-topics" aria-label={t('topics.title')}>
    <div className="topics-heading">
      <h2>{t('topics.title')}</h2>
      {entries.length > 2 || nextTopicCursor ? <button type="button" className="topics-view-all" onClick={() => setShowAll(value => !value)}>{t(showAll ? 'topics.collapse' : 'topics.viewAll')}</button> : null}
    </div>

    {query.loading && !query.data ? <LoadingBlock label={t('topics.loading')} /> : null}
    {query.error ? <ErrorBlock error={query.error} title={t('topics.failed')} onRetry={query.reload} /> : null}
    {!query.loading && !query.error && shownEntries.map(topic => <div className="topic-preview" key={topic.id}>
      <button
        type="button"
        id={`topic-${topic.id}`}
        className="topic-open"
        aria-expanded={topicId === topic.id}
        aria-controls={`topic-thread-${topic.id}`}
        onClick={event => setOpenTopic(topicId === topic.id ? undefined : topic.id, event.currentTarget)}
      >
        <span className="discussion-avatar" aria-hidden="true">{Array.from(topic.author.displayName)[0] ?? '雅'}</span>
        <span className="topic-preview-content">
          <span className="topic-author-line">
            <span className="topic-author-name">{topic.author.displayName}</span>
            {topic.isCreator ? <span className="topic-creator">{t('topics.creator')}</span> : null}
            {topic.hidden ? <span className="topic-hidden-label">{t('topics.hiddenLabel')}</span> : null}
            <span className="topic-meta-stats">
              <time dateTime={topic.createdAt}>{displayDateTime(t, language, topic.createdAt)}</time>
              <span className="topic-reply-count">{t('topics.replyCount', {count:topic.replyCount})}</span>
            </span>
          </span>
          <span className="topic-preview-body">{topic.body}</span>
        </span>
      </button>
      <button type="button" className="topic-report" aria-label={t('topics.report')} onClick={() => user ? setReportTarget({type:'topic',id:topic.id}) : openLogin()}><Flag aria-hidden="true" /></button>
    </div>)}
    {!query.loading && !query.error && entries.length === 0 ? <p className="topics-empty">{t('topics.empty')}</p> : null}
    {showAll && nextTopicCursor ? <><Button type="button" variant="ghost" size="sm" className="topics-load-more" onClick={() => void loadMoreTopics()} disabled={moreTopics.pending}>{moreTopics.pending?t('topics.loadingMore'):t('topics.loadMore')}</Button><ActionStatus error={moreTopics.error} /></> : null}

    {topicId ? <div ref={thread} id={`topic-thread-${topicId}`} className="topic-thread scroll-mt-24" aria-live="polite">
      {detail.loading ? <LoadingBlock label={t('topics.loading')} /> : null}
      {detail.error ? <ErrorBlock error={detail.error} title={t('topics.failed')} onRetry={detail.reload} /> : null}
      {detail.data && !detail.error ? <>
        <div className="topic-thread-heading">
          <span className="topic-thread-title">{t('topics.title')}</span>
          <button type="button" className="topic-close" aria-label={t('topics.collapse')} onClick={() => setOpenTopic()}><X aria-hidden="true" /></button>
        </div>
        {detail.data.topic.hidden ? <p className="topic-hidden-note">{t('topics.hidden')}</p> : null}
        <article className="topic-post">
          <div className="topic-post-byline"><strong>{detail.data.topic.author.displayName}</strong>{detail.data.topic.isCreator ? <span className="topic-creator">{t('topics.creator')}</span> : null}<time dateTime={detail.data.topic.createdAt}>{displayDateTime(t, language, detail.data.topic.createdAt)}</time></div>
          <p>{detail.data.topic.body}</p>
          {detail.data.topic.workCard ? <TopicWorkCard hostWorkId={work.id} hostWorkTitle={work.title} hostWorkOwnerId={work.owner.id} card={detail.data.topic.workCard} /> : null}
          <button type="button" className="topic-report-inline" onClick={() => user ? setReportTarget({type:'topic',id:detail.data!.topic.id}) : openLogin()}><Flag aria-hidden="true" />{t('topics.report')}</button>
          {isAdmin ? <Button size="sm" variant="outline" onClick={() => setModeration({type:'topic',id:detail.data!.topic.id,action:detail.data!.topic.hidden?'unhide':'hide'})}>{t(detail.data.topic.hidden?'topics.restore':'topics.hide')}</Button> : null}
          {moderation?.type==='topic' ? <ModerationForm reason={moderationReason} setReason={setModerationReason} error={fieldError} pending={moderate.pending} onCancel={() => {setModeration(null);setFieldError('')}} onSubmit={submitModeration} /> : null}
        </article>
        <TopicIssues key={`${viewerKey}:${topicId}`} detail={detail.data} refreshing={detail.loading} workTitle={work.title} version={version} onChanged={detail.reload} />
        <div className="topic-replies" aria-label={t('topics.reply')}>
          {detail.data.replies.map(item => <article id={`reply-${item.id}`} className="topic-reply scroll-mt-24" key={item.id}>
            <div className="topic-post-byline"><strong>{item.author.displayName}</strong>{item.isCreator ? <span className="topic-creator">{t('topics.creator')}</span> : null}<time dateTime={item.createdAt}>{displayDateTime(t, language, item.createdAt)}</time></div>
            <p>{item.body}</p>
            {item.workCard ? <TopicWorkCard hostWorkId={work.id} hostWorkTitle={work.title} hostWorkOwnerId={work.owner.id} card={item.workCard} /> : null}
            <div className="topic-reply-actions">
              <button type="button" className="topic-report-inline" onClick={() => user ? setReportTarget({type:'topic_reply',id:item.id}) : openLogin()}><Flag aria-hidden="true" />{t('topics.report')}</button>
              {isAdmin ? <Button size="sm" variant="ghost" onClick={() => setModeration({type:'reply',id:item.id,action:'delete'})}>{t('topics.deleteReply')}</Button> : null}
            </div>
            {moderation?.type==='reply'&&moderation.id===item.id ? <ModerationForm reason={moderationReason} setReason={setModerationReason} error={fieldError} pending={moderate.pending} onCancel={() => {setModeration(null);setFieldError('')}} onSubmit={submitModeration} /> : null}
          </article>)}
          {detail.data.replies.length===0 ? <p className="topics-empty">{t('topics.reply')} · 0</p> : null}
        </div>
        {canWrite ? user ? <form className="topic-compose topic-compose-reply" onSubmit={publishReply}>
          <Field><FieldLabel htmlFor="topic-reply-body">{t('topics.reply')}</FieldLabel><Textarea id="topic-reply-body" rows={3} maxLength={4000} value={replyDraft} onChange={event=>setReplyDraft(event.target.value)} placeholder={t('topics.replyPlaceholder')} /></Field>
          <TopicCardPicker value={replyCard} onChange={setReplyCard} />
          <ActionStatus error={reply.error} message={reply.message} />
          <div className="topic-compose-footer"><span>{Array.from(replyDraft).length}/4000</span><Button type="submit" size="sm" disabled={reply.pending||!replyDraft.trim()}>{reply.pending?t('topics.replying'):t('topics.reply')}</Button></div>
        </form> : <button type="button" className="discussion-start" onClick={openLogin}><MessageCircle aria-hidden="true" />{t('topics.reply')}</button> : null}
      </> : null}
    </div> : null}

    {canWrite ? user ? composeOpen ? <form className="topic-compose" onSubmit={publishTopic}>
      <Textarea id="topic-new-body" autoFocus rows={3} maxLength={4000} value={draft} onChange={event=>setDraft(event.target.value)} placeholder={t('topics.start')} aria-label={t('topics.start')} />
      <TopicCardPicker value={topicCard} onChange={setTopicCard} />
      <FieldDescription className="topic-public-note">{t('topics.publicNote')}</FieldDescription>
      <ActionStatus error={post.error} message={post.message} />
      <div className="topic-compose-footer"><span>{Array.from(draft).length}/4000</span><div className="flex gap-2"><Button type="button" size="sm" variant="ghost" onClick={() => {setComposeOpen(false);setDraft('')}}>{t('common.cancel')}</Button><Button type="submit" size="sm" disabled={post.pending||!draft.trim()}>{post.pending?t('topics.posting'):t('topics.post')}</Button></div></div>
    </form> : <button type="button" className="discussion-start topic-start" onClick={() => setComposeOpen(true)}><MessageCircle aria-hidden="true"/><span>{t('topics.start')}</span></button> : <button type="button" className="discussion-start" onClick={openLogin}><MessageCircle aria-hidden="true"/><span>{t('topics.start')}</span></button> : null}

    {reportTarget ? <ReportDialog workId={work.id} workTitle={work.title} targetType={reportTarget.type} targetId={reportTarget.id} onClose={() => setReportTarget(null)} onSubmitted={() => setReportTarget(null)} /> : null}
  </section>
}

function ModerationForm({reason,setReason,error,pending,onCancel,onSubmit}:{reason:string;setReason:(value:string)=>void;error:string;pending:boolean;onCancel:()=>void;onSubmit:(event:FormEvent<HTMLFormElement>)=>void}) {
  const {t}=useI18n()
  return <form className="topic-moderation-form" onSubmit={onSubmit}>
    <Field><FieldLabel>{t('topics.moderationReason')}</FieldLabel><Textarea value={reason} maxLength={400} rows={2} onChange={event=>setReason(event.target.value)} /></Field>
    <FieldDescription>{t('topics.reasonRequired')}</FieldDescription>
    {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
    <div className="topic-compose-footer"><Button type="button" size="sm" variant="ghost" onClick={onCancel}>{t('common.cancel')}</Button><Button type="submit" size="sm" variant="destructive" disabled={pending}>{t('topics.moderate')}</Button></div>
  </form>
}
