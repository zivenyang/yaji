import { Link } from '@tanstack/react-router'
import { lazy, Suspense, useState } from 'react'
import { ArrowUpRight, MessageCircle, Plus } from 'lucide-react'
import { ActionStatus, LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { useAuth } from '@/lib/auth'
import { api } from '@/lib/api'
import { artUrl } from '@/lib/exhibition'
import { isIssueEffectivelyPublic, issueWriteBlockCode } from '@/lib/api-mapping'
import type { WorkCard, VersionView } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { useAction, useApiQuery } from '@/lib/use-api'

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

const CreateIssueDialog = lazy(() => import('./issues').then((module) => ({ default: module.CreateIssueDialog })))

export function WorkDiscussion({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  const { user, openLogin } = useAuth()
  const [compose, setCompose] = useState(false)
  const [posted, setPosted] = useState<number>()
  const query = useApiQuery(['work-feedback', work.id, user?.id], () => api.listWorkIssues(work.id, { limit: 5 }))
  // Only public, visible entries belong in the gallery, even for the owner.
  const entries = query.data?.items.filter(isIssueEffectivelyPublic).slice(0, 2)
  const block = issueWriteBlockCode(work, null, user, 'create')
  const canStart = work.state === 'active' && (block === null || block === 'unauthorized')
  return (
    <section className="work-discussion" aria-label={t('exhibit.discuss')}>
      <h2>
        <Link to="/works/$workId/issues" params={{ workId: work.id }} className="discussion-link">
          {t('exhibit.discuss')}
          <ArrowUpRight aria-hidden="true" />
        </Link>
      </h2>
      {query.error ? (
        <Button variant="ghost" onClick={query.reload}>
          {t('common.retry')}
        </Button>
      ) : (
        entries?.map((issue) => (
          <Link
            key={issue.id}
            to="/works/$workId/issues/$number"
            params={{ workId: work.id, number: String(issue.number) }}
            className="discussion-preview"
          >
            <span className="discussion-avatar" aria-hidden="true">
              {Array.from(issue.author.displayName)[0]}
            </span>
            <span className="min-w-0">
              <span className="block truncate text-xs text-muted-foreground">{issue.author.displayName}</span>
              <span className="line-clamp-2 wrap-anywhere">{issue.title}</span>
            </span>
          </Link>
        ))
      )}
      {posted && !entries?.some((issue) => issue.number === posted) && (
        <Link
          className="text-sm text-[var(--focus-color)]"
          to="/works/$workId/issues/$number"
          params={{ workId: work.id, number: String(posted) }}
        >
          {t('work.viewFeedback')}
        </Link>
      )}
      {canStart && (
        <button className="discussion-start" type="button" onClick={() => (user ? setCompose(true) : openLogin())}>
          <MessageCircle aria-hidden="true" />
          {t('work.feedback')}
        </button>
      )}
      {compose && user && canStart && (
        <Suspense fallback={<LoadingBlock />}>
          <CreateIssueDialog
            work={work}
            fromVersion={version.id}
            onClose={() => setCompose(false)}
            onCreated={(issue) => {
              setCompose(false)
              setPosted(issue.number)
              query.reload()
            }}
          />
        </Suspense>
      )}
    </section>
  )
}
