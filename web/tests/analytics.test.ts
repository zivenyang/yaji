import assert from 'node:assert/strict'
import test from 'node:test'
import {
  analyticsDayLabel, analyticsDayShort, analyticsRangeLabel, analyticsRanges,
  conversionRate, formatAnalyticsNumber, formatAnalyticsPercent, hasAnalyticsTraffic,
  isAnalyticsRange, recentAnalyticsRows, referrerLabel, workAnalyticsConversion,
} from '../src/lib/analytics.ts'
import type { AccountAnalyticsWork, AnalyticsDay, AnalyticsTotals } from '../src/lib/api-types.ts'
import type { Translate } from '../src/lib/i18n.ts'

// 测试用最小翻译器：直接返回 key + 参数，避免依赖完整 i18n 目录。
const t: Translate = (key, params) =>
  params ? `${key}:${Object.entries(params).map(([k, v]) => `${k}=${v}`).join(',')}` : key

const zeroTotals: AnalyticsTotals = {
  views: 0, viewers: 0, previews: 0, installs: 0, installers: 0,
  forks: 0, likes: 0, bookmarks: 0, issuesOpened: 0, comments: 0,
}

function day(values: Partial<AnalyticsTotals> & { day: string }): AnalyticsDay {
  return { ...zeroTotals, ...values }
}

function work(workId: string, overrides: Partial<AnalyticsTotals> = {}): AccountAnalyticsWork {
  return {
    workId, title: '作品', packageName: null, visibility: 'public', archived: false,
    moderation: 'clear', showInstallCount: true,
    ...zeroTotals, ...overrides,
  }
}

test('range helpers accept only the three frozen contract ranges', () => {
  assert.deepEqual([...analyticsRanges], ['7d', '30d', '90d'])
  for (const range of ['7d', '30d', '90d']) {
    assert.equal(isAnalyticsRange(range), true, `${range} 是合法范围`)
  }
  // 未知/缺省/非字符串一律回退到默认 30 天（页面行为），不得把非法值传给 API。
  for (const value of ['1d', '365d', '', '30', 30, null, undefined, {}, ['7d']]) {
    assert.equal(isAnalyticsRange(value), false, `${String(value)} 必须被拒绝`)
  }
  assert.equal(analyticsRangeLabel(t, '7d'), 'analytics.range.7d')
  assert.equal(analyticsRangeLabel(t, '30d'), 'analytics.range.30d')
  assert.equal(analyticsRangeLabel(t, '90d'), 'analytics.range.90d')
})

test('percent renders null/NaN as an em dash and never as 0%', () => {
  assert.equal(formatAnalyticsPercent('en-US', null), '—')
  assert.equal(formatAnalyticsPercent('zh-CN', null), '—')
  assert.equal(formatAnalyticsPercent('en-US', Number.NaN), '—')
  assert.equal(formatAnalyticsPercent('en-US', Number.POSITIVE_INFINITY), '—')
  assert.match(formatAnalyticsPercent('en-US', 0.1234), /^12\.3%$/)
  assert.match(formatAnalyticsPercent('en-US', 0), /^0%$/)
  assert.match(formatAnalyticsPercent('en-US', 1.5), /^150(\.0)?%$/)
})

test('conversion rate is null when the denominator is zero', () => {
  assert.equal(conversionRate(0, 0), null)
  assert.equal(conversionRate(3, 0), null)
  assert.equal(conversionRate(-1, 0), null)
  assert.equal(conversionRate(3, 10), 0.3)
  assert.equal(conversionRate(0, 10), 0)
  // 作品级转化率复用同一分母规则，不伪造 0%。
  assert.equal(workAnalyticsConversion(work('w0')), null)
  assert.equal(workAnalyticsConversion(work('w1', { installs: 2, views: 8 })), 0.25)
})

test('day labels always interpret YYYY-MM-DD as UTC, not the host time zone', () => {
  // 期望值直接用 Intl 以 UTC 生成，避免测试机本地时区影响结论。
  const expected = new Intl.DateTimeFormat('en-US', { timeZone: 'UTC', dateStyle: 'medium' })
    .format(new Date('2026-12-02T00:00:00Z'))
  assert.equal(analyticsDayLabel('en-US', '2026-12-02'), expected)
  assert.match(analyticsDayLabel('en-US', '2026-12-02'), /2026/)
  // 非法日期退回原始字符串，页面不抛错。
  assert.equal(analyticsDayLabel('en-US', 'not-a-day'), 'not-a-day')
  assert.equal(analyticsDayShort('2026-12-02'), '12-02')
  assert.equal(analyticsDayShort('2026-01-09'), '01-09')
  assert.equal(analyticsDayShort('bad'), 'bad')
})

test('traffic empty-state only when all ten metrics are zero', () => {
  assert.equal(hasAnalyticsTraffic(zeroTotals), false)
  for (const key of Object.keys(zeroTotals) as (keyof AnalyticsTotals)[]) {
    assert.equal(hasAnalyticsTraffic({ ...zeroTotals, [key]: 1 }), true, `${key}=1 不应显示空状态`)
  }
  // 非数值（服务端未来字段/缺字段）不会被误判为有流量。
  assert.equal(hasAnalyticsTraffic({ ...zeroTotals, views: 0 }), false)
})

test('recent 30-day rows are sorted descending by UTC day, server order is not mutated', () => {
  const recent = [
    day({ day: '2026-11-03', views: 7 }),
    day({ day: '2026-12-02', views: 1 }),
    day({ day: '2026-11-30', views: 3 }),
  ]
  const sorted = recentAnalyticsRows(recent)
  assert.deepEqual(sorted.map(row => row.day), ['2026-12-02', '2026-11-30', '2026-11-03'])
  assert.deepEqual(recent.map(row => row.day), ['2026-11-03', '2026-12-02', '2026-11-30'], '不得原地修改服务端数组')
  // 空数组/单行也不抛错。
  assert.deepEqual(recentAnalyticsRows([]), [])
  assert.deepEqual(recentAnalyticsRows([recent[0]]).map(row => row.day), ['2026-11-03'])
})

test('referrer labels localize frozen sources and external:<host> shows only the host', () => {
  assert.equal(referrerLabel(t, 'feed'), 'analytics.referrers.feed')
  assert.equal(referrerLabel(t, 'search'), 'analytics.referrers.search')
  assert.equal(referrerLabel(t, 'user'), 'analytics.referrers.user')
  assert.equal(referrerLabel(t, 'direct'), 'analytics.referrers.direct')
  assert.equal(
    referrerLabel(t, 'external:mirror.example.com'),
    'analytics.referrers.external:host=mirror.example.com',
  )
  // 只显示 host；契约只允许 external:<domain>，不出现协议/路径/query。
  assert.equal(referrerLabel(t, 'external:xn--fiqs8s.example'), 'analytics.referrers.external:host=xn--fiqs8s.example')
  // 未知值原样展示（不吞成「其他」），空值回退 unknown。
  assert.equal(referrerLabel(t, 'campaign'), 'campaign')
  assert.equal(referrerLabel(t, 'external:'), 'analytics.referrers.unknown')
  assert.equal(referrerLabel(t, ''), 'analytics.referrers.unknown')
})

test('number formatting is locale aware and fails closed for non-finite values', () => {
  assert.equal(formatAnalyticsNumber('en-US', 1234567), '1,234,567')
  assert.equal(formatAnalyticsNumber('en-US', Number.NaN), '0')
  assert.equal(formatAnalyticsNumber('en-US', Number.POSITIVE_INFINITY), '0')
  assert.equal(formatAnalyticsNumber('en-US', 0), '0')
})
