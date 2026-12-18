import assert from 'node:assert/strict'
import test from 'node:test'
import {
  requiresPrereleaseConfirmation,
  shouldOfferEmptyVersionBookmark,
  shouldOfferReport,
  showsTopicsEntry,
  workActions,
} from '../src/lib/work-actions.ts'

test('report entry follows P2 visibility: archived works stay reportable, private/taken-down works do not', () => {
  assert.equal(shouldOfferReport({ state: 'active', visibility: 'public' }), true)
  assert.equal(shouldOfferReport({ state: 'archived', visibility: 'public' }), true)
  assert.equal(shouldOfferReport({ state: 'taken_down', visibility: 'public' }), false)
  assert.equal(shouldOfferReport({ state: 'active', visibility: 'private' }), false)
})

test('topics entry follows the public discussion settings without exposing internal issues', () => {
  assert.equal(showsTopicsEntry({ visibility: 'public', issues: { enabled: true, visibility: 'public', openCount: 0 } }), true)
  assert.equal(showsTopicsEntry({ visibility: 'public', issues: { enabled: false, visibility: 'internal', openCount: 0 } }), false)
  assert.equal(showsTopicsEntry({ visibility: 'public', issues: { enabled: true, visibility: 'internal', openCount: 0 } }), false)
  assert.equal(showsTopicsEntry({ visibility: 'private', issues: { enabled: true, visibility: 'public', openCount: 0 } }), false)
})

test('only a prerelease-only default page exposes the work-level bookmark action', () => {
  assert.equal(
    shouldOfferEmptyVersionBookmark({
      defaultVersionId: null,
      latestVersion: { id: 'v1', semver: '2.0.0-beta.1', prerelease: true },
    }),
    true,
  )
  assert.equal(
    shouldOfferEmptyVersionBookmark({
      defaultVersionId: 'ver_1',
      latestVersion: { id: 'ver_1', semver: '1.0.0', prerelease: false },
    }),
    false,
  )
  assert.equal(shouldOfferEmptyVersionBookmark({ defaultVersionId: null, latestVersion: null }), false)
})

test('pre-release packages require an explicit second confirmation before download', () => {
  assert.equal(requiresPrereleaseConfirmation({ prerelease: true }), true)
  assert.equal(requiresPrereleaseConfirmation({ prerelease: false }), false)
})

const work = {
  id: 'wk',
  title: '参考作品',
  owner: { id: 'author' },
  kind: 'skill',
  state: 'active',
  visibility: 'public',
  allowDownload: true,
  packageName: '@artist/work',
} as const
const version = {
  workId: work.id,
  id: 'v1',
  status: 'published' as const,
  files: ['one.md', 'two.md'].map((path) => ({ path, size: 5, sha256: '', contentType: 'text/markdown' })),
  showcase: {
    headline: 'example',
    examples: [
      { before: 'a', after: 'b' },
      { before: 'c', after: 'd' },
    ],
  },
}
const recipe = {
  workId: work.id,
  versionId: version.id,
  canReuse: true,
  canUse: false,
  picked: false,
  sources: [],
  examples: [],
  dependencies: { items: [], missingRequired: 0, missingOptional: 0 },
}

test('every kind uses the server decision for the same creative action, independently of acquisition', () => {
  for (const kind of ['site', 'doc', 'skill', 'plugin', 'mcp', 'bundle', 'prompt', null] as const) {
    const item = { ...work, kind }
    const actions = workActions(item, version, recipe)
    assert.equal(actions.reuse?.versionId, version.id)
    assert.equal(actions.acquire, kind === 'skill' || kind === 'plugin' || kind === 'mcp' ? kind : null)
    assert.equal(workActions(item, version, { ...recipe, canUse: true, canReuse: false }).reuse, null)
    assert.equal(workActions(item, version, null).reuse, null)
  }
})

test('a handoff pins either the selected example or the original manifest ordinal', () => {
  const actions = (file: string) => workActions(work, version, recipe, 'reader', file, 1)
  assert.equal(actions('').reuse?.exampleNumber, 2)
  assert.equal(actions('').reuse?.part, undefined)
  assert.equal(actions('two.md').reuse?.part, 2)
  assert.equal(actions('two.md').reuse?.exampleNumber, undefined)
  assert.equal(actions('missing.md').reuse, null)
  assert.equal(workActions(work, version, { ...recipe, versionId: 'v2' }).reuse, null)
  assert.equal(workActions(work, version, { ...recipe, workId: 'other' }).reuse, null)
})

test('only a signed-in visitor can recommend, only the author can pin', () => {
  const guest = workActions(work, version, recipe)
  const owner = workActions(work, version, recipe, 'author')
  const reader = workActions(work, version, recipe, 'reader')
  assert.ok(guest.share && !guest.recommend && !guest.representative)
  assert.ok(!owner.recommend && owner.representative && !owner.report)
  assert.ok(reader.recommend && !reader.representative && reader.report)
})

test('archived works can be shared but cannot start new recommendations or commissions', () => {
  const archived = { ...work, state: 'archived' as const }
  const actions = workActions(archived, version, recipe, 'reader')
  assert.ok(actions.share && actions.report && !actions.reuse && !actions.recommend)
  assert.equal(workActions(archived, version, recipe, 'author').representative, false)
  assert.equal(workActions(archived, version, { ...recipe, picked: true }, 'author').representative, true)
})

test('private, taken down, mismatched and withdrawn versions never offer public or distribution actions', () => {
  for (const actions of [
    workActions({ ...work, visibility: 'private' }, version, recipe, 'author'),
    workActions({ ...work, state: 'taken_down' }, version, recipe, 'reader'),
    workActions(work, { ...version, workId: 'another' }, recipe, 'reader'),
    workActions(work, { ...version, status: 'withdrawn' }, recipe, 'reader'),
  ]) {
    assert.ok(
      !actions.like &&
        !actions.share &&
        !actions.recommend &&
        !actions.representative &&
        !actions.download &&
        !actions.acquire &&
        !actions.reuse,
    )
  }
})

test('a declared external method can remain available when the inspiration cannot be downloaded', () => {
  const actions = workActions({ ...work, allowDownload: false }, version, recipe)
  assert.ok(actions.reuse && !actions.download && !actions.acquire)
})
