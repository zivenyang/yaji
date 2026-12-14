import { GalleryAction } from './gallery'
import { useAuth } from '@/lib/auth'
import { Link } from '@tanstack/react-router'
import { ArrowLeftRight, ArrowUpRight, ChevronRight, Copy, Loader2, Plus } from 'lucide-react'
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import type { RelatedVersion, Showcase, VersionView, WorkCard } from '@/lib/api-types'
import { availableMethods, creationPrompt, type CreationTarget } from '@/lib/creation'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'

export function PublishAction() {
  const { t } = useI18n()
  return <Dialog>
    <DialogTrigger asChild><Button size="sm" variant="secondary" className="publish-button rounded-full sm:px-4" aria-label={t('creation.create')}><Plus aria-hidden="true" /><span className="hidden sm:inline">{t('creation.create')}</span></Button></DialogTrigger>
    <DialogContent><DialogHeader><DialogTitle>{t('creation.publish')}</DialogTitle><DialogDescription>{t('creation.explain')}</DialogDescription></DialogHeader>
      <RequestText text={t('creation.publishPrompt', { origin: window.location.origin })} />
    </DialogContent>
  </Dialog>
}

export function MaintainAction({ work }: { work: WorkCard }) {
  const { t } = useI18n()
  const text = t('creation.maintainPrompt') + '\n' + JSON.stringify({ origin: window.location.origin, workId: work.id, defaultVersionId: work.defaultVersionId }, null, 2)
  return <Dialog><DialogTrigger asChild><Button variant="outline" size="sm">{t('creation.maintain')}</Button></DialogTrigger>
    <DialogContent><DialogHeader><DialogTitle>{work.title}</DialogTitle><DialogDescription>{t('creation.maintainHint')}</DialogDescription></DialogHeader>
      <RequestText text={text} />
    </DialogContent>
  </Dialog>
}

function RequestText({ text }: { text: string }) {
  const { t } = useI18n()
  const [result, setResult] = useState<'copied' | 'fallback' | null>(null)
  async function copy() {
    try { await navigator.clipboard.writeText(text); setResult('copied') } catch { setResult('fallback') }
  }
  return <>
    <Textarea aria-label={t('detail.acquire.request')} readOnly rows={7} className="max-h-[38dvh] resize-none text-sm leading-relaxed" value={text} onFocus={event => event.target.select()} />
    {result && <p role="status" className="text-sm text-muted-foreground">{t(result === 'copied' ? 'common.copied' : 'creation.copyFailed')}</p>}
    <DialogFooter className="items-center sm:justify-between">
      <a className="text-sm text-muted-foreground hover:underline" href="/connect" target="_blank" rel="noopener noreferrer">{t('creation.connect')}</a>
      <Button type="button" onClick={() => void copy()}><Copy aria-hidden="true" />{t('creation.copy')}</Button>
    </DialogFooter>
  </>
}

export function ReuseAction({ target, className }: { target: CreationTarget; className?: string }) {
  const { t } = useI18n()
  return <Dialog key={target.versionId}><DialogTrigger asChild>
    <Button className={cn('bg-[var(--yaji-signature)] text-background hover:bg-[var(--yaji-signature)]/90', className)}>{t('creation.reuse')}</Button>
  </DialogTrigger><DialogContent className="max-h-[90dvh] overflow-y-auto">
    <DialogHeader><DialogTitle>{t('creation.reuse')}</DialogTitle><DialogDescription>{t('creation.explain')}</DialogDescription></DialogHeader>
    <MethodPicker target={target} />
  </DialogContent></Dialog>
}

function useRecipe(target: CreationTarget) {
  const { user } = useAuth()
  return useApiQuery(['recipe', target.workId, target.versionId, user?.id], signal => api.getRecipe(target.workId, target.versionId, signal))
}

function MethodPicker({ target }: { target: CreationTarget }) {
  const { t } = useI18n()
  const [choice, setChoice] = useState('')
  // Refresh permissions at the point of handoff even if the preview is still open.
  const query = useRecipe(target)
  if (query.error) return <Button variant="outline" onClick={query.reload}>{t('creation.methodError')} · {t('common.retry')}</Button>
  if (!query.data) return <Loader2 className="size-5 animate-spin" aria-label={t('common.loading')} />
  const methods = availableMethods(target, query.data)
  const method = methods.find(item => item.versionId === choice) ?? methods[0]
  if (!method) return <p role="status">{query.data.dependencies.missingRequired ? t('creation.missing', { count: query.data.dependencies.missingRequired }) : t('creation.noMethod')}</p>
  return <>
    {methods.length > 1 ? <fieldset className="grid gap-2"><legend className="mb-1 text-sm font-medium">{t('creation.choose')}</legend>
      {methods.map(item => <label key={item.versionId} className="flex items-center gap-2 text-sm wrap-anywhere"><input type="radio" name="method" checked={method.versionId === item.versionId} onChange={() => setChoice(item.versionId)} />{item.title}</label>)}
    </fieldset> : <p className="text-sm font-medium wrap-anywhere">{method.title}</p>}
    <RequestText key={method.versionId} text={creationPrompt(t, window.location.origin, target, method)} />
  </>
}

function Links({ items, examples, onNavigate }: { items: RelatedVersion[]; examples?: boolean; onNavigate?: () => void }) {
  const { t } = useI18n()
  return <ul className="grid gap-1">{items.map(item => <li key={`${item.kind}-${item.versionId}`}>
    <Link to="/works/$workId" params={{ workId: item.workId }} search={{ version: item.versionId }} onClick={onNavigate} className="flex items-center justify-between gap-2 rounded-lg bg-muted/60 px-3 py-2.5 hover:bg-muted">
      <span className="grid min-w-0 gap-0.5 wrap-anywhere"><span className="font-medium">{item.title}</span>
        <span className="text-xs text-muted-foreground">{!examples && <>{t(item.optional ? 'creation.optional' : `creation.${item.kind}`)} · </>}{item.author} · {item.semver}</span>
      </span><ArrowUpRight className="size-4 shrink-0" aria-hidden="true" />
    </Link>
  </li>)}</ul>
}

export function CreationPanel({ work, version, onNavigate }: { work: WorkCard; version: VersionView; onNavigate?: () => void }) {
  const { t } = useI18n()
  const target = { workId: work.id, versionId: version.id, title: work.title }
  const { data, error, reload } = useRecipe(target)
  const capability = version.capability
  if (error) return <button className="text-left text-xs text-muted-foreground hover:underline" onClick={reload}>{t('creation.methodError')} · {t('common.retry')}</button>
  if (!data || data.versionId !== version.id) return null
  const { sources, examples, dependencies } = data
  const canReuse = availableMethods(target, data).length > 0
  const hasMethod = !!(capability || sources.length || dependencies.items.length || dependencies.missingOptional)
  const publicWork = work.visibility === 'public' && work.state === 'active' && version.status === 'published'
  if (!publicWork && !hasMethod && !examples.length && !dependencies.missingRequired) return null
  return <section aria-label={t('creation.title')} className="grid min-w-0 gap-3 text-sm">
    {publicWork && <GalleryAction work={work} recipe={data} onChanged={reload} />}
    {canReuse && <ReuseAction target={target} className="w-full" />}
    {!!dependencies.missingRequired && <p role="status" className="text-sm text-destructive">{t('creation.missing', { count: dependencies.missingRequired })}</p>}
    {hasMethod && <details className="group/recipe min-w-0">
      <summary className="flex cursor-pointer list-none items-center justify-between gap-2 py-1 font-medium">{t('creation.method')}<ChevronRight className="size-4 group-open/recipe:rotate-90" aria-hidden="true" /></summary>
      <div className="mt-3 grid gap-3">
        {capability && <><p className="font-medium wrap-anywhere">{capability.task}</p><dl className="grid gap-2 text-sm">{(['input','output','usage'] as const).map(key => <div key={key}><dt className="text-xs text-muted-foreground">{t(`creation.${key}`)}</dt><dd className="whitespace-pre-wrap wrap-anywhere">{capability[key]}</dd></div>)}</dl></>}
        <Links items={sources} onNavigate={onNavigate} />
        <Links items={dependencies.items} onNavigate={onNavigate} />
        {!!dependencies.missingOptional && <p className="text-xs text-muted-foreground">{t('creation.missingOptional', { count: dependencies.missingOptional })}</p>}
      </div>
    </details>}
    {!!examples.length && <div className="grid gap-2"><h3 className="font-medium">{t('creation.examples')}</h3><Links examples items={examples} onNavigate={onNavigate} /></div>}
  </section>
}

/** Display only the author's plain text. Nothing from the artifact runs here. */
export function Example({ sample, compact = false }: { sample: Showcase; compact?: boolean }) {
  const { t } = useI18n()
  const [before, setBefore] = useState(false)
  return <div className={cn('creation-example', compact && 'creation-example-compact')}>
    <div className="creation-page" aria-live="polite">
      <p className="text-xs text-[#586957]">{t('creation.declared')}</p>
      <h3 className="my-2 border-b border-[#abb3a3] pb-2 font-serif text-xl font-semibold">{t(before ? 'creation.before' : 'creation.after')}</h3>
      <p className={cn('whitespace-pre-wrap wrap-anywhere', compact ? 'line-clamp-5 text-sm leading-6' : 'text-base leading-8')}>{before ? sample.before : sample.after}</p>
    </div>
    <Button type="button" size="sm" className="creation-toggle" onClick={() => setBefore(value => !value)}><ArrowLeftRight aria-hidden="true" />{t(before ? 'creation.result' : 'creation.compare')}</Button>
  </div>
}
