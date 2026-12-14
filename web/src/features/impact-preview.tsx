import './impact.css'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, Heart, Sparkles, UsersRound } from 'lucide-react'
import { WorkCover } from '@/components/work-cover'
import type { Credit, ImpactSummary } from '@/lib/impact'
import { useI18n } from '@/lib/i18n-context'

export function ImpactNumbers({ summary }: { summary: ImpactSummary }) {
  const { t, language } = useI18n()
  const metrics = [
    ['thankers', Heart], ['creators', UsersRound], ['works', Sparkles],
  ] as const
  return <dl className="impact-numbers">
    {metrics.map(([key, Icon]) => <div key={key}>
      <dt><Icon aria-hidden="true" />{t(`impact.${key}`)}</dt>
      <dd>{summary[key].toLocaleString(language)}</dd>
    </div>)}
  </dl>
}

export function ImpactPreview({ summary, credits }: { summary: ImpactSummary; credits: Credit[] }) {
  const { t } = useI18n()
  const hasActivity = summary.thanks > 0 || summary.works > 0
  return <section aria-labelledby="impact-preview-title" className="impact-preview">
    <Link to="/studio/impact" search={{}} className="impact-invite">
      <h2 id="impact-preview-title">{t('impact.title')}<ArrowUpRight aria-hidden="true" /></h2>
      {hasActivity ? <ImpactNumbers summary={summary} /> : <p className="max-w-xl text-sm text-muted-foreground">{t('impact.empty')}</p>}
    </Link>
    {credits.length > 0 && <div className="impact-covers" role="group" aria-label={t('impact.lead')}>
      {credits.slice(0, 3).map(({ source, result }) => <Link key={result.workId} to="/works/$workId" params={{ workId: result.workId }} search={{ version: result.versionId }} state={state => ({ ...state, yajiFromFeed: true })} className="art-tile" title={t('impact.from', { title: source.title })}>
        <WorkCover work={{ ...result, id: result.workId }} className="tile-media" />
        <span className="tile-open"><span className="truncate text-sm font-semibold">{result.title}</span></span>
        <span className="tile-meta">{result.author}</span>
      </Link>)}
    </div>}
  </section>
}
