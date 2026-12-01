import { createServer } from 'node:http'
import { readFile } from 'node:fs/promises'
import { extname, join, normalize, resolve } from 'node:path'

const ROOT = process.env.WEB_DIST ?? '/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/dist'
const PORT = Number(process.env.PORT ?? 8787)
const MANUAL = process.env.MANUAL === '1'

const json = (res, body, status = 200) => {
  res.writeHead(status, { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' })
  res.end(JSON.stringify(body))
}
const fail = (res, status, code, message) => json(res, { error: { code, message, details: {}, operationId: 'op_mock' } }, status)

const adminUser = { id: 'usr_admin', username: 'yaji-admin', displayName: '雅集管理员', role: 'admin', status: 'active', createdAt: '2026-01-01T00:00:00Z' }
const instance = { id: 'yaji-local', mode: 'intranet', registrationEnabled: false, ldapEnabled: false, oidcEnabled: false, previewEnabled: true, publishReview: MANUAL ? 'manual' : 'auto' }

const MIT = { kind: 'spdx', id: 'MIT', name: 'MIT License', url: 'https://spdx.org/licenses/MIT.html', file: 'LICENSE', text: null }
const CUSTOM = { kind: 'custom', id: null, name: '内部资料许可', url: null, file: 'LICENSE', text: '允许内部使用，禁止对外再分发。' }
const COPY = { holder: '雅集编辑部', years: '2024-2026', notice: '© 2024-2026 雅集编辑部', files: ['LICENSE'] }
const dist = size => ({ sha256: `sha256:${'a'.repeat(64)}`, size, format: 'tgz-v1' })
const zipFile = (path, text, contentType = 'text/markdown') => ({ path, size: new TextEncoder().encode(text).length, sha256: `sha256:${'b'.repeat(64)}`, contentType, text })

const owner = { id: 'usr_admin', displayName: '雅集编辑部' }

function version(id, workId, semver, options = {}) {
  const status = options.status ?? 'published'
  return {
    id, workId, semver,
    notes: options.notes ?? (status === 'ready' ? '待确认版权协议后发布。' : '补充示例并修复文档结构。'),
    status, prerelease: options.prerelease ?? false, isDefault: options.isDefault ?? false, isLatest: options.isLatest ?? false,
    digest: `sha256:${'c'.repeat(64)}`, dist: dist(options.distSize ?? 4567),
    license: options.license ?? MIT, copyright: options.copyright ?? COPY,
    licenseConflict: options.licenseConflict ?? false, licenseSource: options.licenseSource ?? 'user',
    formatCheck: 'passed', createdAt: '2026-11-20T09:00:00Z',
    publishedAt: status === 'published' ? '2026-11-20T10:00:00Z' : null, withdrawnAt: null,
    source: { type: 'upload', label: '本地上传', commit: null, urlVisibleToOwner: null },
    preview: options.preview ?? { kind: 'file', entryPath: 'SKILL.md', url: null },
    files: options.files ?? [zipFile('SKILL.md', '# 团队周报助手\n\n根据工作记录汇总进展、风险与下一步。')],
    requirements: options.requirements ?? ['无需公网', 'Claude Code 或 Codex CLI'],
    dependencies: options.dependencies ?? [],
    yajiManifest: {}, evidence: [{ id: 'ev_1', harness: 'Claude Code', harnessVersion: '2.1', environment: '本地工作区', method: '人工', task: '周报整理', outcome: 'passed', date: '2026-11-20', recordedBy: '雅集编辑部' }],
    taskSpec: null, legalDetection: options.legalDetection ?? { license: null, copyright: null },
  }
}

function work(options) {
  return {
    id: options.id, title: options.title, packageName: options.packageName ?? null,
    kind: options.kind ?? null, kindStatus: options.kind ? 'resolved' : 'pending', kindSource: options.kind ? 'auto' : 'auto',
    kindConfidence: options.kind ? (options.kindConfidence ?? 'high') : 'low', docSubtype: options.docSubtype ?? null,
    summary: options.summary ?? '', owner, visibility: options.visibility ?? 'public',
    state: options.state ?? 'active', archived: options.archived ?? (options.state === 'archived'),
    archivedAt: options.archivedAt ?? null, moderation: options.moderation ?? { state: 'clear' },
    allowFork: true, allowDownload: true, showInstallCount: true, issues: { enabled: true, visibility: 'public' },
    featured: options.featured ?? false, defaultVersionId: options.defaultVersionId ?? null,
    latestVersion: options.latestVersion ?? null, tags: options.tags ?? ['示例'],
    cover: options.cover ?? 'ridge', environment: 'offline', network: '无需公网', publishedAt: '2026-11-20T10:00:00Z',
    likes: options.likes ?? 12, liked: false, bookmarked: options.bookmarked ?? false, previewAvailable: true,
    license: options.license ?? MIT, copyright: options.copyright ?? COPY,
    licenseConflict: options.licenseConflict ?? false, licenseSource: options.licenseSource ?? 'user',
    stats: { views: null, installs: options.installs ?? 87, likes: options.likes ?? 12, bookmarks: options.bookmarks ?? 18, forks: 4 },
    forkedFrom: null,
    capabilities: { canFork: true, canEdit: true, canPublish: true, canArchive: true, canManageIssues: true, canAppeal: options.canAppeal ?? false },
  }
}

const sitePreview = { kind: 'web', entryPath: 'index.html', url: null }
const siteFiles = [zipFile('index.html', '<!doctype html><html><body><h1>山行手记</h1><p>路线、天气与补给点。</p></body></html>', 'text/html'), zipFile('routes.json', '{ "routes": [] }', 'application/json')]
const collectionPreview = { kind: 'collection', entryPath: 'README.md', url: null }
const collectionFiles = [
  zipFile('README.md', '# 城市索引\n\n按区域整理城市公共空间与出行提示。'),
  zipFile('docs/东区.md', '# 东区\n\n- 公园\n- 图书馆'),
  zipFile('docs/西区.md', '# 西区\n\n- 河岸步道'),
]
const bundleFiles = [
  zipFile('data/metrics.csv', 'name,value\nvisits,12\n', 'text/csv'),
  zipFile('assets/map.txt', 'binary-placeholder', 'text/plain'),
  zipFile('notes.txt', '混合资料包，只提供清单与下载。', 'text/plain'),
]

const works = {
  wk_stable: work({
    id: 'wk_stable', title: '山行手记', packageName: '@yaji/shan-xing-shou-ji', kind: 'site',
    summary: '记录城市周边路线、天气与补给点；可离线阅读的静态网页。', tags: ['户外', '地图'], cover: 'ridge',
    defaultVersionId: 'ver_s12', latestVersion: { id: 'ver_s13', semver: 'v1.3.0-rc.1', prerelease: true }, installs: 87,
  }),
  wk_archived: work({
    id: 'wk_archived', title: '周报速写', packageName: '@yaji/zhou-bao-su-xie', kind: 'skill',
    summary: '把一周工作记录整理成进展、风险和下一步。', tags: ['工作效率'], cover: 'notes',
    state: 'archived', archivedAt: '2026-11-30T10:00:00Z', defaultVersionId: 'ver_a12',
    latestVersion: { id: 'ver_a12', semver: 'v1.2.0', prerelease: false }, installs: 128,
  }),
  wk_prerelease: work({
    id: 'wk_prerelease', title: '四季植物志', packageName: '@yaji/si-ji-zhi-wu-zhi', kind: 'doc', docSubtype: 'collection',
    summary: '按季节整理城市植物与观察记录。', tags: ['自然', '文档集'], cover: 'atlas',
    defaultVersionId: null, latestVersion: { id: 'ver_p20rc', semver: 'v2.0.0-rc.2', prerelease: true },
  }),
  wk_none: work({
    id: 'wk_none', title: '内网目录插件', packageName: '@yaji/nei-wang-mu-lu', kind: 'plugin',
    summary: '按标题与标签定位内网资料。', tags: ['内网'], cover: 'spectrum',
    defaultVersionId: null, latestVersion: null, installs: 0,
  }),
  wk_collection: work({
    id: 'wk_collection', title: '城市索引', packageName: '@yaji/cheng-shi-suo-yin', kind: 'doc', docSubtype: 'collection',
    summary: '多文档城市公共空间索引。', tags: ['城市', '文档集'], cover: 'atlas',
    defaultVersionId: 'ver_c10', latestVersion: { id: 'ver_c10', semver: 'v1.0.0', prerelease: false },
  }),
  wk_bundle: work({
    id: 'wk_bundle', title: '混合资料包', packageName: '@yaji/hun-he-zi-liao-bao', kind: 'bundle',
    summary: '无明确文档/网页语义的混合文件包。', tags: ['资料'], cover: 'city',
    defaultVersionId: 'ver_b10', latestVersion: { id: 'ver_b10', semver: 'v1.0.0', prerelease: false },
  }),
  wk_conflict: work({
    id: 'wk_conflict', title: '指标口径词典', packageName: '@yaji/zhi-biao-kou-jing', kind: 'doc', docSubtype: 'single',
    summary: '指标定义、样本与注意事项。', tags: ['数据'], cover: 'atlas',
    defaultVersionId: 'ver_k10', latestVersion: { id: 'ver_k10', semver: 'v1.0.0', prerelease: false },
    license: CUSTOM, licenseConflict: true, licenseSource: 'detected',
  }),
  wk_owner: work({
    id: 'wk_owner', title: '社区投稿指南', packageName: '@yaji/she-qu-tou-gao-zhi-nan', kind: 'doc', docSubtype: 'single',
    summary: '投稿范围、版权与审核流程。', tags: ['社区'], cover: 'atlas',
    state: 'taken_down', moderation: { state: 'taken_down' }, defaultVersionId: 'ver_o10',
    latestVersion: { id: 'ver_o10', semver: 'v1.0.0', prerelease: false }, canAppeal: true,
  }),
  wk_studio: work({
    id: 'wk_studio', title: '团队周报助手', packageName: '@yaji/team-weekly', kind: 'skill',
    summary: '团队周报模板与整理助手，支持预发布版本。', tags: ['工作效率', '团队'], cover: 'notes',
    defaultVersionId: 'ver_st12', latestVersion: { id: 'ver_st13', semver: 'v1.3.0-rc.1', prerelease: true }, installs: 64,
  }),
  wk_skill_rc: work({
    id: 'wk_skill_rc', title: '周报助手（预发布）', packageName: '@yaji/weekly-helper', kind: 'skill',
    summary: '用于走查预发布版本二次确认的 Skill。', tags: ['工作效率'], cover: 'notes',
    defaultVersionId: 'ver_krc10', latestVersion: { id: 'ver_krc11', semver: 'v1.1.0-rc.1', prerelease: true },
  }),
}

const versions = {
  wk_stable: [
    version('ver_s12', 'wk_stable', 'v1.2.0', { isDefault: true, preview: sitePreview, files: siteFiles }),
    version('ver_s13', 'wk_stable', 'v1.3.0-rc.1', { prerelease: true, isLatest: true, preview: sitePreview, files: siteFiles }),
  ],
  wk_archived: [
    version('ver_a12', 'wk_archived', 'v1.2.0', { isDefault: true, isLatest: true }),
    version('ver_a11', 'wk_archived', 'v1.1.0'),
  ],
  wk_prerelease: [
    version('ver_p20rc', 'wk_prerelease', 'v2.0.0-rc.2', { prerelease: true, isLatest: true, preview: collectionPreview, files: collectionFiles }),
    version('ver_p19', 'wk_prerelease', 'v1.9.0', { status: 'withdrawn' }),
  ],
  wk_none: [version('ver_n10', 'wk_none', 'v1.0.0', { status: 'withdrawn' })],
  wk_collection: [
    version('ver_c10', 'wk_collection', 'v1.0.0', { isDefault: true, isLatest: true, preview: collectionPreview, files: collectionFiles }),
  ],
  wk_bundle: [
    version('ver_b10', 'wk_bundle', 'v1.0.0', { isDefault: true, isLatest: true, preview: { kind: 'file', entryPath: '', url: null }, files: bundleFiles }),
  ],
  wk_conflict: [
    version('ver_k10', 'wk_conflict', 'v1.0.0', { isDefault: true, isLatest: true, license: MIT, licenseConflict: true, licenseSource: 'detected', preview: { kind: 'document', entryPath: 'README.md', url: null }, files: [zipFile('README.md', '# 指标口径词典\n\n各指标定义与样本。')] }),
  ],
  wk_owner: [
    version('ver_o10', 'wk_owner', 'v1.0.0', { isDefault: true, isLatest: true }),
  ],
  wk_studio: [
    version('ver_st13', 'wk_studio', 'v1.3.0-rc.1', { status: 'ready', prerelease: true, isLatest: true, licenseSource: 'detected', legalDetection: { license: { source: 'license_file', confidence: 'high', spdxId: 'MIT', evidence: ['LICENSE', 'package.json'], conflict: false }, copyright: { source: 'notice_file', confidence: 'medium', notices: ['© 2024-2026 雅集编辑部'], files: ['NOTICE'] } } }),
    version('ver_st12', 'wk_studio', 'v1.2.0', { isDefault: true }),
    version('ver_st11', 'wk_studio', 'v1.1.0'),
  ],
  wk_skill_rc: [
    version('ver_krc11', 'wk_skill_rc', 'v1.1.0-rc.1', { prerelease: true, isLatest: true }),
    version('ver_krc10', 'wk_skill_rc', 'v1.0.0', { isDefault: true }),
  ],
}

const order = Object.keys(works)
const listCards = () => order.map(id => works[id])
const findWork = id => works[id]
const findVersion = (workId, requested) => {
  const items = versions[workId] ?? []
  if (!requested) return null
  return items.find(item => item.id === requested || item.semver === requested) ?? null
}

function filterWorks(query) {
  let items = listCards()
  if (query.get('includeArchived') === 'false' || query.get('state') === 'active') items = items.filter(item => item.state === 'active')
  if (query.get('state') === 'archived') items = items.filter(item => item.state === 'archived')
  const kind = query.get('kind')
  if (kind) items = items.filter(item => item.kind === kind)
  const q = (query.get('q') ?? '').toLowerCase()
  if (q) items = items.filter(item => `${item.title} ${item.summary}`.toLowerCase().includes(q))
  return items.filter(item => item.id !== 'wk_owner')
}

const requests = []
const server = createServer(async (req, res) => {
  const url = new URL(req.url ?? '/', `http://127.0.0.1:${PORT}`)
  const path = url.pathname
  requests.push(`${req.method} ${path}`)
  try {
    if (path.startsWith('/api/')) {
      if (path === '/api/auth/session') return json(res, { user: adminUser, csrfToken: 'mock-csrf', instance })
      if (path === '/api/me') return json(res, adminUser)
      if (path === '/api/me/bookmarks') return json(res, { items: [
        { work: { ...works.wk_stable, bookmarked: true }, bookmarkedAt: '2026-12-01T10:00:00Z', readable: true },
        { work: { ...works.wk_archived, bookmarked: true }, bookmarkedAt: '2026-11-30T10:00:00Z', readable: true },
        { work: { ...works.wk_owner, bookmarked: true }, bookmarkedAt: '2026-11-29T10:00:00Z', readable: false, unavailableReason: '作品已下架' },
      ] })
      if (path === '/api/me/works') return json(res, { items: Object.values(works) })
      if (path === '/api/me/feedback' || path === '/api/me/feedback/todo') return json(res, { items: [] })
      if (path === '/api/transfers/uploads' && req.method === 'POST') return json(res, { uploadId: 'up_mock', mode: 'multipart', partSize: 5242880, partCount: 2, parts: [], url: '/api/transfers/uploads/up_mock', method: 'PUT', headers: {}, expiresAt: '2026-12-01T23:00:00Z' })
      if (path === '/api/transfers/uploads/up_mock' && req.method === 'GET') return json(res, { status: 'uploading', mode: 'multipart', partSize: 5242880, partCount: 2, receivedParts: [], missingParts: [1, 2], sha256: null, size: 0, expiresAt: '2026-12-01T23:00:00Z' })
      if (/^\/api\/transfers\/uploads\/up_mock\/parts\/\d+$/.test(path) && req.method === 'PUT') {
        const partNo = Number(path.split('/').at(-1))
        await new Promise(resolve => setTimeout(resolve, 400))
        return json(res, { partNo, size: Number(req.headers['content-length'] ?? 0), sha256: String(req.headers['x-part-sha256'] ?? ''), receivedParts: partNo === 1 ? [1] : [1, 2] })
      }
      if (path === '/api/transfers/uploads/up_mock/complete' && req.method === 'POST') return json(res, { uploadId: 'up_mock', status: 'uploaded', sha256: 'a'.repeat(64), size: 0 })
      if (path === '/api/me/following') return json(res, { items: [{ id: 'usr_author', username: 'linjian', displayName: '林见', role: 'member', followedAt: '2026-11-30T08:00:00Z' }] })
      if (path === '/api/me/appeals') return json(res, { items: [{ id: 'apl_1', workId: 'wk_owner', workTitle: '社区投稿指南', status: 'open', message: '已获得授权，请复核。', createdAt: '2026-12-01T08:00:00Z', decidedAt: null, decisionReason: null }] })
      if (path.startsWith('/api/users/')) return json(res, { ...adminUser, followers: 3, following: 1, publicWorks: 6, followedByMe: false, isSelf: true })
      if (path === '/api/works' && req.method === 'GET') return json(res, { items: filterWorks(url.searchParams), nextCursor: null })
      if (path === '/api/works' && req.method === 'POST') return json(res, works.wk_studio)
      if (path === '/api/admin/overview') return json(res, { reports: 2, quality: 1, appeals: 1, quarantined: 3, failedJobs: 0, activeMembers: 7 })
      if (path === '/api/admin/works') return json(res, { items: listCards() })
      if (path === '/api/admin/moderation') return json(res, {
        counts: { pendingAppeals: 1, quarantinedVersions: 1, takenDownWorks: 1 },
        works: [{ id: 'wk_owner', title: '社区投稿指南', owner, state: 'taken_down', archived: false, takenDownAt: '2026-11-30T10:00:00Z', latestAction: { id: 'mod_1', scope: 'work', action: 'takedown', category: 'copyright', reasonInternal: '权利人提供了登记证明。', reasonPublic: '权利人投诉，暂停分发。', actor: owner, createdAt: '2026-11-30T10:00:00Z', revokedAt: null } }],
        quarantined: [{ workId: 'wk_collection', workTitle: '城市索引', versionId: 'ver_c09', semver: 'v0.9.0', scanState: 'quarantined', findingsCount: 2, actionId: 'mod_q1', category: 'malware', reasonPublic: '扫描命中可疑脚本。', quarantinedAt: '2026-12-01T09:00:00Z' }],
      })
      if (path === '/api/admin/appeals') return json(res, { items: [{ id: 'apl_1', workId: 'wk_owner', workTitle: '社区投稿指南', status: 'open', message: '已获得授权，请复核。', createdAt: '2026-12-01T08:00:00Z', decidedAt: null, decisionReason: null, work: { id: 'wk_owner', title: '社区投稿指南', packageName: '@yaji/she-qu-tou-gao-zhi-nan', owner } }] })
      if (path === '/api/admin/registry') return json(res, { available: true, distCount: 128, missingDist: 1, pendingPurges: 2, checkedAt: '2026-12-01T10:00:00Z' })
      if (path === '/api/admin/members') return json(res, { items: [{ id: 'usr_admin', username: 'yaji-admin', displayName: '雅集管理员', role: 'admin', status: 'active', emergencyAdmin: false, createdAt: '2026-01-01T00:00:00Z' }, { id: 'usr_author', username: 'linjian', displayName: '林见', role: 'member', status: 'active', emergencyAdmin: false, createdAt: '2026-03-01T00:00:00Z' }] })
      if (path === '/api/admin/reports') return json(res, { items: [] })
      if (path === '/api/admin/quality') return json(res, { items: [] })
      if (path === '/api/approvals') return json(res, { items: MANUAL ? [{ id: 'apr_1', action: 'work.publish', requester: owner, targetId: 'wk_studio', payload: { visibility: 'public' }, status: 'pending', expiresAt: null, createdAt: '2026-12-01T09:00:00Z' }] : [] })
      if (path === '/api/jobs') return json(res, { items: [] })
      if (path === '/api/audit') return json(res, { items: [] })
      const workMatch = path.match(/^\/api\/works\/([^/]+)(?:\/(.*))?$/)
      if (workMatch) {
        const workId = decodeURIComponent(workMatch[1])
        const rest = workMatch[2] ?? ''
        if (workId === 'wk_takedown_public') return fail(res, 410, 'work_taken_down', '该作品因治理原因已下架。')
        const item = findWork(workId)
        if (!item) return fail(res, 404, 'not_found', '作品不存在或不可见。')
        if (!rest) {
          const requested = url.searchParams.get('version')
          let selected = null
          if (requested) {
            selected = findVersion(workId, requested)
            if (!selected) return fail(res, 404, 'version_not_found', '固定版本不存在、已撤回或已隔离。')
          } else if (item.defaultVersionId) {
            selected = (versions[workId] ?? []).find(entry => entry.id === item.defaultVersionId) ?? null
          }
          return json(res, { work: item, version: selected })
        }
        if (rest === 'versions' && req.method === 'POST') {
          const uploaded = version('ver_new', workId, 'v1.0.0', { status: 'ready', prerelease: true, kind: 'doc', docSubtype: 'collection', legalDetection: { license: { source: 'license_file', confidence: 'high', spdxId: 'MIT', evidence: ['LICENSE'], conflict: false }, copyright: { source: 'notice_file', confidence: 'medium', notices: ['© 2024-2026 雅集编辑部'], files: ['NOTICE'] } } })
          uploaded.kind = 'doc'
          uploaded.kindStatus = 'resolved'
          uploaded.kindSource = 'auto'
          uploaded.kindConfidence = 'high'
          uploaded.docSubtype = 'collection'
          uploaded.licenseSource = 'detected'
          return json(res, { version: uploaded, kind: 'doc', kindStatus: 'resolved', kindSource: 'auto', kindConfidence: 'high', docSubtype: 'collection', license: MIT, copyright: COPY, licenseConflict: false, licenseSource: 'detected', legalDetection: uploaded.legalDetection, dist: dist(4567) })
        }
        if (rest === 'versions') return json(res, { items: (versions[workId] ?? []).filter(entry => entry.status !== 'withdrawn' || workId === 'wk_prerelease') })
        if (rest === 'moderation') return json(res, { state: 'taken_down', takenDownAt: '2026-11-30T10:00:00Z', action: { id: 'mod_1', scope: 'work', category: 'copyright', reasonPublic: '权利人投诉，暂停分发。', reasonInternal: '权利人提供了登记证明，等待作者申诉材料。', createdAt: '2026-11-30T10:00:00Z' }, appeal: null, canAppeal: true })
        if (rest === 'bookmark') return json(res, { bookmarked: req.method === 'PUT' })
        if (rest === 'likes') return json(res, { liked: true, count: item.likes + 1 })
        if (rest === 'appeals') return json(res, { id: 'apl_2', workId, actionId: 'mod_1', status: 'open', message: '申诉已提交。', createdAt: '2026-12-01T10:00:00Z' })
        const fileMatch = rest.match(/^versions\/([^/]+)\/file$/)
        if (fileMatch) {
          const found = findVersion(workId, fileMatch[1])
          if (!found) return fail(res, 404, 'version_not_found', '固定版本不存在。')
          const requestedPath = url.searchParams.get('path') ?? ''
          const file = (found.files ?? []).find(item => item.path === requestedPath)
          return json(res, { path: requestedPath, text: file?.text ?? '' })
        }
        const versionMatch = rest.match(/^versions\/([^/]+)(?:\/(.*))?$/)
        if (versionMatch) {
          const versionId = versionMatch[1]
          const action = versionMatch[2] ?? ''
          if (action === 'publish') return json(res, { version: findVersion(workId, versionId), defaultVersionId: item.defaultVersionId, latestVersionId: (versions[workId] ?? [])[0]?.id ?? null })
          if (action === 'withdraw') return json(res, { defaultVersionId: item.defaultVersionId, latestVersionId: item.latestVersion?.id ?? null })
          const found = findVersion(workId, versionId)
          if (!found) return fail(res, 404, 'version_not_found', '固定版本不存在。')
          return json(res, found)
        }
        return fail(res, 404, 'not_found', '未知作品子资源。')
      }
      const packageMatch = path.match(/^\/api\/packages\/([^/]+)\/([^/]+)(?:\/(.+))?$/)
      if (packageMatch) {
        if (url.pathname === '/api/packages/availability') return json(res, { slug: 'team-weekly', normalized: 'team-weekly', available: true, suggestions: [], reason: null })
        if (packageMatch[3] === 'dist') return json(res, { url: '/api/mock-download', sha256: `sha256:${'a'.repeat(64)}`, size: 4567, expiresAt: null })
        return json(res, { package: `@${packageMatch[1]}/${packageMatch[2]}`, version: '1.0.0', versionId: 'ver_x', prerelease: false, digest: 'sha256:x', integrity: 'sha256-x', dist: dist(4567), tarballUrl: null, license: MIT, licenseSource: 'user', copyright: COPY, licenseConflict: false })
      }
      if (path === '/api/transfers/uploads') return json(res, { uploadId: 'up_mock', mode: 'multipart', partSize: 5242880, partCount: 1, parts: [], url: '/api/transfers/uploads/up_mock', method: 'PUT', headers: {}, expiresAt: null })
      return fail(res, 404, 'not_found', `mock 未实现：${req.method} ${path}`)
    }

    const safePath = normalize(path).replace(/^(\.\.(\/|\\|$))+/, '')
    const filePath = resolve(join(ROOT, safePath === '/' ? 'index.html' : safePath))
    if (!filePath.startsWith(resolve(ROOT))) return res.writeHead(403).end('forbidden')
    try {
      const body = await readFile(filePath)
      const type = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.json': 'application/json', '.woff2': 'font/woff2' }[extname(filePath)] ?? 'application/octet-stream'
      res.writeHead(200, { 'content-type': type })
      return res.end(body)
    } catch {
      const html = await readFile(join(ROOT, 'index.html'))
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' })
      return res.end(html)
    }
  } catch (error) {
    console.error(error)
    return fail(res, 500, 'internal', String(error))
  }
})
server.listen(PORT, '127.0.0.1', () => {
  console.log(`mock yaji listening on http://127.0.0.1:${PORT} (manual=${MANUAL})`)
})
