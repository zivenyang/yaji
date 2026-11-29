// Dependency-free internationalisation core.
//
// The UI language is `zh-CN` by default. `en-US` is the only additional locale
// for the first batch. All message catalogs are typed against the Chinese
// dictionary so a missing key is a compile error when the catalog declares the
// full record type, and a runtime fallback to Chinese when a partial catalog is
// passed (used by tests and by future locales).
//
// This module must stay free of React and browser-only APIs: the Node test
// runner imports it directly.
import { enUS, zhCN } from './i18n-messages.ts'

export const languages = ['zh-CN', 'en-US'] as const
export type Language = (typeof languages)[number]

export const defaultLanguage: Language = 'zh-CN'
export const languageStorageKey = 'yaji.lang'

/** Native language names are shown untranslated in the language picker. */
export const languageNames: Record<Language, string> = {
  'zh-CN': '中文',
  'en-US': 'English',
}

export type MessageKey = keyof typeof zhCN
export type MessageParams = Record<string, string | number | null | undefined>
export type MessageCatalog = Readonly<Partial<Record<string, string>>>
export type Translate = (key: MessageKey, params?: MessageParams) => string

export const zhCNMessages: MessageCatalog = zhCN
export const enUSMessages: MessageCatalog = enUS

/** Normalise a BCP 47 language tag (`en`, `en-GB`, `zh-Hans`, ...). */
export function normalizeLanguage(value: string | null | undefined): Language | null {
  if (!value) return null
  const tag = value.trim().toLowerCase()
  if (!tag) return null
  if (tag === 'zh' || tag.startsWith('zh-')) return 'zh-CN'
  if (tag === 'en' || tag.startsWith('en-')) return 'en-US'
  return null
}

/**
 * Stored preference wins over the browser preference; unsupported browser
 * languages fall back to the product default (zh-CN).
 */
export function resolveLanguage(
  stored: string | null | undefined,
  navigatorLanguage: string | null | undefined,
): Language {
  return normalizeLanguage(stored) ?? normalizeLanguage(navigatorLanguage) ?? defaultLanguage
}

export function isLanguage(value: string | null | undefined): value is Language {
  return value === 'zh-CN' || value === 'en-US'
}

/** Replace `{name}` placeholders; unknown placeholders are left untouched. */
export function interpolate(template: string, params?: MessageParams): string {
  if (!params) return template
  return template.replace(/\{([a-zA-Z0-9_]+)\}/g, (match, name: string) => {
    const value = params[name]
    return value === undefined || value === null ? match : String(value)
  })
}

/**
 * Resolve one message against a catalog and a fallback catalog. Missing keys
 * fall back to the fallback catalog (Chinese) and finally to the key itself,
 * which makes missing translations observable instead of silently blank.
 */
export function translateWith(
  catalog: MessageCatalog,
  fallback: MessageCatalog,
  key: string,
  params?: MessageParams,
): string {
  const template = catalog[key] ?? fallback[key] ?? key
  return interpolate(template, params)
}

export function translate(language: Language, key: MessageKey, params?: MessageParams): string {
  return translateWith(language === 'en-US' ? enUS : zhCN, zhCN, key, params)
}

/** Keys present in the Chinese source dictionary but missing from a catalog. */
export function missingMessageKeys(catalog: MessageCatalog): MessageKey[] {
  return (Object.keys(zhCN) as MessageKey[]).filter(key => !catalog[key])
}

export function hasMessage(catalog: MessageCatalog, key: string): boolean {
  return typeof catalog[key] === 'string'
}

/**
 * Locale-aware date/time formatting using Intl. Returns null for missing or
 * invalid timestamps so callers can render an explicit "unknown" label.
 */
export function formatDateTime(
  value: string | null | undefined,
  language: Language,
  options: { timeZone?: string; dateStyle?: 'short' | 'medium' | 'long'; timeStyle?: 'short' | 'medium' | 'long' } = {},
): string | null {
  if (!value) return null
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return null
  try {
    return new Intl.DateTimeFormat(language, {
      dateStyle: options.dateStyle ?? 'medium',
      timeStyle: options.timeStyle ?? 'short',
      timeZone: options.timeZone,
    }).format(date)
  } catch {
    return null
  }
}

/** Locale-aware date-only formatting. */
export function formatDate(
  value: string | null | undefined,
  language: Language,
  options: { timeZone?: string; dateStyle?: 'short' | 'medium' | 'long' } = {},
): string | null {
  if (!value) return null
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return null
  try {
    return new Intl.DateTimeFormat(language, {
      dateStyle: options.dateStyle ?? 'medium',
      timeZone: options.timeZone,
    }).format(date)
  } catch {
    return null
  }
}
