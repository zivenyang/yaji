import assert from 'node:assert/strict'
import test from 'node:test'
import { previewTargetFromSearch, withPreviewSearch, withoutPreviewSearch } from '../src/lib/preview-url.ts'

test('preview URL state round-trips and preserves feed filters', () => {
  const base = '?q=ridge&tags=outdoor%2Cnotes&preview=wk_1&previewVersion=ver_2'
  assert.deepEqual(previewTargetFromSearch(base), { workId: 'wk_1', versionId: 'ver_2' })
  const cleared = withoutPreviewSearch(base)
  assert.equal(cleared, 'q=ridge&tags=outdoor%2Cnotes')
  const added = withPreviewSearch(cleared, { workId: 'wk_3', versionId: 'ver_4' })
  assert.equal(added, 'q=ridge&tags=outdoor%2Cnotes&preview=wk_3&previewVersion=ver_4')
  assert.equal(previewTargetFromSearch('?preview=wk_1')?.workId, 'wk_1')
})

test('preview URL ignores empty targets and drops stale version ids', () => {
  assert.equal(previewTargetFromSearch('?preview='), null)
  assert.equal(previewTargetFromSearch('?q=x'), null)
  assert.equal(withoutPreviewSearch('?preview=wk_1&previewVersion=ver_2&q=x'), 'q=x')
  assert.equal(withPreviewSearch('?preview=wk_1&previewVersion=ver_2', { workId: 'wk_1' }), 'preview=wk_1')
})
