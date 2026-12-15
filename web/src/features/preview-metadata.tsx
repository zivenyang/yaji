import { useState } from 'react'
import { Download, Eye, Heart, Bookmark, MessageSquare, Scale } from 'lucide-react'
import { FileKindIcon } from '@/components/file-kind-icon'
import { WorkTagBadges } from '@/components/work-tags'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { api } from '@/lib/api'
import { canViewWorkInstalls } from '@/lib/api-mapping'
import type { VersionView, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { hasNativeViewer, orderedFiles } from '@/lib/experience'
import { formatFileSize } from '@/lib/file-size'
import { formatDateTime } from '@/lib/i18n'
import { useI18n } from '@/lib/i18n-context'
import { licenseSummary } from '@/lib/labels'
import { normalizeSemver } from '@/lib/package-ref'
import { useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'

// Neither list is needed for playback. Only read it while the technical
// disclosure is open and abort both requests when leaving the work.
export default function PreviewMetadata({
  work,
  version,
  exampleNumber,
  selectedFile,
  onSelectVersion,
  onSelectFile,
}: {
  work: WorkCard
  version: VersionView
  exampleNumber?: number
  selectedFile: string
  onSelectVersion: (id: string) => void
  onSelectFile: (path: string) => void
}) {
  const { user } = useAuth()
  const { t, language } = useI18n()
  const statsQuery = useApiQuery(['preview-stats', work.id, user?.id], (signal) => api.workStats(work.id, signal))
  const versionsQuery = useApiQuery(['preview-versions', work.id, user?.id], (signal) =>
    api.listWorkVersions(work.id, signal),
  )
  const versions = versionsQuery.data?.items.filter((item) => item.status === 'published') ?? []
  const stats = statsQuery.data
  const installsVisible = canViewWorkInstalls(work, user)
  const installs = stats ? stats.installs : work.stats.installs
  const views = stats?.views ?? work.stats.views ?? null
  const comments = stats?.comments ?? null
  const published = formatDateTime(version.publishedAt, language, { dateStyle: 'medium' })
  const number = (value: number | null) => (value === null ? '—' : new Intl.NumberFormat(language).format(value))
  const tiles = [
    { key: 'views', icon: Eye, label: t('preview.modal.stats.views'), value: views },
    ...(installsVisible && installs !== null
      ? [{ key: 'installs', icon: Download, label: t('preview.modal.stats.installs'), value: installs }]
      : []),
    { key: 'likes', icon: Heart, label: t('preview.modal.stats.likes'), value: work.likes },
    { key: 'bookmarks', icon: Bookmark, label: t('preview.modal.stats.bookmarks'), value: work.stats.bookmarks },
    { key: 'comments', icon: MessageSquare, label: t('preview.modal.stats.comments'), value: comments },
  ].filter((tile) => tile.value !== null && tile.value > 0)
  const files = version.files
  const [showFiles, setShowFiles] = useState(false)
  const activeFile =
    selectedFile ||
    (!exampleNumber && !['plugin', 'mcp'].includes(work.kind ?? '')
      ? orderedFiles(work.kind, version)[0]?.path
      : undefined)

  return (
    <div className="mt-3 grid gap-4">
      {tiles.length > 0 && (
        <div
          className="flex flex-wrap items-center gap-4 text-xs text-muted-foreground"
          role="group"
          aria-label={t('preview.modal.aria')}
        >
          {tiles.map(({ key, icon: Icon, label, value }) => (
            <span
              key={key}
              className="inline-flex items-center gap-1.5 tabular-nums"
              title={label}
              aria-label={`${label} ${number(value)}`}
            >
              <Icon className="size-3.5" aria-hidden="true" />
              {number(value)}
            </span>
          ))}
        </div>
      )}

      <section className="grid gap-2" aria-label={t('preview.modal.version')}>
        <h3 className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
          {t('preview.modal.version')}
        </h3>
        <div className="flex flex-wrap items-center gap-1.5">
          {versionsQuery.loading ? (
            <span className="text-xs">{t('common.loading')}</span>
          ) : versionsQuery.error ? (
            <Button size="sm" variant="outline" onClick={versionsQuery.reload}>
              {t('common.retry')}
            </Button>
          ) : versions.length > 1 ? (
            <Select value={version.id} onValueChange={onSelectVersion}>
              <SelectTrigger
                size="sm"
                className="h-7 min-w-24 font-mono text-xs"
                aria-label={t('preview.modal.versionSelect')}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {versions.map((item) => (
                    <SelectItem key={item.id} value={item.id} className="font-mono">
                      v{normalizeSemver(item.semver)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : (
            <Badge variant="outline" className="font-mono">
              v{normalizeSemver(version.semver)}
            </Badge>
          )}
          {published ? <span className="text-[10px] text-muted-foreground">{published}</span> : null}
        </div>
        {work.packageName ? (
          <p className="truncate font-mono text-[10px] text-muted-foreground" title={work.packageName}>
            {work.packageName}
          </p>
        ) : null}
      </section>
      <details className="min-w-0 text-sm" onToggle={(event) => setShowFiles(event.currentTarget.open)}>
        <summary className="cursor-pointer text-muted-foreground">
          {t('preview.modal.contents')} · {files.length}
        </summary>
        {!!version.showcase?.examples?.length && selectedFile && (
          <Button variant="outline" size="sm" onClick={() => onSelectFile('')}>
            {t('creation.example')}
          </Button>
        )}
        {!showFiles ? null : files.length ? (
          <ul className="grid gap-0.5">
            {files.map((file) => {
              const active = file.path === activeFile
              const selectable = !hasNativeViewer(version)
              return (
                <li key={file.path}>
                  <button
                    type="button"
                    disabled={!selectable}
                    onClick={() => onSelectFile(file.path)}
                    className={cn(
                      'flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs',
                      selectable && 'hover:bg-accent',
                      active && 'bg-accent text-accent-foreground',
                      !selectable && 'cursor-default',
                    )}
                  >
                    <FileKindIcon path={file.path} />
                    <span className="min-w-0 flex-1 truncate">{file.path}</span>
                    <span className="shrink-0 font-mono text-[10px] text-muted-foreground">
                      {formatFileSize(file.size)}
                    </span>
                  </button>
                </li>
              )
            })}
          </ul>
        ) : (
          <p className="text-xs text-muted-foreground">{t('preview.modal.noFiles')}</p>
        )}
      </details>
      {work.tags.length ? (
        <section className="grid gap-2">
          <h3 className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
            {t('preview.modal.tags')}
          </h3>
          <WorkTagBadges tags={work.tags} limit={8} compact />
        </section>
      ) : null}
      <section className="grid gap-2" aria-label={t('preview.modal.license')}>
        <h3 className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
          {t('preview.modal.license')}
        </h3>
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <Scale className="size-3.5" aria-hidden="true" />
          {licenseSummary(t, version.license)}
        </div>
        <div className="flex items-center gap-1 text-[10px] text-muted-foreground">
          {work.allowFork ? t('preview.modal.forkAllowed') : t('preview.modal.forkForbidden')}
        </div>
      </section>
    </div>
  )
}
