import type { ReactNode } from 'react'
import { Terminal } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { WorkTagBadges } from '@/components/work-tags'
import { Note } from '@/components/review-ui'
import { canViewWorkInstalls, hasPrereleaseAhead } from '@/lib/api-mapping'
import type { VersionSummary, VersionView, WorkCard, CreationRecipe } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { handoffActionLabel } from '@/lib/handoff'
import { useI18n } from '@/lib/i18n-context'
import { copyrightSummary, licenseSourceText, licenseSummary, workTypeLabel, versionOptionLabel } from '@/lib/labels'
import { normalizeSemver } from '@/lib/package-ref'
import { mainDocumentPath } from '@/lib/version-file'
import type { workActions } from '@/lib/work-actions'
import { CreationMethod } from './creation'
import { VersionEvidence } from './version-evidence'
import { PackageDownloadButton, WorkFiles } from './work-files'

type Props = {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  versionStatus: ReactNode
  recipe: CreationRecipe | null
  actions: ReturnType<typeof workActions>
  onVersionSelect: (id: string) => void
  onAcquire: () => void
  onClose: () => void
}

export default function WorkInfo({
  work,
  version,
  versions,
  versionStatus,
  recipe,
  actions,
  onVersionSelect,
  onAcquire,
  onClose,
}: Props) {
  const { user } = useAuth()
  const { t } = useI18n()
  const selectable = versions.filter((item) => item.status === 'published')
  const intro = version.showcase?.headline || work.summary
  const collection = work.kind === 'doc' && work.docSubtype === 'collection'
  // §6.4/§8：关闭公开安装量后仅 owner/admin 看到真实值；浏览量是公开聚合值。
  const installsVisible = canViewWorkInstalls(work, user)
  const installsText =
    installsVisible && work.stats.installs !== null ? t('detail.stats.installs', { count: work.stats.installs }) : null
  const viewsText = work.stats.views !== null ? t('detail.stats.views', { count: work.stats.views }) : null
  const statsText = [installsText, viewsText].filter(Boolean).join(' · ')

  const workMeta =
    work.tags.length || work.forkedFrom ? (
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5 text-xs text-muted-foreground">
        <WorkTagBadges tags={work.tags} compact />
        {work.forkedFrom ? (
          <span className="min-w-0 wrap-anywhere">
            {t('detail.forkedFrom', {
              author: work.forkedFrom.author,
              title: work.forkedFrom.title,
              version: work.forkedFrom.versionId,
            })}
          </span>
        ) : null}
      </div>
    ) : null

  return (
    <DialogContent className="max-h-[90dvh] grid-cols-1 gap-4 overflow-y-auto sm:max-w-3xl">
      <DialogHeader>
        <DialogTitle>{t('exhibit.technical')}</DialogTitle>
        <DialogDescription className="wrap-anywhere">
          {work.packageName || work.title} · {version.semver} · {workTypeLabel(t, work.kind, work.docSubtype)}
        </DialogDescription>
      </DialogHeader>
      {work.summary && work.summary !== intro && <p className="text-sm wrap-anywhere">{work.summary}</p>}
      {workMeta}
      {versionStatus}
      <div className="flex flex-wrap items-center gap-3">
        {selectable.length > 1 && (
          <Select value={version.id} onValueChange={onVersionSelect}>
            <SelectTrigger
              size="sm"
              className="max-w-full rounded-full bg-secondary"
              aria-label={t('detail.versionSelectLabel')}
            >
              <SelectValue>v{normalizeSemver(version.semver)}</SelectValue>
            </SelectTrigger>
            <SelectContent position="popper" align="start">
              <SelectGroup>
                {selectable.map((item) => (
                  <SelectItem key={item.id} value={item.id}>
                    {versionOptionLabel(t, item, work.defaultVersionId, work.latestVersion?.id ?? null)}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        )}
        {actions.acquire && (
          <Button variant="outline" size="sm" onClick={onAcquire}>
            <Terminal />
            {handoffActionLabel(t, work)}
          </Button>
        )}
        {actions.download && <PackageDownloadButton work={work} version={version} />}
      </div>
      <CreationMethod recipe={recipe} version={version} onNavigate={onClose} />
      {statsText && (
        <p
          className="text-xs text-muted-foreground"
          title={installsText ? t('analytics.installsDownloadedHint') : undefined}
        >
          {statsText}
        </p>
      )}
      {hasPrereleaseAhead(work) && work.latestVersion && (
        <Note title={t('common.prerelease')}>
          {t('detail.prereleaseNotice', {
            latest: work.latestVersion.semver,
            stable: versions.find((item) => item.id === work.defaultVersionId)?.semver ?? version.semver,
          })}
        </Note>
      )}
      {!collection && (
        <section id="work-files" className="grid min-w-0 gap-3">
          <h2 className="font-semibold">{t('detail.files.title')}</h2>
          <WorkFiles work={work} version={version} />
        </section>
      )}
      {collection && <CollectionCard work={work} version={version} />}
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
      <details id="work-versions" className="min-w-0 text-sm">
        <summary className="cursor-pointer py-2 font-medium">{t('evidence.title')}</summary>
        <VersionEvidence work={work} version={version} versions={versions} onSelectVersion={onVersionSelect} />
      </details>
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
