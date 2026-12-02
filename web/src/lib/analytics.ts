// Pure presentation helpers for the P3 analytics dashboards.
//
// The server is the only source of aggregates (docs/publish-model-p3-plan.md
// §6). Helpers here only format/order data the API already returned, so they
// can be unit-tested without a browser and never invent a metric.
import type {
  AccountAnalyticsWork, AnalyticsDay, AnalyticsRange, AnalyticsTotals,
} from './api-types.ts'
import { formatDate, type Language, type Translate } from './i18n.ts'

export const analyticsRanges: readonly AnalyticsRange[] = ['7d', '30d', '90d']

/** 路由/切换器只接受契约里的三个范围；其他值让页面回退到默认 30 天。 */
export function isAnalyticsRange(value: unknown): value is AnalyticsRange {
  return typeof value === 'string' && (analyticsRanges as readonly string[]).includes(value)
}

export function analyticsRangeLabel(t: Translate, range: AnalyticsRange): string {
  switch (range) {
    case '7d': return t('analytics.range.7d')
    case '90d': return t('analytics.range.90d')
    default: return t('analytics.range.30d')
  }
}

const numberFormatters = new Map<Language, Intl.NumberFormat>()
const percentFormatters = new Map<Language, Intl.NumberFormat>()

function numberFormatter(language: Language): Intl.NumberFormat {
  let formatter = numberFormatters.get(language)
  if (!formatter) {
    formatter = new Intl.NumberFormat(language)
    numberFormatters.set(language, formatter)
  }
  return formatter
}

function percentFormatter(language: Language): Intl.NumberFormat {
  let formatter = percentFormatters.get(language)
  if (!formatter) {
    formatter = new Intl.NumberFormat(language, { style: 'percent', maximumFractionDigits: 1 })
    percentFormatters.set(language, formatter)
  }
  return formatter
}

export function formatAnalyticsNumber(language: Language, value: number): string {
  return numberFormatter(language).format(Number.isFinite(value) ? value : 0)
}

/** 契约用 null 表示分母为 0；null 显示成「—」，绝不显示成 0%。 */
export function formatAnalyticsPercent(language: Language, value: number | null): string {
  if (value === null || !Number.isFinite(value)) return '—'
  return percentFormatter(language).format(value)
}

/** 每日日期按 UTC 解释，避免本地时区把 YYYY-MM-DD 偏移一天。 */
export function analyticsDayLabel(language: Language, day: string): string {
  return formatDate(day, language, { timeZone: 'UTC', dateStyle: 'medium' }) ?? day
}

/** 图表横轴使用紧凑的 MM-DD（服务端只返回 UTC 自然日，不再做本地换算）。 */
export function analyticsDayShort(day: string): string {
  return /^\d{4}-\d{2}-\d{2}$/.test(day) ? day.slice(5) : day
}

/** 契约中的十项指标是否有任意非零值；用于「统计自 … 起暂无数据」空状态。 */
export function hasAnalyticsTraffic(totals: AnalyticsTotals): boolean {
  return Object.values(totals).some(value => typeof value === 'number' && value > 0)
}

export function conversionRate(part: number, whole: number): number | null {
  return whole > 0 ? part / whole : null
}

/** 最近 30 天明细表按日期倒序（服务端按升序返回，页面从最新一天读起）。 */
export function recentAnalyticsRows(recent: readonly AnalyticsDay[]): AnalyticsDay[] {
  return [...recent].sort((a, b) => b.day.localeCompare(a.day))
}

/** 契约排序：installs desc、views desc；派生转化率只用于展示，不写入响应。 */
export function workAnalyticsConversion(work: AccountAnalyticsWork): number | null {
  return conversionRate(work.installs, work.views)
}

/**
 * 来源标签：feed/search/user/direct 为服务端冻结枚举，external:<host> 只显示
 * 域名；未知值原样展示，避免把新来源吞成「其他」。
 */
export function referrerLabel(t: Translate, source: string): string {
  if (source.startsWith('external:')) {
    const host = source.slice('external:'.length)
    return host ? t('analytics.referrers.external', { host }) : t('analytics.referrers.unknown')
  }
  switch (source) {
    case 'feed': return t('analytics.referrers.feed')
    case 'search': return t('analytics.referrers.search')
    case 'user': return t('analytics.referrers.user')
    case 'direct': return t('analytics.referrers.direct')
    default: return source || t('analytics.referrers.unknown')
  }
}
