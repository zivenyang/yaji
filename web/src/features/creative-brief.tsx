import { ArrowLeft, ArrowUpRight, Check, ChevronRight, Copy, Loader2, RefreshCw, Shuffle, Sparkles } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { DialogClose } from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { WorkCover } from '@/components/work-cover'
import { api, isApiError } from '@/lib/api'
import {
  briefLimit,
  canHandOff,
  creationPrompt,
  hasReference,
  keepOptions,
  sameReference,
  type Brief,
  type CreationTarget,
  type ReuseOptions,
} from '@/lib/creation'
import type { WorkKind } from '@/lib/api-types'
import { matchesPreview, type ReusePreview } from '@/lib/reuse'
import { CreditPreview, ReturnWork } from './reuse-preview'
import { useI18n } from '@/lib/i18n-context'
import { licenseSummary } from '@/lib/labels'
import { normalizeSemver } from '@/lib/package-ref'
import { useApiQuery } from '@/lib/use-api'

type Reference = Pick<CreationTarget, 'exampleNumber' | 'part'>
type Screen = 'edit' | 'preview' | 'manual' | 'copied' | 'return'

export default function CreativeBrief({ target }: { target: CreationTarget }) {
  const { t } = useI18n()
  const query = useApiQuery(['reuse', target.workId, target.versionId], (signal) =>
    api.reuseOptions(target.workId, target.versionId, signal),
  )
  if (query.loading)
    return (
      <div className="brief-state">
        <Loader2 className="animate-spin" aria-label={t('common.loading')} />
      </div>
    )
  if (!query.data || !sameReference(target, query.data) || !query.data.methods.length) {
    return (
      <div className="brief-state" role="status">
        <p>
          {t(
            query.error && [401, 403, 404].includes(query.error.status)
              ? 'brief.stale'
              : query.error
                ? 'creation.methodError'
                : 'creation.noMethod',
          )}
        </p>
        <Button variant="secondary" onClick={query.reload}>
          <RefreshCw />
          {t('common.retry')}
        </Button>
      </div>
    )
  }
  return <Composer initial={query.data} target={target} />
}

function Composer({ initial, target }: { initial: ReuseOptions; target: CreationTarget }) {
  const { t } = useI18n()
  const [options, setOptions] = useState(initial)
  const [reference, setReference] = useState<Reference>({ exampleNumber: target.exampleNumber, part: target.part })
  const [methodId, setMethodId] = useState(initial.methods[0].versionId)
  const [brief, setBrief] = useState<Brief>({ goal: 'draft', keep: [], changes: '' })
  const [checked, setChecked] = useState<ReusePreview>()
  const [screen, setScreen] = useState<Screen>('edit')
  const [error, setError] = useState<'review' | 'changed' | 'failed' | 'stale' | null>(null)
  const [adjust, setAdjust] = useState(false)
  const [busy, setBusy] = useState(false)
  const request = useRef<AbortController | null>(null)
  const output = useRef<HTMLTextAreaElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const method = options.methods.find((item) => item.versionId === methodId)
  const current = { ...target, exampleNumber: reference.exampleNumber, part: reference.part }
  const ready = canHandOff(current, methodId, options)
  const instructions = method && ready ? creationPrompt(t, options.origin, current, method, brief) : ''
  const restricted = error === 'stale' || !options.methods.length
  const example = reference.exampleNumber ? options.examples[reference.exampleNumber - 1] : undefined
  const external = method && method.versionId !== options.versionId
  const validSelection = hasReference(current, options)
  const detail = example ? (
    <p className="brief-sample" key={reference.exampleNumber}>
      {example.after}
    </p>
  ) : (
    method && (
      <>
        <p>{method.task}</p>
        <dl>
          {(['input', 'output'] as const).map((key) => (
            <div key={key}>
              <dt>{t(`creation.${key}`)}</dt>
              <dd>{method[key]}</dd>
            </div>
          ))}
        </dl>
      </>
    )
  )
  const detailLabel = external
    ? t('brief.using', { title: method.title })
    : example
      ? t('brief.result')
      : t('brief.source')

  useEffect(() => () => request.current?.abort(), [])
  useEffect(() => {
    body.current?.scrollTo(0, 0)
    if (screen === 'manual') output.current?.select()
  }, [screen])

  async function verify(action: 'retry' | 'preview' | 'copy') {
    if (busy) return
    const controller = new AbortController()
    request.current = controller
    setBusy(true)
    try {
      // Only the pin is sent. Never put the author's notes or the visitor's
      // brief in a URL, analytics event, local storage, or API request.
      const fresh = await api.reuseOptions(target.workId, target.versionId, controller.signal)
      if (controller.signal.aborted) return
      if (fresh.origin !== options.origin || !sameReference(current, fresh)) {
        setError('stale')
        setScreen('edit')
        return
      }
      setOptions(fresh)
      if (!canHandOff(current, methodId, fresh)) {
        setError('changed')
        setScreen('edit')
        return
      }
      setError(null)
      if (action === 'retry') return
      const ref = {
        origin: fresh.origin,
        workId: current.workId,
        versionId: current.versionId,
        methodVersionId: methodId,
        exampleNumber: current.exampleNumber,
        part: current.part,
      }
      const preview = await api.previewReuse(ref, controller.signal)
      if (controller.signal.aborted) return
      if (!matchesPreview(ref, preview) || !preview.canReuse) {
        setError('changed')
        setScreen('edit')
        return
      }
      setChecked(preview)
      if (action === 'preview' || (screen === 'preview' && JSON.stringify(checked) !== JSON.stringify(preview))) {
        setScreen('preview')
        if (action === 'copy') setError('review')
        return
      }
      try {
        await navigator.clipboard.writeText(instructions)
        if (!controller.signal.aborted) setScreen('copied')
      } catch {
        if (!controller.signal.aborted) setScreen('manual')
      }
    } catch (cause) {
      if (controller.signal.aborted) return
      const unavailable = isApiError(cause) && [401, 403, 404].includes(cause.status)
      setError(error === 'stale' || unavailable ? 'stale' : 'failed')
      setScreen('edit')
    } finally {
      if (!controller.signal.aborted) setBusy(false)
    }
  }

  return (
    <div className="brief-layout">
      {restricted ? (
        <div className="brief-state">
          <p>{t('creation.unavailable')}</p>
        </div>
      ) : (
        <div className="brief-reference">
          <WorkCover work={{ ...options, id: options.workId }} eager className="brief-art" />
          <div className="brief-caption">
            <strong>{options.title}</strong>
            <span>
              <bdi>{options.author}</bdi> · v{normalizeSemver(options.semver)}
            </span>
            {external && options.license && <small>{licenseSummary(t, options.license)}</small>}
          </div>
          {detail && (
            <div className="brief-detail" key={`${methodId}-${reference.exampleNumber}`}>
              <span>
                {detailLabel}
                {example?.label && ` · ${example.label}`}
              </span>
              {detail}
            </div>
          )}
        </div>
      )}
      <div className="brief-side">
        <div className="brief-body" ref={body}>
          {screen === 'edit' ? (
            <fieldset className="brief-form" disabled={busy}>
              <h2>{t('creation.reuse')}</h2>
              {(example || reference.part) && !restricted && (
                <p className="brief-target">
                  {example
                    ? t('brief.example', { index: reference.exampleNumber ?? 1 }) +
                      (example.label ? ` · ${example.label}` : '')
                    : reference.part
                      ? t('brief.part', { index: reference.part })
                      : null}
                </p>
              )}
              <BriefIdea brief={brief} setBrief={setBrief} kind={method?.kind ?? options.kind} input={method?.input} />
              <GoalPicker brief={brief} setBrief={setBrief} />
              {method && !restricted && (
                <p className="brief-license">
                  {t('brief.howLabel')} · <bdi>{method.title}</bdi> · v{normalizeSemver(method.semver)} ·{' '}
                  {licenseSummary(t, method.license ?? null)}
                </p>
              )}
              {!restricted && (
                <details
                  className="brief-adjust"
                  open={adjust || !ready}
                  onToggle={(event) => {
                    const details = event.currentTarget
                    setAdjust(details.open)
                    if (details.open && body.current)
                      body.current.scrollTop +=
                        details.getBoundingClientRect().top - body.current.getBoundingClientRect().top - 16
                  }}
                >
                  <summary>
                    {t('brief.adjust')}
                    <ChevronRight />
                  </summary>
                  <div>
                    {(options.examples.length > 0 || target.part || !validSelection) && (
                      <label className="brief-option">
                        {t('brief.reference')}
                        <select
                          value={
                            !validSelection ? 'missing' : reference.part ? 'part' : (reference.exampleNumber ?? '')
                          }
                          onChange={(e) => {
                            const value = e.target.value
                            setReference(
                              value === 'part' ? { part: target.part } : value ? { exampleNumber: Number(value) } : {},
                            )
                            setError(null)
                          }}
                        >
                          {!validSelection && (
                            <option value="missing" disabled>
                              {t('brief.unselected')}
                            </option>
                          )}
                          <option value="">{t('brief.whole')}</option>
                          {target.part && target.part <= options.fileCount && (
                            <option value="part">{t('brief.part', { index: target.part })}</option>
                          )}
                          {options.examples.map((example, index) => (
                            <option key={index} value={index + 1}>
                              {t('brief.example', { index: index + 1 })}
                              {example.label && ` · ${example.label}`}
                            </option>
                          ))}
                        </select>
                      </label>
                    )}
                    {(options.methods.length > 1 || !method) && (
                      <label className="brief-option">
                        {t('brief.how')}
                        <select
                          value={method?.versionId ?? ''}
                          onChange={(event) => {
                            setMethodId(event.target.value)
                            setError(null)
                          }}
                        >
                          {!method && (
                            <option value="" disabled>
                              {t('brief.unselected')}
                            </option>
                          )}
                          {options.methods.map((item) => (
                            <option value={item.versionId} key={item.versionId}>
                              {item.versionId === options.versionId ? t('brief.methodSelf') : item.title} · v
                              {normalizeSemver(item.semver)}
                            </option>
                          ))}
                        </select>
                      </label>
                    )}
                    {detail && (
                      <details className="brief-compact" key={`${methodId}-${reference.exampleNumber}`}>
                        <summary>
                          <span>{external || example ? detailLabel : method?.task}</span>
                          <ChevronRight aria-hidden="true" />
                        </summary>
                        <div className="brief-detail">{detail}</div>
                      </details>
                    )}
                    <BriefOptions brief={brief} setBrief={setBrief} kind={method?.kind ?? options.kind} />
                  </div>
                </details>
              )}
            </fieldset>
          ) : screen === 'return' && checked ? (
            <ReturnWork initial={checked} onBack={() => setScreen('copied')} />
          ) : screen === 'copied' ? (
            <div className="brief-success" role="status">
              <span>
                <Check />
              </span>
              <h2>{t('brief.success')}</h2>
              <p>{t('brief.next')}</p>
              {brief.goal === 'draft' && (
                <>
                  <p>{t('brief.afterDraft')}</p>
                  <Button variant="outline" onClick={() => setScreen('return')}>
                    {t('return.title')}
                  </Button>
                </>
              )}
              <a className="brief-link" href="/connect" target="_blank" rel="noopener noreferrer">
                {t('creation.connect')}
                <ArrowUpRight />
              </a>
            </div>
          ) : (
            <div className="brief-review">
              <h2>{t('brief.review')}</h2>
              {checked && <CreditPreview preview={checked} />}
              <p role="status">{t(screen === 'manual' ? 'creation.copyFailed' : 'brief.instructionsHint')}</p>
              <Textarea
                aria-label={t('detail.acquire.request')}
                ref={output}
                readOnly
                value={instructions}
                onFocus={(event) => event.target.select()}
              />
            </div>
          )}
        </div>
        {screen !== 'return' && (
          <footer className="brief-footer">
            {(error || !ready) && (
              <p role="alert">
                {t(
                  error === 'review'
                    ? 'return.changed'
                    : error === 'stale'
                      ? 'brief.stale'
                      : error === 'failed'
                        ? 'brief.failed'
                        : 'brief.changed',
                )}
              </p>
            )}
            <div>
              {screen === 'edit' ? (
                <button
                  type="button"
                  className="brief-link"
                  disabled={!ready || busy || restricted}
                  onClick={() => void verify('preview')}
                >
                  {t('brief.preview')}
                  <ChevronRight />
                </button>
              ) : (
                <button
                  type="button"
                  className="brief-link"
                  disabled={busy}
                  onClick={() => {
                    setError(null)
                    setScreen('edit')
                  }}
                >
                  <ArrowLeft />
                  {t('brief.back')}
                </button>
              )}
              {screen === 'copied' ? (
                <DialogClose asChild>
                  <Button className="brief-submit">{t('brief.done')}</Button>
                </DialogClose>
              ) : restricted ? (
                <Button className="brief-submit" disabled={busy} onClick={() => void verify('retry')}>
                  <RefreshCw />
                  {t('common.retry')}
                </Button>
              ) : (
                <Button className="brief-submit" disabled={!ready || busy} onClick={() => void verify('copy')}>
                  {busy ? <Loader2 className="animate-spin" /> : <Copy />}
                  {t(busy ? 'brief.checked' : 'creation.copy')}
                </Button>
              )}
            </div>
            {screen !== 'copied' && (
              <div className="brief-footnote">
                <span>{t('brief.local')}</span>
                <a href="/connect" target="_blank" rel="noopener noreferrer">
                  {t('creation.connect')}
                </a>
              </div>
            )}
          </footer>
        )}
      </div>
    </div>
  )
}

type BriefInput = {
  brief: Brief
  setBrief: (value: Brief) => void
  kind: WorkKind | null
}

function BriefIdea({ brief, setBrief, kind, input }: BriefInput & { input?: string }) {
  const { t } = useI18n()
  const ideaKind = kind ?? 'doc'
  const suggestions = [t(`brief.idea.${ideaKind}.0`), t(`brief.idea.${ideaKind}.1`)]
  const suggestion = suggestions.indexOf(brief.changes)
  return (
    <div className="brief-idea">
      <div>
        <label htmlFor="brief-changes">{t('brief.changes')}</label>
        {(!brief.changes.trim() || suggestion !== -1) && (
          <button
            type="button"
            className="brief-link"
            onClick={() => setBrief({ ...brief, changes: suggestions[(suggestion + 1) % suggestions.length] })}
          >
            {suggestion === -1 ? <Sparkles /> : <Shuffle />}
            {t(suggestion === -1 ? 'brief.inspire' : 'brief.another')}
          </button>
        )}
      </div>
      <Textarea
        id="brief-changes"
        autoComplete="off"
        spellCheck={false}
        value={brief.changes}
        maxLength={briefLimit}
        placeholder={input ? t('brief.materialHint', { input }) : suggestions[0]}
        onChange={(event) => setBrief({ ...brief, changes: event.target.value })}
      />
      <div className="brief-helper">
        <span>{t('brief.intentHint')}</span>
        <span aria-label={t('brief.remaining', { count: brief.changes.length, limit: briefLimit })}>
          {brief.changes.length}/{briefLimit}
        </span>
      </div>
    </div>
  )
}

function BriefOptions({ brief, setBrief, kind }: BriefInput) {
  const { t } = useI18n()
  const choices = [...new Set([...keepOptions(kind), ...brief.keep])]
  return (
    <fieldset className="brief-keep">
      <legend>{t('brief.keep')}</legend>
      <div>
        {choices.map((item) => {
          const selected = brief.keep.includes(item)
          return (
            <button
              type="button"
              key={item}
              aria-pressed={selected}
              onClick={() =>
                setBrief({
                  ...brief,
                  keep: selected ? brief.keep.filter((x) => x !== item) : [...brief.keep, item],
                })
              }
            >
              {selected && <Check />}
              {t(`brief.keep.${item}`)}
            </button>
          )
        })}
      </div>
    </fieldset>
  )
}

function GoalPicker({ brief, setBrief }: Pick<BriefInput, 'brief' | 'setBrief'>) {
  const { t } = useI18n()
  return (
    <div className="brief-goal">
      <span>{t('brief.goal')}</span>
      <div role="group" aria-label={t('brief.goal')}>
        {(['draft', 'plan'] as const).map((goal) => (
          <button
            type="button"
            key={goal}
            aria-pressed={brief.goal === goal}
            onClick={() => setBrief({ ...brief, goal })}
          >
            {t(`brief.${goal}`)}
          </button>
        ))}
      </div>
    </div>
  )
}
