import assert from 'node:assert/strict'
import test from 'node:test'
import { creationCaption, discoverySections, publicCreationMode, sequenceWorks, workPosition } from '../src/lib/discovery.ts'
import { feedCardVersionSearch } from '../src/lib/saved-feed.ts'
import type { FeedItem } from '../src/lib/saved-feed.ts'

function entry(id: number, extra = {}): FeedItem {
  return {
    work: {
      id: `work-${id}`,
      defaultVersionId: `v-${id}`,
      state: 'active',
      visibility: 'public',
      owner: { id: `u-${id}` },
      cover: String(id),
      ...extra,
    },
    bookmark: null,
  } as FeedItem
}
const lead = entry(1, { featured: true, showcase: { headline: 'A' }, kind: 'site', previewAvailable: true })
const sample = entry(2, { featured: true, showcase: { headline: 'B', examples: [{ before: 'a', after: 'b' }] } })
const more = entry(3, { showcase: { headline: 'C' }, kind: 'site', previewAvailable: true })
const page = [sample, lead, entry(4), more, entry(5), entry(6)]

test('creation modes stay on public discovery and accept only declared URL choices', () => {
  for (const creation of ['result', 'method']) {
    assert.equal(publicCreationMode({ creation, q: '周报', sort: 'popular' }), creation)
    for (const view of ['saved', 'following']) assert.equal(publicCreationMode({ creation, view }), undefined)
  }
  for (const creation of [undefined, 'all', 'other', ['method'], false, 1]) {
    assert.equal(publicCreationMode({ creation }), undefined)
  }
})

test('a dual-purpose work shows the appropriate caption and opens its displayed default, never the latest prerelease', () => {
  const { work } = entry(4, {
    title: '周报速写', summary: '每周一篇', methodTask: '整理周报', showcase: { headline: '第 8 期' },
    latestVersion: { id: 'v-5', prerelease: true },
  })
  assert.equal(creationCaption(work, 'method'), '整理周报')
  assert.equal(creationCaption(work, 'result'), '第 8 期')
  assert.equal(creationCaption({ ...work, showcase: null }, 'result'), '每周一篇')
  assert.equal(creationCaption(work, undefined), undefined)
  assert.deepEqual(feedCardVersionSearch(work.defaultVersionId), { version: 'v-4' })
  assert.equal(feedCardVersionSearch(), undefined)
})

test('one interactive lead, a reachable sample, and a single grid without duplicate works', () => {
  const { current, choices, cards } = discoverySections([...page, lead])
  assert.equal(current, lead)
  assert.deepEqual(choices, [lead.work, sample.work, more.work])
  assert.deepEqual(
    cards,
    page.filter((item) => item !== lead),
  )
})

test('switching the feature swaps only one grid slot, including across rapid repeated selections', () => {
  const first = discoverySections(page)
  for (let step = 0; step < 30; step++) {
    const picked = first.choices[step % first.choices.length]
    const { current, cards, choices } = discoverySections(page, [], picked.defaultVersionId!)
    assert.deepEqual(choices, first.choices)
    assert.equal(current?.work, picked)
    assert.deepEqual(
      cards,
      first.cards.map((item) => (item.work.id === picked.id ? lead : item)),
    )
    assert.equal(new Set([current, ...cards]).size, page.length)
  }
  assert.equal(discoverySections(page, [], 'v-old').current, lead)
})

test('small or unfeatured collections stay accessible without an empty feature', () => {
  for (const group of [
    [],
    [entry(1)],
    [entry(9, { state: 'archived', showcase: { headline: 'X' } }), entry(3, { defaultVersionId: null })],
  ]) {
    assert.deepEqual(discoverySections(group), { current: undefined, choices: [], cards: group, personal: false })
  }
  const invalid = entry(42, { visibility: 'private', featured: true, showcase: { headline: 'hidden' } })
  assert.deepEqual(discoverySections([...page, invalid]).choices, discoverySections(page).choices)
})

test('pagination cannot reorder the feature or bring a personal recommendation back twice', () => {
  const earlier = [lead, ...Array.from({ length: 23 }, (_, i) => entry(i + 5))]
  const picks = [lead, more, more, earlier[2]].map((item) => ({ work: item.work, reason: 'following' }))
  for (const group of [earlier, [...earlier, more, sample]]) {
    const { current, choices, cards, personal } = discoverySections(group, picks)
    assert.equal(current, lead)
    assert.deepEqual(choices, [lead.work])
    assert.ok(personal)
    assert.deepEqual(
      cards.slice(0, 2).map((item) => item.work),
      [more.work, earlier[2].work],
    )
    assert.equal(cards.length, new Set(cards.map((item) => item.work.id)).size)
    assert.equal(cards[1].recommendation?.reason, 'following')
  }
})

test('exploration-only, private and archived picks never switch a public feed to personal', () => {
  const picks = [
    { work: entry(20).work, reason: 'explore' },
    { work: entry(21, { visibility: 'private' }).work, reason: 'following' },
    { work: entry(22, { state: 'archived' }).work, reason: 'inspired' },
  ]
  assert.deepEqual(discoverySections(page, picks), discoverySections(page))
})

test('continuous browsing has fixed boundaries and skips unreadable or unpinned items', () => {
  const hidden = entry(5)
  hidden.bookmark = { readable: false } as FeedItem['bookmark']
  const items = [
    lead,
    hidden,
    entry(6, { defaultVersionId: null }),
    sample,
    lead,
    entry(8, { state: 'taken_down' }),
    more,
  ]
  const list = sequenceWorks(items)
  assert.deepEqual(list, [lead.work, sample.work, more.work])
  assert.deepEqual(workPosition(list, sample.work.id), { index: 1, total: 3, previous: lead.work, next: more.work })
  assert.equal(workPosition(list, lead.work.id)?.previous, undefined)
  assert.equal(workPosition(list, more.work.id)?.next, undefined)
  assert.equal(workPosition(list, 'missing'), null)
  assert.equal(workPosition([lead.work], lead.work.id), null)
})

test('same-cover works are spaced without losing cards or moving later pages ahead', () => {
  const catalog = [lead, entry(2, { cover: 'book' }), entry(3, { cover: 'book' }), entry(4, { cover: 'sky' })]
  assert.deepEqual(
    discoverySections(catalog).cards.map((item) => item.work.id),
    ['work-2', 'work-4', 'work-3'],
  )
})
