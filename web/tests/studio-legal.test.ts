import assert from 'node:assert/strict'
import test from 'node:test'
import type { LegalDetection } from '../src/lib/api-types.ts'
import {
  legalDetectionForTarget,
  legalTargetVersion,
  selectLegalTargetId,
} from '../src/lib/studio-legal.ts'

const detection: LegalDetection = {
  license: { source: 'license_file', confidence: 'high', spdxId: 'MIT', evidence: ['LICENSE'], conflict: false, suggested: null, suggestedSource: '', candidates: [] },
  copyright: null,
  warnings: [],
}

test('legal target stays on the requested ready version instead of always taking the first ready', () => {
  const ready = ['ver_low', 'ver_high']
  assert.equal(selectLegalTargetId(ready, null), 'ver_low')
  assert.equal(selectLegalTargetId(ready, 'ver_high'), 'ver_high', 'explicit target must win')
  assert.equal(selectLegalTargetId(ready, 'ver_published'), 'ver_low', 'non-ready target falls back')
  assert.equal(selectLegalTargetId(ready, 'ver_low'), 'ver_low')
})

test('temporary upload legal data never backfills another ready version', () => {
  const versions = [
    { id: 'ver_low', semver: '1.0.0', status: 'ready' },
    { id: 'ver_high', semver: '2.0.0', status: 'ready' },
    { id: 'ver_published', semver: '0.9.0', status: 'published' },
  ]
  const upload = { id: 'ver_high', semver: '2.0.0', status: 'ready' as const, legalDetection: detection }
  assert.equal(legalTargetVersion(versions, 'ver_low', upload)?.id, 'ver_low')
  assert.equal(legalDetectionForTarget('ver_low', upload, null), null, 'upload detection must not leak to ver_low')
  assert.equal(legalDetectionForTarget('ver_high', upload, null), detection, 'matching upload target may use the upload response')
  const detail = { id: 'ver_high', legalDetection: { ...detection, warnings: ['reloaded'] } }
  assert.deepEqual(legalDetectionForTarget('ver_high', upload, detail)?.warnings, ['reloaded'], 'reloaded detail wins for the target version')
})
