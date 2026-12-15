import { Link } from '@tanstack/react-router'
import { ArrowDownRight, ArrowUpRight, ChevronDown } from 'lucide-react'
import { useState } from 'react'
import { WorkCover } from '@/components/work-cover'
import type { RelatedVersion } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { normalizeSemver } from '@/lib/package-ref'
import './work-credits.css'

type Credits = { items: RelatedVersion[]; onNavigate?: () => void }

function Cover({ item, className }: { item: RelatedVersion; className: string }) {
  return (
    <WorkCover
      className={className}
      work={{ id: item.workId, title: item.title, kind: item.workKind ?? null, cover: item.cover ?? null }}
    />
  )
}

function Creator({ item, onNavigate }: { item: RelatedVersion; onNavigate?: () => void }) {
  const { t } = useI18n()
  if (!item.authorId) return <span>{item.author}</span>
  return (
    <Link
      to="/users/$userId"
      params={{ userId: item.authorId }}
      className="credit-author"
      onClick={onNavigate}
      aria-label={t('credits.author', { name: item.author })}
    >
      {item.author}
    </Link>
  )
}

export function SourceCredits({ items, onNavigate }: Credits) {
  const { t } = useI18n()
  const [more, setMore] = useState(false)
  if (!items.length) return null
  return (
    <section aria-label={t('creation.from')} className="source-credits">
      {(more ? items : items.slice(0, 2)).map((item) => {
        const label = item.exampleNumber
          ? item.exampleLabel || t('brief.example', { index: item.exampleNumber })
          : item.part
            ? t('brief.part', { index: item.part })
            : null
        const byline = item.kind === 'created_with' && item.task ? t('credits.method') : t(`creation.${item.kind}`)
        return (
          <div className="source-credit" key={`${item.kind}:${item.versionId}`}>
            <Cover item={item} className="credit-cover" />
            <div className="min-w-0">
              <div className="credit-byline">
                <span>{byline}</span>
                <Creator item={item} onNavigate={onNavigate} />
              </div>
              <Link
                to="/works/$workId"
                params={{ workId: item.workId }}
                search={{ version: item.versionId, example: item.exampleNumber, part: item.part }}
                state={(prev) => ({ ...prev, yajiRelated: true })}
                onClick={onNavigate}
                className="credit-link"
                title={`${item.title} · v${normalizeSemver(item.semver)}`}
              >
                <span>{item.title}</span>
                {label && <small>· {label}</small>}
                <ArrowUpRight aria-hidden="true" />
              </Link>
            </div>
          </div>
        )
      })}
      {items.length > 2 && (
        <button className="more-credits" type="button" aria-expanded={more} onClick={() => setMore(!more)}>
          {t(more ? 'credits.less' : 'credits.more', { count: items.length - 2 })}
          <ChevronDown aria-hidden="true" />
        </button>
      )}
    </section>
  )
}

export function OutcomeLink({ items, onNavigate }: Credits) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  if (!items.length) return null
  function visit() {
    if (onNavigate) {
      setOpen(!open)
      return
    }
    const shelf = document.getElementById('work-outcomes')
    shelf?.focus({ preventScroll: true })
    shelf?.scrollIntoView({
      block: 'start',
      behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth',
    })
  }
  return (
    <div className="outcome-preview">
      <button
        type="button"
        onClick={visit}
        aria-expanded={onNavigate ? open : undefined}
        aria-controls={onNavigate ? undefined : 'work-outcomes'}
      >
        <span className="credit-stack" aria-hidden="true">
          {items.slice(0, 3).map((item) => (
            <Cover key={item.versionId} item={item} className="credit-mini" />
          ))}
        </span>
        <span>{t('credits.seeOutcomes')}</span>
        {onNavigate ? <ChevronDown aria-hidden="true" /> : <ArrowDownRight aria-hidden="true" />}
      </button>
      {open && onNavigate && <OutcomeTiles items={items} onNavigate={onNavigate} />}
    </div>
  )
}

export function OutcomeTiles({ items, onNavigate }: Credits) {
  return (
    <ul className="outcome-grid">
      {items.map((item) => (
        <li className="art-tile" key={item.workId}>
          <Cover item={item} className="tile-media" />
          <Link
            className="tile-open"
            to="/works/$workId"
            params={{ workId: item.workId }}
            search={{ version: item.versionId }}
            state={(prev) => ({ ...prev, yajiRelated: true })}
            onClick={onNavigate}
          >
            <h3>{item.title}</h3>
          </Link>
          <div className="tile-meta">
            <Creator item={item} onNavigate={onNavigate} />
            <ArrowUpRight aria-hidden="true" className="ml-auto" />
          </div>
        </li>
      ))}
    </ul>
  )
}
