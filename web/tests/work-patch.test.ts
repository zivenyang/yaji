import assert from 'node:assert/strict'
import test from 'node:test'
import { decodeWorkPatch } from '../src/lib/work-patch.ts'

test('the P1 work PATCH decoder accepts only current fields', () => {
  assert.deepEqual(decodeWorkPatch({ summary: 'new summary', tags: ['a'] }), { summary: 'new summary', tags: ['a'] })
  assert.deepEqual(decodeWorkPatch({ allowDownload: false, legalDefaults: null }), { allowDownload: false, legalDefaults: null })
})

test('unknown PATCH fields fail with unknown_field and are never migrated', () => {
  for (const obsoleteField of ['obsoletePointer', 'legacyVisibilityField', 'oldPackageDigest']) {
    assert.throws(() => decodeWorkPatch({ [obsoleteField]: 'x' }), (error: unknown) => {
      return error instanceof Error && 'code' in error && (error as { code: string }).code === 'unknown_field'
    })
  }
})
