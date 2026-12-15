import { Copy, Download, Loader2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { useApiQuery } from '@/lib/use-api'
import { coverSource } from '@/lib/cover'
import { creationMoment, momentLink, type CreationMoment } from '@/lib/creation-moment'
import type { NotificationListResponse } from '@/lib/api-types'
import type { Translate } from '@/lib/i18n'

async function printCover(ctx: CanvasRenderingContext2D, work: CreationMoment['result'], x: number) {
  const card = { ...work, id: work.workId }
  const art = new Image()
  art.src = coverSource(card)
  try {
    await art.decode()
  } catch {
    art.src = coverSource(card, true)
    await art.decode()
  }
  const w = 527,
    h = 420,
    y = 202
  const scale = Math.max(w / art.naturalWidth, h / art.naturalHeight)
  ctx.save()
  ctx.beginPath()
  ctx.roundRect(x, y, w, h, 23)
  ctx.clip()
  ctx.drawImage(
    art,
    x + (w - art.naturalWidth * scale) / 2,
    y + (h - art.naturalHeight * scale) / 2,
    art.naturalWidth * scale,
    art.naturalHeight * scale,
  )
  ctx.restore()
}

function fit(ctx: CanvasRenderingContext2D, value: string, width: number) {
  let text = ''
  for (const c of value.replace(/\s+/g, ' ')) {
    if (ctx.measureText(text + c).width > width - ctx.measureText('…').width) return text + '…'
    text += c
  }
  return text
}

async function draw(moment: CreationMoment, t: Translate) {
  const node = document.createElement('canvas')
  node.width = 1200
  node.height = 940
  const c = node.getContext('2d')!
  c.fillStyle = '#faf5e9'
  c.fillRect(0, 0, node.width, node.height)
  const ink = '#123e35'
  c.fillStyle = ink
  c.font = '600 33px serif'
  c.fillText(t('app.name'), 58, 83)
  c.fillStyle = '#6b786d'
  c.font = '500 23px system-ui'
  c.textAlign = 'right'
  c.fillText(t('impact.title'), 1142, 81)
  c.textAlign = 'left'
  c.fillStyle = ink
  c.font = 'bold 61px "Songti SC",Georgia,serif'
  c.fillText(t(moment.type === 'creator_featured' ? 'moment.selected' : 'moment.first'), 58, 158, 1084)
  await Promise.all([printCover(c, moment.source, 58), printCover(c, moment.result, 615)])
  // The small centre seal joins the two prints without covering their titles.
  c.save()
  c.translate(600, 412)
  c.fillStyle = '#faf5e9'
  c.beginPath()
  c.arc(0, 0, 48, 0, Math.PI * 2)
  c.fill()
  c.strokeStyle = ink
  c.lineWidth = 4
  c.lineCap = 'round'
  c.lineJoin = 'round'
  c.beginPath()
  c.moveTo(-19, 0)
  c.lineTo(19, 0)
  c.moveTo(4, -15)
  c.lineTo(19, 0)
  c.lineTo(4, 15)
  c.stroke()
  c.restore()
  for (const [index, work] of [moment.source, moment.result].entries()) {
    const x = index ? 615 : 58
    c.fillStyle = '#647568'
    c.font = '500 26px system-ui'
    c.fillText(t(index ? 'moment.result' : 'moment.source'), x, 682)
    c.fillStyle = ink
    c.font = 'bold 40px system-ui'
    c.fillText(fit(c, work.title, 520), x, 749)
    c.font = '500 29px system-ui'
    c.fillText(fit(c, work.author, 520), x, 799)
  }
  c.fillStyle = '#c4cbbb'
  c.fillRect(58, 844, 1084, 2)
  c.fillStyle = ink
  c.font = '500 22px monospace'
  c.fillText(momentLink(moment, window.location.origin), 58, 901, 1084)
  return node
}

type Props = { id: string; read: (signal: AbortSignal) => Promise<NotificationListResponse> }
export default function MomentCard({ id, read }: Props) {
  const { user } = useAuth()
  const { t } = useI18n()
  const canvas = useRef<HTMLCanvasElement>(null)
  const field = useRef<HTMLInputElement>(null)
  const request = useRef<AbortController | null>(null)
  const [state, setState] = useState<'idle' | 'checking' | 'copied' | 'manual' | 'failed' | 'stale'>('idle')
  useEffect(() => () => request.current?.abort(), [])
  async function check(signal: AbortSignal) {
    const item = (await read(signal)).items.find((n) => n.id === id)
    return item && user ? creationMoment(item, user.id) : null
  }
  const query = useApiQuery(['moment', id, user?.id], check)
  const moment = query.data
  const [ready, setReady] = useState(false)
  useEffect(() => {
    if (!moment) return
    let active = true
    setReady(false)
    draw(moment, t)
      .then((node) => {
        if (!active || !canvas.current) return
        canvas.current.getContext('2d')!.drawImage(node, 0, 0)
        setReady(true)
      })
      .catch(() => {
        if (active) setState('failed')
      })
    return () => {
      active = false
    }
  }, [moment, t])
  useEffect(() => {
    if (state === 'manual') field.current?.select()
  }, [state])
  const link = moment ? momentLink(moment, window.location.origin) : ''
  async function share(mode: 'copy' | 'save') {
    if (!moment || !ready || state === 'checking') return
    const controller = new AbortController()
    request.current = controller
    setState('checking')
    try {
      const fresh = await check(controller.signal)
      if (controller.signal.aborted) return
      if (!fresh || JSON.stringify(fresh) !== JSON.stringify(moment)) {
        setState('stale')
        return
      }
      if (mode === 'copy') {
        try {
          await navigator.clipboard.writeText(link)
          setState('copied')
        } catch {
          setState('manual')
        }
      } else {
        const blob = await new Promise<Blob | null>((resolve) => canvas.current!.toBlob(resolve))
        if (controller.signal.aborted) return
        if (!blob) throw Error('export')
        const a = document.createElement('a')
        a.href = URL.createObjectURL(blob)
        a.download = `yaji-${moment.result.versionId}.png`
        a.click()
        setTimeout(() => URL.revokeObjectURL(a.href), 1000)
        setState('idle')
      }
    } catch {
      if (!controller.signal.aborted) setState('failed')
    }
  }
  const busy = state === 'checking' || !ready
  return (
    <DialogContent className="moment-dialog">
      <DialogTitle>{t('moment.share')}</DialogTitle>
      <DialogDescription>{t('moment.hint')}</DialogDescription>
      {query.loading ? (
        <div className="moment-loading">
          <Loader2 className="animate-spin" aria-label={t('common.loading')} />
        </div>
      ) : query.error || !moment || state === 'stale' || state === 'failed' ? (
        <div className="moment-loading" role="alert">
          <p>{t(!query.error && (!moment || state === 'stale') ? 'moment.gone' : 'moment.error')}</p>
          <Button
            variant="secondary"
            onClick={() => {
              setState('idle')
              query.reload()
            }}
          >
            {t('common.retry')}
          </Button>
        </div>
      ) : (
        <>
          <canvas
            width={1200}
            height={940}
            ref={canvas}
            className="rounded-xl w-full"
            role="img"
            aria-label={`${moment.source.title} → ${moment.result.title}`}
          />
          <div className="flex gap-2">
            <Button
              variant="secondary"
              className="rounded-full flex-1"
              disabled={busy}
              onClick={() => void share('copy')}
            >
              <Copy />
              {t(state === 'copied' ? 'common.copied' : 'moment.copy')}
            </Button>
            <Button className="rounded-full flex-1" disabled={busy} onClick={() => void share('save')}>
              <Download />
              {t('gallery.download')}
            </Button>
          </div>
          <div className={state === 'manual' ? 'grid gap-1 text-sm' : 'hidden'}>
            <label htmlFor="moment-url">{t('common.copyFailed')}</label>
            <input id="moment-url" ref={field} readOnly value={link} onFocus={(e) => e.target.select()} />
          </div>
        </>
      )}
    </DialogContent>
  )
}
