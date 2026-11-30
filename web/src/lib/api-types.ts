// Typed view of docs/api-contract.md. The Go service is the source of truth;
// these types describe the JSON the Web app consumes and never invent state.

export type UserRole = 'member' | 'admin'
export type UserStatus = 'active' | 'disabled'

export type User = {
  id: string
  username: string
  displayName: string
  role: UserRole
  status: UserStatus
  createdAt: string | null
}

export type FollowingUser = {
  id: string
  username: string
  displayName: string
  role: UserRole
  followedAt: string | null
}

export type UserProfile = User & {
  followers: number
  following: number
  publicWorks: number
  followedByMe: boolean
  isSelf: boolean
}

export type InstanceInfo = {
  id: string
  mode: 'intranet' | 'public' | string
  registrationEnabled: boolean
  ldapEnabled: boolean
  oidcEnabled: boolean
  previewEnabled: boolean
}

export type SessionResponse = {
  user: User | null
  csrfToken: string | null
  instance: InstanceInfo
}

// 身份绑定摘要（GET /api/me/identities）。服务端只返回绑定事实，不返回目录凭据。
export type Identity = {
  provider: 'local' | 'ldap' | 'oidc' | string
  available: boolean
  subject: string | null
  status: string
  description: string
  directory: string | null
  username: string | null
  boundAt: string | null
  lastLoginAt: string | null
}

export type WorkKind = 'skill' | 'site' | 'doc' | 'prompt' | 'mcp' | 'plugin'
export type WorkVisibility = 'public' | 'private'
export type WorkEnvironment = 'offline' | 'intranet' | 'client'
export type VersionStatus = 'draft' | 'validating' | 'ready' | 'published' | 'withdrawn'
export type FeedbackKind = 'quality' | 'report'
export type FeedbackStatus = 'open' | 'tracking' | 'resolved' | 'dismissed'
export type ApprovalStatus = 'pending' | 'approved' | 'denied' | 'expired' | 'consumed' | 'cancelled'

export type WorkOwner = { id: string; displayName: string }

export type ForkedFrom = {
  workId: string
  versionId: string
  title: string
  author: string
}

export type WorkCapabilities = {
  canFork: boolean
  canEdit: boolean
  canPublish: boolean
}

export type WorkCard = {
  id: string
  title: string
  kind: WorkKind
  summary: string
  owner: WorkOwner
  visibility: WorkVisibility
  allowFork: boolean
  featured: boolean
  recommendedVersionId: string | null
  visibleVersionId: string | null
  tags: string[]
  cover: string | null
  environment: WorkEnvironment | null
  network: string | null
  publishedAt: string | null
  likes: number
  liked: boolean
  bookmarked: boolean
  archived: boolean
  previewAvailable: boolean
  forkedFrom: ForkedFrom | null
  capabilities: WorkCapabilities
}

export type VersionSource = {
  type: string
  label: string
  commit: string | null
  urlVisibleToOwner: string | null
}

export type VersionPreview = {
  kind: 'web' | 'document' | 'file'
  entryPath: string
  url: string | null
}

export type VersionFile = {
  path: string
  size: number
  sha256: string
  contentType: string
  text?: string
}

export type VersionDependency = {
  kind: string
  instance: string
  namespace: string
  name: string
  version: string
}

export type VersionTaskSpec = { expected: string; example: string }

export type VersionView = {
  id: string
  workId: string
  semver: string
  notes: string
  status: VersionStatus
  digest: string
  packageSha256: string
  formatCheck: string
  createdAt: string | null
  publishedAt: string | null
  source: VersionSource | null
  preview: VersionPreview | null
  files: VersionFile[]
  requirements: string[]
  dependencies: VersionDependency[]
  yajiManifest: unknown
  evidence: Record<string, unknown>[]
  taskSpec: VersionTaskSpec | null
}

export type WorkView = {
  work: WorkCard
  version: VersionView | null
}

/**
 * `/api/me/bookmarks` keeps the fixed version that was saved. `readable` is the
 * server's authoritative answer; `unavailableReason` is free-form server text
 * and must be localised by the Web app, not rendered as-is.
 */
export type BookmarkView = {
  work: WorkCard
  versionId: string
  versionStatus: VersionStatus | null
  readable: boolean
  unavailableReason: string | null
}

export type VersionSummary = {
  id: string
  workId: string
  semver: string
  notes: string
  status: VersionStatus
  digest: string
  formatCheck: string
  createdAt: string | null
  publishedAt: string | null
}

export type Page<T> = { items: T[]; nextCursor: string | null }

export type WorksQuery = {
  q?: string
  kind?: WorkKind
  tags?: string[]
  environment?: WorkEnvironment
  sort?: 'latest' | 'popular' | 'featured'
  cursor?: string
  limit?: number
  view?: 'public' | 'saved' | 'following'
}

export type CreateWorkInput = {
  title: string
  kind: WorkKind
  summary: string
  tags: string[]
  allowFork: boolean
}

export type WorkPatch = {
  summary?: string
  tags?: string[]
  allowFork?: boolean
  recommendedVersionId?: string | null
}

export type CreateVersionInput = {
  semver: string
  notes: string
  artifact: File
  previewEntry?: string
  dependencies?: unknown
  requirements?: unknown
  taskSpec?: unknown
}

export type PreviewTicket = { url: string; expiresAt: string | null }
export type DownloadTicket = { url: string; sha256: string; size: number; expiresAt: string | null }
export type LikeResult = { liked: boolean; count: number }
export type FollowResult = { followed: boolean; followers: number }

export type Feedback = {
  id: string
  kind: FeedbackKind
  work: { id: string; title: string }
  versionId: string
  reporter: WorkOwner
  assignee: WorkOwner | null
  title: string
  expected: string
  actual: string
  environment: string | null
  status: FeedbackStatus
  resolution: {
    explanation: string
    fixedVersionId: string | null
    fixedVersion: string | null
    at: string | null
  } | null
  createdAt: string | null
  updatedAt: string | null
  canReply: boolean
}

export type SubmitFeedbackInput = {
  versionId: string
  kind: FeedbackKind
  title: string
  expected: string
  actual: string
  environment?: string
}

export type ResolveFeedbackInput = {
  explanation: string
  fixedVersionId?: string
}

export type MemberSummary = {
  id: string
  username: string
  displayName: string
  role: UserRole
  status: UserStatus
  emergencyAdmin: boolean
  createdAt: string | null
}

export type Approval = {
  id: string
  action: string
  requester: WorkOwner
  targetId: string
  payload: Record<string, unknown>
  status: ApprovalStatus
  expiresAt: string | null
  createdAt: string | null
}

export type ApprovalOutcome = {
  approvalRequired: boolean
  approvalId: string | null
  approval: Approval | null
  work: WorkCard | null
}

export type AdminOverview = {
  pendingReports: number
  openQuality: number
  failedJobs: number
  activeMembers: number
}

export type AuditRecord = {
  id: string
  actor: string
  action: string
  target: string
  reason: string
  at: string | null
  operationId: string | null
}

export type JobRecord = {
  id: string
  target: string
  type: string
  status: string
  message: string
  attempts: number
  startedAt: string | null
  finishedAt: string | null
  commit: string | null
}

export type ApiErrorPayload = {
  code: string
  message: string
  details: Record<string, unknown>
  operationId: string | null
}
