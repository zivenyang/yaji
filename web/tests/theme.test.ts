import assert from 'node:assert/strict'
import test from 'node:test'
import { applyTheme, isTheme, nextTheme, resolveTheme, type ThemeRoot } from '../src/lib/theme.ts'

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

test('stored theme wins, otherwise open the dark gallery', () => {
  assert.equal(isTheme('dark'), true)
  assert.equal(isTheme('light'), true)
  assert.equal(isTheme('auto'), false)
  assert.equal(resolveTheme('dark'), 'dark')
  assert.equal(resolveTheme('light'), 'light')
  assert.equal(resolveTheme(null), 'dark')
  assert.equal(resolveTheme(undefined), 'dark')
  assert.equal(resolveTheme('invalid'), 'dark')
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
