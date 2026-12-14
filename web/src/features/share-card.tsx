import { Download } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { coverSource } from '@/lib/cover'
import type { WorkCard, VersionView } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { normalizeSemver } from '@/lib/package-ref'

// The exported card contains only the public title, author, cover and fixed link.
// Neither the inputs to a showcase nor an access ticket belong in the image.
export function ShareCard({ work, version, link }: { work: WorkCard; version: VersionView; link: string }) {
  const { t } = useI18n()
  const canvas = useRef<HTMLCanvasElement>(null)
  const [ready, setReady] = useState(false)
  const { id, kind, cover, title: workTitle } = work
  const source = useMemo(() => ({ id, kind, cover, title: workTitle }), [id, kind, cover, workTitle])
  const title = version.showcase?.headline ?? work.title
  const author = `${work.owner.displayName}   ·   v${normalizeSemver(version.semver)}`
  useEffect(() => {
    const node = canvas.current
    if (!node) return
    let active = true
    setReady(false)
    async function draw(ctx: CanvasRenderingContext2D) {
      ctx.fillStyle = '#183f36'
      ctx.fillRect(0, 0, 1200, 800)
      // Use the same generated fallback as the gallery if a cover is unavailable.
      for (const fallback of source.cover?.startsWith('upload:') ? [false, true] : [false]) {
        const img = new Image()
        img.src = coverSource(source, fallback)
        try {
          await img.decode()
          if (!active) return
          const scale = Math.max(1200 / img.naturalWidth, 800 / img.naturalHeight)
          const width = img.naturalWidth * scale
          const height = img.naturalHeight * scale
          ctx.drawImage(img, (1200 - width) / 2, (800 - height) / 2, width, height)
          break
        } catch { if (!active) return }
      }
      if (!active) return
      const fade = ctx.createLinearGradient(0, 220, 0, 800)
      fade.addColorStop(0, 'rgba(13,37,32,0)')
      fade.addColorStop(.58, 'rgba(13,37,32,.85)')
      fade.addColorStop(1, '#0d2520')
      ctx.fillStyle = fade
      ctx.fillRect(0, 0, 1200, 800)
      ctx.fillStyle = '#fffdf3'
      ctx.font = 'bold 56px system-ui'
      const lines: string[] = []
      let line = ''
      for (const ch of title.replace(/\s+/g, ' ')) {
        if (ctx.measureText(line + ch).width > 1050) { lines.push(line); line = '' }
        line += ch
      }
      lines.push(line)
      for (const [i, text] of lines.slice(0, 2).entries()) {
        ctx.fillText(text + (i === 1 && lines.length > 2 ? '…' : ''), 65, 574 - (Math.min(lines.length, 2) - 1 - i) * 70, 1070)
      }
      ctx.font = '32px system-ui'
      ctx.fillText(author, 65, 650, 850)
      ctx.font = 'bold 38px serif'
      ctx.fillText(t('app.name'), 1025, 650, 116)
      ctx.fillStyle = '#d3e4d7'
      ctx.font = '22px monospace'
      ctx.fillText(link, 65, 744, 1070)
      setReady(true)
    }
    const ctx = node.getContext('2d')
    if (ctx) void draw(ctx)
    return () => { active = false }
  }, [author, link, source, t, title])

  function download() {
    canvas.current?.toBlob(blob => {
      if (!blob) return
      const a = document.createElement('a')
      a.download = `yaji-${version.id}.png`
      a.href = URL.createObjectURL(blob)
      a.click()
      window.setTimeout(() => URL.revokeObjectURL(a.href), 1000)
    })
  }
  return <div className="grid min-w-0 grid-cols-1 gap-2">
    <canvas ref={canvas} width={1200} height={800} className="w-full rounded-xl" aria-label={title} role="img" />
    <Button variant="outline" disabled={!ready} onClick={download}><Download aria-hidden="true" />{t('gallery.download')}</Button>
  </div>
}
