import { Link } from '@tanstack/react-router'
import { useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { workIntroduction } from '@/lib/experience'
import { workTagKey } from '@/lib/domain'
import { useI18n } from '@/lib/i18n-context'
import { versionOptionLabel, workTypeLabel } from '@/lib/labels'
import { normalizeSemver } from '@/lib/package-ref'

// A long description should not push the work off the first mobile screen.
// Measure real line wrapping so short summaries never get an empty disclosure.
function Summary({ text }: { text: string }) {
  const { t } = useI18n()
  const id = useId()
  const ref = useRef<HTMLParagraphElement>(null)
  const [expanded, setExpanded] = useState(false)
  const [clipped, setClipped] = useState(false)
  useLayoutEffect(() => {
    const node = ref.current
    if (!node || expanded) return
    const measure = () => setClipped(node.scrollHeight > node.clientHeight + 1)
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(node)
    return () => observer.disconnect()
  }, [expanded, text])
  return (
    <>
      <p ref={ref} id={id} className={expanded ? undefined : 'summary-excerpt'}>
        {text}
      </p>
      {(expanded || clipped) && (
        <button
          type="button"
          className="summary-toggle"
          aria-controls={id}
          aria-expanded={expanded}
          onClick={() => setExpanded((value) => !value)}
        >
          {t(expanded ? 'work.collapse' : 'work.expand')}
        </button>
      )}
    </>
  )
}

export function WorkAbout({
  work,
  version,
  versions,
  loadVersions,
  versionStatus,
  onVersionSelect,
}: {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  loadVersions: () => void
  versionStatus: ReactNode
  onVersionSelect: (versionId: string) => void
}) {
  const { t, formatDate } = useI18n()
  const { headline, summary } = workIntroduction(work, version)
  const published = formatDate(version.publishedAt)
  // Use the flags returned with this list. The work page may predate a release.
  const defaultId = versions.find(item => item.isDefault)?.id ?? null
  const latestId = versions.find(item => item.isLatest)?.id ?? null
  const type = workTypeLabel(t, work.kind, work.docSubtype)
  const tags = work.tags.filter((tag) => workTagKey(tag) !== workTagKey(type))
  return (
    <div className="work-about">
      <header className="about-header">
        <h2>{t('exhibit.about')}</h2>
        <Select
          value={version.id}
          onOpenChange={(open) => {
            if (open) loadVersions()
          }}
          onValueChange={onVersionSelect}
        >
          <SelectTrigger size="sm" className="about-version" aria-label={t('detail.versionSelectLabel')}>
            <SelectValue>v{normalizeSemver(version.semver)}</SelectValue>
          </SelectTrigger>
          <SelectContent position="popper" align="end">
            <SelectGroup>
              {versions
                .filter((item) => item.status === 'published')
                .map((item) => (
                  <SelectItem key={item.id} value={item.id}>
                    {versionOptionLabel(t, item, defaultId, latestId)}
                  </SelectItem>
                ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </header>
      {versionStatus}
      {(headline || summary) && (
        <div className="work-purpose">
          {headline && <h3>{headline}</h3>}
          {summary && <Summary text={summary} />}
        </div>
      )}
      <div className="work-meta">
        <span className="work-facts">
          {type}
          {published && <time dateTime={version.publishedAt ?? undefined}>{published}</time>}
        </span>
        {tags.length > 0 && (
          <ul className="work-topics" aria-label={t('tags.aria')}>
            {tags.map((tag) => (
              <li key={workTagKey(tag)}>
                <Link to="/" search={{ tags: [workTagKey(tag)], includeArchived: false }}>
                  {tag}
                </Link>
              </li>
            ))}
          </ul>
        )}
        {work.forkedFrom && (
          <p>
            {t('detail.forkedFrom', {
              author: work.forkedFrom.author,
              title: work.forkedFrom.title,
              version: work.forkedFrom.versionId,
            })}
          </p>
        )}
      </div>
    </div>
  )
}
