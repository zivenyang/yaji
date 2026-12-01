import assert from 'node:assert/strict'
import test from 'node:test'
import type { LegalDetection } from '../src/lib/api-types.ts'
import {
  chooseLegalDetection,
  sanitizeCopyright,
  visibleCopyrightNotices,
} from '../src/lib/legal-display.ts'

const apacheNotices = [
  '© notice that is included in or attached to the work',
  '© license to reproduce, prepare Derivative Works of',
  '© You must retain, in the Source form of any Derivative Works',
  '© 2026 林见',
]

test('Apache license prose must not be shown as a copyright holder', () => {
  assert.deepEqual(visibleCopyrightNotices(apacheNotices), ['© 2026 林见'])
  assert.equal(sanitizeCopyright({
    holder: 'notice that is included in or attached to the work',
    years: '',
    notice: '© notice that is included in or attached to the work',
    files: ['LICENSE'],
  }), null)
  assert.equal(sanitizeCopyright({ holder: '[yyyy] [name of copyright owner]', years: 'yyyy', notice: '', files: [] }), null)
  assert.deepEqual(sanitizeCopyright({ holder: '林见', years: '2026', notice: '© 2026 林见', files: [] }), {
    holder: '林见', years: '2026', notice: '© 2026 林见', files: [],
  })
})

test('reloaded version details take precedence over stale upload-time detection', () => {
  const upload: LegalDetection = { license: null, copyright: null, warnings: [] }
  const detail: LegalDetection = {
    license: {
      source: 'license_file', confidence: 'high', spdxId: 'Apache-2.0', evidence: ['LICENSE'], conflict: true,
      suggested: null, suggestedSource: 'license_file', candidates: [{ name: 'Apache License', kind: 'custom', file: 'LICENSE', confidence: 'low', similarity: 0 }],
    },
    copyright: null,
    warnings: ['发现多个版权持有人，全部并列展示'],
  }
  assert.equal(chooseLegalDetection(upload, detail), detail)
  assert.equal(chooseLegalDetection(upload, null), upload)
  assert.equal(chooseLegalDetection(null, null), null)
  const emptyDetail: LegalDetection = { license: null, copyright: null, warnings: [] }
  assert.equal(chooseLegalDetection(upload, emptyDetail), upload, 'an empty detail payload falls back to upload-time detection')
})
