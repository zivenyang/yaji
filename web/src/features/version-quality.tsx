import { Link } from '@tanstack/react-router'
import { ArrowRight, CheckCircle2, CircleX, GitCompare, ListChecks, MessagesSquare } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { LoadingBlock } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { api } from '@/lib/api'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { formatCheckText, licenseSummary, verificationKindText } from '@/lib/labels'
import { useApiQuery } from '@/lib/use-api'
import { qualityBaselines, type Comparison, type VersionCheck, type VersionQuality } from '@/lib/version-quality'

type Props = {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  versionStatus: ReactNode
  onVersionSelect: (id: string) => void
  loadVersions: () => void
  onDetails: () => void
}

export default function QualityDialog({ work, version, versions, versionStatus, onVersionSelect, loadVersions, onDetails }: Props) {
  const { t } = useI18n()
  const [from, setFrom] = useState('')
  const baselines = qualityBaselines(versions, work.id, version.id)
  const query = useApiQuery(['version-quality', work.id, version.id, from], signal =>
    api.getVersionQuality(work.id, version.id, from || undefined, signal))
  const report = query.data
  return (
    <DialogContent className="max-h-[90dvh] grid-cols-1 gap-5 overflow-y-auto text-sm wrap-anywhere sm:max-w-2xl">
      <DialogHeader className="gap-1.5 pr-5 text-left">
        <DialogTitle>{t('quality.title')}</DialogTitle>
        <DialogDescription>{work.title} · {version.semver}{version.prerelease && ` · ${t('common.prerelease')}`}</DialogDescription>
      </DialogHeader>
      <section className="grid min-w-0 gap-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="flex items-center gap-2 font-semibold"><GitCompare size={17} />{t('quality.compare')}</h3>
          {baselines.length > 0 && !versionStatus && <div className="flex min-w-0 items-center gap-2 tabular-nums">
            <select className="h-9 min-w-0 max-w-48 rounded-lg border bg-background px-2 text-sm" value={from}
              aria-label={t('quality.baseline')} onChange={event => setFrom(event.target.value)}>
              <option value="">{t('quality.baseline')}</option>
              {baselines.map(item => <option key={item.id} value={item.id}>{item.semver}{item.prerelease ? ` · ${t('common.prerelease')}` : ''}</option>)}
            </select>
            <ArrowRight size={15} aria-hidden="true" /><strong>{version.semver}</strong>
          </div>}
        </div>
        {versionStatus || (!baselines.length && <p className="text-muted-foreground">{t('quality.single')}</p>)}
        {report && !query.error && !query.loading && !from && version.notes && <p className="max-h-28 overflow-y-auto whitespace-pre-wrap text-muted-foreground">{version.notes}</p>}
      </section>
      {query.error ? (
        <div role="alert" className="grid gap-3 rounded-xl bg-muted p-4">
          <p>{t(query.error.details.reason === 'license_file_unavailable'
            ? 'quality.licenseUnavailable' : from ? 'quality.compareFailed' : 'quality.failed')}</p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" onClick={() => { loadVersions(); query.reload() }}>{t('common.retry')}</Button>
            {from && <Button size="sm" variant="ghost" onClick={() => { loadVersions(); setFrom('') }}>{t('quality.clear')}</Button>}
          </div>
        </div>
      ) : query.loading || !report ? <LoadingBlock /> : <>
        {report.comparison && <Changes comparison={report.comparison} />}
        <section className="grid gap-3 border-t pt-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="flex items-center gap-2 font-semibold"><ListChecks size={17} />{t('quality.checks')}</h3>
            <span className="text-xs text-muted-foreground">{t('quality.platform')} · {formatCheckText(t, report.formatCheck)}</span>
          </div>
          {report.verification.length ? <>
            <p className="text-xs text-muted-foreground">{t('quality.scope')}</p>
            <ul className="grid gap-2">{report.verification.map(check => <Check key={check.verificationKind} check={check} />)}</ul>
          </> : <p className="text-muted-foreground">{t('quality.empty')}</p>}
        </section>
        <Maintenance report={report} onVersionSelect={onVersionSelect} />
        <button type="button" className="flex items-center justify-between gap-2 border-t pt-4 text-left font-medium hover:underline" onClick={onDetails}>
          {t('quality.details')}<ArrowRight size={16} aria-hidden="true" />
        </button>
      </>}
    </DialogContent>
  )
}

function Changes({ comparison: diff }: { comparison: Comparison }) {
  const { t } = useI18n()
  const kinds = (['added','modified','removed'] as const).filter(key => diff[key].count > 0)
  function value(decl: Comparison['before'], key: Comparison['changed'][number]) {
    if (key === 'license') return licenseSummary(t, decl.license)
    if (key === 'requirements') return decl.requirements.join(' · ') || t('quality.none')
    if (key === 'dependencies') return t('quality.depCount', { required: decl.required, optional: decl.optional })
  }
  return (
    <div aria-live="polite" className="-mt-2 grid gap-2 rounded-xl bg-muted/60 p-3.5">
      {!kinds.length && <p>{t('fix.same')}</p>}
      {kinds.map(key => <details key={key}>
        <summary className="cursor-pointer font-medium">{t(`fix.${key}`)} · {diff[key].count}</summary>
        <ul className="my-1 max-h-36 overflow-y-auto pl-4 text-xs leading-6">
          {diff[key].paths.map(path => <li key={path}><code>{path}</code></li>)}
        </ul>
        {diff[key].count > diff[key].paths.length && <p className="text-xs">{t('quality.limited', { count: diff[key].paths.length })}</p>}
      </details>)}
      <p className="text-xs text-muted-foreground">{t('fix.comparisonScope')}</p>
      <div className="grid gap-1 border-t pt-2">
        {diff.changed.length ? diff.changed.map(key => {
          const before = value(diff.before, key), after = value(diff.after, key)
          return <div key={key}>
            <strong className="font-medium">{t(`quality.changed.${key}`)}</strong>
            {before !== after && <p className="text-xs text-muted-foreground">{before} → {after}</p>}
          </div>
        }) : <p>{t('quality.same')}</p>}
      </div>
    </div>
  )
}

function Check({ check }: { check: VersionCheck }) {
  const { t, formatDateTime } = useI18n()
  const passed = check.outcome === 'passed'
  const details = [[check.harness, check.harnessVersion].filter(Boolean).join(' '), check.environment,
    check.method === 'automated' ? t('quality.automated') : check.method === 'manual' ? t('quality.manual') : check.method,
    formatDateTime(check.recordedAt)].filter(Boolean)
  return <li className="grid min-w-0 gap-1.5 rounded-xl border p-3">
    <div className="flex flex-wrap items-center justify-between gap-1.5">
      <strong className="font-medium">{check.verificationKind === 'unspecified' ? t('quality.legacy') : verificationKindText(t, check.verificationKind)}</strong>
      <span className={`flex items-center gap-1 text-xs font-medium ${passed ? 'text-emerald-700 dark:text-emerald-400' : 'text-destructive'}`}>
        {passed ? <CheckCircle2 size={14} /> : <CircleX size={14} />}{t(passed ? 'quality.passed' : 'quality.notPassed')}
      </span>
    </div>
    <p>{check.task}</p>
    <p className="text-xs leading-relaxed text-muted-foreground">{details.join(' · ')}</p>
    {check.passed + check.failed > 1 && <p className="text-xs text-muted-foreground">{t('quality.history', { passed: check.passed, failed: check.failed })}</p>}
  </li>
}

function Maintenance({ report, onVersionSelect }: { report: VersionQuality; onVersionSelect: Props['onVersionSelect'] }) {
  const { t, formatDate } = useI18n()
  const { status, latestRelease: latest, archivedAt, publicIssues: issues } = report.maintenance
  return <section className="grid gap-2 border-t pt-4">
    <h3 className="flex items-center gap-2 font-semibold"><MessagesSquare size={17} />{t('quality.maintenance')}</h3>
    {archivedAt && <p>{t('quality.archived', { date: formatDate(archivedAt) })}</p>}
    {latest && <p>{t('quality.recent')} · {formatDate(latest.publishedAt)} · {' '}
      {latest.versionId === report.versionId ? latest.semver : (
        <button className="underline underline-offset-2" type="button" onClick={() => onVersionSelect(latest.versionId)}>{latest.semver}</button>
      )}{latest.prerelease && ` · ${t('common.prerelease')}`}</p>}
    {issues ? <>
      <Link to="/works/$workId/issues" params={{ workId: report.workId }} className="justify-self-start underline underline-offset-3">
        {t(status === 'archived' ? 'quality.readOnly' : 'quality.open', { count: issues.openCount })}
      </Link>
      {issues.fixedCount > 0 && <>
        <p className="mt-1 text-xs text-muted-foreground">{t(issues.fixedCount > issues.fixes.length ? 'quality.fixes' : 'quality.allFixes', { count: issues.fixedCount, shown: issues.fixes.length })}</p>
        {issues.fixes.map(fix => {
          const proof = fix.authorVerification
          return <Link key={fix.number} to="/works/$workId/issues/$number" params={{ workId: report.workId, number: String(fix.number) }}
            className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 hover:underline">
            <span>#{fix.number} {fix.title}</span>
            <span className="text-xs text-muted-foreground">{proof
              ? [t('quality.author'), verificationKindText(t, proof.verificationKind), t(`evidence.outcome.${proof.outcome}`)].join(' · ')
              : t('quality.unverified')}</span>
          </Link>
        })}
      </>}
    </> : <p className="text-muted-foreground">{t('quality.hidden')}</p>}
  </section>
}
