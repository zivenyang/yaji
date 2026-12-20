import type { LicenseKind, ReuseReference, WorkEnvironment } from './api-types.ts'
import type { Translate } from './i18n.ts'

export type ReuseLicense = { kind: LicenseKind; id?: string; name?: string }
export type ReusePreview = {
  reuse: ReuseReference
  credits: {
    kind: 'created_with' | 'inspired_by'
    workId: string
    versionId: string
    title: string
    semver: string
    author: string
    authorId: string
    license: ReuseLicense
    exampleNumber?: number
    exampleLabel?: string
    part?: number
  }[]
  method: {
    workId: string
    versionId: string
    title: string
    semver: string
    task: string
    input: string
    output: string
    environment: WorkEnvironment
    license: ReuseLicense
  }
  missingRequired: number
  missingOptional: number
  canReuse: boolean
}

// Accept the original handoff or just the pin. Never forward pasted text,
// prompts or an author's metadata, even inside a nominally valid object.
export function parseReuse(text: string): ReuseReference | null {
  if (text.length > 16384) return null
  const raw = text.trim()
  const start = raw.startsWith('{') ? 0 : raw.indexOf('\n{')
  if (start < 0) return null
  try {
    const data = JSON.parse(raw.slice(start))
    if (data.reuse && Object.keys(data).some((key) => key !== 'reuse' && key !== 'brief')) return null
    const obj = data.reuse ?? data
    const keys = ['origin', 'workId', 'versionId', 'methodVersionId', 'exampleNumber', 'part']
    if (Object.keys(obj).some((k) => !keys.includes(k))) return null
    const { origin, workId, versionId, methodVersionId, exampleNumber, part } = obj
    if (!keys.slice(0, 4).every((k) => typeof obj[k] === 'string')) return null
    const url = new URL(origin)
    if (!['https:', 'http:'].includes(url.protocol) || url.origin !== origin) return null
    const version = /^ver_[a-zA-Z0-9_-]{1,100}$/
    if (!/^wk_[a-zA-Z0-9_-]{1,100}$/.test(workId) || !version.test(versionId) || !version.test(methodVersionId))
      return null
    if (
      exampleNumber !== undefined &&
      (part !== undefined || !Number.isSafeInteger(exampleNumber) || exampleNumber < 1 || exampleNumber > 4)
    )
      return null
    if (part !== undefined && (!Number.isSafeInteger(part) || part < 1)) return null
    return pin({ origin, workId, versionId, methodVersionId, part, exampleNumber })
  } catch {
    return null
  }
}

function pin({ origin, workId, versionId, methodVersionId, exampleNumber, part }: ReuseReference): ReuseReference {
  return {
    origin,
    workId,
    versionId,
    methodVersionId,
    ...(exampleNumber !== undefined && { exampleNumber }),
    ...(part !== undefined && { part }),
  }
}

// A successful response can still describe another choice, or a method whose
// required dependencies are currently unavailable. No fallback to the default.
export function matchesPreview(ref: ReuseReference, result: ReusePreview): boolean {
  if (!result?.reuse || JSON.stringify(pin(ref)) !== JSON.stringify(pin(result.reuse))) return false
  if (
    !Array.isArray(result.credits) ||
    !result.credits.every((c) => c?.title && c.authorId && c.semver && c.license?.kind)
  )
    return false
  const [source, method] = result.credits
  const self = ref.versionId === ref.methodVersionId
  return (
    result.method?.versionId === ref.methodVersionId &&
    !!result.method.workId &&
    ['client', 'intranet', 'offline'].includes(result.method.environment) &&
    result.credits?.length === (self ? 1 : 2) &&
    source.workId === ref.workId &&
    source.versionId === ref.versionId &&
    source.exampleNumber === ref.exampleNumber &&
    source.part === ref.part &&
    source.kind === (self ? 'created_with' : 'inspired_by') &&
    (self ||
      (method.kind === 'created_with' &&
        method.versionId === ref.methodVersionId &&
        method.exampleNumber === undefined &&
        method.part === undefined)) &&
    (self ? source : method).workId === result.method.workId &&
    [result.missingRequired, result.missingOptional].every((n) => Number.isSafeInteger(n) && n >= 0) &&
    result.canReuse === (result.missingRequired === 0)
  )
}

export function returnPrompt(t: Translate, ref: ReuseReference): string {
  return t('return.instructions') + '\n' + JSON.stringify({ reuse: pin(ref) }, null, 2)
}
