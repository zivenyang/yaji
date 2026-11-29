// React bindings for the dependency-free i18n core.
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import {
  formatDate as formatDateValue,
  formatDateTime as formatDateTimeValue,
  languageStorageKey,
  resolveLanguage,
  translate,
  type Language,
  type MessageKey,
  type MessageParams,
} from './i18n'
import { readLocalStorage, writeLocalStorage } from './storage'

type I18nContextValue = {
  language: Language
  setLanguage: (language: Language) => void
  toggleLanguage: () => void
  t: (key: MessageKey, params?: MessageParams) => string
  formatDateTime: (value: string | null | undefined) => string | null
  formatDate: (value: string | null | undefined) => string | null
}

const I18nContext = createContext<I18nContextValue | null>(null)

function initialLanguage(): Language {
  const navigatorLanguage = typeof navigator === 'undefined' ? null : navigator.language
  return resolveLanguage(readLocalStorage(languageStorageKey), navigatorLanguage)
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [language, setLanguageState] = useState<Language>(initialLanguage)

  const setLanguage = useCallback((next: Language) => {
    setLanguageState(next)
    writeLocalStorage(languageStorageKey, next)
    if (typeof document !== 'undefined') document.documentElement.lang = next
  }, [])

  const toggleLanguage = useCallback(() => {
    setLanguage(language === 'zh-CN' ? 'en-US' : 'zh-CN')
  }, [language, setLanguage])

  // Keep <html lang>, the document title and the meta description in sync with
  // the selected locale. The inline boot script already sets the first two
  // attributes before React runs; this keeps later switches consistent.
  useEffect(() => {
    if (typeof document === 'undefined') return
    document.documentElement.lang = language
    document.title = translate(language, 'app.documentTitle')
    const description = document.querySelector('meta[name="description"]')
    if (description) description.setAttribute('content', translate(language, 'app.metaDescription'))
  }, [language])

  const t = useCallback((key: MessageKey, params?: MessageParams) => translate(language, key, params), [language])
  const formatDateTime = useCallback((value: string | null | undefined) => formatDateTimeValue(value, language), [language])
  const formatDate = useCallback((value: string | null | undefined) => formatDateValue(value, language), [language])

  const value = useMemo<I18nContextValue>(
    () => ({ language, setLanguage, toggleLanguage, t, formatDateTime, formatDate }),
    [language, setLanguage, toggleLanguage, t, formatDateTime, formatDate],
  )

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}

export function useI18n(): I18nContextValue {
  const value = useContext(I18nContext)
  if (!value) throw new Error('I18nProvider is required')
  return value
}
