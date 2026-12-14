import assert from 'node:assert/strict'
import test from 'node:test'
import { coverSource, type CoverSource } from '../src/lib/cover.ts'

const work: CoverSource = { id: 'wk_1', cover: 'letters', kind: 'prompt', title: '标题助手' }

test('the same artwork follows a work across surfaces, while titles vary a template', () => {
  const url = coverSource(work)
  assert.equal(coverSource({ ...work }), url)
  assert.notEqual(coverSource({ ...work, title: '写作练习' }), url)
  assert.equal(coverSource({ ...work, cover: 'title' }), url)
  assert.notEqual(coverSource({ ...work, cover: 'title', kind: 'doc' }), url)
})

test('only local service images or self-contained prints reach the cover', () => {
  const custom = { ...work, cover: 'upload:abcd' }
  assert.equal(coverSource(custom), '/api/works/wk_1/cover')
  assert.equal(coverSource(custom, true), coverSource(work))
  const title = '<script>private-token</script>'
  for (const cover of ['city', 'mapkit', 'tide', 'letters', 'atlas', 'connector', 'notes', 'spectrum', 'files', 'ridge', '__proto__', 'https://example.com/a', null]) {
    const url = decodeURIComponent(coverSource({ ...work, cover, title }))
    assert.match(url, /^data:image\/svg\+xml;charset=utf-8,<svg/)
    assert.doesNotMatch(url, /<script|private-token|example\.com|href=|<image|NaN|undefined/)
  }
})
