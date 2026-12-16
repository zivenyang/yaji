import { Camera, Check, Pencil, Upload } from 'lucide-react'
import { useState } from 'react'
import { ActionStatus } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogTrigger,
  DialogFooter,
} from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import type { UserProfile } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { useAction } from '@/lib/use-api'
import { artUrl, avatarStyles, bannerStyles, preparePhoto, type Exhibition, type ExhibitionEdit } from '@/lib/exhibition'
import { bannerSource, panorama } from '@/lib/creator-art'

export type ExhibitionProps = { person: UserProfile; data: Exhibition }

export function Portrait({ person, data, preview }: ExhibitionProps & { preview?: string }) {
  const variant = preview || data.avatar
  const image = variant.startsWith('data:image/jpeg;')
    ? variant
    : variant === 'custom'
      ? artUrl(person.id, 'avatar', data.revision)
      : null
  return (
    <span className="ex-portrait" data-style={image ? undefined : variant} aria-hidden="true">
      {image ? <img src={image} alt="" /> : Array.from(person.displayName)[0]}
    </span>
  )
}

export function ExhibitionEditor({ person, data, onSaved }: ExhibitionProps & { onSaved: () => void }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button className="ex-primary rounded-full">
          <Pencil />
          {t('exhibit.edit')}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[92dvh] overflow-auto rounded-2xl sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{t('exhibit.edit')}</DialogTitle>
          <DialogDescription>{t('exhibit.publicHint')}</DialogDescription>
        </DialogHeader>
        {open && (
          <EditForm
            person={person}
            data={data}
            close={(saved) => {
              setOpen(false)
              if (saved) onSaved()
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

function EditForm({ person, data, close }: ExhibitionProps & { close: (saved: boolean) => void }) {
  const { t } = useI18n()
  const action = useAction()
  const [edits, setEdits] = useState<ExhibitionEdit>({})
  const [processing, setProcessing] = useState(false)
  const [error, setError] = useState(false)
  const current = { ...data, ...edits }
  async function load(slot: 'avatar' | 'banner', file?: File) {
    if (!file) return
    setProcessing(true)
    setError(false)
    try {
      const image = await preparePhoto(file, slot === 'avatar')
      setEdits((prev) => ({ ...prev, [slot]: image }))
    } catch {
      setError(true)
    } finally {
      setProcessing(false)
    }
  }
  const banner = current.banner.startsWith('data:image/jpeg;') ? current.banner : bannerSource(person.id, current)
  return (
    <form
      className="grid min-w-0 gap-4"
      onSubmit={async (event) => {
        event.preventDefault()
        if (await action.run(() => api.editExhibition(edits))) close(true)
      }}
    >
      <div className="ex-edit-preview">
        <img src={banner} alt="" />
        <Portrait person={person} data={current} />
      </div>
      <fieldset disabled={processing || action.pending} className="grid gap-4">
        <div className="flex flex-wrap items-center gap-3">
          {avatarStyles.map((color) => (
            <button
              key={color}
              type="button"
              className="ex-color"
              data-style={color}
              aria-pressed={current.avatar === color}
              aria-label={t(`exhibit.${color}`)}
              onClick={() => setEdits({ ...edits, avatar: color })}
            >
              {current.avatar === color && <Check />}
            </button>
          ))}
          <label className="ex-file ml-auto">
            <Camera />
            {t('exhibit.changeAvatar')}
            <input
              type="file"
              accept="image/jpeg,image/webp,image/png"
              onChange={(event) => {
                void load('avatar', event.target.files?.[0])
                event.target.value = ''
              }}
            />
          </label>
        </div>
        <div className="grid grid-cols-4 gap-2">
          {bannerStyles.map((style) => (
            <button
              key={style}
              type="button"
              className="ex-scene"
              aria-label={t(`exhibit.${style}`)}
              aria-pressed={current.banner === style}
              onClick={() => setEdits({ ...edits, banner: style })}
            >
              <img alt="" src={panorama(style)} />
              <span>{t(`exhibit.${style}`)}</span>
            </button>
          ))}
        </div>
        <label className="ex-file w-fit">
          <Upload />
          {t('exhibit.changeBanner')}
          <input
            type="file"
            accept="image/jpeg,image/webp,image/png"
            onChange={(event) => {
              void load('banner', event.target.files?.[0])
              event.target.value = ''
            }}
          />
        </label>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {t('exhibit.invalidPhoto')}
          </p>
        )}
        <label className="grid gap-1.5 text-sm">
          <span>
            {t('exhibit.bio')} <span className="float-right text-muted-foreground">{current.bio.length} / 120</span>
          </span>
          <Textarea
            maxLength={120}
            value={current.bio}
            placeholder={t('exhibit.bioHint')}
            onChange={(event) => setEdits({ ...edits, bio: event.target.value })}
          />
        </label>
      </fieldset>
      <ActionStatus error={action.error} />
      <DialogFooter>
        <Button variant="ghost" type="button" onClick={() => close(false)}>
          {t('common.cancel')}
        </Button>
        <Button disabled={processing || action.pending || !Object.keys(edits).length} type="submit">
          {t('common.save')}
        </Button>
      </DialogFooter>
    </form>
  )
}
