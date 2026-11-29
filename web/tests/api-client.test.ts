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
