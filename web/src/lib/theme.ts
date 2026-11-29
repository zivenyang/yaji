// Dependency-free theme resolution. The DOM wiring lives in theme-context.tsx
// so this module can be unit-tested with plain Node.
export const themes = ['light', 'dark'] as const
export type Theme = (typeof themes)[number]

export const themeStorageKey = 'yaji.theme'
export const darkClass = 'dark'

export function isTheme(value: unknown): value is Theme {
  return value === 'light' || value === 'dark'
}

/** Stored preference wins; otherwise follow the system colour scheme. */
export function resolveTheme(stored: string | null | undefined, prefersDark: boolean): Theme {
  if (isTheme(stored)) return stored
  return prefersDark ? 'dark' : 'light'
}

export function nextTheme(theme: Theme): Theme {
  return theme === 'dark' ? 'light' : 'dark'
}

export type ThemeRoot = {
  classList: { toggle: (token: string, force?: boolean) => unknown }
  style: { colorScheme: string }
}

/**
 * Apply a theme to a root element (the document element in production).
 * Kept as a pure-ish helper receiving the element so tests can pass a fake.
 */
export function applyTheme(theme: Theme, root: ThemeRoot | null | undefined): void {
  if (!root) return
  root.classList.toggle(darkClass, theme === 'dark')
  root.style.colorScheme = theme
}

export function prefersDarkScheme(matchMedia: ((query: string) => { matches: boolean }) | undefined): boolean {
  if (!matchMedia) return false
  try {
    return matchMedia('(prefers-color-scheme: dark)').matches
  } catch {
    return false
  }
}
