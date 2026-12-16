import { ArrowRight } from 'lucide-react'
import { WorkCover } from '@/components/work-cover'
import type { GalleryEntry } from '@/lib/api-types'
import { Link } from '@tanstack/react-router'
import { Button } from '@/components/ui/button'
import { api } from '@/lib/api'
import { workTagKey } from '@/lib/domain'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'

export function GalleryStrip() {
  const { t } = useI18n()
  const query = useApiQuery(['gallery-themes'], signal => api.galleryThemes(signal))
  const themes = query.data?.themes ?? []
  if (!themes.length && !query.error) return null
  return <section aria-label={t('gallery.themes')} className="theme-strip">
    {query.error ? <Button variant="ghost" size="sm" onClick={query.reload}>{t('common.retry')}</Button> : themes.map(theme =>
      <Link key={theme.tag} title={`${theme.tag} · ${theme.count}`} to="/" search={{ tags: [workTagKey(theme.tag)], includeArchived: false }}>{theme.tag}</Link>)}
  </section>
}

export function GalleryLink({ item }: { item: GalleryEntry }) {
  const { t } = useI18n()
  const reason = item.reason === 'following' ? t('gallery.following') : item.reason?.startsWith('tag:') ? t('gallery.tag', { tag: item.reason.slice(4) }) : null
  return <Link to="/works/$workId" params={{ workId: item.workId }} search={{ version: item.versionId }} className="flex min-w-0 items-center gap-3 rounded-xl border bg-card p-2.5 transition-colors hover:bg-muted">
    <WorkCover work={{ ...item, id: item.workId }} className="w-24 shrink-0 overflow-hidden rounded-md" />
    <span className="grid min-w-0 gap-1">
      <span className="line-clamp-2 font-medium wrap-anywhere">{item.title}</span>
      <span className="truncate text-xs text-muted-foreground">{item.author}{reason && ` · ${reason}`}</span>
    </span><ArrowRight className="ml-auto size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
  </Link>
}
