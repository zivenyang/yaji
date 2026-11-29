// Small browser storage helpers shared by the language/theme providers.
// All reads tolerate disabled storage (private mode, embedded webviews) and
// return null so callers fall back to system defaults.
export function readLocalStorage(key: string): string | null {
  if (typeof window === 'undefined') return null
  try {
    return window.localStorage.getItem(key)
  } catch {
    return null
  }
}

export function writeLocalStorage(key: string, value: string): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(key, value)
  } catch {
    // Storage can be unavailable; the in-memory preference still applies.
  }
}
