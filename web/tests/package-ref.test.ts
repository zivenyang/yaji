import assert from 'node:assert/strict'
import test from 'node:test'
import {
  fixedPackageRef, isPrereleaseSemver, isValidSlug, normalizeSemver, packageApiPath, packageDistUrl, packageRef, packageSlug,
  parsePackageName, registryApiPath, registryFileUrl, validateSlugInput,
} from '../src/lib/package-ref.ts'

test('package names are scoped @owner/slug and never guessed', () => {
  assert.deepEqual(parsePackageName('@linjian/weekly-notes'), { owner: 'linjian', slug: 'weekly-notes' })
  assert.deepEqual(parsePackageName('  @linjian/weekly-notes  '), { owner: 'linjian', slug: 'weekly-notes' })
  assert.equal(parsePackageName('weekly-notes'), null, 'unscoped names are not valid in Yaji')
  assert.equal(parsePackageName('@Linjian/weekly'), null, 'owner must be lowercase')
  assert.equal(parsePackageName('@li/weekly'), null, 'owner must be 3-32 characters')
  assert.equal(parsePackageName('@linjian/'), null)
  assert.equal(parsePackageName(null), null)
  assert.equal(parsePackageName(undefined), null)
  assert.equal(packageSlug('@linjian/weekly-notes'), 'weekly-notes')
  assert.equal(packageSlug(null), null)
  assert.equal(isValidSlug('zhou-bao-su-xie'), true)
  assert.equal(isValidSlug('Zhou-Bao'), false)
  assert.equal(isValidSlug('-start'), false)
  assert.deepEqual(validateSlugInput(''), 'empty')
  assert.deepEqual(validateSlugInput('--bad'), 'invalid')
  assert.deepEqual(validateSlugInput('good-slug'), null)
})

test('semver helpers default prerelease from the suffix and normalise refs without a leading v', () => {
  assert.equal(isPrereleaseSemver('v1.2.0'), false)
  assert.equal(isPrereleaseSemver('1.2.0-rc.1'), true)
  assert.equal(isPrereleaseSemver('v1.2.0-beta.2+build.5'), true)
  assert.equal(isPrereleaseSemver('not-a-version'), false)
  assert.equal(normalizeSemver('v1.2.0'), '1.2.0')
  assert.equal(normalizeSemver('V1.2.0'), '1.2.0')
  assert.equal(packageRef('@linjian/weekly-notes', 'v1.2.0'), '@linjian/weekly-notes@1.2.0')
  assert.equal(packageRef('@linjian/weekly-notes', 'latest'), '@linjian/weekly-notes@latest')
  assert.equal(packageRef('@linjian/weekly-notes', 'next'), '@linjian/weekly-notes@next')
  assert.equal(packageRef(null, '1.2.0'), '')
  assert.equal(fixedPackageRef('@linjian/weekly-notes', { id: 'ver_1', workId: 'wk_1', semver: 'v1.2.0', notes: '', status: 'published', prerelease: false, isDefault: true, isLatest: true, digest: '', dist: null, license: null, copyright: null, licenseConflict: false, licenseSource: null, formatCheck: 'passed', createdAt: null, publishedAt: null, withdrawnAt: null }), '@linjian/weekly-notes@1.2.0')
  assert.equal(fixedPackageRef(null, null), '')
})

test('API paths encode owner and slug segments and never build a raw @ path', () => {
  assert.equal(packageApiPath('linjian', 'weekly-notes'), '/api/packages/linjian/weekly-notes')
  assert.equal(registryApiPath('lin jian', 'a/b'), '/api/registry/packages/lin%20jian/a%2Fb')
})

test('download/file URLs use the real GET routes and lock the exact version', () => {
  assert.equal(packageDistUrl('@linjian/weekly-notes', 'v1.2.0'), '/api/packages/linjian/weekly-notes/1.2.0/dist')
  assert.equal(packageDistUrl('@linjian/weekly-notes', '1.2.0'), '/api/packages/linjian/weekly-notes/1.2.0/dist')
  assert.equal(packageDistUrl(null, '1.2.0'), '')
  assert.equal(registryFileUrl('@mingjing/ridge', 'v1.3.0', 'index.html'), '/api/registry/packages/mingjing/ridge/1.3.0/files/index.html')
  assert.equal(registryFileUrl('@yanji/文档', '1.0.0', 'docs/东区.md'), '')
  assert.equal(registryFileUrl('@mingjing/ridge', '1.3.0', 'docs/示例 文档.md'), '/api/registry/packages/mingjing/ridge/1.3.0/files/docs/%E7%A4%BA%E4%BE%8B%20%E6%96%87%E6%A1%A3.md')
  assert.equal(registryFileUrl(null, '1.3.0', 'index.html'), '')
})
