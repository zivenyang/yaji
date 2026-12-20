import { useAuth } from '@/lib/auth'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, ChevronRight, Copy, Loader2, Plus } from 'lucide-react'
import { lazy, Suspense, useState } from 'react'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import type { CreationRecipe, RelatedVersion, VersionView, WorkCard } from '@/lib/api-types'
import type { CreationTarget } from '@/lib/creation'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'
import { ReturnWork } from './reuse-preview'
import './creative-brief.css'

export function PublishAction() {
  const { t } = useI18n()
  const [returning, setReturning] = useState(false)
  const { user } = useAuth()
  return (
    <Dialog key={user?.id} onOpenChange={() => setReturning(false)}>
      <DialogTrigger asChild>
        <Button
          size="sm"
          variant="secondary"
          className="publish-button rounded-full sm:px-4"
          aria-label={t('creation.create')}
        >
          <Plus aria-hidden="true" />
          <span className="hidden sm:inline">{t('creation.create')}</span>
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[90dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t(returning ? 'return.title' : 'creation.publish')}</DialogTitle>
          <DialogDescription>{t(returning ? 'return.hint' : 'creation.explain')}</DialogDescription>
        </DialogHeader>
        {returning ? (
          <ReturnWork onBack={() => setReturning(false)} />
        ) : (
          <>
            <button
              type="button"
              className="flex w-full items-center justify-between rounded-lg bg-secondary px-3 py-3 text-sm font-medium hover:underline"
              onClick={() => setReturning(true)}
            >
              {t('return.have')}
              <ChevronRight className="size-4" />
            </button>
            <RequestText text={t('creation.publishPrompt', { origin: window.location.origin })} />
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

export function MaintainAction({ work }: { work: WorkCard }) {
  const { t } = useI18n()
  const text =
    t('creation.maintainPrompt') +
    '\n' +
    JSON.stringify(
      { origin: window.location.origin, workId: work.id, defaultVersionId: work.defaultVersionId },
      null,
      2,
    )
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          {t('creation.maintain')}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{work.title}</DialogTitle>
          <DialogDescription>{t('creation.maintainHint')}</DialogDescription>
        </DialogHeader>
        <RequestText text={text} />
      </DialogContent>
    </Dialog>
  )
}

function RequestText({ text }: { text: string }) {
  const { t } = useI18n()
  const [result, setResult] = useState<'copied' | 'fallback' | null>(null)
  async function copy() {
    try {
      await navigator.clipboard.writeText(text)
      setResult('copied')
    } catch {
      setResult('fallback')
    }
  }
  return (
    <>
      <Textarea
        aria-label={t('detail.acquire.request')}
        readOnly
        rows={7}
        className="max-h-[38dvh] resize-none text-sm leading-relaxed"
        value={text}
        onFocus={(event) => event.target.select()}
      />
      {result && (
        <p role="status" className="text-sm text-muted-foreground">
          {t(result === 'copied' ? 'common.copied' : 'creation.copyFailed')}
        </p>
      )}
      <DialogFooter className="items-center sm:justify-between">
        <a
          className="text-sm text-muted-foreground hover:underline"
          href="/connect"
          target="_blank"
          rel="noopener noreferrer"
        >
          {t('creation.connect')}
        </a>
        <Button type="button" onClick={() => void copy()}>
          <Copy aria-hidden="true" />
          {t('creation.copy')}
        </Button>
      </DialogFooter>
    </>
  )
}

const CreativeBrief = lazy(() => import('./creative-brief'))

export function ReuseAction({ target }: { target: CreationTarget }) {
  const { t } = useI18n()
  const { user } = useAuth()
  const [open, setOpen] = useState(false)
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" className="reuse-button">
          {t('creation.reuse')}
        </Button>
      </DialogTrigger>
      {open && (
        <DialogContent
          className="brief-dialog"
          onOpenAutoFocus={(event) => {
            event.preventDefault()
            if (event.currentTarget instanceof HTMLElement) event.currentTarget.focus()
          }}
        >
          <DialogTitle className="sr-only">{t('creation.reuse')}</DialogTitle>
          <DialogDescription className="sr-only">{t('brief.description')}</DialogDescription>
          <Suspense
            fallback={
              <div className="grid min-h-48 place-items-center">
                <Loader2 className="animate-spin" aria-label={t('common.loading')} />
              </div>
            }
          >
            <CreativeBrief
              key={`${user?.id}:${target.versionId}:${target.exampleNumber}:${target.part}`}
              target={target}
            />
          </Suspense>
        </DialogContent>
      )}
    </Dialog>
  )
}

export function useRecipe(workId: string, versionId: string) {
  const { user } = useAuth()
  return useApiQuery(['recipe', workId, versionId, user?.id], (signal) => api.getRecipe(workId, versionId, signal))
}

function Dependencies({ items }: { items: RelatedVersion[] }) {
  const { t } = useI18n()
  return (
    <ul className="grid gap-1">
      {items.map((item) => (
        <li key={`${item.kind}-${item.versionId}`}>
          <Link
            to="/works/$workId"
            params={{ workId: item.workId }}
            search={{ version: item.versionId }}
            state={(state) => ({ ...state, yajiRelated: true })}
            className="flex items-center justify-between gap-2 rounded-lg bg-muted/60 px-3 py-2.5 hover:bg-muted"
          >
            <span className="grid min-w-0 gap-0.5 wrap-anywhere">
              <span className="font-medium">{item.title}</span>
              <span className="text-xs text-muted-foreground">
                {t(item.optional ? 'creation.optional' : 'creation.depends_on')} · {item.author} · {item.semver}
              </span>
            </span>
            <ArrowUpRight className="size-4 shrink-0" aria-hidden="true" />
          </Link>
        </li>
      ))}
    </ul>
  )
}

export function CreationMethod({ recipe, version }: { recipe: CreationRecipe | null; version: VersionView }) {
  const { t } = useI18n()
  if (!recipe || recipe.versionId !== version.id) return null
  const { dependencies } = recipe
  const capability = version.capability
  const hasMethod = !!(capability || dependencies.items.length || dependencies.missingOptional)
  if (!hasMethod && !dependencies.missingRequired) return null
  return (
    <section aria-label={t('creation.title')} className="grid min-w-0 gap-3 text-sm">
      {!!dependencies.missingRequired && (
        <p role="status" className="text-sm text-destructive">
          {t('creation.missing', { count: dependencies.missingRequired })}
        </p>
      )}
      {hasMethod && (
        <details className="group/recipe min-w-0">
          <summary className="flex cursor-pointer list-none items-center justify-between gap-2 py-1 font-medium">
            {t('creation.method')}
            <ChevronRight className="size-4 group-open/recipe:rotate-90" aria-hidden="true" />
          </summary>
          <div className="mt-3 grid gap-3">
            {capability && (
              <>
                <p className="font-medium wrap-anywhere">{capability.task}</p>
                <dl className="grid gap-2 text-sm">
                  {(['input', 'output', 'usage'] as const).map((key) => (
                    <div key={key}>
                      <dt className="text-xs text-muted-foreground">{t(`creation.${key}`)}</dt>
                      <dd className="whitespace-pre-wrap wrap-anywhere">{capability[key]}</dd>
                    </div>
                  ))}
                </dl>
              </>
            )}
            <Dependencies items={dependencies.items} />
            {!!dependencies.missingOptional && (
              <p className="text-xs text-muted-foreground">
                {t('creation.missingOptional', { count: dependencies.missingOptional })}
              </p>
            )}
          </div>
        </details>
      )}
    </section>
  )
}
