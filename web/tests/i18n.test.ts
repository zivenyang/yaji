import assert from 'node:assert/strict'
import test from 'node:test'
import {
  formatDate, formatDateTime, hasMessage, interpolate, isLanguage, missingMessageKeys,
  normalizeLanguage, resolveLanguage, translate, translateWith, type Translate,
} from '../src/lib/i18n.ts'
import { enUS, zhCN } from '../src/lib/i18n-messages.ts'
import { localizeApiErrorMessage } from '../src/lib/api-errors.ts'
import {
  approvalStatusText, formatCheckText, validateWorkTagsText, versionStatusText, workKindLabel,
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
  assert.equal(localizeApiErrorMessage({ code: 'version_not_found', message: '找不到该版本' }, 'en-US'), 'The requested version does not exist, is malformed, or was removed. Fixed links do not fall back.')
  assert.equal(localizeApiErrorMessage({ code: 'new_backend_code', message: '未知的新错误' }, 'en-US'), '未知的新错误')
  assert.equal(localizeApiErrorMessage({ code: 'forbidden', message: '当前账号没有权限。' }, 'zh-CN'), '当前账号没有权限。')
  assert.equal(localizeApiErrorMessage(new Error('boom'), 'en-US'), 'boom')
  assert.equal(localizeApiErrorMessage(null, 'en-US'), 'The operation did not complete. Please try again.')
  assert.equal(localizeApiErrorMessage({}, 'zh-CN'), '操作未完成，请稍后重试。')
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
})
