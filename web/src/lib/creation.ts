import type { CreationRecipe } from './api-types.ts'
import type { Translate } from './i18n.ts'

export type CreationTarget = { workId: string; versionId: string; title: string; exampleNumber?: number }
export type Method = { versionId: string; title: string; task?: string }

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

// Do not copy third-party text, examples, user materials or temporary URLs into the request.
export function creationPrompt(t: Translate, origin: string, target: CreationTarget, method: Method): string {
  const request = { origin, workId: target.workId, versionId: target.versionId, methodVersionId: method.versionId, exampleNumber: target.exampleNumber }
  return `${t('creation.prompt')}\n${JSON.stringify(request, null, 2)}`
}
