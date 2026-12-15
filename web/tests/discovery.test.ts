import assert from 'node:assert/strict'
import test from 'node:test'
import { discoverySections, neighboringWorks, spotlightAlternatives } from '../src/lib/discovery.ts'
import type { FeedItem } from '../src/lib/saved-feed.ts'

function entry(id: number, cover = String(id), extra = {}): FeedItem {
  return { work: { id: `work-${id}`, defaultVersionId: `v-${id}`, state: 'active', cover, ...extra }, bookmark: null } as FeedItem
}

test('the feature pair puts the interactive work first and never drops a card', () => {
  const lead = entry(1,'landscape',{ featured:true, showcase:{ headline:'A' } })
  const sample = entry(2,'notes',{ featured:true, showcase:{ headline:'B', examples:[{before:'notes',after:'sample'}] } })
  const items = [sample,lead,entry(3,'x'),entry(4,'x'),entry(5,'y',{state:'archived'}),entry(6,'z',{defaultVersionId:null}),entry(7),entry(8),entry(9)]
  const { highlights, shelf, remaining } = discoverySections(items)
  assert.deepEqual(highlights, [lead,sample])
  assert.deepEqual(shelf, [items[2],items[6],items[7],items[8]])
  assert.deepEqual(remaining, items.slice(3,6))
  assert.deepEqual(new Set([...highlights,...shelf,...remaining]), new Set(items))
})

test('small or repetitive catalogues keep the grid, including works without a default version', () => {
  const items = Array.from({ length: 8 }, (_, i) => entry(i, 'shared'))
  for (const group of [items, items.slice(0, 2), []]) {
    assert.deepEqual(discoverySections(group), { highlights: [], shelf: [], remaining: group })
  }
})

test('sequential browsing respects the current list and skips inaccessible entries', () => {
  const items = [entry(1),entry(2,'cover',{defaultVersionId:null}),entry(3),entry(4),entry(5)]
  items[3].bookmark = { readable: false } as FeedItem['bookmark']
  assert.deepEqual(neighboringWorks(items, 'work-3'), [items[0].work,items[4].work])
  assert.deepEqual(neighboringWorks(items, 'work-1'), [undefined,items[2].work])
  assert.equal(neighboringWorks(items, 'missing'), null)
})

test('automatically illustrated works can share the shelf even when the template key is title', () => {
  const items = Array.from({ length: 8 }, (_, i) => entry(i, 'title', { title: `Work ${i}` }))
  assert.equal(discoverySections(items).shelf.length, 7)
})


test('featured choices mix recent results with examples even when covers share a family', () => {
  const sample = { showcase: { headline: 'A', examples: [{ before: 'input', after: 'result' }] } }
  const shelf = [entry(1), entry(2), entry(3), entry(4), entry(5, 'city', sample)]
  const remaining = [entry(6, 'notes', { ...sample, state: 'archived' }), entry(7, 'city', sample)]
  assert.deepEqual(spotlightAlternatives(shelf, remaining).map(work => work.id), ['work-1', 'work-2', 'work-5', 'work-7'])
  assert.deepEqual(spotlightAlternatives([], []), [])
})

test('personal works keep their ranking across pagination and stay out of the public grid', () => {
  const lead = entry(1, 'ridge', { featured:true, showcase:{ headline:'A' }, visibility:'public' })
  const first = entry(2,'x',{ visibility:'public' }), later = entry(3,'y',{ visibility:'public' })
  const items = [lead,first,entry(4)]
  const recommendations = [lead,later,first,first].map(item => ({ work:item.work, reason:'following' }))
  for (const page of [items, [...items,later]]) {
    const { highlights, shelf, remaining } = discoverySections(page, recommendations)
    assert.deepEqual(highlights, [lead])
    assert.deepEqual(shelf.map(item => item.work), [later.work, first.work])
    assert.equal(shelf[1].recommendation?.reason, 'following')
    assert.deepEqual(remaining, [items[2]])
    assert.deepEqual(neighboringWorks([...highlights, ...shelf, ...remaining], later.work.id), [lead.work, first.work])
  }
  assert.deepEqual(discoverySections(items).remaining, [first,items[2]])
})

test('an exploration slot alone cannot replace the public shelf', () => {
  const page = Array.from({ length: 9 }, (_, i) => entry(i))
  const picks = [{ work:entry(20,'x',{ visibility:'public' }).work, reason:'explore' },
    { work:entry(21,'y',{ visibility:'private' }).work, reason:'following' },
    { work:entry(22,'z',{ visibility:'public', state:'archived' }).work, reason:'inspired' }]
  assert.deepEqual(discoverySections(page,picks), discoverySections(page))
})
