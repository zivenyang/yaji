// Typed client for the P1 publish/governance contract
// (docs/publish-model-redesign.md §5.1/§5.4/§5.5).
//
// All requests are same-origin, send cookies (`credentials: "include"`) and
// attach the readable `yaji_csrf` cookie as `X-CSRF-Token` on writes. Any 401
// response notifies the AuthProvider so the in-memory session is cleared
// instead of continuing to render stale identity.
import {
  isRecord, mapAccountAnalytics, mapAdminAppeal, mapAdminModeration, mapAdminOverview, mapAdminReportList, mapAppealDecision, mapAppealSubmission,
  mapApproval, mapAudit, mapAuthResult, mapBookmarkView, mapFollowingUser,
  mapFollowResult, mapIdentities, mapIssue, mapIssueComment, mapIssueDetail, mapIssueLabelResponse, mapIssueLabels, mapIssueList, mapIssueResponse,
  mapJob, mapLikeResult, mapMeProfile, mapMember, mapMirrorHealth, mapMyAppeal, mapNotificationList,
  mapReport, mapAdminReport,
  mapLicenseOptions, mapPackageAvailability, mapPackageMetadata, mapPackageResolution, mapPreviewTicket, mapPublishVersionResult,
  mapRegistryCatalogEntry, mapRegistryDiscovery, mapRegistryHealth, mapRegistryManifest, mapRegistryPackument,
  mapSession, mapShowcase, mapWorkTopic, mapWorkTopicDetail, mapTopicReply, mapUploadComplete, mapUploadedVersion, mapUploadPartResult, mapUploadSession, mapUploadStatus, mapUserProfile,
  mapVersionSummary, mapVersionView, mapWorkAnalytics, mapWorkCard, mapWorkModerationDetail, mapWorkStatsResponse, mapWorkView, parseApprovalOutcome, parseErrorBody,
  selectFixedVersion, toPage,
} from './api-mapping.ts'
import { communityTypes, type CommunityType } from './api-types.ts'
import { decodeWorkPatch } from './work-patch.ts'
import type {
  AccountAnalytics, ActionPreview, AdminAppeal, AdminModerationOverview, AdminOverview, AdminReport, AdminReportQuery, AnalyticsRange, AppealDecision, AppealSubmission, Approval, ApprovalOutcome,
  AuditRecord, BookmarkView, CreateIssueInput, CreateLabelInput, CreateUploadInput, CreateVersionInput, CreateWorkInput, DecideAppealInput,
  DecideReportInput, FollowingUser, FollowResult, GitImportInput, Identity, Issue, IssueComment, IssueDetail, IssueLabel, IssueListQuery,
  IssueListResponse, JobRecord, LicenseOption, LikeResult, MarkNotificationsReadInput, MarkNotificationsReadResult,
  MemberSummary, MirrorHealth, ModerateIssueInput, MyAppeal, MeProfile,
  NotificationListResponse, Page, PackageAvailability, PackageMetadata, PackageResolution, PreviewTicket, PublishVersionResult, RegistryCatalogEntry,
  RegistryDiscovery, RegistryHealth, RegistryManifest, RegistryPackument, Report, RestoreInput,
  ReissueVersionInput,
  SessionResponse, SubmitAppealInput, SubmitReportInput, TakedownInput, WorkTopic, WorkTopicDetail, TopicReply, TopicWorkCardInput, TopicIssueInput, TopicIssueReceipt, UpdateIssueInput, UpdateLabelInput, UploadComplete, UploadPartResult, UploadSession, UploadStatus, WorkAnalytics, WorkStatsResponse,
  UpdateVersionInput, User, UserProfile, VersionLegalPatch, VersionSummary, VersionView, WorkCard, WorkModerationDetail, WorkPatch,
  CreationRecipe, ReuseReference, Gallery, GalleryEntry, Recommendation, WorksQuery, WorkView,
} from './api-types.ts'
import type { CurationState, Exhibition, ExhibitionEdit } from './exhibition.ts'
import { matchesReview, type VersionQuality } from './version-quality.ts'
import type { ReusePreview } from './reuse.ts'
import type { ReuseOptions } from './creation.ts'
import type { Credit, ImpactReport, ImpactSearch, ImpactSummary } from './impact.ts'
import { packageApiPath, registryApiPath, registryFileUrl } from './package-ref.ts'

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly details: Record<string, unknown>
  readonly operationId: string | null

  constructor(status: number, code: string, message: string, details: Record<string, unknown> = {}, operationId: string | null = null) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
    this.operationId = operationId
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError
}

export function toApiError(error: unknown): ApiError {
  if (error instanceof ApiError) return error
  if (error instanceof Error) return new ApiError(0, 'client_error', error.message)
  return new ApiError(0, 'client_error', '操作未完成，请稍后重试。')
}

export function isAbortError(error: unknown): boolean {
  return typeof error === 'object' && error !== null && 'name' in error && (error as { name?: string }).name === 'AbortError'
}

function buildQuery(params: Record<string, string | number | boolean | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') continue
    search.set(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ''
}

// Reuse the key only for this exact reviewed action. A changed target yields a new snapshot.
function reviewHeaders(snapshot?: string): Record<string, string> {
  return snapshot ? { 'X-Yaji-Require-Snapshot': '1', 'Idempotency-Key': 'review-' + snapshot } : { 'X-Yaji-Require-Snapshot': '1' }
}

function unwrapWork(payload: unknown): WorkCard {
  if (isRecord(payload) && isRecord(payload.work)) return mapWorkCard(payload.work)
  if (isRecord(payload) && isRecord(payload.data) && isRecord(payload.data.work)) return mapWorkCard(payload.data.work)
  return mapWorkCard(payload)
}

function unwrapData(payload: unknown): unknown {
  return isRecord(payload) && isRecord(payload.data) ? payload.data : payload
}

/**
 * 同源 CSV 下载地址（§6.3）。用 <a download> 而不是 fetch blob：浏览器会带上
 * 当前会话 Cookie，服务端仍按 owner/admin + private,no-store 复核权限。
 */
export function accountAnalyticsExportUrl(range: AnalyticsRange = '30d'): string {
  return `/api/me/analytics/export.csv${buildQuery({ range })}`
}

export function workAnalyticsExportUrl(workId: string, range: AnalyticsRange = '30d'): string {
  return `/api/works/${encodeURIComponent(workId)}/analytics/export.csv${buildQuery({ range })}`
}

class ApiClient {
  private csrfToken: string | null = null
  private unauthorizedHandler: (() => void) | null = null

  setCsrfToken(token: string | null): void {
    this.csrfToken = token
  }

  setUnauthorizedHandler(handler: (() => void) | null): void {
    this.unauthorizedHandler = handler
  }

  private readCsrfCookie(): string | null {
    if (typeof document === 'undefined') return null
    const prefix = 'yaji_csrf='
    const entry = document.cookie.split(';').map(part => part.trim()).find(part => part.startsWith(prefix))
    if (!entry) return null
    const raw = entry.slice(prefix.length)
    try {
      return decodeURIComponent(raw)
    } catch {
      return raw
    }
  }

  private async requestWithStatus<T>(
    path: string,
    init: RequestInit = {},
    options: { skipUnauthorized?: boolean } = {},
  ): Promise<{ status: number; data: T }> {
    const headers = new Headers(init.headers)
    headers.set('Accept', 'application/json')
    const method = (init.method ?? 'GET').toUpperCase()
    const body = init.body
    // 只有字符串 JSON 请求体才自动补 Content-Type；Blob/分片上传自带类型。
    if (typeof body === 'string' && !headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json')
    }
    if (!['GET', 'HEAD', 'OPTIONS'].includes(method)) {
      const csrf = this.readCsrfCookie() ?? this.csrfToken
      if (csrf) headers.set('X-CSRF-Token', csrf)
    }

    let response: Response
    try {
      response = await fetch(path, { ...init, method, headers, credentials: 'include' })
    } catch (error) {
      if (isAbortError(error)) throw error
      throw new ApiError(0, 'network_error', '无法连接雅集服务，请确认服务已启动并检查网络。')
    }

    if (!response.ok) {
      let payload: unknown = null
      try {
        payload = await response.json()
      } catch {
        // A proxy or gateway may answer with HTML; fall back to status codes.
      }
      if (response.status === 401 && !options.skipUnauthorized) this.unauthorizedHandler?.()
      const parsed = parseErrorBody(payload, response.status)
      throw new ApiError(response.status, parsed.code, parsed.message, parsed.details, parsed.operationId)
    }

    if (response.status === 204 || response.status === 205) {
      return { status: response.status, data: undefined as T }
    }
    const text = await response.text()
    if (!text) return { status: response.status, data: undefined as T }
    try {
      return { status: response.status, data: JSON.parse(text) as T }
    } catch {
      return { status: response.status, data: text as unknown as T }
    }
  }

  private async request<T>(path: string, init: RequestInit = {}, options: { skipUnauthorized?: boolean } = {}): Promise<T> {
    return (await this.requestWithStatus<T>(path, init, options)).data
  }

  // ---- auth ----------------------------------------------------------------

  async session(): Promise<SessionResponse> {
    return mapSession(await this.request<unknown>('/api/auth/session', {}, { skipUnauthorized: true }))
  }

  async login(username: string, password: string): Promise<{ user: User; csrfToken: string | null }> {
    return mapAuthResult(await this.request<unknown>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }, { skipUnauthorized: true }))
  }

  async ldapLogin(username: string, password: string): Promise<{ user: User; csrfToken: string | null }> {
    return mapAuthResult(await this.request<unknown>('/api/auth/ldap', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }, { skipUnauthorized: true }))
  }

  async identities(): Promise<Identity[]> {
    return mapIdentities(await this.request<unknown>('/api/me/identities'))
  }

  async bindLDAPIdentity(username: string, password: string): Promise<Identity[]> {
    return mapIdentities(await this.request<unknown>('/api/me/identities/ldap/bind', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }))
  }

  async register(input: { username: string; displayName: string; password: string }): Promise<{ user: User; csrfToken: string | null }> {
    return mapAuthResult(await this.request<unknown>('/api/auth/register', {
      method: 'POST',
      body: JSON.stringify(input),
    }, { skipUnauthorized: true }))
  }

  async logout(): Promise<void> {
    await this.request<unknown>('/api/auth/logout', { method: 'POST' })
  }

  /** `/api/me`：P2 起 stats 为 issuesSubmitted/reportsSubmitted（旧 feedbackSubmitted 已删除）。 */
  async me(): Promise<MeProfile> {
    const payload = await this.request<unknown>('/api/me')
    const record = isRecord(payload) ? payload : {}
    const profile = mapMeProfile(payload)
    if (!profile.id) {
      const fallback = mapSession({ user: isRecord(record.user) ? record.user : payload }).user
      if (fallback) return { ...fallback, stats: profile.stats }
    }
    return profile
  }

  // ---- works / discovery ---------------------------------------------------

  async listWorks(query: WorksQuery = {}, signal?: AbortSignal): Promise<Page<WorkCard>> {
    const payload = await this.request<unknown>(`/api/works${buildQuery({
      q: query.q,
      creation: query.creation,
      kind: query.kind,
      tags: query.tags?.length ? query.tags.join(',') : undefined,
      environment: query.environment,
      sort: query.sort,
      cursor: query.cursor,
      limit: query.limit,
      view: query.view,
      includeArchived: query.includeArchived,
      state: query.state,
    })}`, { signal })
    return toPage(payload, mapWorkCard, ['works', 'items'])
  }

  async exhibition(userId: string, signal?: AbortSignal) {
    return this.request<Exhibition>(`/api/users/${encodeURIComponent(userId)}/exhibition`, { signal, cache: 'no-store' })
  }

  async editExhibition(edit: ExhibitionEdit) {
    return this.request<{ updated: boolean }>('/api/me/exhibition', { method: 'PATCH', body: JSON.stringify(edit) })
  }

  async curation(version: string, signal: AbortSignal) {
    return this.request<CurationState>(`/api/me/curations/${encodeURIComponent(version)}`, { signal, cache: 'no-store' })
  }

  async setCuration(version: string, edit: { enabled: boolean; note?: string; sourceVersionId?: string }) {
    return this.request<{ enabled: boolean }>(`/api/me/curations/${encodeURIComponent(version)}`, { method: 'PUT', body: JSON.stringify(edit) })
  }

  async getUserProfile(userId: string): Promise<UserProfile> {
    return mapUserProfile(await this.request<unknown>(`/api/users/${encodeURIComponent(userId)}`))
  }

  async listUserWorks(userId: string, options: { cursor?: string; limit?: number } = {}): Promise<Page<WorkCard>> {
    const payload = await this.request<unknown>(`/api/users/${encodeURIComponent(userId)}/works${buildQuery({
      cursor: options.cursor,
      limit: options.limit,
    })}`)
    return toPage(payload, mapWorkCard, ['items', 'works'])
  }

  async myFollowing(): Promise<Page<FollowingUser>> {
    const payload = await this.request<unknown>('/api/me/following')
    return toPage(payload, mapFollowingUser, ['items', 'following'])
  }

  /** 归档返回更新后的 WorkCard（§5.1），不再返回裸 archived 布尔。 */
  async archiveWork(workId: string): Promise<WorkCard> {
    return unwrapWork(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/archive`, { method: 'POST' }))
  }

  async unarchiveWork(workId: string): Promise<WorkCard> {
    return unwrapWork(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/unarchive`, { method: 'POST' }))
  }

  async deleteWork(workId: string): Promise<{ deleted: boolean }> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}`, { method: 'DELETE' })
    return { deleted: isRecord(payload) ? payload.deleted === true : true }
  }

  async followUser(userId: string): Promise<FollowResult> {
    return mapFollowResult(await this.request<unknown>(`/api/users/${encodeURIComponent(userId)}/follow`, { method: 'POST' }))
  }

  async unfollowUser(userId: string): Promise<FollowResult> {
    return mapFollowResult(await this.request<unknown>(`/api/users/${encodeURIComponent(userId)}/follow`, { method: 'DELETE' }))
  }

  /**
   * 作品详情读取。只有真正的 Web 详情路由传 `trackView: true`（带
   * `X-Yaji-Surface: web` 供浏览统计）；Issue/预览/Studio 等元数据读取不计数。
   * `referrerSource` 只含短分类（feed/search/user/direct/external:<domain>），
   * 由服务端再次白名单校验，不携带原始 URL。
   */
  async getWork(workId: string, version?: string, options?: { trackView?: boolean; referrerSource?: string; signal?: AbortSignal; fresh?: boolean }): Promise<WorkView> {
    const headers: Record<string, string> = {}
    if (options?.trackView) {
      headers['X-Yaji-Surface'] = 'web'
      if (options.referrerSource) headers['X-Yaji-Referrer-Source'] = options.referrerSource
    }
    const init: RequestInit = { headers, signal: options?.signal }
    if (options?.trackView || options?.fresh) {
      // Issue/Studio 元数据读取曾把同一 URL 放入 30s 公共缓存；详情计数必须真正到服务端。
      init.cache = 'no-store'
    }
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}${buildQuery({ version })}`, init)
    return mapWorkView(payload)
  }

  /** Fixed-version helper used by pages that receive a `?version=` query. */
  async getFixedWork(workId: string, requested?: string | null, options?: { trackView?: boolean; referrerSource?: string }): Promise<{ view: WorkView; version: VersionView | null; missing: boolean }> {
    const view = await this.getWork(workId, requested ?? undefined, options)
    const selected = selectFixedVersion(view, requested)
    return { view, version: selected.version, missing: selected.missing }
  }

  async createWork(input: CreateWorkInput): Promise<WorkCard> {
    return unwrapWork(await this.request<unknown>('/api/works', { method: 'POST', body: JSON.stringify(input) }))
  }

  async updateWork(workId: string, patch: WorkPatch): Promise<WorkCard> {
    const strictPatch = decodeWorkPatch(patch as unknown as Record<string, unknown>)
    return unwrapWork(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}`, {
      method: 'PATCH',
      body: JSON.stringify(strictPatch),
    }))
  }

  /**
   * 公开写入：auto 模式直接 200 WorkCard；manual 模式首次公开仍可能 202。
   * 页面按 approvalRequired 分支，不伪造「已公开」。
   */
  async setWorkCover(workId: string, cover: string): Promise<WorkCard> {
    return unwrapWork(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/cover`, {
      method: 'PATCH',
      body: JSON.stringify({ cover }),
    }))
  }

  async uploadWorkCover(workId: string, image: File): Promise<WorkCard> {
    const form = new FormData()
    form.set('image', image)
    return unwrapWork(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/cover`, {
      method: 'POST',
      body: form,
    }))
  }

  async previewAction(workId: string, versionId: string, action: ActionPreview['action'], number?: number, signal?: AbortSignal) {
    const path = `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/action-preview`
    const preview = await this.request<ActionPreview>(path + buildQuery({ action, number }), { cache: 'no-store', signal })
    if (preview.workId !== workId || preview.versionId !== versionId || preview.action !== action || preview.number !== number ||
        !preview.current || !Array.isArray(preview.blockers) || (preview.allowed && (!preview.snapshot || !preview.ifApplied))) {
      throw new ApiError(409, 'target_changed', '无法核对本次操作的目标，请刷新后重试。')
    }
    return preview
  }

  async setVisibility(workId: string, visibility: 'public' | 'private', review?: { versionId: string; expectedSnapshot: string }): Promise<ApprovalOutcome> {
    const result = await this.requestWithStatus<unknown>(`/api/works/${encodeURIComponent(workId)}`, {
      method: 'PATCH',
      headers: reviewHeaders(review?.expectedSnapshot),
      body: JSON.stringify({ visibility, ...review }),
    })
    return parseApprovalOutcome(result.status, result.data)
  }

  async getShowcase(workId: string, versionId: string, signal?: AbortSignal) {
    const path = `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/showcase`
    return mapShowcase(await this.request<unknown>(path, { cache: 'no-store', signal }))
  }

  async relatedWorks(versionId: string, signal: AbortSignal) {
    return this.request<{ items: GalleryEntry[] }>(`/api/gallery?view=related&versionId=${encodeURIComponent(versionId)}`, { signal, cache: 'no-store' })
  }

  async reuseOptions(workId: string, versionId: string, signal: AbortSignal) {
    return this.request<ReuseOptions>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/reuse`, {
      signal: AbortSignal.any([signal, AbortSignal.timeout(12_000)]),
      cache: 'no-store',
    })
  }

  async previewReuse(ref: ReuseReference, signal: AbortSignal) {
    const { workId, versionId, origin, methodVersionId, exampleNumber, part } = ref
    const query = new URLSearchParams({ origin, methodVersionId })
    if (exampleNumber !== undefined) query.set('exampleNumber', String(exampleNumber))
    if (part !== undefined) query.set('part', String(part))
    return this.request<ReusePreview>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/reuse/preview?${query}`, {
      signal: AbortSignal.any([signal, AbortSignal.timeout(12_000)]), cache: 'no-store',
    })
  }

  async getRecipe(workId: string, versionId: string, signal?: AbortSignal): Promise<CreationRecipe> {
    return this.request<CreationRecipe>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/recipe`, { cache: 'no-store', signal })
  }

  async getVersionQuality(workId: string, versionId: string, fromVersionId?: string, signal?: AbortSignal) {
    const query = fromVersionId === undefined ? '' : `?${new URLSearchParams({ fromVersionId })}`
    const result = await this.request<VersionQuality>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/quality${query}`,
      { signal, cache: 'no-store' },
    )
    if (!matchesReview(result, workId, versionId, fromVersionId)) {
      throw new ApiError(409, 'target_changed', '无法核对目标版本或对比基准。')
    }
    return result
  }

  async listWorkVersions(workId: string, signal?: AbortSignal): Promise<Page<VersionSummary>> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions`, { signal, cache: 'no-store' })
    return toPage(payload, mapVersionSummary, ['versions', 'items'])
  }

  // Read only the file manifests. Never fall back to a tag or fetch file bytes.
  async compareVersionFiles(workId: string, from: string, to: string, signal?: AbortSignal) {
    const manifest = async (versionId: string) => {
      const payload = await this.request<unknown>(
        `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/files`,
        { signal, cache: 'no-store' },
      )
      if (!isRecord(payload) || payload.workId !== workId || payload.versionId !== versionId
        || payload.status !== 'published' || !Array.isArray(payload.items)) {
        throw new ApiError(409, 'target_changed', '无法核对固定版本的文件清单。')
      }
      const hashes = new Map<string, string>()
      for (const file of payload.items) {
        if (!isRecord(file) || typeof file.path !== 'string' || !file.path || hashes.has(file.path)
          || typeof file.sha256 !== 'string' || !/^(?:sha256:)?[a-f0-9]{64}$/i.test(file.sha256)) {
          throw new ApiError(409, 'target_changed', '无法核对文件路径或摘要。')
        }
        hashes.set(file.path, file.sha256.slice(-64).toLowerCase())
      }
      return hashes
    }
    const [before, after] = await Promise.all([manifest(from), manifest(to)])
    const changes: { added: string[]; modified: string[]; removed: string[] } = { added: [], modified: [], removed: [] }
    for (const [path, sha] of after) {
      if (!before.has(path)) changes.added.push(path)
      else if (before.get(path) !== sha) changes.modified.push(path)
    }
    for (const path of before.keys()) if (!after.has(path)) changes.removed.push(path)
    return changes
  }

  async createVersion(workId: string, input: CreateVersionInput): Promise<ReturnType<typeof mapUploadedVersion>> {
    const form = new FormData()
    form.set('semver', input.semver)
    form.set('notes', input.notes)
    if (input.uploadId) form.set('uploadId', input.uploadId)
    else if (input.artifact) form.set('artifact', input.artifact)
    else throw new ApiError(400, 'invalid', '缺少作品包文件或已完成的上传会话。')
    if (input.prerelease !== undefined) form.set('prerelease', String(input.prerelease))
    if (input.license !== undefined && input.license !== null) form.set('license', JSON.stringify(input.license))
    if (input.copyright !== undefined && input.copyright !== null) form.set('copyright', JSON.stringify(input.copyright))
    if (input.previewEntry) form.set('previewEntry', input.previewEntry)
    if (input.creation) form.set('creation', JSON.stringify(input.creation))
    if (input.requirements !== undefined) form.set('requirements', JSON.stringify(input.requirements))
    for (const key of ['sourceProvider', 'sourceUrl', 'sourceRef', 'sourceCommit', 'sourcePath', 'sourceAuthor', 'sourceVisibility', 'sourceRetrievedAt'] as const) {
      const value = input[key]
      if (value) form.set(key, value)
    }
    return mapUploadedVersion(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions`, {
      method: 'POST',
      body: form,
    }))
  }

  async gitImport(workId: string, input: GitImportInput): Promise<ReturnType<typeof mapUploadedVersion>> {
    return mapUploadedVersion(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/git-import`, {
      method: 'POST',
      body: JSON.stringify(input),
    }))
  }

  async reissueVersion(workId: string, versionId: string, input: ReissueVersionInput): Promise<VersionView> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/reissue`, {
      method: 'POST',
      body: JSON.stringify(input),
    })
    return mapVersionView(isRecord(payload) && isRecord(payload.version) ? payload.version : payload)
  }

  /** 发布前确认/覆盖自动发现结果；发布后法务字段不可改（§5.1 PATCH）。 */
  async updateVersionLegal(workId: string, versionId: string, patch: VersionLegalPatch): Promise<VersionView> {
    return mapUploadedVersion(await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}`,
      { method: 'PATCH', body: JSON.stringify(patch) },
    ))
  }

  /** 草稿编辑：版本号/说明/预览入口/预发布/协议/来源；发布后由服务端拒绝。 */
  async updateVersion(workId: string, versionId: string, patch: UpdateVersionInput): Promise<VersionView> {
    const payload = await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}`,
      { method: 'PATCH', body: JSON.stringify(patch) },
    )
    return mapVersionView(isRecord(payload) && isRecord(payload.version) ? payload.version : payload)
  }

  /** 记录作者对协议冲突/低置信度检测的确认（2–500 字理由）；不修改协议快照。 */
  async confirmVersionLicense(workId: string, versionId: string, reason: string): Promise<VersionView> {
    const payload = await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/license-confirmation`,
      { method: 'POST', body: JSON.stringify({ reason }) },
    )
    return mapVersionView(isRecord(payload) && isRecord(payload.version) ? payload.version : payload)
  }

  /** 删除 ready 草稿；已发布/撤回/隔离版本由服务端返回 409。 */
  async deleteVersion(workId: string, versionId: string): Promise<{ deleted: boolean }> {
    const payload = await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}`,
      { method: 'DELETE' },
    )
    return { deleted: isRecord(payload) && payload.deleted === true }
  }

  async publishVersion(workId: string, versionId: string, expectedSnapshot?: string): Promise<PublishVersionResult> {
    return mapPublishVersionResult(await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/publish`,
      { method: 'POST', headers: reviewHeaders(expectedSnapshot), body: expectedSnapshot === undefined ? undefined : JSON.stringify({ expectedSnapshot }) },
    ))
  }

  async withdrawVersion(workId: string, versionId: string, reason: string): Promise<PublishVersionResult> {
    return mapPublishVersionResult(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/withdraw`, {
      method: 'POST',
      body: JSON.stringify({ reason }),
    }))
  }

  async like(workId: string): Promise<LikeResult> {
    return mapLikeResult(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/likes`, { method: 'POST' }))
  }

  /** 作品级收藏：请求体可省略，忽略旧 versionId（§5.1）。 */
  async bookmark(workId: string): Promise<{ bookmarked: boolean }> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/bookmark`, { method: 'PUT' })
    return { bookmarked: isRecord(payload) && typeof payload.bookmarked === 'boolean' ? payload.bookmarked : true }
  }

  async unbookmark(workId: string): Promise<{ bookmarked: boolean }> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/bookmark`, { method: 'DELETE' })
    return { bookmarked: isRecord(payload) && typeof payload.bookmarked === 'boolean' ? payload.bookmarked : false }
  }

  async getFile(workId: string, versionId: string, path: string): Promise<string> {
    const payload = await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/file${buildQuery({ path })}`,
    )
    if (typeof payload === 'string') return payload
    if (isRecord(payload)) {
      if (typeof payload.text === 'string') return payload.text
      if (typeof payload.content === 'string') return payload.content
    }
    return ''
  }

  async previewTicket(workId: string, versionId: string, signal?: AbortSignal): Promise<PreviewTicket> {
    const ticket = mapPreviewTicket(await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/preview-ticket`,
      { method: 'POST', signal },
    ))
    if (!ticket.url) {
      throw new ApiError(0, 'preview_unavailable', '预览票据没有返回可用的独立预览地址。')
    }
    return ticket
  }

  // ---- packages / registry -------------------------------------------------

  async getPackage(owner: string, slug: string): Promise<PackageMetadata> {
    return mapPackageMetadata(await this.request<unknown>(packageApiPath(owner, slug)))
  }

  async resolvePackage(owner: string, slug: string, versionOrTag: string): Promise<PackageResolution> {
    return mapPackageResolution(await this.request<unknown>(
      `${packageApiPath(owner, slug)}/${encodeURIComponent(versionOrTag)}`,
    ))
  }

  async checkPackageAvailability(slug: string): Promise<PackageAvailability> {
    return mapPackageAvailability(await this.request<unknown>(`/api/packages/availability${buildQuery({ slug })}`))
  }

  async registryDiscovery(): Promise<RegistryDiscovery> {
    return mapRegistryDiscovery(await this.request<unknown>('/api/registry/.well-known'))
  }

  async registryCatalog(options: { cursor?: string; since?: string } = {}): Promise<Page<RegistryCatalogEntry>> {
    return toPage(await this.request<unknown>(`/api/registry/catalog${buildQuery({ cursor: options.cursor, since: options.since })}`), mapRegistryCatalogEntry)
  }

  async registryPackument(owner: string, slug: string): Promise<RegistryPackument> {
    return mapRegistryPackument(await this.request<unknown>(registryApiPath(owner, slug)))
  }

  async registryManifest(owner: string, slug: string, versionOrTag: string): Promise<RegistryManifest> {
    return mapRegistryManifest(await this.request<unknown>(
      `${registryApiPath(owner, slug)}/${encodeURIComponent(versionOrTag)}`,
    ))
  }

  /** Registry 只读文件正文（公开、未下架、已发布版本）。 */
  async registryFile(packageName: string, version: string, path: string): Promise<string> {
    const url = registryFileUrl(packageName, version, path)
    if (!url) throw new ApiError(400, 'invalid_package_name', '包名格式无效，无法读取文件。')
    const payload = await this.request<unknown>(url)
    if (typeof payload === 'string') return payload
    if (isRecord(payload)) {
      if (typeof payload.text === 'string') return payload.text
      if (typeof payload.content === 'string') return payload.content
    }
    return ''
  }

  /** 内置 SPDX/CC 协议列表；Studio 的 SPDX 输入使用其 id 建议。 */
  async licenses(): Promise<LicenseOption[]> {
    return mapLicenseOptions(await this.request<unknown>('/api/licenses'))
  }

  /** 公开聚合统计；views 公开，installs 受 showInstallCount 控制。 */
  async workStats(workId: string, signal?: AbortSignal): Promise<WorkStatsResponse> {
    return mapWorkStatsResponse(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/stats`, { signal }))
  }

  // ---- analytics（P3 §6；只返回聚合值，不含个体访客字段） -----------------

  /** GET /api/me/analytics：当前用户拥有的全部作品（含私有/归档/下架）。 */
  async accountAnalytics(range: AnalyticsRange = '30d'): Promise<AccountAnalytics> {
    return mapAccountAnalytics(await this.request<unknown>(`/api/me/analytics${buildQuery({ range })}`), range)
  }

  /** GET /api/works/{workId}/analytics：owner 或 admin（admin 仅公开/已下架）。 */
  async workAnalytics(workId: string, range: AnalyticsRange = '30d'): Promise<WorkAnalytics> {
    return mapWorkAnalytics(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/analytics${buildQuery({ range })}`), range)
  }

  // ---- uploads（P1 分片骨架；页面暂只走单文件 createVersion） ---------------

  async createUpload(input: CreateUploadInput): Promise<UploadSession> {
    return mapUploadSession(await this.request<unknown>('/api/transfers/uploads', {
      method: 'POST',
      body: JSON.stringify(input),
    }))
  }

  /** 分片原始字节上传；服务端用 `X-Part-Sha256`（64 位 hex）校验。 */
  async uploadPart(uploadId: string, partNo: number, data: Blob, sha256Hex: string): Promise<UploadPartResult> {
    return mapUploadPartResult(await this.request<unknown>(`/api/transfers/uploads/${encodeURIComponent(uploadId)}/parts/${partNo}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/octet-stream', 'X-Part-Sha256': sha256Hex },
      body: data,
    }))
  }

  async completeUpload(uploadId: string, input: { sha256: string; size: number }): Promise<UploadComplete> {
    return mapUploadComplete(await this.request<unknown>(`/api/transfers/uploads/${encodeURIComponent(uploadId)}/complete`, {
      method: 'POST',
      body: JSON.stringify(input),
    }))
  }

  async uploadStatus(uploadId: string): Promise<UploadStatus> {
    return mapUploadStatus(await this.request<unknown>(`/api/transfers/uploads/${encodeURIComponent(uploadId)}`))
  }

  // ---- me / reports --------------------------------------------------------

  async galleryThemes(signal: AbortSignal) {
    return this.request<Gallery>('/api/gallery', { signal, cache: 'no-store' })
  }

  async recommendations(signal: AbortSignal): Promise<Recommendation[]> {
    const { items } = await this.request<{ items: Recommendation[] }>('/api/gallery?view=personal&cards=1', { signal, cache: 'no-store' })
    return items.map(({ work, reason, sourceTitle }) => ({ work: mapWorkCard(work), reason, sourceTitle }))
  }

  async setRepresentativeWork(workId: string, versionId: string, enabled: boolean) {
    return this.request<{ enabled: boolean }>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/pick`, {
      method: 'PUT', body: JSON.stringify({ enabled }),
    })
  }

  async meWorks(cursor?: string) {
    const result = await this.request<{ impact: ImpactSummary; pick: GalleryEntry | null; credits: Credit[] }>('/api/me/works' + buildQuery({ cursor }), { cache: 'no-store' })
    return { ...toPage(result, mapWorkCard, ['items']), credits: result.credits, impact: result.impact, pick: result.pick }
  }

  async creatorImpact({ range, workId, page }: ImpactSearch, signal: AbortSignal) {
    return this.request<ImpactReport>(`/api/me/impact${buildQuery({range, workId, page})}`, { signal, cache: 'no-store' })
  }

  /** 作品级收藏快照；服务端最多返回 100 条，无分页游标语义。 */
  async meBookmarks(signal?: AbortSignal): Promise<Page<BookmarkView>> {
    const payload = await this.request<unknown>('/api/me/bookmarks', { signal })
    return toPage(payload, mapBookmarkView, ['bookmarks', 'items'])
  }





  // ---- issues（P2 §3.1） ---------------------------------------------------

  async listWorkIssues(workId: string, query: IssueListQuery = {}): Promise<IssueListResponse> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/issues${buildQuery({
      state: query.state,
      label: query.label,
      author: query.author,
      limit: query.limit,
      cursor: query.cursor,
    })}`)
    return mapIssueList(payload)
  }

  async createIssue(workId: string, input: CreateIssueInput): Promise<Issue> {
    return mapIssueResponse(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/issues`, {
      method: 'POST',
      body: JSON.stringify(input),
    }))
  }

  async getWorkIssue(workId: string, numberOrId: string | number): Promise<IssueDetail> {
    return mapIssueDetail(await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/issues/${encodeURIComponent(String(numberOrId))}`,
    ))
  }

  async getIssue(issueId: string): Promise<IssueDetail> {
    return mapIssueDetail(await this.request<unknown>(`/api/issues/${encodeURIComponent(issueId)}`))
  }

  async updateIssue(workId: string, numberOrId: string | number, patch: UpdateIssueInput): Promise<Issue> {
    return mapIssueResponse(await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/issues/${encodeURIComponent(String(numberOrId))}`,
      { method: 'PATCH', headers: reviewHeaders(patch.expectedSnapshot), body: JSON.stringify(patch) },
    ))
  }

  async deleteIssue(workId: string, numberOrId: string | number): Promise<void> {
    await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/issues/${encodeURIComponent(String(numberOrId))}`,
      { method: 'DELETE' },
    )
  }

  async addIssueComment(issueId: string, body: string): Promise<IssueComment> {
    const payload = await this.request<unknown>(`/api/issues/${encodeURIComponent(issueId)}/comments`, {
      method: 'POST',
      body: JSON.stringify({ body }),
    })
    const record = isRecord(payload) ? (isRecord(payload.comment) ? payload.comment : payload) : {}
    return mapIssueComment(record)
  }

  async updateIssueComment(issueId: string, commentId: string, body: string): Promise<IssueComment> {
    const payload = await this.request<unknown>(
      `/api/issues/${encodeURIComponent(issueId)}/comments/${encodeURIComponent(commentId)}`,
      { method: 'PATCH', body: JSON.stringify({ body }) },
    )
    const record = isRecord(payload) ? (isRecord(payload.comment) ? payload.comment : payload) : {}
    return mapIssueComment(record)
  }

  async deleteIssueComment(issueId: string, commentId: string): Promise<void> {
    await this.request<unknown>(
      `/api/issues/${encodeURIComponent(issueId)}/comments/${encodeURIComponent(commentId)}`,
      { method: 'DELETE' },
    )
  }

  async workLabels(workId: string): Promise<IssueLabel[]> {
    return mapIssueLabels(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/labels`))
  }

  async createWorkLabel(workId: string, input: CreateLabelInput): Promise<IssueLabel> {
    return mapIssueLabelResponse(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/labels`, {
      method: 'POST',
      body: JSON.stringify(input),
    }))
  }

  async updateWorkLabel(workId: string, labelId: string, patch: UpdateLabelInput): Promise<IssueLabel> {
    return mapIssueLabelResponse(await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/labels/${encodeURIComponent(labelId)}`,
      { method: 'PATCH', body: JSON.stringify(patch) },
    ))
  }

  async deleteWorkLabel(workId: string, labelId: string): Promise<void> {
    await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/labels/${encodeURIComponent(labelId)}`,
      { method: 'DELETE' },
    )
  }

  /** role=author 我提交的；role=owner 我维护作品的待办。 */
  async myIssues(role: 'author' | 'owner' = 'author', cursor?: string, limit = 100): Promise<IssueListResponse> {
    return mapIssueList(await this.request<unknown>(`/api/me/issues${buildQuery({ role, cursor, limit })}`))
  }

  /** 拉全量“我提交/我维护”的 Issues，避免 UI 只展示第一页。 */
  async allMyIssues(role: 'author' | 'owner' = 'author'): Promise<IssueListResponse> {
    const items: Issue[] = []
    const seen = new Set<string>()
    let cursor: string | null = null
    let first: IssueListResponse | null = null
    do {
      const page: IssueListResponse = await this.myIssues(role, cursor ?? undefined)
      first ??= page
      items.push(...page.items)
      cursor = page.nextCursor
      if (cursor && seen.has(cursor)) throw new Error('分页游标重复，拒绝把截断结果当成全量')
      if (cursor) seen.add(cursor)
    } while (cursor)
    return { ...(first ?? { items: [], nextCursor: null, openCount: 0, closedCount: 0 }), items, nextCursor: null }
  }

  // ---- 作品话题 ------------------------------------------------------------

  async listWorkTopics(workId: string, query: {limit?:number;cursor?:string} = {}, signal?: AbortSignal): Promise<{items: WorkTopic[]; nextCursor?: string}> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/topics${buildQuery({limit:query.limit,cursor:query.cursor})}`, { signal })
    const record = isRecord(payload) ? payload : {}
    return { items: Array.isArray(record.items) ? record.items.filter(isRecord).map(mapWorkTopic) : [], nextCursor: typeof record.nextCursor === 'string' ? record.nextCursor : undefined }
  }

  async getTopic(topicId: string, signal?: AbortSignal): Promise<WorkTopicDetail> {
    const detail = mapWorkTopicDetail(await this.request<unknown>(`/api/topics/${encodeURIComponent(topicId)}`, {
      signal, cache: 'no-store',
    }))
    if (detail.topic.id !== topicId) throw new ApiError(409, 'target_changed', '话题已变化，请刷新后重试。')
    return detail
  }

  async manageTopicIssue(workId: string, topicId: string, input: TopicIssueInput, key: string): Promise<TopicIssueReceipt> {
    if (input.confirmed !== true || key.length < 8 || key.length > 128) {
      throw new ApiError(400, 'invalid', '请核对后再提交。')
    }
    const body = input.action === 'create'
      ? { action: input.action, title: input.title, body: input.body, versionContextId: input.versionContextId, confirmed: true }
      : { action: input.action, issueId: input.issueId, number: input.number, confirmed: true }
    const result = await this.request<TopicIssueReceipt>(`/api/topics/${encodeURIComponent(topicId)}/issues`, {
      method: 'POST', headers: { 'Idempotency-Key': key }, body: JSON.stringify(body),
    })
    if (result?.topicId !== topicId || result.workId !== workId || result.action !== input.action ||
        typeof result.issueId !== 'string' || !result.issueId || !Number.isSafeInteger(result.number) || result.number < 1 ||
        (input.action !== 'create' && (result.issueId !== input.issueId || result.number !== input.number))) {
      throw new ApiError(409, 'target_changed', '无法核对关联结果，请重新读取话题。')
    }
    return result
  }

  async createWorkTopic(workId: string, body: string, workCard?: TopicWorkCardInput): Promise<WorkTopic> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/topics`, {
      method: 'POST', body: JSON.stringify({body, ...(workCard ? { workCard: { workId: workCard.workId, versionId: workCard.versionId } } : {}) }),
    })
    const record = isRecord(payload) && isRecord(payload.topic) ? payload.topic : payload
    return mapWorkTopic(record)
  }

  async replyToTopic(topicId: string, body: string, workCard?: TopicWorkCardInput): Promise<TopicReply> {
    const payload = await this.request<unknown>(`/api/topics/${encodeURIComponent(topicId)}/replies`, {
      method: 'POST', body: JSON.stringify({body, ...(workCard ? { workCard: { workId: workCard.workId, versionId: workCard.versionId } } : {}) }),
    })
    const record = isRecord(payload) && isRecord(payload.reply) ? payload.reply : payload
    return mapTopicReply(record)
  }

  async moderateTopic(topicId: string, action: 'hide'|'unhide', reason: string): Promise<void> {
    await this.request<unknown>(`/api/admin/topics/${encodeURIComponent(topicId)}/moderate`, { method: 'POST', body: JSON.stringify({action,reason}) })
  }

  async adminDeleteTopicReply(topicId: string, replyId: string, reason: string): Promise<void> {
    await this.request<unknown>(`/api/admin/topics/${encodeURIComponent(topicId)}/replies/${encodeURIComponent(replyId)}`, { method: 'DELETE', body: JSON.stringify({reason}) })
  }

  // ---- reports（P2 §3.1；替代旧 feedback report） -------------------------

  async submitReport(workId: string, input: SubmitReportInput): Promise<Report> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/reports`, {
      method: 'POST',
      body: JSON.stringify(input),
    })
    return mapReport(isRecord(payload) && isRecord(payload.report) ? payload.report : payload)
  }

  /** 我提交的举报状态；响应不含 internalReason。 */
  async myReports(cursor?: string, limit = 100): Promise<Page<Report>> {
    return toPage(await this.request<unknown>(`/api/me/reports${buildQuery({ cursor, limit })}`), mapReport, ['reports', 'items'])
  }

  /** 拉全量“我提交的举报”，避免 Studio 只显示第一页。 */
  async allMyReports(): Promise<Page<Report>> {
    const items: Report[] = []
    const seen = new Set<string>()
    let cursor: string | null = null
    do {
      const page = await this.myReports(cursor ?? undefined)
      items.push(...page.items)
      cursor = page.nextCursor
      if (cursor && seen.has(cursor)) throw new Error('分页游标重复，拒绝把截断结果当成全量')
      if (cursor) seen.add(cursor)
    } while (cursor)
    return { items, nextCursor: null }
  }







  // ---- governance: owner ---------------------------------------------------

  /** 所有者/管理员查看下架状态与理由摘要（§5.1）。 */
  async workModeration(workId: string): Promise<WorkModerationDetail> {
    return mapWorkModerationDetail(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/moderation`))
  }

  /** 所有者申诉：不自动恢复，处理期间下架持续（§3.5.5）。 */
  async submitAppeal(workId: string, input: SubmitAppealInput): Promise<AppealSubmission> {
    return mapAppealSubmission(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/appeals`, {
      method: 'POST',
      body: JSON.stringify(input),
    }))
  }

  async myAppeals(): Promise<Page<MyAppeal>> {
    return toPage(await this.request<unknown>('/api/me/appeals'), mapMyAppeal, ['appeals', 'items'])
  }

  // ---- admin ---------------------------------------------------------------

  async adminOverview(): Promise<AdminOverview> {
    return mapAdminOverview(await this.request<unknown>('/api/admin/overview'))
  }

  async adminWorks(): Promise<Page<WorkCard>> {
    return toPage(await this.request<unknown>('/api/admin/works'), mapWorkCard, ['works', 'items'])
  }

  async featureWork(workId: string, featured: boolean, reason: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/admin/works/${encodeURIComponent(workId)}/feature`, {
      method: 'POST',
      body: JSON.stringify({ featured, reason }),
    })) ?? {}
  }

  /** 管理员直接下架作品；立即生效（§3.5.2）。 */
  async adminTakedownWork(workId: string, input: TakedownInput): Promise<unknown> {
    return (await this.request<unknown>(`/api/admin/works/${encodeURIComponent(workId)}/takedown`, {
      method: 'POST',
      body: JSON.stringify(input),
    })) ?? {}
  }

  /** 恢复作品：回到下架前的 visibility + archived_at。 */
  async adminRestoreWork(workId: string, input: RestoreInput): Promise<unknown> {
    return (await this.request<unknown>(`/api/admin/works/${encodeURIComponent(workId)}/restore`, {
      method: 'POST',
      body: JSON.stringify(input),
    })) ?? {}
  }

  /** 单版隔离/撤回；其他版本不受影响。 */
  async adminTakedownVersion(workId: string, versionId: string, input: TakedownInput): Promise<unknown> {
    return (await this.request<unknown>(
      `/api/admin/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/takedown`,
      { method: 'POST', body: JSON.stringify(input) },
    )) ?? {}
  }

  async adminRestoreVersion(workId: string, versionId: string, input: RestoreInput): Promise<unknown> {
    return (await this.request<unknown>(
      `/api/admin/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/restore`,
      { method: 'POST', body: JSON.stringify(input) },
    )) ?? {}
  }

  async adminAppeals(status: 'open' | 'accepted' | 'rejected' = 'open'): Promise<Page<AdminAppeal>> {
    return toPage(await this.request<unknown>(`/api/admin/appeals${buildQuery({ status })}`), mapAdminAppeal, ['appeals', 'items'])
  }

  async decideAppeal(appealId: string, input: DecideAppealInput): Promise<AppealDecision> {
    return mapAppealDecision(await this.request<unknown>(`/api/admin/appeals/${encodeURIComponent(appealId)}/decide`, {
      method: 'POST',
      body: JSON.stringify(input),
    }))
  }

  async adminModeration(): Promise<AdminModerationOverview> {
    return mapAdminModeration(await this.request<unknown>('/api/admin/moderation'))
  }

  /** 只读 Registry/dist 健康；purge 动作在 P2。 */
  async adminRegistry(): Promise<RegistryHealth> {
    return mapRegistryHealth(await this.request<unknown>('/api/admin/registry'))
  }

  /** 管理端举报队列（仅公开/已下架作品），条目含内部理由。 */
  async adminReports(query: AdminReportQuery = {}): Promise<Page<AdminReport>> {
    return mapAdminReportList(await this.request<unknown>(`/api/admin/reports${buildQuery({
      status: query.status,
      category: query.category,
      workId: query.workId,
      limit: query.limit,
      cursor: query.cursor,
    })}`))
  }

  /** 管理端举报队列全量分页；筛选条件变化时从空 cursor 重新拉取。 */
  async allAdminReports(query: Omit<AdminReportQuery, 'cursor'> = {}): Promise<Page<AdminReport>> {
    const items: AdminReport[] = []
    const seen = new Set<string>()
    let cursor: string | null = null
    do {
      const page = await this.adminReports({ ...query, cursor: cursor ?? undefined })
      items.push(...page.items)
      cursor = page.nextCursor
      if (cursor && seen.has(cursor)) throw new Error('分页游标重复，拒绝把截断结果当成全量')
      if (cursor) seen.add(cursor)
    } while (cursor)
    return { items, nextCursor: null }
  }

  /** 举报处置：reviewing/resolved/dismissed；处置不自动下架内容。 */
  async decideReport(reportId: string, input: DecideReportInput): Promise<AdminReport> {
    const payload = await this.request<unknown>(`/api/admin/reports/${encodeURIComponent(reportId)}/decide`, {
      method: 'POST',
      body: JSON.stringify(input),
    })
    return mapAdminReport(isRecord(payload) && isRecord(payload.report) ? payload.report : payload)
  }

  /** 管理员隐藏/恢复公开 Issue（治理动作，不替作者关闭或改产品决策）。 */
  async adminModerateIssue(issueId: string, input: ModerateIssueInput): Promise<Issue> {
    return mapIssueResponse(await this.request<unknown>(`/api/admin/issues/${encodeURIComponent(issueId)}/moderate`, {
      method: 'POST',
      body: JSON.stringify(input),
    }))
  }

  /** 管理员删除违规评论（body `{reason}`）。 */
  async adminDeleteIssueComment(issueId: string, commentId: string, reason: string): Promise<void> {
    await this.request<unknown>(`/api/admin/issues/${encodeURIComponent(issueId)}/comments/${encodeURIComponent(commentId)}`, {
      method: 'DELETE',
      body: JSON.stringify({ reason }),
    })
  }

  // ---- notifications（P2 §2.3） -------------------------------------------

  async myNotifications(options: { unreadOnly?: boolean; limit?: number; cursor?: string } = {}, signal?: AbortSignal): Promise<NotificationListResponse> {
    return mapNotificationList(await this.request<unknown>(`/api/me/notifications${buildQuery({
      unreadOnly: options.unreadOnly ? 1 : undefined,
      limit: options.limit,
      cursor: options.cursor,
    })}`, { signal }))
  }

  async notificationPreferences(signal: AbortSignal): Promise<CommunityType[]> {
    const { muted } = await this.request<{ muted: string[] }>('/api/me/notifications/preferences', { signal })
    return communityTypes.filter(type => muted.includes(type))
  }

  async setNotificationPreferences(muted: CommunityType[]) {
    return this.request<{ muted: CommunityType[] }>('/api/me/notifications/preferences', {
      method: 'PUT', body: JSON.stringify({ muted }),
    })
  }

  async markNotificationsRead(input: MarkNotificationsReadInput): Promise<MarkNotificationsReadResult> {
    const payload = await this.request<unknown>('/api/me/notifications/read', {
      method: 'POST',
      body: JSON.stringify(input),
    })
    const record = isRecord(payload) ? payload : {}
    return {
      updated: typeof record.updated === 'number' ? record.updated : 0,
      unreadCount: typeof record.unreadCount === 'number' ? record.unreadCount : 0,
    }
  }

  /** `GET /api/admin/mirror`：未配置时返回 `{configured:false}`，不伪造健康。 */
  async adminMirror(): Promise<MirrorHealth> {
    return mapMirrorHealth(await this.request<unknown>('/api/admin/mirror'))
  }



  async members(): Promise<Page<MemberSummary>> {
    return toPage(await this.request<unknown>('/api/admin/members'), mapMember, ['members', 'items'])
  }

  async disableMember(userId: string, reason: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/admin/members/${encodeURIComponent(userId)}/disable`, {
      method: 'POST',
      body: JSON.stringify({ reason }),
    })) ?? {}
  }

  async enableMember(userId: string, reason: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/admin/members/${encodeURIComponent(userId)}/enable`, {
      method: 'POST',
      body: JSON.stringify({ reason }),
    })) ?? {}
  }

  /** manual 模式保留；auto 模式后台不显示审批入口（§5.1 / §6.4）。 */
  async approvals(status: 'pending' = 'pending'): Promise<Page<Approval>> {
    return toPage(await this.request<unknown>(`/api/approvals${buildQuery({ status })}`), mapApproval, ['approvals', 'items'])
  }

  async approval(id: string): Promise<Approval> {
    return mapApproval(await this.request<unknown>(`/api/approvals/${encodeURIComponent(id)}`))
  }

  async approve(id: string, reason: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/approvals/${encodeURIComponent(id)}/approve`, {
      method: 'POST',
      body: JSON.stringify({ reason }),
    })) ?? {}
  }

  async deny(id: string, reason: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/approvals/${encodeURIComponent(id)}/deny`, {
      method: 'POST',
      body: JSON.stringify({ reason }),
    })) ?? {}
  }

  async audit(q = '', limit = 50): Promise<Page<AuditRecord>> {
    const payload = await this.request<unknown>(`/api/audit${buildQuery({ q, limit })}`)
    return toPage(payload, mapAudit, ['audit', 'items'])
  }

  async jobs(): Promise<Page<JobRecord>> {
    return toPage(await this.request<unknown>('/api/jobs'), mapJob, ['jobs', 'items'])
  }

  async operation(id: string): Promise<unknown> {
    return this.request<unknown>(`/api/operations/${encodeURIComponent(id)}`)
  }
}

export const api = new ApiClient()
