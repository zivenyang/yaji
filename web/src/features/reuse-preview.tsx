import { ArrowLeft, ArrowUpRight, Check, Copy, Loader2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { api, isApiError } from '@/lib/api'
import type { ReuseReference } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { licenseSummary, workEnvironmentLabel } from '@/lib/labels'
import { normalizeSemver } from '@/lib/package-ref'
import { matchesPreview, parseReuse, returnPrompt, type ReusePreview } from '@/lib/reuse'

export function CreditPreview({ preview }: { preview: ReusePreview }) {
  const { t } = useI18n()
  return (
    <section className="reuse-credits" aria-label={t('return.credits')}>
      <h3>{t('return.credits')}</h3>
      {preview.credits.map((credit) => (
        <div key={credit.versionId}>
          <span>{t(credit.kind === 'created_with' ? 'credits.method' : 'creation.inspired_by')}</span>
          <div>
            <Link
              to="/works/$workId"
              params={{ workId: credit.workId }}
              search={{ version: credit.versionId, example: credit.exampleNumber, part: credit.part }}
              target="_blank"
              rel="noopener noreferrer"
            >
              {credit.title} · v{normalizeSemver(credit.semver)}
              {credit.exampleNumber
                ? ' · ' + t('brief.example', { index: credit.exampleNumber })
                : credit.part
                  ? ' · ' + t('brief.part', { index: credit.part })
                  : null}
              <ArrowUpRight aria-hidden="true" />
            </Link>
            <p>
              <bdi>{credit.author}</bdi> · {licenseSummary(t, credit.license)}
            </p>
          </div>
        </div>
      ))}
      <p>
        {workEnvironmentLabel(t, preview.method.environment)} · {t('return.license')}
      </p>
      {preview.missingOptional > 0 && <p>{t('creation.missingOptional', { count: preview.missingOptional })}</p>}
      {preview.missingRequired > 0 && <p role="alert">{t('creation.missing', { count: preview.missingRequired })}</p>}
    </section>
  )
}

export function ReturnWork({ onBack, initial }: { onBack: () => void; initial?: ReusePreview }) {
  const { t } = useI18n()
  const [paste, setPaste] = useState('')
  const [preview, setPreview] = useState<ReusePreview>()
  const [state, setState] = useState<
    'idle' | 'invalid' | 'failed' | 'stale' | 'changed' | 'manual' | 'copied' | 'busy'
  >('idle')
  const request = useRef<AbortController | null>(null)
  useEffect(() => () => request.current?.abort(), [])
  const busy = state === 'busy'

  async function check(ref: ReuseReference | null, copy = false) {
    if (busy) return
    if (!ref) return setState('invalid')
    const controller = new AbortController()
    request.current = controller
    setState('busy')
    try {
      const fresh = await api.previewReuse(ref, controller.signal)
      if (controller.signal.aborted) return
      if (!matchesPreview(ref, fresh)) {
        setPreview(undefined)
        setState('stale')
        return
      }
      setPaste('')
      setPreview(fresh)
      if (!copy || !fresh.canReuse) return setState('idle')
      if (JSON.stringify(preview) !== JSON.stringify(fresh)) return setState('changed')
      try {
        await navigator.clipboard.writeText(returnPrompt(t, ref))
        if (!controller.signal.aborted) setState('copied')
      } catch {
        if (!controller.signal.aborted) setState('manual')
      }
    } catch (err) {
      if (controller.signal.aborted) return
      if (isApiError(err) && [400, 401, 403, 404].includes(err.status)) {
        setPreview(undefined)
        setState('stale')
      } else setState('failed')
    }
  }

  // A preview from the previous screen may have gone stale while the draft
  // was being prepared. Re-resolve the fixed pins before showing copy controls.
  useEffect(() => {
    if (initial) void check(initial.reuse)
  }, [initial])

  return (
    <div className="grid min-w-0 gap-4 text-sm">
      {preview ? (
        <>
          <CreditPreview preview={preview} />
          {preview.canReuse && <p className="text-muted-foreground">{t('return.scope')}</p>}
          {state === 'manual' && (
            <Textarea
              aria-label={t('detail.acquire.request')}
              readOnly
              rows={6}
              autoFocus
              onFocus={(event) => event.target.select()}
              value={returnPrompt(t, preview.reuse)}
            />
          )}
          {state === 'copied' && <p role="status">{t('return.copied')}</p>}
        </>
      ) : (
        <label className="grid gap-2">
          {t('return.paste')}
          <Textarea
            value={paste}
            rows={5}
            autoComplete="off"
            spellCheck={false}
            placeholder={t('return.placeholder')}
            onChange={(event) => {
              setPaste(event.target.value)
              setState('idle')
            }}
            disabled={busy}
          />
          <span className="text-xs text-muted-foreground">{t('return.local')}</span>
        </label>
      )}
      {(state === 'invalid' || state === 'failed' || state === 'stale' || state === 'changed') && (
        <p role="alert" className="text-destructive">
          {t(`return.${state}`)}
        </p>
      )}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          disabled={busy}
          className="brief-link"
          onClick={() => {
            if (!initial && preview) {
              setPreview(undefined)
              setState('idle')
            } else onBack()
          }}
        >
          <ArrowLeft />
          {t('return.back')}
        </button>
        <Button
          disabled={busy || (!preview && !paste.trim())}
          onClick={() => void check(preview?.reuse ?? parseReuse(paste), preview?.canReuse)}
        >
          {busy ? <Loader2 className="animate-spin" /> : state === 'copied' ? <Check /> : preview?.canReuse && <Copy />}
          {t(busy ? 'brief.checked' : !preview ? 'return.check' : preview.canReuse ? 'return.copy' : 'common.retry')}
        </Button>
      </div>
    </div>
  )
}
