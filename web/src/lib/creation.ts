import type { CreationRecipe, GalleryEntry, ReuseReference, ShowcaseExample, WorkKind } from './api-types.ts'
import type { Translate } from './i18n.ts'

export type CreationTarget = {
  workId: string
  versionId: string
  title: string
  exampleNumber?: number
  part?: number
}
export type Method = { versionId: string; title: string; task?: string }
export type ReuseMethod = Required<Method> & { kind: WorkKind | null; semver: string; input: string; output: string }
export type ReuseOptions = GalleryEntry & {
  origin: string
  semver: string
  fileCount: number
  examples: ShowcaseExample[]
  methods: ReuseMethod[]
}

/** Links are attribution by default. Only declared, currently available methods
 * may be handed off. A fork or a runtime dependency is never a recipe. */
export function availableMethods(target: CreationTarget, recipe: CreationRecipe): Method[] {
  if (recipe.versionId !== target.versionId || recipe.workId !== target.workId) return []
  const methods = new Map<string, Method>()
  if (recipe.canUse && !recipe.dependencies.missingRequired) methods.set(target.versionId, target)
  for (const item of recipe.sources) {
    if (item.canUse && (item.kind === 'created_with' || item.kind === 'showcase_of')) methods.set(item.versionId, item)
  }
  return [...methods.values()]
}

const aspects = {
  site: ['palette', 'layout', 'interaction'],
  doc: ['structure', 'tone', 'length'],
  prompt: ['tone', 'format', 'length'],
  skill: ['workflow', 'structure', 'format'],
  plugin: ['palette', 'workflow', 'format'],
  mcp: ['workflow', 'format', 'detail'],
  bundle: ['structure', 'format', 'palette'],
} as const satisfies Record<WorkKind, readonly string[]>
export type Aspect = (typeof aspects)[WorkKind][number]
export type Brief = { goal: 'draft' | 'plan'; changes: string; keep: Aspect[] }
export const briefLimit = 500

export function keepOptions(kind: WorkKind | null): readonly Aspect[] {
  return kind && Object.hasOwn(aspects, kind) ? aspects[kind] : ['structure', 'tone', 'format']
}

export function sameReference(target: CreationTarget, options: ReuseOptions) {
  return target.workId === options.workId && target.versionId === options.versionId
}

function inRange(index: number, count: number) {
  return Number.isSafeInteger(index) && index > 0 && index <= count
}

export function hasReference({ part, exampleNumber }: CreationTarget, options: ReuseOptions) {
  if (part !== undefined) return exampleNumber === undefined && inRange(part, options.fileCount)
  return exampleNumber === undefined || inRange(exampleNumber, Math.min(4, options.examples.length))
}

// Never silently substitute another method when a selected source disappears.
export function canHandOff(target: CreationTarget, methodId: string, options: ReuseOptions) {
  return (
    sameReference(target, options) &&
    hasReference(target, options) &&
    options.methods.some((method) => method.versionId === methodId)
  )
}

// Build the request from an allowlist. Do not copy author text, paths, or examples.
export function creationPrompt(
  t: Translate,
  origin: string,
  target: CreationTarget,
  method: Method,
  brief: Brief,
): string {
  const { exampleNumber, part } = target
  if (exampleNumber !== undefined && !inRange(exampleNumber, 4)) throw new RangeError('exampleNumber')
  if (part !== undefined && (!inRange(part, Number.MAX_SAFE_INTEGER) || exampleNumber !== undefined))
    throw new RangeError('part')
  const changes = brief.changes.trim()
  if (changes.length > briefLimit) throw new RangeError('changes')
  const reuse: ReuseReference = {
    origin: new URL(origin).origin,
    workId: target.workId,
    versionId: target.versionId,
    methodVersionId: method.versionId,
    exampleNumber,
    part,
  }
  const request = {
    reuse,
    brief: {
      goal: brief.goal,
      keep: brief.keep.length ? [...new Set(brief.keep)] : undefined,
      changes: changes || undefined,
    },
  }
  const guidance = [
    t('creation.prompt'),
    exampleNumber && t('brief.exampleInstruction'),
    part && t('brief.partInstruction'),
    t(brief.goal === 'plan' ? 'brief.planInstruction' : 'brief.draftInstruction'),
    t('brief.boundary'),
    t('brief.returnInstruction'),
  ]
  return `${guidance.filter(Boolean).join('\n')}\n${JSON.stringify(request, null, 2)}`
}
