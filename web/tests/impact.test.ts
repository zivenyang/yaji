import assert from 'node:assert/strict'
import test from 'node:test'
import { impactDay, impactDays, validateImpactSearch, type ImpactEvent } from '../src/lib/impact.ts'

const source = {
  workId: 'wk_source', versionId: 'ver_original', title: '原作', author: '作者',
  kind: 'doc', cover: 'atlas', semver: '1.0.0',
} as const

test('creator impact filters preserve one work, time window and pagination in a URL', () => {
  const search = { workId: 'wk_source', range: '7d', page: 2 }
  assert.deepEqual(validateImpactSearch(search), search)
  for (const page of [-1, 0, 1, 1.5, 1000001, '3', ['4']]) {
    assert.deepEqual(validateImpactSearch({ workId: ['not-a-work'], page, range: 'yesterday' }), {
      workId: undefined, page: undefined, range: undefined,
    })
  }
})

test('day groups keep UTC dates and preserve the order of separate events', () => {
  const day = '2026-12-13'
  const items: ImpactEvent[] = [
    { day, kind: 'created_with', creatorId: 'usr_other', source, result: { ...source, workId: 'wk_other', versionId: 'ver_other' } },
    { day, kind: 'thanks', source, thanks: 2 },
    { day: '2026-12-04', kind: 'thanks', source, thanks: 1 },
  ]
  assert.deepEqual(impactDays(items), [{ day, items: items.slice(0, 2) }, { day: '2026-12-04', items: items.slice(2) }])
  assert.deepEqual(impactDays([]), [])
  assert.equal(impactDay(day, 'en-US'), 'Dec 13, 2026')
  assert.match(impactDay(day, 'zh-CN'), /12月13日/)
})
