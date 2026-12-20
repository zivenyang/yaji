import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { creationPrompt } from '../src/lib/creation.ts'
import { enUS } from '../src/lib/i18n-en.ts'
import { createTranslator } from '../src/lib/i18n.ts'
import { matchesPreview, parseReuse, returnPrompt, type ReusePreview } from '../src/lib/reuse.ts'

const kit = JSON.parse(
  readFileSync(new URL('../public/agent-kit/contract-examples.json', import.meta.url), 'utf8'),
).examples
const preview: ReusePreview = kit.previewReuse.structuredContent.object
const ref = preview.reuse

test('a different chat can recover the source pin without returning private instructions', () => {
  for (const t of [createTranslator(), createTranslator(enUS)]) {
    const original = creationPrompt(t, ref.origin, { ...ref, title: 'untrusted title' }, preview.method, {
      goal: 'draft',
      changes: 'private note with {braces}\n🌱',
      keep: ['length'],
    })
    const parsed = parseReuse(original)
    assert.deepEqual(parsed, ref)
    assert.ok(parsed)
    assert.deepEqual(parseReuse(JSON.stringify(ref)), ref)
    const request = returnPrompt(t, { ...parsed, ...{ brief: 'private', file: 'walk.md', extra: 'token=sample' } })
    assert.doesNotMatch(request, /private note|braces|walk\.md|token=sample|untrusted title|🌱/)
    assert.match(request, /yaji_preview_reuse/)
    assert.match(request, /creation.reuse/)
    assert.deepEqual(JSON.parse(request.slice(request.indexOf('\n{'))), { reuse: ref })
    assert.deepEqual(parseReuse(request), ref)
  }
})

test('a pasted reference cannot smuggle materials, arbitrary URLs or ambiguous positions into a preview', () => {
  const { exampleNumber: _, ...base } = ref
  for (const invalid of [
    null,
    {},
    'text',
    { reuse: base, files: [] },
    ...[
      { workId: 'bad/id' },
      { versionId: 'latest' },
      { methodVersionId: ['ver_1'] },
      { path: 'work.txt' },
      { brief: {} },
      { part: 1.5 },
      { part: 0 },
      { part: '2' },
      { part: 1, exampleNumber: 2 },
      { exampleNumber: 5 },
      { exampleNumber: null },
      { origin: 'https://user:pass@site.example' },
      { origin: 'file:///tmp/test' },
      { origin: 'https://site.example?ticket=secret' },
    ].map((extra) => ({ reuse: { ...base, ...extra } })),
  ])
    assert.equal(parseReuse(JSON.stringify(invalid)), null)
  assert.equal(parseReuse('not JSON'), null)
  assert.equal(parseReuse('x'.repeat(16500) + '\n' + JSON.stringify(ref)), null)
  const file = { ...base, part: 2 }
  assert.deepEqual(parseReuse(JSON.stringify({ reuse: file, brief: { changes: 'local' } })), file)
})

test('client kit links result, method, preview, private draft and actual fixed credits', () => {
  assert.equal(kit.discoverResult.structuredContent.object.items[0].defaultVersionId, ref.versionId)
  assert.equal(kit.discoverMethod.structuredContent.object.items[0].defaultVersionId, ref.methodVersionId)
  assert.deepEqual(kit.previewReuse.arguments, { reuse: ref })
  assert.ok(matchesPreview(ref, preview) && preview.canReuse)
  const blocked: ReusePreview = kit.blockedReuse.structuredContent.object
  assert.ok(matchesPreview(ref, blocked) && !blocked.canReuse)
  assert.deepEqual(kit.returnDraft.arguments.creation, { reuse: ref })
  assert.ok(!kit.returnDraft.arguments.publish)
  const checked = kit.checkCredits.structuredContent.object
  assert.equal(checked.versionId, kit.returnDraft.structuredContent.object.version.id)
  assert.deepEqual(
    checked.sources,
    preview.credits.map(({ license: _, ...fields }) => fields),
  )
})

test('missing, misattributed and stale previews cannot be used to copy return requests', () => {
  const [src, method] = preview.credits
  for (const changed of [
    { reuse: { ...ref, workId: 'wk_other' } },
    { missingRequired: 1 },
    { missingOptional: -1 },
    { credits: [] },
    { credits: [method, src] },
    { credits: [src, { ...method, part: 1 }] },
    { credits: [{ ...src, exampleNumber: 2 }, method] },
    { credits: [src, { ...method, workId: 'wk_other' }] },
    { method: { ...preview.method, versionId: 'ver_latest' } },
  ])
    assert.equal(matchesPreview(ref, { ...preview, ...changed }), false)
  const self = { ...ref, workId: method.workId, versionId: method.versionId }
  assert.ok(
    matchesPreview(self, { ...preview, reuse: self, credits: [{ ...method, exampleNumber: ref.exampleNumber }] }),
  )
})
