import assert from 'node:assert/strict'
import test from 'node:test'
import { translate, type Translate } from '../src/lib/i18n.ts'
import type { PublishVersionResult, VersionSummary } from '../src/lib/api-types.ts'
import { publishSuccessMessage } from '../src/lib/publish-message.ts'

const t: Translate = (key, params) => translate('zh-CN', key, params)

function version(id: string, semver: string, prerelease = false): VersionSummary {
  return {
    id, workId: 'wk_1', semver, notes: '', status: 'published', prerelease,
    isDefault: false, isLatest: false, digest: `sha256:${id}`, dist: { sha256: `sha256:${id}`, size: 1, format: 'tgz-v1' },
    license: null, copyright: null, licenseConflict: false, licenseSource: null, formatCheck: 'passed',
    createdAt: null, publishedAt: null, withdrawnAt: null,
  }
}

const low = version('ver_low', '1.0.0')
const high = version('ver_high', '2.0.0')
const rc = version('ver_rc', '3.0.0-rc.1', true)
const versions = [low, high, rc]

test('publishing a lower stable must not claim it became the default version', () => {
  const outcome: PublishVersionResult = { defaultVersionId: high.id, latestVersionId: high.id }
  const message = publishSuccessMessage(t, low, outcome, versions, '@linjian/demo')
  assert.match(message, /已发布 1\.0\.0/)
  assert.doesNotMatch(message, /默认版本 1\.0\.0/, '1.0.0 is not the default; the toast must not say so')
  assert.match(message, /默认版本仍为 2\.0\.0/)
  assert.match(message, /@linjian\/demo@1\.0\.0/)
})

test('a stable version that actually becomes default uses the API defaultVersionId', () => {
  const outcome: PublishVersionResult = { defaultVersionId: high.id, latestVersionId: high.id }
  const message = publishSuccessMessage(t, high, outcome, versions)
  assert.match(message, /已发布为默认版本 2\.0\.0/)
  assert.doesNotMatch(message, /仍为/)
})

test('pre-release publishes keep pointing at the existing stable and never invent a default', () => {
  const message = publishSuccessMessage(t, rc, { defaultVersionId: high.id, latestVersionId: rc.id }, versions)
  assert.match(message, /已发布为预发布 3\.0\.0-rc\.1/)
  assert.match(message, /默认版本仍为 2\.0\.0/)
  const noStable = publishSuccessMessage(t, rc, { defaultVersionId: null, latestVersionId: rc.id }, versions)
  assert.match(noStable, /尚无正式版本/)
  assert.doesNotMatch(noStable, /默认版本/)
})

test('a missing default pointer is reported honestly instead of claiming a default', () => {
  const message = publishSuccessMessage(t, low, { defaultVersionId: null, latestVersionId: low.id }, versions)
  assert.match(message, /已发布 1\.0\.0/)
  assert.doesNotMatch(message, /已发布为默认版本/)
  assert.match(message, /未改变默认版本/)
})
