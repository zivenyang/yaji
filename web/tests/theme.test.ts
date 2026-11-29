import assert from 'node:assert/strict'
import test from 'node:test'
import { applyTheme, isTheme, nextTheme, prefersDarkScheme, resolveTheme, type ThemeRoot } from '../src/lib/theme.ts'

function fakeRoot(): ThemeRoot & { tokens: Map<string, boolean> } {
  const tokens = new Map<string, boolean>()
  return {
    tokens,
    classList: {
      toggle(token: string, force?: boolean) {
        const value = force ?? !tokens.get(token)
        tokens.set(token, value)
        return value
      },
    },
    style: { colorScheme: '' },
  }
}

test('stored theme wins, otherwise the system preference decides', () => {
  assert.equal(isTheme('dark'), true)
  assert.equal(isTheme('light'), true)
  assert.equal(isTheme('auto'), false)
  assert.equal(resolveTheme('dark', false), 'dark')
  assert.equal(resolveTheme('light', true), 'light')
  assert.equal(resolveTheme(null, true), 'dark')
  assert.equal(resolveTheme(undefined, false), 'light')
  assert.equal(resolveTheme('invalid', true), 'dark', 'an invalid stored value falls back to the system')
  assert.equal(resolveTheme('invalid', false), 'light')
})

test('toggle flips between the two supported themes', () => {
  assert.equal(nextTheme('dark'), 'light')
  assert.equal(nextTheme('light'), 'dark')
  assert.equal(nextTheme(nextTheme('light')), 'light')
})

test('applyTheme toggles the dark class and color-scheme on the root', () => {
  const root = fakeRoot()
  applyTheme('dark', root)
  assert.equal(root.tokens.get('dark'), true)
  assert.equal(root.style.colorScheme, 'dark')
  applyTheme('light', root)
  assert.equal(root.tokens.get('dark'), false)
  assert.equal(root.style.colorScheme, 'light')
  applyTheme('dark', null)
  applyTheme('dark', undefined)
})

test('system preference reader tolerates missing or throwing matchMedia', () => {
  assert.equal(prefersDarkScheme(undefined), false)
  assert.equal(prefersDarkScheme(query => ({ matches: query.includes('prefers-color-scheme: dark') })), true)
  assert.equal(prefersDarkScheme(() => { throw new Error('denied') }), false)
})
