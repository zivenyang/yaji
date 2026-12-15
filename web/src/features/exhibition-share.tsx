import { Copy, Download, Share2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogTrigger } from '@/components/ui/dialog'
import { useI18n } from '@/lib/i18n-context'
import { bannerSource } from '@/lib/creator-art'
import { coverSource } from '@/lib/cover'
import type { ExhibitionProps } from './exhibition-editor'
import type { Milestone } from '@/lib/exhibition'

export function ExhibitionShare({ person, data, milestone }: ExhibitionProps & { milestone?: Milestone }) {
  const [open, setOpen] = useState(false)
  const { t } = useI18n()
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button
          size={milestone ? 'sm' : 'default'}
          className={`rounded-full ${milestone ? '' : 'ex-share'}`}
          variant="secondary"
        >
          <Share2 />
          {t(milestone ? 'exhibit.shareAward' : 'exhibit.share')}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[92dvh] overflow-auto rounded-2xl">
        <DialogHeader>
          <DialogTitle>{t(milestone ? 'exhibit.shareAward' : 'exhibit.share')}</DialogTitle>
          <DialogDescription>{t(milestone ? 'exhibit.awardShareHint' : 'exhibit.shareHint')}</DialogDescription>
        </DialogHeader>
        {open && <Poster person={person} data={data} milestone={milestone} />}
      </DialogContent>
    </Dialog>
  )
}

function Poster({ person, data, milestone }: ExhibitionProps & { milestone?: Milestone }) {
  const { t } = useI18n()
  const [ready, setReady] = useState(false)
  const [copied, setCopied] = useState(false)
  const canvas = useRef<HTMLCanvasElement>(null)
  const link = new URL(`/users/${encodeURIComponent(person.id)}`, window.location.origin).href
  const title = milestone ? t(`milestone.${milestone}`) : person.displayName
  const subtitle = milestone ? person.displayName : data.bio || `@${person.username}`
  const pick = person.pick
  const banner = bannerSource(person.id, data)
  const brand = t('app.name')
  useEffect(() => {
    const ctx = canvas.current?.getContext('2d')
    if (!ctx) return
    let active = true
    setReady(false)
    const layer = async (src: string, x: number, y: number, w: number, h: number) => {
      const image = new Image()
      image.src = src
      try {
        await image.decode()
      } catch {
        return
      }
      if (!active) return
      const scale = Math.max(w / image.width, h / image.height)
      ctx.save()
      ctx.beginPath()
      ctx.roundRect(x, y, w, h, x ? 20 : 0)
      ctx.clip()
      ctx.drawImage(
        image,
        x + (w - image.width * scale) / 2,
        y + (h - image.height * scale) / 2,
        image.width * scale,
        image.height * scale,
      )
      ctx.restore()
    }
    async function draw(c: CanvasRenderingContext2D) {
      c.fillStyle = '#102b2a'
      c.fillRect(0, 0, 1200, 800)
      await layer(banner, 0, 0, 1200, 410)
      if (!active) return
      const fade = c.createLinearGradient(0, 225, 0, 411)
      fade.addColorStop(0, '#102b2a00')
      fade.addColorStop(1, '#102b2a')
      c.fillStyle = fade
      c.fillRect(0, 225, 1200, 186)
      c.fillStyle = '#bcf4df'
      c.font = 'bold 38px serif'
      c.fillText(brand, 65, 85)
      c.fillStyle = '#fff9eb'
      c.font = 'bold 64px system-ui'
      c.fillText(title, 65, 481, 1070)
      c.fillStyle = '#d4ede4'
      c.font = '34px system-ui'
      const width = pick && !milestone ? 725 : 1070
      let text = ''
      let line = 0
      for (const ch of subtitle.replace(/\s+/g, ' ')) {
        if (c.measureText(text + ch).width > width) {
          c.fillText(text + (line === 2 ? '…' : ''), 65, 552 + line * 50, width)
          text = ''
          line++
          if (line > 2) break
        }
        text += ch
      }
      if (text) c.fillText(text, 65, 552 + line * 50, width)
      if (pick && !milestone) await layer(coverSource({ ...pick, id: pick.workId }), 850, 505, 280, 160)
      if (!active) return
      c.fillStyle = '#96bdb1'
      c.font = '25px monospace'
      c.fillText(link, 65, 744, 1060)
      setReady(true)
    }
    void draw(ctx)
    return () => {
      active = false
    }
  }, [title, subtitle, banner, brand, link, pick, milestone])
  function save() {
    canvas.current?.toBlob((blob) => {
      if (!blob) return
      const a = document.createElement('a')
      a.download = `yaji-${person.username}-${milestone ?? 'gallery'}.png`
      a.href = URL.createObjectURL(blob)
      a.click()
      window.setTimeout(() => URL.revokeObjectURL(a.href), 1000)
    })
  }
  return (
    <div className="grid min-w-0 gap-4">
      <canvas ref={canvas} role="img" aria-label={title} width={1200} height={800} className="w-full rounded-xl" />
      <div className="flex gap-2">
        <input
          readOnly
          className="min-w-0 flex-1 rounded-lg bg-secondary px-3 text-xs"
          value={link}
          aria-label={t('exhibit.link')}
          onFocus={(e) => e.target.select()}
        />
        <Button
          variant="secondary"
          onClick={async (e) => {
            const field = e.currentTarget.previousElementSibling as HTMLInputElement
            try {
              await navigator.clipboard.writeText(link)
              setCopied(true)
            } catch {
              field.select()
            }
          }}
        >
          <Copy />
          {t(copied ? 'common.copied' : 'detail.share.action')}
        </Button>
      </div>
      <Button disabled={!ready} onClick={save}>
        <Download />
        {t('gallery.download')}
      </Button>
    </div>
  )
}
