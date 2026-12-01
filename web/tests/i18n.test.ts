import assert from 'node:assert/strict'
import test from 'node:test'
import {
  formatDate, formatDateTime, hasMessage, interpolate, isLanguage, missingMessageKeys,
  normalizeLanguage, resolveLanguage, translate, translateWith, type Translate,
} from '../src/lib/i18n.ts'
import { enUS, zhCN } from '../src/lib/i18n-messages.ts'
import { localizeApiErrorMessage } from '../src/lib/api-errors.ts'
import { localizeLegalWarning } from '../src/lib/legal-display.ts'
import {
  appealStatusText, approvalStatusText, confidenceText, copyrightSummary, formatCheckText, licenseSourceText,
  licenseSummary, moderationCategoryText, validateWorkTagsText, versionStatusText, workKindLabel, workTypeLabel,
} from '../src/lib/labels.ts'

const en: Translate = (key, params) => translate('en-US', key, params)

test('English catalog covers every Chinese key and missing keys fall back to Chinese', () => {
  assert.deepEqual(missingMessageKeys(enUS), [])
  assert.equal(missingMessageKeys(zhCN).length, 0)
  const partial = { 'nav.discover': 'Discover' }
  assert.deepEqual(missingMessageKeys(partial).includes('nav.saved'), true)
  assert.equal(translateWith(partial, zhCN, 'nav.saved'), '收藏', 'partial catalog falls back to the Chinese source')
  assert.equal(translateWith({}, zhCN, 'browse.loaded', { count: 3 }), '已加载 3 件')
  assert.equal(translateWith({}, {}, 'unknown.key'), 'unknown.key', 'a key missing from both catalogs stays visible')
  assert.equal(hasMessage(zhCN, 'nav.discover'), true)
  assert.equal(hasMessage(zhCN, 'nav.missing'), false)
})

test('translate returns the selected locale and supports {name} interpolation', () => {
  assert.equal(translate('zh-CN', 'nav.discover'), '发现')
  assert.equal(translate('en-US', 'nav.discover'), 'Discover')
  assert.equal(translate('en-US', 'browse.viewWork', { title: 'Weekly' }), 'View work: Weekly')
  assert.equal(translate('zh-CN', 'browse.viewWork', { title: '周报' }), '查看作品：周报')
  assert.equal(translate('en-US', 'detail.acquire.title', { verb: 'install' }), 'Hand to an Agent to install')
  assert.equal(interpolate('{a} + {b} = {missing}', { a: 1, b: 2 }), '1 + 2 = {missing}')
  assert.equal(interpolate('no params'), 'no params')
  assert.equal(interpolate('{count}', { count: 0 }), '0')
})

test('language resolution prefers stored, then the browser, then zh-CN', () => {
  assert.equal(normalizeLanguage('en'), 'en-US')
  assert.equal(normalizeLanguage('en-GB'), 'en-US')
  assert.equal(normalizeLanguage('zh-Hans-CN'), 'zh-CN')
  assert.equal(normalizeLanguage('fr-FR'), null)
  assert.equal(normalizeLanguage(''), null)
  assert.equal(resolveLanguage('en-US', 'zh-CN'), 'en-US', 'stored preference wins')
  assert.equal(resolveLanguage('zh-CN', 'en-US'), 'zh-CN')
  assert.equal(resolveLanguage(null, 'en-GB'), 'en-US')
  assert.equal(resolveLanguage(undefined, 'zh-Hant-TW'), 'zh-CN')
  assert.equal(resolveLanguage('fr', 'de-DE'), 'zh-CN', 'invalid stored preference is ignored and unsupported browser defaults to Chinese')
  assert.equal(resolveLanguage('fr', 'en-US'), 'en-US')
  assert.equal(isLanguage('en-US'), true)
  assert.equal(isLanguage('fr'), false)
})

test('Intl date and time formatting follows the active locale and is pure', () => {
  const stamp = '2026-11-29T10:00:00Z'
  const enDate = formatDateTime(stamp, 'en-US', { timeZone: 'UTC' })
  const zhDate = formatDateTime(stamp, 'zh-CN', { timeZone: 'UTC' })
  assert.ok(enDate?.includes('Nov'), `expected an English month in ${enDate}`)
  assert.ok(enDate?.includes('AM'), `expected a 12-hour clock in ${enDate}`)
  assert.ok(zhDate?.includes('2026') && zhDate?.includes('11'), `expected a Chinese date in ${zhDate}`)
  assert.notEqual(enDate, zhDate)
  assert.equal(formatDateTime(null, 'en-US'), null)
  assert.equal(formatDateTime(undefined, 'zh-CN'), null)
  assert.equal(formatDateTime('not-a-date', 'en-US'), null)
  assert.ok(formatDate(stamp, 'en-US', { timeZone: 'UTC' })?.includes('Nov'))
  assert.ok(formatDate(stamp, 'zh-CN', { timeZone: 'UTC' })?.includes('2026'))
  assert.equal(formatDate('nope', 'zh-CN'), null)
})

test('backend error codes get English messages while unknown codes keep the server message', () => {
  assert.equal(localizeApiErrorMessage({ code: 'unauthorized', message: '请登录后再操作。' }, 'en-US'), 'Please sign in to continue.')
  assert.equal(localizeApiErrorMessage({ code: 'version_not_found', message: '找不到该版本' }, 'en-US'), 'The requested version does not exist, is malformed, was withdrawn or quarantined. Fixed links never switch to another version.')
  assert.equal(localizeApiErrorMessage({ code: 'new_backend_code', message: '未知的新错误' }, 'en-US'), '未知的新错误')
  assert.equal(localizeApiErrorMessage({ code: 'forbidden', message: '当前账号没有权限。' }, 'zh-CN'), '当前账号没有权限。')
  assert.equal(localizeApiErrorMessage(new Error('boom'), 'en-US'), 'boom')
  assert.equal(localizeApiErrorMessage(null, 'en-US'), 'The operation did not complete. Please try again.')
  assert.equal(localizeApiErrorMessage({}, 'zh-CN'), '操作未完成，请稍后重试。')
})

test('P1 publish and governance error codes are mapped in both locales', () => {
  const codes = ['slug_taken', 'slug_locked', 'kind_mismatch', 'kind_pending', 'legal_confirmation_required', 'license_conflict', 'invalid_license', 'no_stable_version', 'no_prerelease', 'work_archived', 'work_taken_down', 'work_quarantined', 'unknown_field', 'upload_incomplete', 'upload_part_mismatch', 'upload_expired']
  for (const code of codes) {
    const english = localizeApiErrorMessage({ code, message: '' }, 'en-US')
    const chinese = localizeApiErrorMessage({ code, message: '' }, 'zh-CN')
    assert.notEqual(english, code, `${code} needs an English message`)
    assert.notEqual(chinese, '操作未完成，请稍后重试。', `${code} needs a Chinese fallback`)
    assert.notEqual(english, 'The operation did not complete. Please try again.')
  }
  assert.match(localizeApiErrorMessage({ code: 'slug_locked', message: '' }, 'zh-CN'), /首次发布/)
  assert.match(localizeApiErrorMessage({ code: 'legal_confirmation_required', message: '' }, 'en-US'), /license/i)
  assert.match(localizeApiErrorMessage({ code: 'unknown_field', message: '' }, 'en-US'), /field/i)
  assert.match(localizeApiErrorMessage({ code: 'unknown_field', message: '' }, 'zh-CN'), /字段/)
  const retiredQualityPrefix = ['studio', 'quality'].join('.')
  assert.equal(Object.keys(zhCN).some(key => key.startsWith(retiredQualityPrefix)), false, 'retired Studio quality copy must be removed')
})

test('user-facing Chinese copy never uses 制品 as the main noun', () => {
  for (const [key, value] of Object.entries(zhCN)) {
    // 「版本制品」是允许的精确说法；裸用「制品」作为主名词不允许（§6.7）。
    const stripped = value.replaceAll('版本制品', '')
    assert.equal(stripped.includes('制品'), false, `${key} leaks 制品 as a main noun: ${value}`)
  }
  assert.match(translate('zh-CN', 'studio.upload.fileLabel'), /作品包/)
  assert.doesNotMatch(translate('zh-CN', 'studio.upload.fileLabel'), /制品/)
})

test('shared label helpers translate stable server enums', () => {
  assert.equal(workKindLabel(en, 'site'), 'Static site')
  assert.equal(workKindLabel(en, 'mcp'), 'MCP')
  assert.equal(versionStatusText(en, 'published'), 'Published')
  assert.equal(versionStatusText(en, 'mystery'), 'Unknown status')
  assert.equal(approvalStatusText(en, 'consumed'), 'Consumed')
  assert.equal(formatCheckText(en, 'warning'), 'Format check warning')
  assert.equal(formatCheckText(en, 'whatever'), 'Format check not run')
  assert.equal(validateWorkTagsText(en, ['a', 'b', 'c', 'd', 'e', 'f']), 'A work can have at most 5 tags.')
  assert.equal(validateWorkTagsText(en, ['x'.repeat(25)]), 'Each tag can be at most 24 characters.')
  assert.equal(validateWorkTagsText(en, ['fine']), undefined)
  assert.equal(workKindLabel(en, null), 'Unrecognized')
  assert.equal(workTypeLabel(en, 'doc', 'collection'), 'Document collection')
  assert.equal(workTypeLabel(en, 'doc', null), 'Document')
  assert.equal(workKindLabel(en, 'bundle'), 'File bundle')
  assert.equal(versionStatusText(en, 'quarantined'), 'Quarantined')
  assert.equal(appealStatusText(en, 'accepted'), 'Accepted')
  assert.equal(confidenceText(en, 'low'), 'Low')
  assert.equal(moderationCategoryText(en, 'copyright'), 'Copyright')
  assert.equal(licenseSummary(en, null), 'Not declared · all rights reserved by default')
  assert.equal(licenseSummary(en, { kind: 'spdx', id: 'MIT', name: 'MIT License', url: null, file: null, text: null }), 'MIT')
  assert.equal(licenseSummary(en, { kind: 'all-rights-reserved', id: null, name: '', url: null, file: null, text: null }), 'All rights reserved')
  assert.equal(licenseSourceText(en, 'user'), 'Author confirmed')
  assert.equal(copyrightSummary(en, { holder: '林见', years: '2020-2026', notice: '© 2020-2026 林见' }), '© 2020-2026 林见')
})


test('Apache license prose is not rendered as the copyright holder', () => {
  assert.equal(copyrightSummary(en, {
    holder: 'notice that is included in or attached to the work',
    years: '',
    notice: '© notice that is included in or attached to the work',
  }), translate('en-US', 'common.notDeclared'))
})

test('saved and fixed-version copy is work-level and uses default-version terminology', () => {
  assert.doesNotMatch(zhCN['browse.savedLoginDetail'], /固定版本/)
  assert.match(zhCN['browse.savedLoginDetail'], /作品/)
  assert.doesNotMatch(enUS['browse.savedLoginDetail'], /fixed version/i)
  assert.doesNotMatch(enUS['browse.subtitle.saved'], /fixed version/i)
  assert.doesNotMatch(enUS['detail.versionMissing.detail'], /recommended version/i)
  assert.doesNotMatch(enUS['detail.invalidVersionQuery'], /recommended version/i)
  assert.doesNotMatch(enUS['preview.immersive.versionMissing.detail'], /recommended version/i)
  assert.match(enUS['detail.versionMissing.detail'], /default version/i)
})


test('legal warning copy is localized and obsolete recommended-version wording is gone', () => {
  assert.match(localizeLegalWarning(en, '发现多个版权持有人，全部并列展示，请作者选择或合并后再发布'), /copyright/i)
  assert.match(localizeLegalWarning(en, '结构化协议声明与包内协议文件不一致，未自动选择；请作者确认（以手动选择为准）'), /license/i)
  assert.equal(localizeLegalWarning(en, '未知法务提示'), '未知法务提示')
  assert.doesNotMatch(JSON.stringify(zhCN), /推荐版/)
  assert.doesNotMatch(JSON.stringify(enUS), /recommended version/i)
  assert.doesNotMatch(JSON.stringify({ zh: zhCN, en: enUS }), /推荐版|撤回不回退|不会回退|never fall back|does not fall back/i)
})
