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

const card = {
  id: 'wk_1', title: '周报速写', packageName: '@linjian/weekly-notes', kind: 'skill', kindStatus: 'resolved', kindSource: 'auto',
  docSubtype: null, summary: '整理周报。', owner: { id: 'usr_author', displayName: '林见' },
  visibility: 'public', state: 'active', archived: false, archivedAt: null, moderation: { state: 'clear' },
  allowFork: true, featured: false, defaultVersionId: 'ver_1', latestVersion: { id: 'ver_1', semver: 'v1.0.0', prerelease: false },
  tags: [], likes: 0, liked: false, bookmarked: true, previewAvailable: false,
  license: { kind: 'spdx', id: 'MIT', name: 'MIT License', url: null, file: 'LICENSE', text: null },
  copyright: { holder: '林见', years: '2026', notice: '© 2026 林见', files: [] },
  licenseConflict: false, licenseSource: 'user',
  stats: { views: null, installs: 5, likes: 0, bookmarks: 1, forks: 0 }, forkedFrom: null,
  capabilities: { canFork: true, canEdit: false, canPublish: false, canArchive: false, canManageIssues: false },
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

test('only detail view requests carry analytics headers; other metadata reads do not', async () => {
  const stub = installFetch(async () => jsonResponse({ work: card, version: null }))
  try {
    const plain = await api.getWork('wk_1', 'ver_1')
    assert.equal(plain.work.id, 'wk_1')
    assert.equal(stub.calls[0].url, '/api/works/wk_1?version=ver_1')
    assert.equal(new Headers(stub.calls[0].init.headers).get('X-Yaji-Surface'), null)
    assert.equal(stub.calls[0].init.cache, undefined)

    await api.getWork('wk_1', 'ver_1', { trackView: true, referrerSource: 'feed' })
    assert.equal(stub.calls[1].init.cache, 'no-store', '计浏览的详情读取必须绕过 HTTP 缓存')
    const headers = new Headers(stub.calls[1].init.headers)
    assert.equal(headers.get('X-Yaji-Surface'), 'web')
    assert.equal(headers.get('X-Yaji-Referrer-Source'), 'feed')
  } finally {
    stub.restore()
  }
})

test('public creation discovery sends its mode with the other composed filters', async () => {
  const stub = installFetch(async ({ url }) => jsonResponse({
    items: [url.includes('creation=method') ? { ...card, methodTask: '按模板整理周报' } : card], nextCursor: null,
  }))
  try {
    const page = await api.listWorks({ creation: 'method', q: '周报', kind: 'skill', tags: ['写作'], environment: 'offline', limit: 12 })
    const query = new URL(stub.calls[0].url, 'http://yaji.test').searchParams
    assert.equal(query.get('creation'), 'method')
    assert.equal(query.get('q'), '周报')
    assert.equal(query.get('kind'), 'skill')
    assert.equal(query.get('tags'), '写作')
    assert.equal(query.get('environment'), 'offline')
    assert.equal(page.items[0].methodTask, '按模板整理周报')
    const plain = await api.listWorks({ q: '周报' })
    assert.equal(new URL(stub.calls[1].url, 'http://yaji.test').searchParams.has('creation'), false)
    assert.equal(plain.items[0].methodTask, undefined)
    await api.listWorks({ creation: 'result', cursor: 'next 2' })
    const next = new URL(stub.calls[2].url, 'http://yaji.test').searchParams
    assert.equal(next.get('creation'), 'result')
    assert.equal(next.get('cursor'), 'next 2')
  } finally {
    stub.restore()
  }
})

test('topic and reply writes send only the fixed work and version card references', async () => {
  const workCard = { workId: 'wk_shared', versionId: 'ver_fixed' }
  const stub = installFetch(async call => {
    const body = JSON.parse(String(call.init.body)) as { workCard?: { workId: string; versionId: string } }
    return call.url.includes('/replies')
      ? jsonResponse({ reply: { id: 'trp_1', topicId: 'top_1', body: '分享一下', author: { id: 'usr_1', displayName: '林见' }, workCard: { ...body.workCard, kind: 'doc', title: '萤火来信', author: '陈鹿', authorId: 'usr_creator', cover: 'night', semver: '1.2.0' } } })
      : jsonResponse({ topic: { id: 'top_1', workId: 'wk_host', body: '我做了一版', author: { id: 'usr_1', displayName: '林见' }, workCard: { ...body.workCard, kind: 'doc', title: '萤火来信', author: '陈鹿', authorId: 'usr_creator', cover: 'night', semver: '1.2.0' } } })
  })
  try {
    const topic = await api.createWorkTopic('wk_host', '我做了一版', workCard)
    const reply = await api.replyToTopic('top_1', '分享一下', workCard)
    assert.equal(topic.workCard?.versionId, 'ver_fixed')
    assert.equal(reply.workCard?.versionId, 'ver_fixed')
    for (const call of stub.calls) {
      assert.deepEqual(JSON.parse(String(call.init.body)), {
        body: call.url.includes('/replies') ? '分享一下' : '我做了一版',
        workCard,
      })
    }
  } finally {
    stub.restore()
  }
})

test('bookmarks are work-level: PUT without versionId and DELETE, saved feed keeps work status', async () => {
  const stub = installFetch(async call => {
    if (call.url === '/api/me/bookmarks') return jsonResponse({ items: [{ work: card, bookmarkedAt: '2026-12-01T10:00:00Z', readable: true }] })
    if (call.url === '/api/works/wk_1/bookmark') return jsonResponse({ bookmarked: (call.init.method ?? 'GET') === 'PUT' })
    return jsonResponse({})
  })
  try {
    const page = await api.meBookmarks()
    assert.equal(page.items[0].work.id, 'wk_1')
    assert.equal(page.items[0].bookmarkedAt, '2026-12-01T10:00:00Z')
    assert.equal(page.items[0].readable, true)
    assert.equal('versionId' in page.items[0], false)
    assert.deepEqual(await api.bookmark('wk_1'), { bookmarked: true })
    const putCall = stub.calls[1]
    assert.equal(putCall.url, '/api/works/wk_1/bookmark')
    assert.equal(putCall.init.method, 'PUT')
    assert.equal(putCall.init.body, undefined, 'the bookmark body may be omitted')
    assert.deepEqual(await api.unbookmark('wk_1'), { bookmarked: false })
    assert.equal(stub.calls[2].init.method, 'DELETE')
  } finally {
    stub.restore()
  }
})

test('archive, restore and permanent delete use the work lifecycle endpoints and return the WorkCard', async () => {
  const stub = installFetch(async call => {
    if (call.url.endsWith('/api/works/wk_1/archive')) return jsonResponse({ ...card, state: 'archived', archived: true, archivedAt: '2026-12-01T10:00:00Z' })
    if (call.url.endsWith('/api/works/wk_1/unarchive')) return jsonResponse(card)
    if (call.url.endsWith('/api/works/wk_1') && call.init.method === 'DELETE') return jsonResponse({ deleted: true })
    return jsonResponse({})
  })
  try {
    const archived = await api.archiveWork('wk_1')
    assert.equal(archived.state, 'archived')
    assert.equal(archived.archived, true)
    const restored = await api.unarchiveWork('wk_1')
    assert.equal(restored.state, 'active')
    assert.deepEqual(await api.deleteWork('wk_1'), { deleted: true })
    assert.equal(stub.calls[0].init.method, 'POST')
    assert.equal(stub.calls[2].init.method, 'DELETE')
  } finally {
    stub.restore()
  }
})

test('package resolution and availability use the /api/packages routes', async () => {
  const stub = installFetch(async call => {
    if (call.url === '/api/packages/linjian/weekly-notes') return jsonResponse({
      package: '@linjian/weekly-notes', owner: { id: 'usr_author', username: 'linjian', displayName: '林见' },
      visibility: 'public', archived: false, moderation: { state: 'clear' },
      distTags: { latest: '1.0.0', next: null }, defaultVersionId: 'ver_1',
      latestVersion: { id: 'ver_1', semver: '1.0.0', prerelease: false }, versions: [], license: null, copyright: null,
      origin: { instanceId: 'yaji-local', package: '@linjian/weekly-notes' },
    })
    if (call.url === '/api/packages/linjian/weekly-notes/1.0.0') return jsonResponse({
      package: '@linjian/weekly-notes', version: '1.0.0', versionId: 'ver_1', prerelease: false, digest: 'sha256:aaa',
      integrity: 'sha512-x', dist: { sha256: 'sha256:dist', size: 10, format: 'tgz-v1' }, tarballUrl: 'https://example.invalid/d',
      license: null, licenseSource: 'user', copyright: null, licenseConflict: false,
    })
    if (call.url.startsWith('/api/packages/availability')) return jsonResponse({ slug: 'weekly-notes', normalized: 'weekly-notes', generated: false, available: false, suggestions: ['weekly-notes-2'], reason: 'taken' })
    return jsonResponse({})
  })
  try {
    const metadata = await api.getPackage('linjian', 'weekly-notes')
    assert.equal(metadata.distTags.latest, '1.0.0')
    const resolved = await api.resolvePackage('linjian', 'weekly-notes', '1.0.0')
    assert.equal(resolved.versionId, 'ver_1')
    assert.equal(resolved.dist?.format, 'tgz-v1')
    const availability = await api.checkPackageAvailability('weekly-notes')
    assert.equal(availability.available, false)
    assert.equal(availability.generated, false)
    assert.deepEqual(availability.suggestions, ['weekly-notes-2'])
  } finally {
    stub.restore()
  }
})

test('owner and admin governance endpoints use the P1 takedown/appeal routes', async () => {
  const stub = installFetch(async call => {
    if (call.url === '/api/works/wk_1/moderation') return jsonResponse({ state: 'taken_down', canAppeal: true, action: { id: 'mod_1', scope: 'work', category: 'copyright', reasonPublic: '', reasonInternal: '证明', createdAt: null }, appeal: null })
    if (call.url === '/api/works/wk_1/appeals') return jsonResponse({ id: 'apl_1', workId: 'wk_1', actionId: 'mod_1', status: 'open', message: '已获授权', createdAt: null })
    if (call.url === '/api/me/appeals') return jsonResponse({ items: [{ id: 'apl_1', workId: 'wk_1', workTitle: '周报速写', status: 'rejected', message: '已获授权', createdAt: null, decidedAt: null, decisionReason: '证据不足' }] })
    if (call.url.startsWith('/api/admin/appeals?status=open')) return jsonResponse({ items: [{ id: 'apl_1', workId: 'wk_1', workTitle: '周报速写', status: 'open', message: '已获授权', createdAt: null, decidedAt: null, decisionReason: null, work: { id: 'wk_1', title: '周报速写', packageName: '@linjian/weekly-notes', owner: { id: 'usr_author', displayName: '林见' } } }] })
    if (call.url === '/api/admin/appeals/apl_1/decide') return jsonResponse({ id: 'apl_1', status: 'accepted', decidedAt: '2026-12-02T10:00:00Z', restored: true })
    if (call.url === '/api/admin/works/wk_1/takedown') return jsonResponse({ moderationActionId: 'mod_1' })
    if (call.url === '/api/admin/works/wk_1/restore') return jsonResponse({ moderationActionId: 'mod_2' })
    if (call.url === '/api/admin/works/wk_1/versions/ver_1/takedown') return jsonResponse({ moderationActionId: 'mod_3' })
    if (call.url === '/api/admin/works/wk_1/versions/ver_1/restore') return jsonResponse({ moderationActionId: 'mod_4' })
    if (call.url === '/api/admin/moderation') return jsonResponse({ counts: { pendingAppeals: 1, quarantinedVersions: 0, takenDownWorks: 1 }, works: [], quarantined: [] })
    if (call.url === '/api/admin/registry') return jsonResponse({ available: true, distCount: 1, missingDist: 0, pendingPurges: 0, checkedAt: null })
    return jsonResponse({})
  })
  try {
    const detail = await api.workModeration('wk_1')
    assert.equal(detail.state, 'taken_down')
    const submission = await api.submitAppeal('wk_1', { message: '已获授权' })
    assert.equal(submission.status, 'open')
    const mine = await api.myAppeals()
    assert.equal(mine.items[0].decisionReason, '证据不足')
    const admin = await api.adminAppeals('open')
    assert.equal(admin.items[0].work.packageName, '@linjian/weekly-notes')
    const decision = await api.decideAppeal('apl_1', { decision: 'accepted', reason: '授权有效' })
    assert.equal(decision.restored, true)
    await api.adminTakedownWork('wk_1', { category: 'copyright', internalReason: '权利人证明' })
    await api.adminRestoreWork('wk_1', { actionId: 'mod_1', internalReason: '申诉通过' })
    await api.adminTakedownVersion('wk_1', 'ver_1', { category: 'malware', internalReason: '扫描命中' })
    await api.adminRestoreVersion('wk_1', 'ver_1', { actionId: 'mod_3', internalReason: '误报' })
    const moderation = await api.adminModeration()
    assert.equal(moderation.counts.takenDownWorks, 1)
    const health = await api.adminRegistry()
    assert.equal(health.available, true)
    assert.equal(stub.calls[4].init.method, 'POST')
    assert.match(String(stub.calls[4].init.body), /"decision":"accepted"/)
  } finally {
    stub.restore()
  }
})

test('multipart upload skeleton sends the part digest header and completes with the total digest', async () => {
  const stub = installFetch(async call => {
    if (call.url === '/api/transfers/uploads') return jsonResponse({ uploadId: 'up_1', mode: 'multipart', partSize: 1024, partCount: 2, parts: [], expiresAt: '2026-12-01T11:00:00Z' })
    if (call.url === '/api/transfers/uploads/up_1/parts/1') return jsonResponse({ partNo: 1, size: 4, sha256: 'b'.repeat(64), receivedParts: [1] })
    if (call.url === '/api/transfers/uploads/up_1/complete') return jsonResponse({ uploadId: 'up_1', status: 'uploaded', sha256: 'a'.repeat(64), size: 2048 })
    if (call.url === '/api/transfers/uploads/up_1') return jsonResponse({ mode: 'multipart', partSize: 1024, partCount: 2, receivedParts: [1], missingParts: [2], sha256: null, size: 2048, status: 'uploading', expiresAt: null })
    return jsonResponse({})
  })
  try {
    const session = await api.createUpload({ filename: 'work.zip', size: 2048, sha256: 'a'.repeat(64), mode: 'multipart', partSize: 1024 })
    assert.equal(session.uploadId, 'up_1')
    assert.equal(session.partSize, 1024)
    const part = await api.uploadPart('up_1', 1, new Blob(['abcd']), 'b'.repeat(64))
    assert.equal(part.partNo, 1)
    assert.deepEqual(part.receivedParts, [1])
    const partCall = stub.calls[1]
    const headers = new Headers(partCall.init.headers)
    assert.equal(partCall.init.method, 'PUT')
    assert.equal(headers.get('X-Part-Sha256'), 'b'.repeat(64))
    assert.equal(headers.get('Content-Type'), 'application/octet-stream')
    const complete = await api.completeUpload('up_1', { sha256: 'a'.repeat(64), size: 2048 })
    assert.equal(complete.status, 'uploaded')
    const status = await api.uploadStatus('up_1')
    assert.deepEqual(status.receivedParts, [1])
    assert.deepEqual(status.missingParts, [2])
  } finally {
    stub.restore()
  }
})

test('createVersion sends either artifact bytes or a completed uploadId', async () => {
  const stub = installFetch(async () => jsonResponse({ version: { id: 'ver_9', workId: 'wk_1', semver: 'v1.0.0', status: 'ready' } }))
  try {
    const version = await api.createVersion('wk_1', { semver: 'v1.0.0', notes: '首个版本', uploadId: 'up_1', prerelease: true })
    assert.equal(version.id, 'ver_9')
    const body = stub.calls[0].init.body
    assert.ok(body instanceof FormData)
    assert.equal(body.get('uploadId'), 'up_1')
    assert.equal(body.get('artifact'), null)
    assert.equal(body.get('prerelease'), 'true')
    await assert.rejects(api.createVersion('wk_1', { semver: 'v1.0.0', notes: 'x' }), ApiError)
  } finally {
    stub.restore()
  }
})

test('gitImport posts the constrained Git snapshot request', async () => {
  const stub = installFetch(async () => jsonResponse({ version: { id: 'ver_git', workId: 'wk_1', semver: 'v1.0.0', status: 'ready' } }))
  try {
    const version = await api.gitImport('wk_1', { url: 'https://git.example/repo.git', ref: 'main', subdir: 'pkg', semver: 'v1.0.0', notes: 'import' })
    assert.equal(version.id, 'ver_git')
    assert.equal(stub.calls[0].url, '/api/works/wk_1/git-import')
    assert.equal(stub.calls[0].init.method, 'POST')
    assert.deepEqual(JSON.parse(String(stub.calls[0].init.body)), {
      url: 'https://git.example/repo.git', ref: 'main', subdir: 'pkg', semver: 'v1.0.0', notes: 'import',
    })
  } finally {
    stub.restore()
  }
})

test('licenses, work stats and registry file text use the real read-only routes', async () => {
  const stub = installFetch(async call => {
    if (call.url === '/api/licenses') return jsonResponse({ licenses: [{ id: 'MIT', name: 'MIT License', url: 'https://spdx.org/licenses/MIT.html', hasText: true }] })
    if (call.url === '/api/works/wk_1/stats') return jsonResponse({ likes: 1, bookmarks: 1, forks: 0, installs: 0, views: null, comments: 4, installCountVisible: true })
    if (call.url === '/api/registry/packages/linjian/weekly-notes/1.2.0/files/SKILL.md') return new Response('# Skill', { status: 200, headers: { 'content-type': 'text/markdown' } })
    return jsonResponse({})
  })
  try {
    const licenses = await api.licenses()
    assert.deepEqual(licenses, [{ id: 'MIT', name: 'MIT License', url: 'https://spdx.org/licenses/MIT.html', hasText: true }])
    const stats = await api.workStats('wk_1')
    assert.deepEqual(stats, { likes: 1, bookmarks: 1, forks: 0, installs: 0, views: null, comments: 4, installCountVisible: true })
    const text = await api.registryFile('@linjian/weekly-notes', 'v1.2.0', 'SKILL.md')
    assert.equal(text, '# Skill')
    assert.equal(stub.calls[2].url, '/api/registry/packages/linjian/weekly-notes/1.2.0/files/SKILL.md')
    assert.equal(stub.calls[2].init.method, 'GET')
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


test('updateWork sends legalDefaults as part of the documented work patch', async () => {
  const { calls, restore } = installFetch(async () => jsonResponse(card))
  try {
    const defaults = {
      license: { kind: 'spdx' as const, id: 'MIT', name: 'MIT License', url: null, file: null, text: null },
      copyright: null,
    }
    const result = await api.updateWork('wk_1', { legalDefaults: defaults })
    assert.equal(result.id, 'wk_1')
    const call = calls.at(-1)
    assert.ok(call)
    assert.equal(call.url, '/api/works/wk_1')
    assert.equal(call.init.method, 'PATCH')
    assert.deepEqual(JSON.parse(String(call.init.body)), { legalDefaults: defaults })
  } finally { restore() }
})


test('updateWork rejects unknown legacy fields locally and never sends a compatibility PATCH', async () => {
  const { calls, restore } = installFetch(async () => jsonResponse(card))
  try {
    await assert.rejects(
      api.updateWork('wk_1', { summary: 'x', obsoletePointer: 'ver_old' } as never),
      (error: unknown) => error instanceof Error && 'code' in error && (error as { code: string }).code === 'unknown_field',
    )
    assert.equal(calls.length, 0, 'strict decoding must fail before the network request')
  } finally { restore() }
})

test('review uses a read-only fixed target, carries the same snapshot on retries and never silently changes it', async () => {
  const snapshot = 'b'.repeat(64)
  const target = { action: 'publish', workId: 'wk_1', versionId: 'ver_1', allowed: true, snapshot, blockers: [], current: { publiclyVisible: false }, ifApplied: { publiclyVisible: true } }
  const stub = installFetch(async ({ url, init }) => {
    if (init.method === 'POST') return jsonResponse({ error: { code: 'target_changed', message: 'change' } }, 409)
    if (init.method === 'PATCH') return jsonResponse({ approvalId: 'apr_1', outcome: { kind: 'pending_approval' } }, 202)
    return jsonResponse(url.includes('action=share') ? { ...target, action: 'share' } : target)
  })
  try {
    const preview = await api.previewAction('wk_1', 'ver_1', 'publish')
    assert.equal(stub.calls.length, 1)
    assert.equal(stub.calls[0].url, '/api/works/wk_1/versions/ver_1/action-preview?action=publish')
    assert.equal(stub.calls[0].init.cache, 'no-store')
    assert.equal(preview.ifApplied?.publiclyVisible, true)
    for (let i = 0; i < 2; ++i) {
      await assert.rejects(api.publishVersion('wk_1', 'ver_1', preview.snapshot), { code: 'target_changed' })
    }
    assert.equal(stub.calls.length, 3)
    for (const { init } of stub.calls.slice(1)) {
      assert.deepEqual(JSON.parse(String(init.body)), { expectedSnapshot: snapshot })
      assert.equal(new Headers(init.headers).get('X-Yaji-Require-Snapshot'), '1')
      assert.equal(new Headers(init.headers).get('Idempotency-Key'), 'review-' + snapshot)
    }
    const share = await api.previewAction('wk_1', 'ver_1', 'share')
    const result = await api.setVisibility('wk_1', 'public', { versionId: share.versionId, expectedSnapshot: share.snapshot! })
    assert.equal(result.approvalRequired, true)
    assert.deepEqual(JSON.parse(String(stub.calls.at(-1)?.init.body)), { visibility: 'public', versionId: 'ver_1', expectedSnapshot: snapshot })
    await assert.rejects(api.previewAction('wk_1', 'ver_2', 'publish'), { code: 'target_changed' })
    await assert.rejects(api.previewAction('wk_1', 'ver_1', 'resolve', 3), { code: 'target_changed' })
    assert.match(stub.calls.at(-1)!.url, /action=resolve&number=3$/)
  } finally {
    stub.restore()
  }
})

test('reuse preview always uses the current site and only the pin as query data', async () => {
  const mock = installFetch(async () => jsonResponse({}))
  try {
    const pasted = {
      workId: 'wk_1', versionId: 'ver_2', methodVersionId: 'ver_3', origin: 'https://yaji.example',
      part: 3, brief: { changes: 'private' }, path: 'private.txt',
    }
    await api.previewReuse(pasted, new AbortController().signal)
    assert.equal(mock.calls.length, 1)
    const { url, init } = mock.calls[0]
    assert.equal(url, '/api/works/wk_1/versions/ver_2/reuse/preview?origin=https%3A%2F%2Fyaji.example&methodVersionId=ver_3&part=3')
    assert.equal(init.cache, 'no-store')
    assert.equal(init.method ?? 'GET', 'GET')
    assert.ok(!init.body)
  } finally { mock.restore() }
})

test('quality checks use one read-only request tied to the exact work, target and base', async () => {
  const empty = { count: 0, paths: [] }
  const declaration = { license: { kind: 'unspecified' }, required: 0, optional: 0, requirements: [] }
  const result = {
    workId: 'wk_a', versionId: 'ver_b', semver: '1.2.0', formatCheck: 'passed', maintenance: { status: 'feedback_not_public' }, verification: [],
    comparison: { fromVersionId: 'ver_a', fromSemver: '1.0.0', added: empty, modified: empty, removed: empty, changed: [], before: declaration, after: declaration },
  }
  let payload: unknown = result
  const mock = installFetch(async () => jsonResponse(payload))
  try {
    const compare = () => api.getVersionQuality('wk_a', 'ver_b', 'ver_a')
    assert.deepEqual(await compare(), result)
    assert.equal(mock.calls[0].url, '/api/works/wk_a/versions/ver_b/quality?fromVersionId=ver_a')
    assert.equal(mock.calls[0].init.cache, 'no-store')
    for (const mismatch of [
      { workId: 'wk_b' }, { versionId: 'ver_a' }, { comparison: undefined }, { verification: undefined },
      { comparison: { ...result.comparison, fromVersionId: 'ver_other' } },
      { comparison: { ...result.comparison, modified: { paths: [], count: 1 } } },
      { maintenance: {} }, { maintenance: { status: 'feedback_open' } },
      { verification: [{ outcome: 'passed', passed: 0, failed: 1 }] },
      { comparison: { ...result.comparison, after: {} } },
      { formatCheck: undefined }, { semver: undefined },
      ...[
        { versionId: 'ver_other', outcome: 'passed', verificationKind: 'file_check', recordedAt: '2026-12-21T00:00:00Z' },
        { versionId: 'ver_b', outcome: 'passed' },
      ].map(authorVerification => ({ maintenance: { status: 'feedback_open', publicIssues: {
        openCount: 0, fixedCount: 1, fixes: [{ number: 1, title: '公开问题', authorVerification }],
      } } })),
    ]) {
      payload = { ...result, ...mismatch }
      await assert.rejects(compare, (err: unknown) => err instanceof ApiError && err.code === 'target_changed')
    }
    payload = { ...result, comparison: undefined }
    assert.equal((await api.getVersionQuality('wk_a', 'ver_b')).comparison, undefined)
    assert.equal(mock.calls.at(-1)?.url, '/api/works/wk_a/versions/ver_b/quality')
    assert.ok(mock.calls.every(call => (call.init.method ?? 'GET') === 'GET' && !call.init.body))
  } finally { mock.restore() }
})


test('inspection re-reads both the pinned work and version list without adding a view', async () => {
  const version = { id: 'ver_1', workId: card.id, status: 'published', semver: '1.0.0' }
  let fields: Record<string, unknown> = { evidence: [], evidenceUnavailable: true }
  const mock = installFetch(async ({ url }) => url.endsWith('/versions')
    ? jsonResponse({ items: [version] })
    : jsonResponse({ work: card, version: { ...version, ...fields } }))
  const inspect = async () => (await api.getWork(card.id, version.id, { fresh: true })).version
  try {
    assert.equal((await inspect())?.evidenceUnavailable, true)
    fields = {}
    assert.equal((await inspect())?.evidenceUnavailable, true)
    fields = { evidence: [null] }
    assert.equal((await inspect())?.evidenceUnavailable, true)
    fields = { evidence: [] }
    assert.equal((await inspect())?.evidenceUnavailable, false)
    await api.listWorkVersions(card.id)
    assert.equal(mock.calls.at(-1)?.url, '/api/works/wk_1/versions')
    for (const { init } of mock.calls) {
      assert.equal(init.cache, 'no-store')
      assert.equal(new Headers(init.headers).get('X-Yaji-Surface'), null)
    }
  } finally { mock.restore() }
})
