import { Curate } from './curate'
import { Link } from '@tanstack/react-router'
import { ArrowRight, Heart, Pin } from 'lucide-react'
import { ActionStatus } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { WorkCover } from '@/components/work-cover'
import { api } from '@/lib/api'
import type { CreationRecipe, GalleryEntry, WorkCard } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { workTagKey } from '@/lib/domain'
import { useI18n } from '@/lib/i18n-context'
import { useAction, useApiQuery } from '@/lib/use-api'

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

export function GalleryStrip() {
  const { t } = useI18n()
  const query = useApiQuery(['gallery-themes'], signal => api.galleryThemes(signal))
  const themes = query.data?.themes ?? []
  if (!themes.length && !query.error) return null
  return <section aria-label={t('gallery.themes')} className="theme-strip">
    <h2>{t('gallery.themes')}</h2>
    {query.error ? <Button variant="ghost" size="sm" onClick={query.reload}>{t('common.retry')}</Button> : themes.map(theme =>
      <Link key={theme.tag} to="/" search={{ tags: [workTagKey(theme.tag)], includeArchived: false }}>#{theme.tag}<span>{theme.count}</span></Link>)}
  </section>
}

export function GalleryAction({ work, recipe, onChanged }: { work: WorkCard; recipe: CreationRecipe; onChanged: () => void }) {
  const { user, openLogin } = useAuth()
  const { t } = useI18n()
  const action = useAction()
  const self = work.owner.id === user?.id
  const selected = self ? recipe.picked : recipe.thanked
  const Icon = self ? Pin : Heart
  async function perform() {
    if (!user) { openLogin(); return }
    const updated = await action.run(() => api.galleryAction(work.id, recipe.versionId, self ? 'pick' : 'thanks', !selected))
    if (updated) onChanged()
  }
  return <div className="flex flex-wrap items-center gap-2">
    <Button size="sm" variant={selected ? 'secondary' : 'outline'} aria-pressed={selected} disabled={action.pending} onClick={() => void perform()}>
      <Icon aria-hidden="true" className={selected ? 'fill-current' : ''} />{t(self ? selected ? 'gallery.unpin' : 'gallery.pin' : selected ? 'gallery.thanked' : 'gallery.thanks')}
    </Button>
    {recipe.thanks > 0 && <span className="text-xs text-muted-foreground">{t('gallery.total', { count: recipe.thanks })}</span>}
    {!self && <Curate key={recipe.versionId} version={recipe.versionId} title={work.title} />}
    {self && <Link to="/studio/impact" search={{ workId: work.id }} className="inline-flex items-center gap-1 text-xs text-[var(--focus-color)] hover:underline">{t('impact.title')}<ArrowRight className="size-3.5" aria-hidden="true" /></Link>}
    <ActionStatus error={action.error} />
  </div>
}
