// React bindings for the dependency-free i18n core.
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import {
  formatDate as formatDateValue,
  formatDateTime as formatDateTimeValue,
  languageStorageKey,
  resolveLanguage,
  createTranslator,
  type MessageCatalog,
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
  const [requested, setRequested] = useState<Language>(initialLanguage)
  const [english, setEnglish] = useState<MessageCatalog | null>(null)
  const [failed, setFailed] = useState(false)
  const [initial, setInitial] = useState(requested === 'en-US')
  const language = requested === 'en-US' && english ? 'en-US' : 'zh-CN'
  const t = useMemo(
    () => createTranslator(requested === 'en-US' && english ? english : undefined),
    [requested, english],
  )

  // The default locale is always usable offline. A language switch must not
  // unmount the current work or clear a draft if the optional chunk is slow.
  useEffect(() => {
    if (requested !== 'en-US' || english) return
    let active = true
    function fallback() {
      if (!active) return
      active = false
      setRequested('zh-CN')
      setFailed(true)
      setInitial(false)
    }
    const timer = window.setTimeout(fallback, 5000)
    import('./i18n-en')
      .then(({ enUS }) => {
        if (!active) return
        clearTimeout(timer)
        setEnglish(enUS)
        setInitial(false)
      })
      .catch(fallback)
    return () => {
      active = false
      clearTimeout(timer)
    }
  }, [requested, english])

  const setLanguage = useCallback((next: Language) => {
    setFailed(false)
    setRequested(next)
    writeLocalStorage(languageStorageKey, next)
  }, [])

  const toggleLanguage = useCallback(() => {
    setLanguage(language === 'zh-CN' ? 'en-US' : 'zh-CN')
  }, [language, setLanguage])

  // Keep <html lang>, the document title and the meta description in sync with
  // the selected locale. The inline boot script already sets the first two
  // attributes before React runs; this keeps later switches consistent.
  useEffect(() => {
    if (initial || typeof document === 'undefined') return
    document.documentElement.lang = language
    document.title = t('app.documentTitle')
    const description = document.querySelector('meta[name="description"]')
    if (description) description.setAttribute('content', t('app.metaDescription'))
  }, [language, t, initial])

  const formatDateTime = useCallback(
    (value: string | null | undefined) => formatDateTimeValue(value, language),
    [language],
  )
  const formatDate = useCallback((value: string | null | undefined) => formatDateValue(value, language), [language])

  const value = useMemo<I18nContextValue>(
    () => ({ language, setLanguage, toggleLanguage, t, formatDateTime, formatDate }),
    [language, setLanguage, toggleLanguage, t, formatDateTime, formatDate],
  )

  if (initial)
    return (
      <div role="status" className="p-6 text-center text-sm text-muted-foreground">
        Loading Yaji…
      </div>
    )
  return (
    <I18nContext.Provider value={value}>
      {failed && (
        <div role="alert" lang="en" className="bg-muted p-3 text-center text-sm">
          English could not load.{' '}
          <button className="underline" onClick={() => window.location.reload()}>
            Reload
          </button>
          <button className="ml-4 underline" onClick={() => setLanguage('zh-CN')}>
            使用中文
          </button>
        </div>
      )}
      {children}
    </I18nContext.Provider>
  )
}

export function useI18n(): I18nContextValue {
  const value = useContext(I18nContext)
  if (!value) throw new Error('I18nProvider is required')
  return value
}
