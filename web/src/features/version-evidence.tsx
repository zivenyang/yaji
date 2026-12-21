import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { formatDateTime } from '@/lib/i18n'
import type { Language, Translate } from '@/lib/i18n'
import { copyrightSummary, formatCheckText, licenseSummary, verificationKindText, versionStatusText } from '@/lib/labels'

function evidenceValue(entry: Record<string, unknown>, key: string): string | null {
  const value = entry[key]
  if (key === 'recordedBy' && value && typeof value === 'object' && 'displayName' in value && typeof value.displayName === 'string') {
    return value.displayName || null
  }
  return typeof value === 'string' && value ? value : typeof value === 'number' ? String(value) : null
}

function evidenceEntries(t: Translate, language: Language, entry: Record<string, unknown>): { label: string; value: string }[] {
  const relevant: [string, Parameters<Translate>[0]][] = [
    ['harness', 'evidence.field.harness'], ['harnessVersion', 'evidence.field.harnessVersion'], ['environment', 'evidence.field.environment'],
    ['method', 'evidence.field.method'], ['task', 'evidence.field.task'], ['outcome', 'evidence.field.outcome'], ['recordedBy', 'evidence.field.recordedBy'], ['date', 'evidence.field.date'],
  ]
  const rows: { label: string; value: string }[] = []
  if (typeof entry.verificationKind === 'string') {
    rows.push({ label: t('evidence.field.kind'), value: verificationKindText(t, entry.verificationKind) })
  }
  for (const [key, labelKey] of relevant) {
    const raw = evidenceValue(entry, key)
    let value = key === 'date' && raw ? formatDateTime(raw, language) : raw
    if (key === 'method' && (raw === 'manual' || raw === 'automated')) value = t(`quality.${raw}`)
    if (value) rows.push({ label: t(labelKey), value: key === 'outcome' ? (value === 'passed' ? t('evidence.outcome.passed') : value === 'failed' ? t('evidence.outcome.failed') : value) : value })
  }
  if (!rows.length) rows.push({ label: t('evidence.snapshots'), value: t('evidence.unreadable') })
  return rows
}

function formatBytes(size: number, unknown: string): string {
  if (!Number.isFinite(size) || size < 0) return unknown
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`
}

/**
 * 版本证据区：固定版本、摘要、协议、格式检查、预发布/默认/最新与归档状态分开
 * 展示（§6.2）。版本级下架/隔离状态由 status=quarantined 表达，不混入格式检查。
 */
export function VersionEvidence({ work, version, versions, onSelectVersion, onRetry }: {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  onSelectVersion: (versionId: string) => void
  onRetry: () => void
}) {
  const { t, language } = useI18n()
  const publishedAt = formatDateTime(version.publishedAt, language)
  const isDefault = work.defaultVersionId === version.id
  const isLatest = work.latestVersion?.id === version.id
  return <Card>
    <CardHeader>
      <CardTitle><h2>{t('evidence.title')}</h2></CardTitle>
    </CardHeader>
    <CardContent className="grid gap-4">
      <div className="flex flex-wrap gap-2">
        <Badge variant="outline">{version.id} · {version.semver}</Badge>
        {version.prerelease ? <Badge variant="secondary">{t('evidence.badge.prerelease')}</Badge>
          : <Badge variant="outline">{t('common.stableVersion')}</Badge>}
        {isDefault ? <Badge variant="secondary">{t('evidence.badge.default')}</Badge> : null}
        {isLatest && !isDefault ? <Badge variant="outline">{t('evidence.badge.latest')}</Badge> : null}
        <Badge variant={version.status === 'quarantined' ? 'destructive' : 'outline'}>{versionStatusText(t, version.status)}</Badge>
        <Badge variant="outline">{formatCheckText(t, version.formatCheck)}</Badge>
        {!version.evidenceUnavailable && <Badge variant="outline">{version.evidence.length ? t('evidence.count', { count: version.evidence.length }) : t('evidence.emptyBadge')}</Badge>}
      </div>

      {version.status === 'quarantined' ? <p role="note" className="text-sm text-destructive">{t('evidence.quarantined')}</p> : null}
      {version.prerelease ? <p className="text-sm text-muted-foreground">{t('evidence.prereleaseNote')}</p> : null}

      <dl className="grid min-w-0 gap-2 text-sm">
        <div className="min-w-0"><dt className="font-medium">{t('evidence.versionNotes')}</dt><dd className="text-muted-foreground wrap-anywhere">{version.notes || t('evidence.notesEmpty')}</dd></div>
        <div className="min-w-0"><dt className="font-medium">{t('evidence.digest')}</dt><dd><code className="block rounded bg-muted p-2 text-xs wrap-anywhere">{version.digest || t('evidence.digestMissing')}</code></dd></div>
        <div className="min-w-0"><dt className="font-medium">{t('evidence.dist')}</dt><dd><code className="block rounded bg-muted p-2 text-xs wrap-anywhere">{version.dist?.sha256 || t('evidence.digestMissing')}</code>{version.dist ? <span className="mt-1 block text-xs text-muted-foreground">{t('evidence.distFormat', { format: version.dist.format, size: formatBytes(version.dist.size, t('files.unknownSize')) })}</span> : null}</dd></div>
        <div><dt className="font-medium">{t('evidence.license')}</dt><dd className="text-muted-foreground">{licenseSummary(t, version.license)}{version.licenseConflict ? ` · ${t('evidence.licenseConflict')}` : ''}</dd></div>
        <div><dt className="font-medium">{t('evidence.copyright')}</dt><dd className="text-muted-foreground">{copyrightSummary(t, version.copyright)}</dd></div>
        {publishedAt ? <div><dt className="font-medium">{t('evidence.publishedAt')}</dt><dd className="text-muted-foreground">{publishedAt}</dd></div> : null}
      </dl>

      {version.evidenceUnavailable ? (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-sm">
          <span>{t('evidence.unavailable')}</span>
          <Button type="button" size="sm" variant="outline" onClick={onRetry}>{t('common.retry')}</Button>
        </div>
      ) : version.evidence.length ? <ul className="grid gap-3 text-sm">
        {version.evidence.map((entry, index) => <li key={typeof entry.id === 'string' ? entry.id : index} className="grid gap-1 rounded-md border p-3">
          {evidenceEntries(t, language, entry).map(row => <div key={row.label} className="grid gap-0.5"><strong>{row.label}</strong><span className="wrap-anywhere text-muted-foreground">{row.value}</span></div>)}
        </li>)}
      </ul> : <p className="text-sm text-muted-foreground">{t('evidence.emptyRecords')}</p>}

      <div className="grid gap-2">
        <h3 className="text-sm font-medium">{t('evidence.snapshots')}</h3>
        <ul className="grid gap-1.5">
          {versions.map(item => <li key={item.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm">
            <span className="min-w-0 wrap-anywhere">{item.semver} · {item.id}</span>
            <Badge variant="outline">{versionStatusText(t, item.status)}</Badge>
            {item.prerelease ? <Badge variant="secondary">{t('evidence.badge.prerelease')}</Badge> : null}
            {item.id === work.defaultVersionId ? <Badge variant="secondary">{t('evidence.badge.default')}</Badge> : null}
            {item.id === work.latestVersion?.id ? <Badge variant="outline">{t('evidence.badge.latest')}</Badge> : null}
            {item.id !== version.id
              ? <Button type="button" size="xs" variant="ghost" className="ml-auto" onClick={() => onSelectVersion(item.id)}>{t('detail.viewThisVersion')}</Button>
              : <span className="ml-auto text-xs text-muted-foreground">{t('evidence.currentlyViewing')}</span>}
          </li>)}
        </ul>
      </div>
    </CardContent>
  </Card>
}
