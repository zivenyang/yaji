import assert from 'node:assert/strict'
import test from 'node:test'
import { formatFileSize } from '../src/lib/file-size.ts'

test('file sizes share one formatter across preview and detail', () => {
  assert.equal(formatFileSize(512), '512 B')
  assert.equal(formatFileSize(1536), '1.5 KiB')
  assert.equal(formatFileSize(2.5 * 1024 * 1024), '2.5 MiB')
  assert.equal(formatFileSize(-1, '?'), '?')
  assert.equal(formatFileSize(Number.NaN), '—')
})
