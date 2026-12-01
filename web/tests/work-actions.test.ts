import assert from 'node:assert/strict'
import test from 'node:test'
import {
  requiresPrereleaseConfirmation,
  shouldOfferEmptyVersionBookmark,
  shouldOfferFeedback,
} from '../src/lib/work-actions.ts'

test('archived works hide the legacy feedback entry instead of returning 409 after submit', () => {
  assert.equal(shouldOfferFeedback({ state: 'active' }), true)
  assert.equal(shouldOfferFeedback({ state: 'archived' }), false)
  assert.equal(shouldOfferFeedback({ state: 'taken_down' }), true)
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
