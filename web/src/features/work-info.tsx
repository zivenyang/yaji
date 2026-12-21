import { useState, type ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { api, ApiError } from '@/lib/api'
import { useApiQuery } from '@/lib/use-api'
import { Terminal } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Note } from '@/components/review-ui'
import { canViewWorkInstalls, hasPrereleaseAhead } from '@/lib/api-mapping'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { handoffActionLabel } from '@/lib/handoff'
import { useI18n } from '@/lib/i18n-context'
import { copyrightSummary, licenseSourceText, licenseSummary, workTypeLabel } from '@/lib/labels'
import { mainDocumentPath } from '@/lib/version-file'
import { workActions } from '@/lib/work-actions'
import { VersionEvidence } from './version-evidence'
import { PackageDownloadButton, WorkFiles } from './work-files'

type Props = {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  versionStatus: ReactNode
  loadVersions: () => void
  onVersionSelect: (id: string) => void
  showHistory: boolean
  onAcquire: (current: WorkCard) => void
}

// Both entry points re-read the fixed pin without counting another page view.
// A different client can record a check or change distribution while this page is open.
export default function WorkInfo({ work: initialWork, version: initialVersion, versions, versionStatus,
  onVersionSelect, showHistory, onAcquire, loadVersions }: Props) {
  const { user } = useAuth()
  const { t } = useI18n()
  const [expanded, setExpanded] = useState(showHistory)
  const workId = initialWork.id
  const versionId = initialVersion.id
  const query = useApiQuery(['version-history', user?.id, workId, versionId], async signal => {
    const { work, version } = await api.getWork(workId, versionId, { signal, fresh: true })
    if (work.id !== workId || work.state === 'taken_down' || version?.id !== versionId || version.workId !== workId ||
      version.status !== 'published' || version.withdrawnAt) throw new ApiError(409, 'target_changed', t('quality.failed'))
    return { work, version }
  })
  function refresh() {
    loadVersions()
    query.reload()
  }
  if (query.error || !query.data) return <DialogContent>
    <DialogTitle>{t(showHistory ? 'evidence.title' : 'exhibit.technical')}</DialogTitle>
    <DialogDescription>{initialWork.title} · {initialVersion.semver}</DialogDescription>
    {query.error ? <ErrorBlock error={query.error} onRetry={refresh} /> : <LoadingBlock />}
  </DialogContent>

  const { work, version } = query.data
  const actions = workActions(work, version, null, user?.id)
  const stable = versions.find(item => item.id === work.defaultVersionId)
  const history = (
    <details id="work-versions" open={expanded} className="min-w-0 text-sm" onToggle={event => {
      const open = event.currentTarget.open
      if (open && !expanded) refresh()
      setExpanded(open)
    }}>
      <summary className="cursor-pointer py-2 font-medium">{t('evidence.title')}</summary>
      {expanded && (query.loading ? <LoadingBlock /> : (
        <VersionEvidence work={work} version={version} versions={versions} onSelectVersion={onVersionSelect} onRetry={refresh} />
      ))}
    </details>
  )
  const collection = work.kind === 'doc' && work.docSubtype === 'collection'
  // §6.4/§8：关闭公开安装量后仅 owner/admin 看到真实值；浏览量是公开聚合值。
  const installsVisible = canViewWorkInstalls(work, user)
  const installsText =
    installsVisible && work.stats.installs !== null ? t('detail.stats.installs', { count: work.stats.installs }) : null
  const viewsText = work.stats.views !== null ? t('detail.stats.views', { count: work.stats.views }) : null
  const statsText = [installsText, viewsText].filter(Boolean).join(' · ')

  return (
    <DialogContent className="max-h-[90dvh] grid-cols-1 gap-4 overflow-y-auto sm:max-w-3xl">
      <DialogHeader>
        <DialogTitle>{t('exhibit.technical')}</DialogTitle>
        <DialogDescription className="wrap-anywhere">
          {work.packageName || work.title} · {version.semver} · {workTypeLabel(t, work.kind, work.docSubtype)}
        </DialogDescription>
      </DialogHeader>
      {versionStatus}
      {showHistory && history}
      <div className="flex flex-wrap items-center gap-3">
        {!query.loading && actions.acquire && (
          <Button variant="outline" size="sm" onClick={() => onAcquire(work)}>
            <Terminal />
            {handoffActionLabel(t, work)}
          </Button>
        )}
        {!query.loading && actions.download && <PackageDownloadButton work={work} version={version} />}
      </div>
      {statsText && (
        <p
          className="text-xs text-muted-foreground"
          title={installsText ? t('analytics.installsDownloadedHint') : undefined}
        >
          {statsText}
        </p>
      )}
      {stable && hasPrereleaseAhead(work) && work.latestVersion && (
        <Note title={t('common.prerelease')}>
          {t('detail.prereleaseNotice', {
            latest: work.latestVersion.semver,
            stable: stable.semver,
          })}
        </Note>
      )}
      {!query.loading && !collection && (
        <section id="work-files" className="grid min-w-0 gap-3">
          <h2 className="font-semibold">{t('detail.files.title')}</h2>
          <WorkFiles work={work} version={version} />
        </section>
      )}
      {!query.loading && collection && <CollectionCard work={work} version={version} />}
      <LicenseAndCopyright version={version} />
      <section id="work-requirements" tabIndex={-1} aria-labelledby="work-requirements-title" className="min-w-0">
        <Card className="gap-3">
          <CardHeader>
            <CardTitle>
              <h2 id="work-requirements-title">{t('detail.requirements.title')}</h2>
            </CardTitle>
          </CardHeader>
          <CardContent className="grid gap-3 text-sm">
            <p className="text-xs text-muted-foreground">{work.network || t('detail.requirements.noNetwork')}</p>
            {version.requirements.length ? (
              <ul className="ml-5 grid list-disc gap-1">
                {version.requirements.map((item) => (
                  <li key={item}>{item}</li>
                ))}
              </ul>
            ) : (
              <p className="text-muted-foreground">{t('detail.requirements.none')}</p>
            )}
            <div className="grid gap-1 rounded-md border px-3 py-2 wrap-anywhere">
              <p>
                <span className="font-medium">{t('detail.requirements.source')}</span>
                {version.source
                  ? [version.source.provider || version.source.type, version.source.author].filter(Boolean).join(' · ')
                  : t('detail.requirements.sourceEmpty')}
              </p>
              {version.source?.url ? (
                <a
                  href={version.source.url}
                  target="_blank"
                  rel="nofollow noopener noreferrer"
                  className="text-xs text-primary underline underline-offset-2"
                >
                  {version.source.url}
                </a>
              ) : null}
              {version.source?.ref || version.source?.commit || version.source?.path ? (
                <p className="text-xs text-muted-foreground">
                  {[version.source.ref, version.source.commit, version.source.path].filter(Boolean).join(' · ')}
                </p>
              ) : null}
              {version.source?.urlVisibleToOwner ? (
                <p className="text-xs text-muted-foreground">
                  {t('detail.requirements.sourceOwnerOnly', { url: version.source.urlVisibleToOwner })}
                </p>
              ) : null}
            </div>
          </CardContent>
        </Card>
      </section>
      {!showHistory && history}
    </DialogContent>
  )
}

/** A document collection names its entry point when one is available. */
function CollectionCard({ work, version }: { work: WorkCard; version: VersionView }) {
  const { t } = useI18n()
  const mainDocument = mainDocumentPath(version)
  return (
    <Card>
      <CardHeader>
        <CardTitle>
          <h2>{t('detail.collection.title')}</h2>
        </CardTitle>
        <CardDescription>
          {mainDocument ? `${t('detail.collection.main')} · ${mainDocument}` : t('detail.collection.generated')}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <WorkFiles work={work} version={version} />
      </CardContent>
    </Card>
  )
}

/** 协议/版权是版本快照；冲突以作者选择为准（§3.3.8）。 */
function LicenseAndCopyright({ version }: { version: VersionView }) {
  const { t } = useI18n()
  const license = version.license
  return (
    <Card>
      <CardHeader>
        <CardTitle>
          <h2>{t('detail.license.title')}</h2>
        </CardTitle>
        <CardDescription>
          {t('detail.license.source', { source: licenseSourceText(t, version.licenseSource) })}
        </CardDescription>
      </CardHeader>
      <CardContent className="grid gap-2 text-sm">
        <dl className="grid gap-2">
          <div>
            <dt className="font-medium">{t('detail.license.license')}</dt>
            <dd>
              {licenseSummary(t, license)}
              {license?.kind === 'spdx' && license.id ? (
                <span className="text-muted-foreground"> · {license.name}</span>
              ) : null}
            </dd>
          </div>
          {license?.file ? (
            <div>
              <dt className="font-medium">{t('detail.license.file', { file: license.file })}</dt>
            </div>
          ) : null}
          <div>
            <dt className="font-medium">{t('detail.license.copyright')}</dt>
            <dd>{copyrightSummary(t, version.copyright)}</dd>
          </div>
        </dl>
        {version.licenseConflict ? (
          <p role="note" className="text-sm text-destructive">
            {t('detail.license.conflict')}
          </p>
        ) : null}
        {license?.text ? (
          <details className="text-xs">
            <summary className="cursor-pointer text-muted-foreground">{t('detail.license.viewText')}</summary>
            <pre className="mt-1 max-h-64 overflow-auto rounded bg-muted p-2 whitespace-pre-wrap wrap-anywhere">
              {license.text}
            </pre>
          </details>
        ) : license?.url ? (
          <a href={license.url} target="_blank" rel="noreferrer" className="text-xs underline underline-offset-2">
            {t('detail.license.viewText')}
          </a>
        ) : null}
      </CardContent>
    </Card>
  )
}
