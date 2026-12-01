import assert from 'node:assert/strict'
import test from 'node:test'
import { canReadVersionText, canDownloadPackage, shouldShowMobileDownload } from '../src/lib/download-access.ts'

const work = (overrides: Record<string, unknown> = {}) => ({
  allowDownload: true,
  capabilities: { canEdit: false, canFork: false, canPublish: false, canArchive: false, canManageIssues: false, canAppeal: false },
  ...overrides,
})
test('download authorization is separate from read-only text access', () => {
  assert.equal(canDownloadPackage(work() as never), true)
  assert.equal(canDownloadPackage(work({ allowDownload: false }) as never), false)
  assert.equal(canReadVersionText(work() as never), true)
  assert.equal(canReadVersionText(work({ allowDownload: false }) as never), false)
  assert.equal(canDownloadPackage(work({ allowDownload: false, capabilities: { ...work().capabilities, canEdit: true } }) as never), true, 'owner keeps download controls')
})
test('mobile bar shows download only when the package is available', () => {
  assert.equal(shouldShowMobileDownload(work() as never, 'ver_1'), true)
  assert.equal(shouldShowMobileDownload(work({ allowDownload: false }) as never, 'ver_1'), false)
  assert.equal(shouldShowMobileDownload(work() as never, ''), false)
})
