import { Link } from '@tanstack/react-router'
import { ArrowUpRight } from 'lucide-react'
import { WorkCover } from '@/components/work-cover'
import { api } from '@/lib/api'
import { useApiQuery } from '@/lib/use-api'
import { useI18n } from '@/lib/i18n-context'
import type { Translate } from '@/lib/i18n'

function reasonText(reason: string | undefined, t: Translate) {
  if (reason?.startsWith('tag:')) return t('experience.topic', { tag: reason.slice(4) })
  if (reason === 'source' || reason === 'result' || reason === 'author') return t(`experience.${reason}`)
  return ''
}

export function RelatedWorks({ versionId }: { versionId: string }) {
  const { t } = useI18n()
  const query = useApiQuery(['related', versionId], signal => api.relatedWorks(versionId, signal))
  if (!query.data?.items.length) return null
  return <section className="related-works" aria-labelledby="related-heading">
    <h2 id="related-heading" className="shelf-title mb-4">{t('experience.related')}</h2>
    <ul>{query.data.items.map(item => <li key={item.workId} className="art-tile">
      <WorkCover work={{ ...item, id: item.workId }} className="tile-media" />
      <Link to="/works/$workId" params={{ workId: item.workId }} search={{ version: item.versionId }} state={state => ({ ...state, yajiRelated: true })} className="tile-open">
        <span className="related-reason">{reasonText(item.reason, t)}</span>
        <h3>{item.title}</h3>
        <span className="tile-meta">{item.author}<ArrowUpRight className="ml-auto" aria-hidden="true" /></span>
      </Link>
    </li>)}</ul>
  </section>
}
