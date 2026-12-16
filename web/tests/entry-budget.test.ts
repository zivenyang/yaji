import assert from 'node:assert/strict'
import test from 'node:test'
import { checkEntryBudget } from '../build/entry-budget.ts'

function chunk(fileName: string, code: string, imports: string[] = []) {
  return { fileName, type: 'chunk' as const, code, imports, isEntry: fileName === 'main' }
}

test('the gallery budget counts UTF-8 and shared imports once, excluding deferred code and styles', () => {
  const size = checkEntryBudget({
    main: chunk('main', '雅集', ['vendor', 'ui']),
    ui: chunk('ui', '1', ['vendor']),
    vendor: chunk('vendor', '2', ['ui']),
    deferred: chunk('deferred', 'x'.repeat(800_000)),
    css: { type: 'asset' },
  })
  assert.deepEqual(size, { bytes: 8, count: 3 })
})

test('the build rejects an empty graph, oversized aggregate or too many boot scripts', () => {
  assert.throws(() => checkEntryBudget({}), /Gallery entry/)
  assert.throws(
    () =>
      checkEntryBudget({
        main: chunk('main', 'a'.repeat(390_000), ['vendor']),
        vendor: chunk('vendor', 'b'.repeat(380_000)),
      }),
    /770000 bytes/,
  )
  const shared = Array.from({ length: 6 }, (_, i) => `part-${i}`)
  assert.throws(
    () =>
      checkEntryBudget({
        main: chunk('main', 'a', shared),
        ...Object.fromEntries(shared.map((name) => [name, chunk(name, 'b')])),
      }),
    /7 scripts/,
  )
})
