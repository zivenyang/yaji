import assert from 'node:assert/strict'
import test from 'node:test'
import { api, ApiError } from '../src/lib/api.ts'

type FetchCall = { url: string; init: RequestInit }
type MutableGlobal = { fetch: typeof fetch; document?: { cookie: string } }

function installFetch(handler: (call: FetchCall) => Promise<Response>): { calls: FetchCall[]; restore: () => void } {
  const globalObject = globalThis as unknown as MutableGlobal
  const originalFetch = globalObject.fetch
  const originalDocument = globalObject.document
  const calls: FetchCall[] = []
  globalObject.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const call = { url: String(input), init: init ?? {} }
    calls.push(call)
    return handler(call)
  }) as typeof fetch
  globalObject.document = { cookie: 'yaji_csrf=csrf-cookie' }
  return {
    calls,
    restore: () => {
      globalObject.fetch = originalFetch
      if (originalDocument === undefined) delete globalObject.document
      else globalObject.document = originalDocument
    },
  }
}

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

test('writes send cookies and the readable CSRF cookie as X-CSRF-Token', async () => {
  const stub = installFetch(async () => jsonResponse({
    user: { id: 'usr_1', username: 'linjian', displayName: '林见', role: 'member', status: 'active', createdAt: '2026-11-29T10:00:00Z' },
    csrfToken: 'server-csrf',
  }))
  api.setCsrfToken('session-csrf')
  try {
    const result = await api.login('linjian', 'yaji-dev-only')
    assert.equal(result.user.displayName, '林见')
    assert.equal(result.csrfToken, 'server-csrf')
    const call = stub.calls[0]
    const headers = new Headers(call.init.headers)
    assert.equal(call.url, '/api/auth/login')
    assert.equal(call.init.method, 'POST')
    assert.equal(call.init.credentials, 'include')
    assert.equal(headers.get('X-CSRF-Token'), 'csrf-cookie', 'readable cookie wins over the in-memory mirror')
    assert.equal(headers.get('Content-Type'), 'application/json')
  } finally {
    stub.restore()
  }
})

test('saved bookmarks come from /api/me/bookmarks and keep the fixed version and readability', async () => {
  const stub = installFetch(async () => jsonResponse({
    items: [{
      work: {
        id: 'wk_1', title: '周报速写', kind: 'skill', summary: '整理周报。',
        owner: { id: 'usr_author', displayName: '林见' }, visibility: 'public', allowFork: true, featured: false,
        recommendedVersionId: 'ver_recommended', visibleVersionId: 'ver_recommended', tags: ['工作效率'],
        likes: 3, liked: false, bookmarked: true, previewAvailable: false,
        capabilities: { canFork: true, canEdit: false, canPublish: false },
      },
      versionId: 'ver_saved',
      versionStatus: 'withdrawn',
      readable: false,
      unavailableReason: '收藏版本已撤回或不可用',
    }],
  }))
  try {
    const page = await api.meBookmarks()
    assert.equal(stub.calls[0].url, '/api/me/bookmarks', 'the saved feed must not reuse the discovery endpoint')
    assert.equal(page.items[0].versionId, 'ver_saved')
    assert.equal(page.items[0].versionStatus, 'withdrawn')
    assert.equal(page.items[0].readable, false)
    assert.equal(page.items[0].unavailableReason, '收藏版本已撤回或不可用')
    assert.equal(page.nextCursor, null)
  } finally {
    stub.restore()
  }
})

test('user space, following feed and follow writes use the social endpoints', async () => {
  const profile = {
    id: 'usr_author', username: 'linjian', displayName: '林见', role: 'member', status: 'active',
    createdAt: '2026-11-29T10:00:00Z', followers: 1, following: 0, publicWorks: 1, followedByMe: true, isSelf: false,
  }
  const card = {
    id: 'wk_social', title: '关注流作品', kind: 'site', summary: '社交作品',
    owner: { id: 'usr_author', displayName: '林见' }, visibility: 'public', allowFork: false, featured: false,
    recommendedVersionId: 'ver_1', visibleVersionId: 'ver_1', tags: [], likes: 0, liked: false, bookmarked: false,
    previewAvailable: false, capabilities: { canFork: false, canEdit: false, canPublish: false },
  }
  const stub = installFetch(async call => {
    if (call.url.startsWith('/api/users/usr_author/works')) return jsonResponse({ items: [card], nextCursor: 'next' })
    if (call.url.endsWith('/users/usr_author/follow')) return jsonResponse({ followed: (call.init.method ?? 'GET') === 'POST', followers: (call.init.method ?? 'GET') === 'POST' ? 2 : 1 })
    if (call.url.endsWith('/users/usr_author')) return jsonResponse(profile)
    if (call.url.endsWith('/api/me/following')) return jsonResponse({ items: [{ id: 'usr_author', username: 'linjian', displayName: '林见', role: 'member', followedAt: '2026-11-30T08:00:00Z' }] })
    if (call.url.includes('/api/works')) return jsonResponse({ items: [card], nextCursor: null })
    return jsonResponse({})
  })
  try {
    const following = await api.listWorks({ view: 'following' })
    assert.equal(following.items[0].id, 'wk_social')
    assert.match(stub.calls[0].url, /view=following/)
    const space = await api.getUserProfile('usr_author')
    assert.equal(space.followers, 1)
    assert.equal(space.followedByMe, true)
    const works = await api.listUserWorks('usr_author', { limit: 24 })
    assert.equal(works.items[0].title, '关注流作品')
    assert.equal(works.nextCursor, 'next')
    const followingUsers = await api.myFollowing()
    assert.equal(followingUsers.items[0].username, 'linjian')
    assert.deepEqual(await api.followUser('usr_author'), { followed: true, followers: 2 })
    assert.deepEqual(await api.unfollowUser('usr_author'), { followed: false, followers: 1 })
  } finally {
    stub.restore()
  }
})

test('archive, restore and permanent delete use the work lifecycle endpoints', async () => {
  const stub = installFetch(async call => {
    if (call.url.endsWith('/api/works/wk_1/archive')) return jsonResponse({ archived: true })
    if (call.url.endsWith('/api/works/wk_1/unarchive')) return jsonResponse({ archived: false })
    if (call.url.endsWith('/api/works/wk_1') && call.init.method === 'DELETE') return jsonResponse({ deleted: true })
    return jsonResponse({})
  })
  try {
    assert.deepEqual(await api.archiveWork('wk_1'), { archived: true })
    assert.deepEqual(await api.unarchiveWork('wk_1'), { archived: false })
    assert.deepEqual(await api.deleteWork('wk_1'), { deleted: true })
    assert.equal(stub.calls[0].init.method, 'POST')
    assert.equal(stub.calls[2].init.method, 'DELETE')
  } finally {
    stub.restore()
  }
})

test('a 401 notifies the session provider and keeps the unified error fields', async () => {
  const stub = installFetch(async () => jsonResponse({
    error: { code: 'unauthorized', message: '登录已过期', details: { reason: 'expired' }, operationId: 'op_1' },
  }, 401))
  let cleared = 0
  api.setUnauthorizedHandler(() => { cleared += 1 })
  try {
    await assert.rejects(api.listWorks(), (error: unknown) => {
      assert.ok(error instanceof ApiError)
      assert.equal(error.status, 401)
      assert.equal(error.code, 'unauthorized')
      assert.equal(error.message, '登录已过期')
      assert.deepEqual(error.details, { reason: 'expired' })
      assert.equal(error.operationId, 'op_1')
      return true
    })
    assert.equal(cleared, 1)
  } finally {
    api.setUnauthorizedHandler(null)
    stub.restore()
  }
})

test('a failed login does not clear the current session', async () => {
  const stub = installFetch(async () => jsonResponse({
    error: { code: 'invalid_credentials', message: '用户名或密码不正确', details: {} },
  }, 401))
  let cleared = 0
  api.setUnauthorizedHandler(() => { cleared += 1 })
  try {
    await assert.rejects(api.login('linjian', 'wrong-password'), ApiError)
    assert.equal(cleared, 0, 'login failures are form errors, not session-expiry events')
  } finally {
    api.setUnauthorizedHandler(null)
    stub.restore()
  }
})

test('network failures are surfaced as a retryable API error', async () => {
  const stub = installFetch(async () => { throw new TypeError('fetch failed') })
  try {
    await assert.rejects(api.listWorks(), (error: unknown) => {
      assert.ok(error instanceof ApiError)
      assert.equal(error.status, 0)
      assert.equal(error.code, 'network_error')
      return true
    })
  } finally {
    stub.restore()
  }
})
