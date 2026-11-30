// Typed client for docs/api-contract.md.
//
// All requests are same-origin, send cookies (`credentials: "include"`) and
// attach the readable `yaji_csrf` cookie as `X-CSRF-Token` on writes. Any 401
// response notifies the AuthProvider so the in-memory session is cleared
// instead of continuing to render stale identity.
import {
  isRecord, mapAdminOverview, mapApproval, mapAudit, mapAuthResult, mapBookmarkView, mapDownloadTicket,
  mapFeedback, mapFollowingUser, mapFollowResult, mapIdentities, mapJob, mapLikeResult, mapMember, mapPreviewTicket, mapSession, mapUploadedVersion,
  mapUserProfile, mapVersionSummary, mapWorkCard, mapWorkView, parseApprovalOutcome, parseErrorBody,
  selectFixedVersion, toPage,
} from './api-mapping.ts'
import type {
  AdminOverview, Approval, ApprovalOutcome, AuditRecord, BookmarkView, CreateVersionInput, CreateWorkInput,
  DownloadTicket, Feedback, FollowingUser, FollowResult, Identity, JobRecord, LikeResult, MemberSummary, Page, PreviewTicket, ResolveFeedbackInput,
  SessionResponse, SubmitFeedbackInput, User, UserProfile, VersionSummary, VersionView, WorkCard, WorkPatch, WorksQuery, WorkView,
} from './api-types.ts'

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

function buildQuery(params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') continue
    search.set(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ''
}

function unwrapWork(payload: unknown): WorkCard {
  if (isRecord(payload) && isRecord(payload.work)) return mapWorkCard(payload.work)
  if (isRecord(payload) && isRecord(payload.data) && isRecord(payload.data.work)) return mapWorkCard(payload.data.work)
  return mapWorkCard(payload)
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
    if (body !== undefined && body !== null && !(body instanceof FormData) && !headers.has('Content-Type')) {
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

  async me(): Promise<User> {
    const payload = await this.request<unknown>('/api/me')
    const record = isRecord(payload) ? payload : {}
    return mapSession({ user: isRecord(record.user) ? record.user : payload }).user ?? mapAuthResult({ user: payload }).user
  }

  // ---- works / discovery ---------------------------------------------------

  async listWorks(query: WorksQuery = {}): Promise<Page<WorkCard>> {
    const payload = await this.request<unknown>(`/api/works${buildQuery({
      q: query.q,
      kind: query.kind,
      tags: query.tags?.length ? query.tags.join(',') : undefined,
      environment: query.environment,
      sort: query.sort,
      cursor: query.cursor,
      limit: query.limit,
      view: query.view,
    })}`)
    return toPage(payload, mapWorkCard, ['works', 'items'])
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

  async archiveWork(workId: string): Promise<{ archived: boolean }> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/archive`, { method: 'POST' })
    return { archived: isRecord(payload) ? payload.archived === true : true }
  }

  async unarchiveWork(workId: string): Promise<{ archived: boolean }> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/unarchive`, { method: 'POST' })
    return { archived: isRecord(payload) ? payload.archived === true : false }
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

  async getWork(workId: string, version?: string): Promise<WorkView> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}${buildQuery({ version })}`)
    return mapWorkView(payload)
  }

  /** Fixed-version helper used by pages that receive a `?version=` query. */
  async getFixedWork(workId: string, requested?: string | null): Promise<{ view: WorkView; version: VersionView | null; missing: boolean }> {
    const view = await this.getWork(workId, requested ?? undefined)
    const selected = selectFixedVersion(view, requested)
    return { view, version: selected.version, missing: selected.missing }
  }

  async createWork(input: CreateWorkInput): Promise<WorkCard> {
    return unwrapWork(await this.request<unknown>('/api/works', { method: 'POST', body: JSON.stringify(input) }))
  }

  async updateWork(workId: string, patch: WorkPatch): Promise<WorkCard> {
    return unwrapWork(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    }))
  }

  async setVisibility(workId: string, visibility: 'public' | 'private'): Promise<ApprovalOutcome> {
    const result = await this.requestWithStatus<unknown>(`/api/works/${encodeURIComponent(workId)}`, {
      method: 'PATCH',
      body: JSON.stringify({ visibility }),
    })
    return parseApprovalOutcome(result.status, result.data)
  }

  async listWorkVersions(workId: string): Promise<Page<VersionSummary>> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions`)
    return toPage(payload, mapVersionSummary, ['versions', 'items'])
  }

  async createVersion(workId: string, input: CreateVersionInput): Promise<VersionView> {
    const form = new FormData()
    form.set('semver', input.semver)
    form.set('notes', input.notes)
    form.set('artifact', input.artifact)
    if (input.previewEntry) form.set('previewEntry', input.previewEntry)
    if (input.dependencies !== undefined) form.set('dependencies', JSON.stringify(input.dependencies))
    if (input.requirements !== undefined) form.set('requirements', JSON.stringify(input.requirements))
    if (input.taskSpec !== undefined) form.set('taskSpec', JSON.stringify(input.taskSpec))
    return mapUploadedVersion(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions`, {
      method: 'POST',
      body: form,
    }))
  }

  async publishVersion(workId: string, versionId: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/publish`, { method: 'POST' })) ?? {}
  }

  async withdrawVersion(workId: string, versionId: string, reason: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/withdraw`, {
      method: 'POST',
      body: JSON.stringify({ reason }),
    })) ?? {}
  }

  async forkVersion(workId: string, versionId: string): Promise<WorkCard> {
    return unwrapWork(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/fork`, { method: 'POST' }))
  }

  async like(workId: string): Promise<LikeResult> {
    return mapLikeResult(await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/likes`, { method: 'POST' }))
  }

  async bookmark(workId: string, versionId: string): Promise<{ bookmarked: boolean }> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/bookmark`, {
      method: 'PUT',
      body: JSON.stringify({ versionId }),
    })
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

  async downloadTicket(workId: string, versionId: string): Promise<DownloadTicket> {
    return mapDownloadTicket(await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/download-ticket`,
      { method: 'POST' },
    ))
  }

  async previewTicket(workId: string, versionId: string): Promise<PreviewTicket> {
    const ticket = mapPreviewTicket(await this.request<unknown>(
      `/api/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/preview-ticket`,
      { method: 'POST' },
    ))
    if (!ticket.url) {
      throw new ApiError(0, 'preview_unavailable', '预览票据没有返回可用的独立预览地址。')
    }
    return ticket
  }

  // ---- me / feedback -------------------------------------------------------

  async meWorks(): Promise<Page<WorkCard>> {
    return toPage(await this.request<unknown>('/api/me/works'), mapWorkCard, ['works', 'items'])
  }

  /**
   * Saved feed source. The server returns the fixed version saved by the user
   * plus its current readability; this endpoint has no pagination cursor (the
   * contract caps it at 100), so the feed renders one complete snapshot.
   */
  async meBookmarks(): Promise<Page<BookmarkView>> {
    const payload = await this.request<unknown>('/api/me/bookmarks')
    return toPage(payload, mapBookmarkView, ['bookmarks', 'items'])
  }

  async meFeedback(): Promise<Page<Feedback>> {
    return toPage(await this.request<unknown>('/api/me/feedback'), mapFeedback, ['feedback', 'items'])
  }

  async meFeedbackTodo(): Promise<Page<Feedback>> {
    return toPage(await this.request<unknown>('/api/me/feedback/todo'), mapFeedback, ['feedback', 'items'])
  }

  async submitFeedback(workId: string, input: SubmitFeedbackInput): Promise<Feedback> {
    const payload = await this.request<unknown>(`/api/works/${encodeURIComponent(workId)}/feedback`, {
      method: 'POST',
      body: JSON.stringify(input),
    })
    return mapFeedback(isRecord(payload) && isRecord(payload.feedback) ? payload.feedback : payload)
  }

  async trackFeedback(feedbackId: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/feedback/${encodeURIComponent(feedbackId)}/track`, { method: 'POST' })) ?? {}
  }

  async resolveFeedback(feedbackId: string, input: ResolveFeedbackInput): Promise<unknown> {
    return (await this.request<unknown>(`/api/feedback/${encodeURIComponent(feedbackId)}/resolve`, {
      method: 'POST',
      body: JSON.stringify(input),
    })) ?? {}
  }

  async dismissFeedback(feedbackId: string, internalReason: string): Promise<unknown> {
    return (await this.request<unknown>(`/api/feedback/${encodeURIComponent(feedbackId)}/dismiss`, {
      method: 'POST',
      body: JSON.stringify({ internalReason }),
    })) ?? {}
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

  /** Admin withdrawal can answer 202 when the recommended public version needs a second admin. */
  async adminWithdrawVersion(workId: string, versionId: string, reason: string): Promise<ApprovalOutcome> {
    const result = await this.requestWithStatus<unknown>(
      `/api/admin/works/${encodeURIComponent(workId)}/versions/${encodeURIComponent(versionId)}/withdraw`,
      { method: 'POST', body: JSON.stringify({ reason }) },
    )
    return parseApprovalOutcome(result.status, result.data)
  }

  async adminReports(): Promise<Page<Feedback>> {
    return toPage(await this.request<unknown>('/api/admin/reports'), mapFeedback, ['reports', 'feedback', 'items'])
  }

  async adminQuality(): Promise<Page<Feedback>> {
    return toPage(await this.request<unknown>('/api/admin/quality'), mapFeedback, ['quality', 'feedback', 'items'])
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
