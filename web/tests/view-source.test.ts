import assert from 'node:assert/strict'
import test from 'node:test'
import { classifyLinkClick, classifyViewPath, classifyViewUrl } from '../src/lib/view-source.ts'

const origin = 'https://yaji.example.com'

test('classifyViewPath returns only the frozen referrer categories', () => {
  assert.equal(classifyViewPath('/'), 'feed')
  assert.equal(classifyViewPath('/', '?q=agent'), 'search')
  assert.equal(classifyViewPath('/search', '?q=x'), 'search')
  assert.equal(classifyViewPath('/users/usr_1'), 'user')
  assert.equal(classifyViewPath('/works/wk_1'), 'direct')
  assert.equal(classifyViewPath('/studio'), 'direct')
})

test('classifyViewUrl keeps only external domain, never path/query', () => {
  assert.equal(classifyViewUrl('https://news.example.org/a/b?token=secret', origin), 'external:news.example.org')
  assert.equal(classifyViewUrl('https://News.Example.org:8443/a', origin), 'external:news.example.org')
  assert.equal(classifyViewUrl(`${origin}/?q=agent`, origin), 'search')
  assert.equal(classifyViewUrl(`${origin}/works/wk_1`, origin), 'direct')
  assert.equal(classifyViewUrl('http://bad host/x', origin), undefined)
  assert.equal(classifyViewUrl('https://bad host/x', origin), undefined)
})

test('internal link clicks inherit the current page category, not the destination', () => {
  assert.equal(classifyLinkClick(`${origin}/works/wk_1`, '/', '?q=agent', origin), 'search')
  assert.equal(classifyLinkClick('/works/wk_1', '/', '', origin), 'feed')
  assert.equal(classifyLinkClick('/works/wk_1', '/users/usr_1', '', origin), 'user')
  assert.equal(classifyLinkClick(`${origin}/works/wk_1`, '/works/wk_2', '', origin), 'direct')
  assert.equal(classifyLinkClick('https://news.example.org/a/b?x=1', '/works/wk_1', '', origin), 'external:news.example.org')
  assert.equal(classifyLinkClick(`${origin}/studio`, '/', '?q=agent', origin), undefined)
  assert.equal(classifyLinkClick(`${origin}/works/wk_2/issues`, '/', '?q=agent', origin), undefined)
  assert.equal(classifyLinkClick(`${origin}/works/wk_2/analytics`, '/', '?q=agent', origin), undefined)
})

test('classifyViewUrl treats same host over another scheme as external domain', () => {
  assert.equal(classifyViewUrl('http://yaji.example.com/works/wk_1', origin), 'external:yaji.example.com')
})
