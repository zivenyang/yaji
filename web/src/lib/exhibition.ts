import type { GalleryEntry } from './api-types.ts'

export const milestones = ['published', 'thanked', 'inspired', 'featured', 'creators_10', 'thanks_100'] as const
export type Milestone = (typeof milestones)[number]
export const avatarStyles = ['jade', 'apricot', 'indigo', 'rose'] as const
export const bannerStyles = ['pine', 'tide', 'dusk', 'night'] as const
export type Curation = { work: GalleryEntry; authorId: string; source?: GalleryEntry; note: string }
export type CurationState = { item?: Curation; sources: GalleryEntry[]; replaces?: boolean }
export type Connection = { id: string; name: string; reason: 'result' | 'source' | 'selection'; work: GalleryEntry }
export type Exhibition = {
  bio: string
  avatar: string
  banner: string
  revision: number
  displayed: Milestone[]
  milestones?: Milestone[]
  inspired: number
  curations: Curation[]
  connections: Connection[]
  unavailable?: string[]
}
export type ExhibitionEdit = Partial<Pick<Exhibition, 'avatar' | 'banner' | 'bio' | 'displayed'>>

export function artUrl(userId: string, slot: 'banner' | 'avatar', revision: number) {
  return `/api/users/${encodeURIComponent(userId)}/art/${slot}?v=${revision}`
}

// Resample locally, cropping from the centre. Never transmit the original file.
export async function preparePhoto(file: File, avatar: boolean) {
  if (!['image/jpeg', 'image/png', 'image/webp'].includes(file.type) || file.size > 10 * 1024 * 1024)
    throw new Error('image')
  const bitmap = await createImageBitmap(file)
  try {
    const canvas = document.createElement('canvas')
    canvas.width = avatar ? 400 : 1600
    canvas.height = avatar ? 400 : 560
    const ctx = canvas.getContext('2d')!
    const scale = Math.max(canvas.width / bitmap.width, canvas.height / bitmap.height)
    const w = bitmap.width * scale,
      h = bitmap.height * scale
    ctx.drawImage(bitmap, (canvas.width - w) / 2, (canvas.height - h) / 2, w, h)
    const photo = canvas.toDataURL('image/jpeg', 0.85)
    if (photo.length > 740000) throw new Error('size')
    return photo
  } finally {
    bitmap.close()
  }
}
