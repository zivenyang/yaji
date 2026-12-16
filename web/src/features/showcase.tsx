import { ArrowLeftRight, ChevronLeft, ChevronRight, Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { api } from '@/lib/api'
import type { Showcase, WorkCard } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'

// The feed carries just one example. A second example is fetched only on a
// deliberate page turn, and only for the version that supplied the first one.
export function Example({ sample, index, onSelect, card }: {
  sample: Showcase
  index: number
  onSelect: (index: number) => void
  card?: WorkCard
}) {
  const { t } = useI18n()
  const [request, setRequest] = useState<AbortController | null>(null)
  useEffect(() => () => request?.abort(), [request])
  const [input, setInput] = useState(false)
  const [loaded, setLoaded] = useState<Showcase | null>(null)
  const pending = request !== null
  const [retryIndex, setRetryIndex] = useState<number | null>(null)
  const examples = (loaded ?? sample).examples ?? []
  const total = card?.showcase?.exampleCount ?? examples.length
  const current = examples[index]
  if (!current) return null

  async function select(next: number) {
    if (pending) return
    setRetryIndex(null)
    if (card?.defaultVersionId && !examples[next]) {
      const controller = new AbortController()
      setRequest(controller)
      try {
        const result = await api.getShowcase(card.id, card.defaultVersionId, controller.signal)
        if (controller.signal.aborted) return
        if (result?.examples?.length !== total) { setRetryIndex(next); return }
        setLoaded(result)
      } catch {
        if (!controller.signal.aborted) setRetryIndex(next)
        return
      } finally { setRequest(null) }
    }
    setInput(false)
    onSelect(next)
  }

  return <div className={cn('creation-example', card && 'creation-example-compact')}>
    <div className="creation-page" key={`${index}-${input}`} aria-live="polite">
      <p className="text-xs text-[#586957]">{t('creation.declared')}</p>
      <h3 className="my-2 border-b border-[#abb3a3] pb-2 font-serif text-xl font-semibold">
        {current.label || t(input ? 'creation.before' : 'creation.after')}
        {current.label && <span className="ml-2 font-sans text-xs font-normal text-[#586957]">{t(input ? 'creation.before' : 'creation.after')}</span>}
      </h3>
      <p className={cn('whitespace-pre-wrap wrap-anywhere', card ? 'line-clamp-5 text-sm leading-6' : 'text-base leading-8')}>{input ? current.before : current.after}</p>
    </div>
    <div className="example-controls">
      {retryIndex !== null ? <button type="button" onClick={() => select(retryIndex)}>{t('experience.retry')}</button>
        : total > 1 && <div className="example-pages" role="group" aria-label={t('creation.example')}>
          <button type="button" disabled={pending} aria-label={t('experience.prev')} onClick={() => select((index + total - 1) % total)}><ChevronLeft /></button>
          {pending ? <Loader2 className="animate-spin" aria-label={t('common.loading')} /> : <span aria-live="polite" aria-label={t('experience.slide', { index: index + 1, total })}>{index + 1} / {total}</span>}
          <button type="button" disabled={pending} aria-label={t('experience.next')} onClick={() => select((index + 1) % total)}><ChevronRight /></button>
        </div>}
      <Button type="button" size="sm" className="creation-toggle" onClick={() => setInput(!input)}><ArrowLeftRight aria-hidden="true" />{t(input ? 'creation.result' : 'creation.compare')}</Button>
    </div>
  </div>
}
