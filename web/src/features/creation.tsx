import { GalleryAction } from './gallery'
import { useAuth } from '@/lib/auth'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, ChevronRight, Copy, Loader2, Plus } from 'lucide-react'
import { lazy, Suspense, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import type { RelatedVersion, VersionView, WorkCard } from '@/lib/api-types'
import { availableMethods, type CreationTarget } from '@/lib/creation'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'
import { cn } from '@/lib/utils'
import './creative-brief.css'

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

const CreativeBrief = lazy(() => import('./creative-brief'))

export function ReuseAction({ target, className }: { target: CreationTarget; className?: string }) {
  const { t } = useI18n()
  const { user } = useAuth()
  const [open, setOpen] = useState(false)
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger asChild><Button type="button" className={cn('bg-[var(--yaji-signature)] text-background hover:bg-[var(--yaji-signature)]/90', className)}>{t('creation.reuse')}</Button></DialogTrigger>
    {open && <DialogContent className="brief-dialog" onOpenAutoFocus={event => {
      event.preventDefault()
      if (event.currentTarget instanceof HTMLElement) event.currentTarget.focus()
    }}>
      <DialogTitle className="sr-only">{t('creation.reuse')}</DialogTitle>
      <DialogDescription className="sr-only">{t('brief.description')}</DialogDescription>
      <Suspense fallback={<div className="grid min-h-48 place-items-center"><Loader2 className="animate-spin" aria-label={t('common.loading')} /></div>}>
        <CreativeBrief key={`${user?.id}:${target.versionId}:${target.exampleNumber}:${target.part}`} target={target} />
      </Suspense>
    </DialogContent>}
  </Dialog>
}

function useRecipe(target: CreationTarget) {
  const { user } = useAuth()
  return useApiQuery(['recipe', target.workId, target.versionId, user?.id], signal => api.getRecipe(target.workId, target.versionId, signal))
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

export function CreationPanel({ work, version, onNavigate, exampleNumber, selectedFile }: { work: WorkCard; version: VersionView; onNavigate?: () => void; exampleNumber?: number; selectedFile?: string }) {
  const { t } = useI18n()
  const part = selectedFile ? version.files.findIndex(file => file.path === selectedFile) + 1 : 0
  const target = { workId: work.id, versionId: version.id, title: work.title, exampleNumber, part: part || undefined }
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
    {publicWork && canReuse && <ReuseAction target={target} className="w-full" />}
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
