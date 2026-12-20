import { Link } from '@tanstack/react-router'
import { ArrowUpRight, ChevronDown, Files } from 'lucide-react'
import { useState } from 'react'
import { LoadingBlock } from '@/components/async-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { api } from '@/lib/api'
import type { IssueDetail, Page, VersionSummary } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { reportedVersion } from '@/lib/issue-fix'
import { displayDateTime, verificationKindText } from '@/lib/labels'
import { useApiQuery, type QueryResult } from '@/lib/use-api'

export function IssueFix({ detail, versions }: { detail: IssueDetail; versions: QueryResult<Page<VersionSummary>> }) {
  const { t, language } = useI18n()
  const [expanded, setExpanded] = useState(false)
  const { issue, fix } = detail
  if (!issue.fixedVersionId) return null
  if (!fix) return <p className="rounded-lg border px-4 py-3 text-sm text-muted-foreground">{t('fix.unavailable')}</p>
  const { workId, authorVerification: proof } = issue
  const reported = reportedVersion(issue, versions)
  const { from, linkId } = reported
  return <Card className="min-w-0 gap-4 wrap-anywhere">
    <CardHeader>
      <div className="flex flex-wrap items-center gap-2">
        <CardTitle>{t('fix.title', { version: fix.semver })}</CardTitle>
        {fix.prerelease && <Badge variant="outline">{t('common.prerelease')}</Badge>}
        {fix.publishedAt && <time className="text-xs text-muted-foreground" dateTime={fix.publishedAt}>{displayDateTime(t, language, fix.publishedAt)}</time>}
      </div>
    </CardHeader>
    <CardContent className="grid min-w-0 gap-4">
      <p className="max-h-56 overflow-y-auto text-sm leading-relaxed whitespace-pre-wrap">{fix.notes.trim() || t('fix.noNotes')}</p>
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span className="text-muted-foreground">{t('issues.authorVerification')}</span>
        {proof ? <>
          <span>{verificationKindText(t, proof.verificationKind)}</span>
          <Badge variant={proof.outcome === 'passed' ? 'secondary' : 'destructive'}>
            {t(proof.outcome === 'passed' ? 'evidence.outcome.passed' : 'evidence.outcome.failed')}
          </Badge>
          <time className="text-xs text-muted-foreground" dateTime={proof.recordedAt}>{displayDateTime(t, language, proof.recordedAt)}</time>
        </> : <span>{t('issues.noVerification')}</span>}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" asChild>
          <Link to="/works/$workId" params={{ workId }} search={{ version: fix.versionId }}>
            {t('fix.open')}<ArrowUpRight aria-hidden="true" />
          </Link>
        </Button>
        {linkId && <Button size="sm" variant="outline" className="h-auto min-h-8 max-w-full whitespace-normal" asChild>
          <Link to="/works/$workId" params={{ workId }} search={{ version: linkId }}>{t('fix.reported', { version: from?.semver ?? linkId })}</Link>
        </Button>}
        {from && <Button size="sm" variant="ghost" aria-expanded={expanded} onClick={() => setExpanded(value => !value)}>
          <Files aria-hidden="true" />{t('fix.compare')}<ChevronDown className={expanded ? 'rotate-180' : ''} aria-hidden="true" />
        </Button>}
      </div>
      {reported.state === 'failed' && <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
        <span>{t('fix.versionsFailed')}</span>
        <Button type="button" size="xs" variant="outline" onClick={versions.reload}>{t('common.retry')}</Button>
      </div>}
      {reported.state === 'unavailable' && <p className="text-xs text-muted-foreground">{t('fix.fromUnavailable')}</p>}
      {reported.state === 'missing' && <p className="text-xs text-muted-foreground">{t('fix.noContext')}</p>}
      {expanded && from && <FileChanges workId={workId} from={from} to={fix} />}
    </CardContent>
  </Card>
}

function FileChanges({ workId, from, to }: { workId: string; from: VersionSummary; to: NonNullable<IssueDetail['fix']> }) {
  const { t } = useI18n()
  const query = useApiQuery(['fix-files', workId, from.id, to.versionId], signal => api.compareVersionFiles(workId, from.id, to.versionId, signal))
  if (query.error) return <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
    {t('fix.compareFailed')}<Button size="xs" variant="outline" onClick={query.reload}>{t('common.retry')}</Button>
  </div>
  if (!query.data || query.loading) return <LoadingBlock />
  const changes = query.data
  const kinds = (['added', 'modified', 'removed'] as const).filter(kind => changes[kind].length)
  return <section className="grid min-w-0 gap-3 border-t pt-4 text-sm">
    <h3 className="font-medium">{from.semver} → {to.semver}</h3>
    {!kinds.length && <p>{t('fix.same')}</p>}
    {kinds.map(kind => <div key={kind} className="grid min-w-0 gap-1">
      <h4 className="text-xs font-medium text-muted-foreground">{t(`fix.${kind}`)} · {changes[kind].length}</h4>
      <ul className="max-h-48 min-w-0 overflow-y-auto text-xs leading-6">
        {changes[kind].map(path => <li key={path}><code className="wrap-anywhere">{path}</code></li>)}
      </ul>
    </div>)}
    <p className="text-xs text-muted-foreground">{t('fix.comparisonScope')}</p>
  </section>
}
