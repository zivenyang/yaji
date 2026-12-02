import assert from 'node:assert/strict'
import test from 'node:test'
import {
  requiresPrereleaseConfirmation,
  shouldOfferEmptyVersionBookmark,
  shouldOfferReport,
  showsIssuesEntry,
} from '../src/lib/work-actions.ts'

test('report entry follows P2 visibility: archived works stay reportable, private/taken-down works do not', () => {
  assert.equal(shouldOfferReport({ state: 'active', visibility: 'public' }), true)
  assert.equal(shouldOfferReport({ state: 'archived', visibility: 'public' }), true)
  assert.equal(shouldOfferReport({ state: 'taken_down', visibility: 'public' }), false)
  assert.equal(shouldOfferReport({ state: 'active', visibility: 'private' }), false)
})

test('issues entry is shown only when the work enables issues', () => {
  assert.equal(showsIssuesEntry({ issues: { enabled: true, visibility: 'public', openCount: 0 } }), true)
  assert.equal(showsIssuesEntry({ issues: { enabled: false, visibility: 'internal', openCount: 0 } }), false)
})

test('only a prerelease-only default page exposes the work-level bookmark action', () => {
  assert.equal(shouldOfferEmptyVersionBookmark({ defaultVersionId: null, latestVersion: { id: 'v1', semver: '2.0.0-beta.1', prerelease: true } }), true)
  assert.equal(shouldOfferEmptyVersionBookmark({ defaultVersionId: 'ver_1', latestVersion: { id: 'ver_1', semver: '1.0.0', prerelease: false } }), false)
  assert.equal(shouldOfferEmptyVersionBookmark({ defaultVersionId: null, latestVersion: null }), false)
})

test('pre-release packages require an explicit second confirmation before download', () => {
  assert.equal(requiresPrereleaseConfirmation({ prerelease: true }), true)
  assert.equal(requiresPrereleaseConfirmation({ prerelease: false }), false)
})
