import type { WorkPatch } from './api-types.ts'
import { ApiError } from './api.ts'

/** 当前 P1 PATCH 只接受这些字段；旧字段一律 unknown_field，不做兼容或迁移。 */
const ALLOWED_WORK_PATCH_FIELDS = new Set<keyof WorkPatch>([
  'title', 'summary', 'tags', 'cover', 'allowFork', 'slug', 'kind', 'docSubtype',
  'issuesEnabled', 'issuesVisibility', 'allowDownload', 'showInstallCount', 'legalDefaults',
])

export function decodeWorkPatch(patch: Record<string, unknown>): WorkPatch {
  const unknown = Object.keys(patch).filter(key => !ALLOWED_WORK_PATCH_FIELDS.has(key as keyof WorkPatch))
  if (unknown.length) throw new ApiError(400, 'unknown_field', `unknown_field: ${unknown.join(', ')}`)
  return patch as WorkPatch
}
