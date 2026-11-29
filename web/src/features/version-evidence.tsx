import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { formatDateTime } from '@/lib/i18n'
import type { Translate } from '@/lib/i18n'
import { formatCheckText, versionStatusText } from '@/lib/labels'

function evidenceValue(entry: Record<string, unknown>, key: string): string | null {
  const value = entry[key]
  return typeof value === 'string' && value ? value : typeof value === 'number' ? String(value) : null
}

function evidenceEntries(t: Translate, entry: Record<string, unknown>): { label: string; value: string }[] {
  const relevant: [string, Parameters<Translate>[0]][] = [
    ['harness', 'evidence.field.harness'], ['harnessVersion', 'evidence.field.harnessVersion'], ['environment', 'evidence.field.environment'],
    ['method', 'evidence.field.method'], ['task', 'evidence.field.task'], ['outcome', 'evidence.field.outcome'], ['recordedBy', 'evidence.field.recordedBy'], ['date', 'evidence.field.date'],
  ]
  const rows: { label: string; value: string }[] = []
  for (const [key, labelKey] of relevant) {
    const value = evidenceValue(entry, key)
    if (value) rows.push({ label: t(labelKey), value: key === 'outcome' ? (value === 'passed' ? t('evidence.outcome.passed') : value === 'failed' ? t('evidence.outcome.failed') : value) : value })
  }
  if (!rows.length) rows.push({ label: t('evidence.snapshots'), value: t('evidence.unreadable') })
  return rows
}

export function VersionEvidence({ work, version, versions, onSelectVersion }: {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  onSelectVersion: (versionId: string) => void
}) {
  const { t, language } = useI18n()
  const publishedAt = formatDateTime(version.publishedAt, language)
  return <Card>
    <CardHeader>
      <CardTitle><h2>{t('evidence.title')}</h2></CardTitle>
      <CardDescription>{t('evidence.description')}</CardDescription>
    </CardHeader>
    <CardContent className="grid gap-4">
      <div className="flex flex-wrap gap-2">
        <Badge variant="outline">{version.id} · {version.semver}</Badge>
        <Badge variant="outline">{versionStatusText(t, version.status)}</Badge>
        <Badge variant="outline">{formatCheckText(t, version.formatCheck)}</Badge>
        <Badge variant="outline">{version.evidence.length ? t('evidence.count', { count: version.evidence.length }) : t('evidence.emptyBadge')}</Badge>
        {work.recommendedVersionId === version.id ? <Badge variant="secondary">{t('evidence.currentRecommended')}</Badge> : null}
      </div>

      <dl className="grid min-w-0 gap-2 text-sm">
        <div className="min-w-0"><dt className="font-medium">{t('evidence.versionNotes')}</dt><dd className="text-muted-foreground wrap-anywhere">{version.notes || t('evidence.notesEmpty')}</dd></div>
        <div className="min-w-0"><dt className="font-medium">{t('evidence.digest')}</dt><dd><code className="block rounded bg-muted p-2 text-xs wrap-anywhere">{version.digest || t('evidence.digestMissing')}</code></dd></div>
        <div className="min-w-0"><dt className="font-medium">{t('evidence.package')}</dt><dd><code className="block rounded bg-muted p-2 text-xs wrap-anywhere">{version.packageSha256 || t('evidence.digestMissing')}</code></dd></div>
        {publishedAt ? <div><dt className="font-medium">{t('evidence.publishedAt')}</dt><dd className="text-muted-foreground">{publishedAt}</dd></div> : null}
      </dl>

      {version.evidence.length ? <ul className="grid gap-3 text-sm">
        {version.evidence.map((entry, index) => <li key={typeof entry.id === 'string' ? entry.id : index} className="grid gap-1 rounded-md border p-3">
          {evidenceEntries(t, entry).map(row => <div key={row.label} className="grid gap-0.5"><strong>{row.label}</strong><span className="wrap-anywhere text-muted-foreground">{row.value}</span></div>)}
        </li>)}
      </ul> : <p className="text-sm text-muted-foreground">{t('evidence.emptyRecords')}</p>}

      <div className="grid gap-2">
        <h3 className="text-sm font-medium">{t('evidence.snapshots')}</h3>
        <ul className="grid gap-1.5">
          {versions.map(item => <li key={item.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm">
            <span className="min-w-0 wrap-anywhere">{item.id} · {item.semver}</span>
            <Badge variant="outline">{versionStatusText(t, item.status)}</Badge>
            {work.recommendedVersionId === item.id ? <Badge variant="secondary">{t('common.recommended')}</Badge> : null}
            {item.id !== version.id
              ? <Button type="button" size="xs" variant="ghost" className="ml-auto" onClick={() => onSelectVersion(item.id)}>{t('detail.viewThisVersion')}</Button>
              : <span className="ml-auto text-xs text-muted-foreground">{t('evidence.currentlyViewing')}</span>}
          </li>)}
        </ul>
        <p className="text-xs text-muted-foreground">{t('evidence.contractNote')}</p>
      </div>
    </CardContent>
  </Card>
}
