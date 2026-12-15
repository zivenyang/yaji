import assert from 'node:assert/strict'
import test from 'node:test'
import {
  availableMethods,
  briefLimit,
  canHandOff,
  creationPrompt,
  keepOptions,
  type ReuseOptions,
  type Brief,
} from '../src/lib/creation.ts'
import type { CreationRecipe, RelatedVersion } from '../src/lib/api-types.ts'
import { translate, type Translate } from '../src/lib/i18n.ts'

const target = { workId: 'wk_1', versionId: 'ver_1', title: 'never include text from a work' }
const source: RelatedVersion = {
  kind: 'created_with',
  workId: 'wk_2',
  versionId: 'ver_2',
  title: 'untrusted',
  semver: '1.0.0',
  author: 'A',
  packageName: '@a/b',
  canUse: true,
}
const recipe: CreationRecipe = {
  ...target,
  thanks: 0,
  picked: false,
  thanked: false,
  canUse: true,
  sources: [source],
  examples: [],
  dependencies: { items: [], missingRequired: 0, missingOptional: 0 },
}

test('a recipe offers only approved methods, without duplicates or stale versions', () => {
  assert.deepEqual(availableMethods(target, { ...recipe, versionId: 'ver_old' }), [])
  const sources: RelatedVersion[] = [
    source,
    { ...source, kind: 'showcase_of' },
    { ...source, kind: 'derived_from', versionId: 'ver_3' },
    { ...source, canUse: false, versionId: 'ver_4' },
    { ...source, kind: 'inspired_by', versionId: 'ver_5' },
  ]
  assert.deepEqual(
    availableMethods(target, { ...recipe, sources }).map((e) => e.versionId),
    ['ver_1', 'ver_2'],
  )
  assert.deepEqual(
    availableMethods(target, { ...recipe, sources: [], dependencies: { ...recipe.dependencies, missingRequired: 1 } }),
    [],
  )
})

const zh: Translate = (key, params) => translate('zh-CN', key, params)
const en: Translate = (key, params) => translate('en-US', key, params)
const empty: Brief = { goal: 'draft', changes: '   ', keep: [] }
const origin = 'https://example.org'
const pinned = { origin, workId: target.workId, versionId: target.versionId, methodVersionId: source.versionId }
const options: ReuseOptions = {
  origin,
  ...target,
  semver: '1.0.0',
  kind: 'site',
  author: 'never include author',
  cover: 'atlas',
  fileCount: 3,
  examples: [{ label: 'never include label', before: 'never include before', after: 'never include after' }],
  methods: [
    {
      ...source,
      kind: 'plugin',
      task: 'never include task',
      input: 'never include input',
      output: 'never include output',
    },
  ],
}
function payload(prompt: string) {
  return JSON.parse(prompt.slice(prompt.indexOf('{')))
}

test('a blank handoff asks for the goal and includes only the origin, fixed IDs and draft goal', () => {
  const prompt = creationPrompt(zh, origin + '/works/wk_1?preview=ticket#session', options, options.methods[0], empty)
  assert.doesNotMatch(prompt, /never include|untrusted|ticket|session/)
  assert.match(prompt, /请先问我/)
  assert.match(prompt, /creation.reuse/)
  assert.match(prompt, /不要上传 brief/)
  assert.deepEqual(payload(prompt), { reuse: pinned, brief: { goal: 'draft' } })
})

test('an example handoff keeps a one-based reference on the original version without quoting its content', () => {
  const prompt = creationPrompt(zh, origin, { ...options, exampleNumber: 1 }, options.methods[0], empty)
  assert.doesNotMatch(prompt, /never include|untrusted/)
  assert.match(prompt, /version.showcase.examples/)
  assert.deepEqual(payload(prompt), { reuse: { ...pinned, exampleNumber: 1 }, brief: { goal: 'draft' } })
})

test('only explicit user selections and notes are serialized, preserving quotes, line breaks and Unicode', () => {
  const changes = '给小朋友做一张“夏夜”明信片 🌙\n加上 "晚安" 和一颗星。'
  const prompt = creationPrompt(zh, origin, target, source, {
    ...empty,
    keep: ['palette', 'interaction', 'palette'],
    changes: `  ${changes}  `,
  })
  assert.deepEqual(payload(prompt), {
    reuse: pinned,
    brief: { goal: 'draft', keep: ['palette', 'interaction'], changes },
  })
  assert.match(prompt, /不安装、不上传、不发布/)
  assert.doesNotMatch(prompt, /never include|untrusted/)
})

test('the English plan requests two ideas and references a file by its manifest position only', () => {
  const file = { ...target, part: 3, path: 'example/notes.md', text: 'not my text' }
  const prompt = creationPrompt(en, origin, file, source, {
    goal: 'plan',
    keep: ['format'],
    changes: 'For a class trip',
  })
  assert.match(prompt, /two distinct approaches/)
  assert.match(prompt, /wait for my choice before creating any files/)
  assert.match(prompt, /version.files/)
  assert.doesNotMatch(prompt, /notes.md|not my text|exampleNumber|untrusted|local draft/)
  assert.deepEqual(payload(prompt), {
    reuse: { ...pinned, part: 3 },
    brief: { goal: 'plan', keep: ['format'], changes: 'For a class trip' },
  })
})

test('rechecking membership never substitutes another method, version, file or example', () => {
  const can = (current: ReuseOptions) => canHandOff(target, source.versionId, current)
  assert.ok(can(options))
  assert.equal(can({ ...options, methods: [] }), false)
  assert.equal(can({ ...options, methods: [{ ...options.methods[0], versionId: 'other' }] }), false)
  assert.equal(can({ ...options, workId: 'other' }), false)
  assert.equal(can({ ...options, versionId: 'other' }), false)
  assert.ok(canHandOff({ ...target, part: 3 }, source.versionId, options))
  assert.ok(canHandOff({ ...target, exampleNumber: 1 }, source.versionId, options))
  for (const ref of [
    { part: 4 },
    { part: 1.5 },
    { part: 0 },
    { exampleNumber: 2 },
    { exampleNumber: 0 },
    { exampleNumber: 1, part: 1 },
  ]) {
    assert.equal(canHandOff({ ...target, ...ref }, source.versionId, options), false)
  }
})

test('invalid ordinals and overlong input are rejected, never silently rewritten', () => {
  for (const ref of [
    { exampleNumber: 5 },
    { exampleNumber: -1 },
    { exampleNumber: 1.5 },
    { part: -1 },
    { part: 1, exampleNumber: 1 },
  ]) {
    assert.throws(() => creationPrompt(zh, origin, { ...target, ...ref }, source, empty), RangeError)
  }
  const max = '好'.repeat(briefLimit)
  assert.equal(payload(creationPrompt(zh, origin, target, source, { ...empty, changes: max })).brief.changes, max)
  assert.throws(() => creationPrompt(zh, origin, target, source, { ...empty, changes: max + '!' }), RangeError)
})

test('suggestions suit the chosen method, including a fallback for unclassified works', () => {
  assert.deepEqual(keepOptions('site'), ['palette', 'layout', 'interaction'])
  assert.deepEqual(keepOptions('plugin'), ['palette', 'workflow', 'format'])
  assert.ok(keepOptions(null).includes('structure'))
})
