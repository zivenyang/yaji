// React bindings for theme resolution. The DOM class is also applied by the
// inline boot script in index.html so the first paint never flashes a light
// page before React mounts.
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { applyTheme, nextTheme, prefersDarkScheme, resolveTheme, themeStorageKey, type Theme } from './theme'
import { readLocalStorage, writeLocalStorage } from './storage'

type ThemeContextValue = {
  theme: Theme
  setTheme: (theme: Theme) => void
  toggleTheme: () => void
}

const ThemeContext = createContext<ThemeContextValue | null>(null)

function initialTheme(): Theme {
  if (typeof window === 'undefined') return 'light'
  const systemDark = prefersDarkScheme(query => window.matchMedia(query))
  return resolveTheme(readLocalStorage(themeStorageKey), systemDark)
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setThemeState] = useState<Theme>(initialTheme)

  const setTheme = useCallback((next: Theme) => {
    setThemeState(next)
    writeLocalStorage(themeStorageKey, next)
  }, [])

  const toggleTheme = useCallback(() => setTheme(nextTheme(theme)), [theme, setTheme])

  // Apply to the real document element. This is a no-op in non-browser tests.
  useEffect(() => {
    if (typeof document === 'undefined') return
    applyTheme(theme, document.documentElement)
  }, [theme])

  // Follow OS changes only while the user has not chosen an explicit theme.
  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    const handleChange = (event: MediaQueryListEvent) => {
      if (readLocalStorage(themeStorageKey) === null) setThemeState(event.matches ? 'dark' : 'light')
    }
    media.addEventListener?.('change', handleChange)
    return () => media.removeEventListener?.('change', handleChange)
  }, [])

  const value = useMemo<ThemeContextValue>(() => ({ theme, setTheme, toggleTheme }), [theme, setTheme, toggleTheme])
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
}

export function useTheme(): ThemeContextValue {
  const value = useContext(ThemeContext)
  if (!value) throw new Error('ThemeProvider is required')
  return value
}
