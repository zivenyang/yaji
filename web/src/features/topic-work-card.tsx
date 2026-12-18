import { ArrowUpRight, Link2, Search, X } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { Link } from '@tanstack/react-router'
import { ActionStatus, LoadingBlock } from '@/components/async-state'
import { WorkCover } from '@/components/work-cover'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import type { TopicWorkCard as TopicWorkCardType, WorkCard, VersionSummary } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { useAction, useApiQuery } from '@/lib/use-api'
import { citedSourceForTopicRecommendation } from '@/lib/topic-recommendation'
import { CurationEditor } from './curate'

export function TopicCardPicker({ value, onChange }: {
  value: TopicWorkCardType | null
  onChange: (card: TopicWorkCardType | null) => void
}) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [term, setTerm] = useState('')
  const [results, setResults] = useState<WorkCard[]>([])
  const [loaded, setLoaded] = useState(false)
  const [chosenWork, setChosenWork] = useState<WorkCard | null>(null)
  const [versions, setVersions] = useState<VersionSummary[]>([])
  const [versionId, setVersionId] = useState('')
  const search = useAction()
  const loadVersions = useAction()

  async function searchWorks(query: string) {
    const result = await search.run(() => api.listWorks({ q: query.trim() || undefined, limit: 20, sort: 'popular', view: 'public', state: 'active' }))
    if (result) {
      setResults(result.items.filter(work => work.visibility === 'public' && work.state === 'active'))
      setLoaded(true)
      setChosenWork(null)
      setVersions([])
      setVersionId('')
    }
  }

  async function togglePicker() {
    if (open) {
      setOpen(false)
      return
    }
    setOpen(true)
    if (!loaded) await searchWorks('')
  }

  async function chooseWork(work: WorkCard) {
    setChosenWork(work)
    setVersionId('')
    const result = await loadVersions.run(() => api.listWorkVersions(work.id))
    if (result) setVersions(result.items.filter(version => version.status === 'published'))
  }

  function chooseVersion(id: string) {
    setVersionId(id)
    if (!chosenWork) return
    const version = versions.find(item => item.id === id)
    if (!version) return
    onChange({
      kind: chosenWork.kind,
      workId: chosenWork.id,
      versionId: version.id,
      title: chosenWork.title,
      author: chosenWork.owner.displayName,
      authorId: chosenWork.owner.id,
      cover: chosenWork.cover ?? '',
      semver: version.semver,
    })
    setOpen(false)
  }

  return <div className="topic-card-picker">
    {value ? <div className="topic-card-picked">
      <Link2 aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate">{value.title} · {value.semver}</span>
      <Button type="button" variant="ghost" size="icon-xs" aria-label={t('topics.removeCard')} onClick={() => onChange(null)}><X aria-hidden="true" /></Button>
    </div> : <Button type="button" variant="outline" size="sm" onClick={() => void togglePicker()}><Link2 aria-hidden="true" />{t('topics.attachWork')}</Button>}
    {open ? <div className="topic-card-search">
      <form className="topic-card-search-form" onSubmit={(event: FormEvent<HTMLFormElement>) => { event.preventDefault(); void searchWorks(term) }}>
        <Input value={term} onChange={event => setTerm(event.target.value)} placeholder={t('topics.searchWork')} aria-label={t('topics.searchWork')} />
        <Button type="submit" size="icon" variant="secondary" aria-label={t('search.submit')} disabled={search.pending}><Search aria-hidden="true" /></Button>
      </form>
      <ActionStatus error={search.error} />
      {search.pending && results.length === 0 ? <LoadingBlock /> : null}
      <div className="topic-card-results">
        {results.map(work => <button type="button" className="topic-card-result" key={work.id} onClick={() => void chooseWork(work)}>
          <span className="truncate">{work.title}</span><span className="truncate">{work.owner.displayName}</span>
        </button>)}
        {loaded && results.length === 0 && !search.pending ? <p className="topics-empty">{t('topics.noWorks')}</p> : null}
      </div>
      {loadVersions.error ? <ActionStatus error={loadVersions.error} /> : null}
      {chosenWork ? <label className="topic-card-version">
        <span>{t('topics.chooseVersion')}</span>
        {loadVersions.pending ? <span>{t('topics.loadingVersions')}</span> : <select value={versionId} onChange={event => chooseVersion(event.target.value)}>
          <option value="">{t('topics.chooseVersionPlaceholder')}</option>
          {versions.map(version => <option key={version.id} value={version.id}>{version.semver}</option>)}
        </select>}
        {!loadVersions.pending && versions.length === 0 ? <span>{t('topics.noVersions')}</span> : null}
      </label> : null}
      <Button type="button" variant="ghost" size="sm" className="justify-self-end" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
    </div> : null}
  </div>
}

export function TopicWorkCard({ hostWorkId, hostWorkTitle, hostWorkOwnerId, card }: {
  hostWorkId: string
  hostWorkTitle: string
  hostWorkOwnerId: string
  card: TopicWorkCardType
}) {
  const { t } = useI18n()
  return <div className="topic-shared-work-card">
    <Link className="topic-shared-work-link" to="/works/$workId" params={{ workId: card.workId }} search={{ version: card.versionId }}>
      <WorkCover work={{ id: card.workId, title: card.title, cover: card.cover, kind: card.kind }} className="topic-shared-work-cover" />
      <span className="topic-shared-work-meta"><strong className="truncate">{card.title}</strong><span>{card.semver} · {card.author}</span></span>
      <ArrowUpRight aria-hidden="true" />
    </Link>
    <CreatorRecommendation hostWorkId={hostWorkId} hostWorkTitle={hostWorkTitle} hostWorkOwnerId={hostWorkOwnerId} card={card} />
    <span className="sr-only">{t('topics.fixedVersion')}</span>
  </div>
}

function CreatorRecommendation({ hostWorkId, hostWorkTitle, hostWorkOwnerId, card }: {
  hostWorkId: string
  hostWorkTitle: string
  hostWorkOwnerId: string
  card: TopicWorkCardType
}) {
  const { t } = useI18n()
  const { user } = useAuth()
  const [open, setOpen] = useState(false)
  const isOriginalCreator = user?.id === hostWorkOwnerId
  const query = useApiQuery(['topic-card-curation', user?.id ?? 'guest', card.versionId], signal =>
    isOriginalCreator ? api.curation(card.versionId, signal) : Promise.resolve(null),
  )
  const source = query.data
    ? citedSourceForTopicRecommendation(user?.id, hostWorkId, hostWorkOwnerId, query.data.sources)
    : undefined
  if (!source || !query.data) return null
  const alreadyRecommended = query.data.item?.source?.versionId === source.versionId

  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger asChild><Button className="topic-recommend" type="button" variant="ghost" size="sm">{t(alreadyRecommended ? 'topics.editRecommendation' : 'topics.recommend')}</Button></DialogTrigger>
    <DialogContent className="max-h-[90dvh] overflow-y-auto rounded-2xl">
      <DialogHeader>
        <DialogTitle>{card.title}</DialogTitle>
        <DialogDescription>{t('topics.recommendHint', { title: hostWorkTitle })}</DialogDescription>
      </DialogHeader>
      {open ? <CurationEditor
        key={`${user?.id ?? 'guest'}:${card.versionId}:${source.versionId}`}
        version={card.versionId}
        source={source.versionId}
        sourceTitle={source.title}
        fixedSource
        done={() => { setOpen(false); query.reload() }}
      /> : null}
    </DialogContent>
  </Dialog>
}
