// React bindings for theme resolution. The DOM class is also applied by the
// inline boot script in index.html so the first paint never flashes a light
// page before React mounts.
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { applyTheme, nextTheme, resolveTheme, themeStorageKey, type Theme } from './theme'
import { readLocalStorage, writeLocalStorage } from './storage'

type ThemeContextValue = {
  theme: Theme
  setTheme: (theme: Theme) => void
  toggleTheme: () => void
}

const ThemeContext = createContext<ThemeContextValue | null>(null)

function initialTheme(): Theme {
  return resolveTheme(readLocalStorage(themeStorageKey))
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

  const value = useMemo<ThemeContextValue>(() => ({ theme, setTheme, toggleTheme }), [theme, setTheme, toggleTheme])
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
}

export function useTheme(): ThemeContextValue {
  const value = useContext(ThemeContext)
  if (!value) throw new Error('ThemeProvider is required')
  return value
}
