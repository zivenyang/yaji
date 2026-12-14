import assert from 'node:assert/strict'
import test from 'node:test'
import { availableMethods, creationPrompt } from '../src/lib/creation.ts'
import type { CreationRecipe, RelatedVersion } from '../src/lib/api-types.ts'
import { translate } from '../src/lib/i18n.ts'

const target = { workId: 'wk_1', versionId: 'ver_1', title: 'never include text from a work' }
const source: RelatedVersion = { kind: 'created_with', workId: 'wk_2', versionId: 'ver_2', title: 'untrusted', semver: '1.0.0', author: 'A', packageName: '@a/b', canUse: true }
const recipe: CreationRecipe = { ...target, thanks: 0, picked: false, thanked: false, canUse: true, sources: [source], examples: [], dependencies: { items: [], missingRequired: 0, missingOptional: 0 } }

test('a recipe offers only approved methods, without duplicates or stale versions', () => {
  assert.deepEqual(availableMethods(target, { ...recipe, versionId: 'ver_old' }), [])
  const sources: RelatedVersion[] = [source, { ...source, kind: 'showcase_of' }, { ...source, kind: 'derived_from', versionId: 'ver_3' }, { ...source, canUse: false, versionId: 'ver_4' }]
  assert.deepEqual(availableMethods(target, { ...recipe, sources }).map(e => e.versionId), ['ver_1', 'ver_2'])
  assert.deepEqual(availableMethods(target, { ...recipe, sources: [], dependencies: { ...recipe.dependencies, missingRequired: 1 } }), [])
})

test('handoff keeps only the instance and immutable identifiers', () => {
  const prompt = creationPrompt((key, params) => translate('zh-CN', key, params), 'https://example.org', target, source)
  assert.ok(!prompt.includes(source.title) && !prompt.includes(target.title))
  assert.deepEqual(JSON.parse(prompt.slice(prompt.indexOf('{'))), { origin: 'https://example.org', workId: 'wk_1', versionId: 'ver_1', methodVersionId: 'ver_2' })
})

test('an example handoff sends its position on the target version, never the example text', () => {
  const prompt = creationPrompt((key, params) => translate('zh-CN', key, params), 'https://example.org', { ...target, exampleNumber: 3 }, source)
  assert.deepEqual(JSON.parse(prompt.slice(prompt.indexOf('{'))), { origin: 'https://example.org', workId: 'wk_1', versionId: 'ver_1', methodVersionId: 'ver_2', exampleNumber: 3 })
})
