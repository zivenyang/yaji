// Typed view of the P1 publish/governance contract.
//
// Design source: docs/publish-model-redesign.md §4.9/§5.1/§5.5 and
// docs/artifact-registry.md. The Go service is the source of truth; these
// types describe the JSON the Web app consumes and never invent local state.
// `recommendedVersionId` / `versionId` bookmarks / `packageSha256` were removed
// in P1 and must not be reintroduced here.
//
// P1 形状由 lead 冻结（2026-12-01 增量契约）；第二轮与后端真实实现对齐时
// 只允许在这些类型上收紧，不在页面里另行猜字段。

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

export type PublishReview = 'auto' | 'manual'

export type InstanceInfo = {
  id: string
  mode: 'intranet' | 'public' | string
  registrationEnabled: boolean
  ldapEnabled: boolean
  oidcEnabled: boolean
  previewEnabled: boolean
  /** P1 新增：auto 默认放行；manual 才显示审批队列。缺省按 auto 兼容。 */
  publishReview: PublishReview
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

/** `bundle` 是自动兜底的文件包类型，不进入创建页选项（§3.3.7）。 */
export type WorkKind = 'skill' | 'site' | 'doc' | 'prompt' | 'mcp' | 'plugin' | 'bundle'
export type WorkVisibility = 'public' | 'private'
export type WorkEnvironment = 'offline' | 'intranet' | 'client'

/** 派生状态：下架优先覆盖归档；具体治理原因见 moderation.state。 */
export type WorkState = 'active' | 'archived' | 'taken_down'
export type KindStatus = 'pending' | 'resolved'
export type KindSource = 'auto' | 'manifest' | 'user' | 'legacy'
export type KindConfidence = 'high' | 'medium' | 'low'
export type DocSubtype = 'single' | 'collection'
export type ModerationState = 'clear' | 'taken_down'
export type ModerationScope = 'work' | 'version'
export type ModerationActionKind = 'takedown' | 'restore' | 'quarantine' | 'restore_version'
export type ModerationCategory =
  | 'illegal' | 'malware' | 'security' | 'privacy' | 'harassment'
  | 'hate' | 'spam' | 'copyright' | 'impersonation' | 'other'
export type VersionStatus = 'draft' | 'validating' | 'ready' | 'published' | 'withdrawn' | 'quarantined'
export type FeedbackKind = 'quality' | 'report'
export type FeedbackStatus = 'open' | 'tracking' | 'resolved' | 'dismissed'
export type ApprovalStatus = 'pending' | 'approved' | 'denied' | 'expired' | 'consumed' | 'cancelled'
export type LicenseKind = 'spdx' | 'custom' | 'all-rights-reserved' | 'unspecified'
export type LicenseSource = 'user' | 'detected' | 'manifest' | 'default' | 'legacy'
export type AppealStatus = 'open' | 'accepted' | 'rejected'
export type UploadMode = 'single' | 'multipart'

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
  canArchive: boolean
  canManageIssues: boolean
  canAppeal: boolean
}

export type WorkIssues = {
  enabled: boolean
  visibility: 'public' | 'internal'
  openCount: number
}

/** 协议声明；版本快照，不是作品可变标签（§3.3.8 / §4.9）。 */
export type LicenseDeclaration = {
  kind: LicenseKind
  id: string | null
  name: string
  url: string | null
  file: string | null
  text: string | null
}

export type CopyrightDeclaration = {
  holder: string
  years: string
  notice: string
  files: string[]
}

export type LegalDefaults = {
  license: LicenseDeclaration | null
  copyright: CopyrightDeclaration | null
}

export type LegalLicenseCandidate = {
  name: string
  kind: string
  file: string
  confidence: KindConfidence
  similarity: number
}

export type LegalCopyrightCandidate = {
  holder: string
  notice: string
  file: string
  source: string
  confidence: KindConfidence
}

/** 自动发现证据，仅所有者/Agent 可见（§4.9）。 */
export type LegalDetection = {
  license: {
    source: string
    confidence: KindConfidence
    spdxId: string | null
    evidence: string[]
    conflict: boolean
    suggested: LicenseDeclaration | null
    suggestedSource: string
    candidates: LegalLicenseCandidate[]
  } | null
  copyright: {
    source: string
    confidence: KindConfidence
    notices: string[]
    files: string[]
    suggested: CopyrightDeclaration | null
    candidates: LegalCopyrightCandidate[]
  } | null
  warnings: string[]
}

export type VersionDist = {
  sha256: string
  size: number
  format: string
  contentType?: string | null
}

export type WorkModeration = {
  state: ModerationState
}

export type LatestVersionRef = {
  id: string
  semver: string
  prerelease: boolean
}

export type WorkStats = {
  /** 只对 owner/管理员返回；公开接口为 null。 */
  views: number | null
  /** showInstallCount=false 且非 owner 时为 null。 */
  installs: number | null
  likes: number
  bookmarks: number
  forks: number
}

/** GET /api/works/{workId}/stats 公开聚合。 */
export type WorkStatsResponse = {
  likes: number
  bookmarks: number
  forks: number
  installs: number
  views: number | null
  installCountVisible: boolean
}

export type WorkCard = {
  id: string
  title: string
  /** 稳定包名 `@owner/slug`；识别完成前可能为 null。 */
  packageName: string | null
  /** 首个版本分析前可为 null（kindStatus=pending）。 */
  kind: WorkKind | null
  kindStatus: KindStatus
  kindSource: KindSource
  kindConfidence: KindConfidence | null
  docSubtype: DocSubtype | null
  summary: string
  owner: WorkOwner
  visibility: WorkVisibility
  state: WorkState
  archived: boolean
  archivedAt: string | null
  moderation: WorkModeration
  allowFork: boolean
  allowDownload: boolean
  showInstallCount: boolean
  issues: WorkIssues
  featured: boolean
  /** 最新正式版；null 表示没有正式版（§3.3.5）。 */
  defaultVersionId: string | null
  /** 最新已发布版本，可能是预发布；仅用于展示/选择。 */
  latestVersion: LatestVersionRef | null
  tags: string[]
  cover: string | null
  environment: WorkEnvironment | null
  network: string | null
  publishedAt: string | null
  likes: number
  liked: boolean
  bookmarked: boolean
  previewAvailable: boolean
  license: LicenseDeclaration | null
  copyright: CopyrightDeclaration | null
  licenseConflict: boolean
  licenseSource: LicenseSource | null
  stats: WorkStats
  forkedFrom: ForkedFrom | null
  capabilities: WorkCapabilities
}

export type VersionSource = {
  type: string
  label: string
  commit: string | null
  urlVisibleToOwner: string | null
}

export type VersionPreviewKind = 'web' | 'document' | 'collection' | 'file'

export type VersionPreview = {
  kind: VersionPreviewKind
  /** 真实 API 的 document/file 预览可能没有入口文件。 */
  entryPath: string | null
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
  prerelease: boolean
  digest: string
  dist: VersionDist | null
  license: LicenseDeclaration | null
  copyright: CopyrightDeclaration | null
  licenseConflict: boolean
  licenseSource: LicenseSource | null
  /** 仅 owner/Agent 可见的自动发现证据。 */
  legalDetection: LegalDetection | null
  formatCheck: string
  createdAt: string | null
  publishedAt: string | null
  withdrawnAt: string | null
  source: VersionSource | null
  preview: VersionPreview | null
  files: VersionFile[]
  requirements: string[]
  dependencies: VersionDependency[]
  yajiManifest: unknown
  evidence: Record<string, unknown>[]
  taskSpec: VersionTaskSpec | null
}

/** POST /api/works/{workId}/versions 在上传结果上追加识别与法务检测。 */
export type VersionUploadResult = VersionView & {
  kind: WorkKind | null
  kindStatus: KindStatus
  kindSource: KindSource
  kindConfidence: KindConfidence | null
  docSubtype: DocSubtype | null
  legalDetection: LegalDetection
}

export type WorkView = {
  work: WorkCard
  /** 未传 version 时是默认正式版；只有预发布或没有可用版本时为 null。 */
  version: VersionView | null
}

/**
 * `/api/me/bookmarks` 是作品级收藏（P1 去掉 versionId/versionStatus）。
 * `readable` 仍由服务端给出：收藏后作品转私/下架时列表显示不可用状态。
 */
export type BookmarkView = {
  work: WorkCard
  bookmarkedAt: string | null
  readable: boolean
  unavailableReason: string | null
}

export type VersionSummary = {
  id: string
  workId: string
  semver: string
  notes: string
  status: VersionStatus
  prerelease: boolean
  isDefault: boolean
  isLatest: boolean
  digest: string
  dist: VersionDist | null
  license: LicenseDeclaration | null
  copyright: CopyrightDeclaration | null
  licenseConflict: boolean
  licenseSource: LicenseSource | null
  formatCheck: string
  createdAt: string | null
  publishedAt: string | null
  withdrawnAt: string | null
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
  /** 发现流默认包含归档作品；false 表示「隐藏已归档」。 */
  includeArchived?: boolean
  state?: WorkState
}

export type CreateWorkInput = {
  title: string
  /** 创建页不再要求选类型；仅在显式修正时传。 */
  kind?: WorkKind
  summary?: string
  tags?: string[]
  allowFork?: boolean
}

export type WorkPatch = {
  summary?: string
  tags?: string[]
  allowFork?: boolean
  /** 仅首次发布前可改，之后 409 slug_locked。 */
  slug?: string
  kind?: WorkKind
  docSubtype?: DocSubtype | null
  issuesEnabled?: boolean
  issuesVisibility?: 'public' | 'internal'
  allowDownload?: boolean
  showInstallCount?: boolean
  legalDefaults?: LegalDefaults
}

export type CreateVersionInput = {
  semver: string
  notes: string
  /** 单文件 ≤10 MiB 直传；与 uploadId 二选一。 */
  artifact?: File
  /** 分片上传 completed 会话 ID；由 POST /api/transfers/uploads 流程取得。 */
  uploadId?: string
  prerelease?: boolean
  license?: LicenseDeclaration | null
  copyright?: CopyrightDeclaration | null
  previewEntry?: string
  dependencies?: unknown
  requirements?: unknown
  taskSpec?: unknown
}

export type VersionLegalPatch = {
  prerelease?: boolean
  license?: LicenseDeclaration | null
  copyright?: CopyrightDeclaration | null
}

export type PublishVersionResult = {
  defaultVersionId: string | null
  latestVersionId: string | null
}

export type PreviewTicket = { url: string; expiresAt: string | null }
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

/** 后台总览计数：默认没有「首次公开审批」（§5.1 / §6.4）。 */
export type AdminOverview = {
  pendingReports: number
  pendingAppeals: number
  quarantinedVersions: number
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

// ---- packages / registry ---------------------------------------------------

/** Registry packument 的版本条目；P1 Web 只做健康展示，未消费可执行字段。 */
export type PackageVersionSummary = {
  version: string
  versionId: string
  prerelease: boolean
  digest: string
  dist: VersionDist | null
  publishedAt: string | null
}

/** GET /api/packages/{owner}/{slug}（形状已由 lead 冻结）。 */
export type PackageMetadata = {
  package: string
  owner: { id: string; username: string; displayName: string }
  visibility: WorkVisibility
  archived: boolean
  moderation: WorkModeration
  distTags: { latest: string | null; next: string | null }
  defaultVersionId: string | null
  latestVersion: LatestVersionRef | null
  versions: VersionSummary[]
  license: LicenseDeclaration | null
  copyright: CopyrightDeclaration | null
  origin: { instanceId: string; package: string } | null
  updatedAt: string | null
}

/** 包解析结果（artifact-registry.md §0.6）。 */
export type PackageResolution = {
  package: string
  version: string
  versionId: string
  prerelease: boolean
  digest: string
  integrity: string
  dist: VersionDist | null
  tarballUrl: string | null
  license: LicenseDeclaration | null
  licenseSource: LicenseSource | null
  copyright: CopyrightDeclaration | null
  licenseConflict: boolean
}

/** `GET /api/packages/availability?slug=`：首次发布前的 slug 可用性。 */
export type PackageAvailability = {
  slug: string
  normalized: string
  available: boolean
  /** 服务端是否自动生成过候选 slug。 */
  generated: boolean
  suggestions: string[]
  reason: string | null
}

/** GET /api/licenses：内置 SPDX/CC 列表（P1 Web 只用于 SPDX 输入建议）。 */
export type LicenseOption = {
  id: string
  name: string
  url: string | null
  hasText: boolean
}

export type RegistryDiscovery = {
  schema: string
  protocol: string
  instance: string
  origin: string
  distFormat: string
  endpoints: {
    catalog: string
    dist: string
    files: string
    manifest: string
    packument: string
  }
}

export type RegistryCatalogEntry = {
  package: string
  workId: string
  owner: { id: string; username: string; displayName: string }
  visibility: WorkVisibility
  archived: boolean
  updatedAt: string | null
}

/** Registry packument 与 /api/packages/{owner}/{slug} 同形并带 updatedAt。 */
export type RegistryPackument = {
  package: string
  owner: { id: string; username: string; displayName: string }
  visibility: WorkVisibility
  archived: boolean
  moderation: WorkModeration
  distTags: { latest: string | null; next: string | null }
  defaultVersionId: string | null
  latestVersion: LatestVersionRef | null
  versions: VersionSummary[]
  license: LicenseDeclaration | null
  copyright: CopyrightDeclaration | null
  origin: { instanceId: string; package: string } | null
  updatedAt: string | null
}

export type RegistryManifest = {
  schema: string
  package: string
  version: string
  kind: WorkKind | null
  tool: string | null
  dist: VersionDist | null
  files: VersionFile[]
  license: LicenseDeclaration | null
  copyright: CopyrightDeclaration | null
}

/** `GET /api/admin/registry`：只读健康摘要（形状已由 lead 冻结）。 */
export type RegistryHealth = {
  available: boolean
  distCount: number
  missingDist: number
  pendingPurges: number
  checkedAt: string | null
}

// ---- uploads (P1 分片骨架) -------------------------------------------------

/** 已收分片摘要；multipart 会话返回。 */
export type UploadPartClaim = {
  partNo: number
  size: number
  sha256: string
}

export type UploadSession = {
  uploadId: string
  mode: UploadMode
  partSize: number | null
  partCount: number
  parts: UploadPartClaim[]
  /** single 模式的 PUT 地址与方法/头；multipart 时也返回会话 URL。 */
  url: string | null
  method: string
  headers: Record<string, string>
  expiresAt: string | null
}

/** PUT 分片响应：已收分片与摘要。 */
export type UploadPartResult = {
  partNo: number
  size: number
  sha256: string
  receivedParts: number[]
}

export type UploadStatus = {
  mode: UploadMode
  partSize: number | null
  partCount: number
  receivedParts: number[]
  missingParts: number[]
  sha256: string | null
  size: number
  status: string
  expiresAt: string | null
}

export type UploadComplete = {
  uploadId: string
  status: 'uploaded'
  sha256: string
  size: number
}

export type CreateUploadInput = {
  filename: string
  size: number
  sha256: string
  mode?: UploadMode
  partSize?: number
}

// ---- governance / moderation ----------------------------------------------

/** GET /api/works/{id}/moderation（owner/admin；形状已由 lead 冻结）。 */
export type WorkModerationAction = {
  id: string
  scope: ModerationScope
  category: ModerationCategory
  reasonPublic: string
  /** 对所有者只返回理由摘要，不含举报人身份。 */
  reasonInternal: string
  createdAt: string | null
}

export type WorkAppealSummary = {
  id: string
  status: AppealStatus
  message: string
  createdAt: string | null
  decidedAt: string | null
  decisionReason: string | null
}

export type WorkModerationDetail = {
  state: ModerationState
  takenDownAt: string | null
  action: WorkModerationAction | null
  appeal: WorkAppealSummary | null
  canAppeal: boolean
}

/** POST /api/works/{id}/appeals 响应。 */
export type AppealSubmission = {
  id: string
  workId: string
  actionId: string
  status: AppealStatus
  message: string
  createdAt: string | null
}

/** GET /api/me/appeals 条目。 */
export type MyAppeal = {
  id: string
  workId: string
  workTitle: string
  status: AppealStatus
  message: string
  createdAt: string | null
  decidedAt: string | null
  decisionReason: string | null
}

/** GET /api/admin/appeals 条目。 */
export type AdminAppeal = MyAppeal & {
  work: {
    id: string
    title: string
    packageName: string | null
    owner: WorkOwner
  }
}

export type AppealDecision = {
  id: string
  status: AppealStatus
  decidedAt: string | null
  restored: boolean
}

export type TakedownInput = {
  category: ModerationCategory
  internalReason: string
  publicNotice?: string
}

export type RestoreInput = {
  /** 治理动作 ID；恢复必须引用具体下架/隔离动作，不接受 null。 */
  actionId: string
  internalReason: string
}

export type SubmitAppealInput = {
  message: string
  evidenceUrl?: string
}

export type DecideAppealInput = {
  decision: 'accepted' | 'rejected'
  reason: string
}

export type ModerationAction = {
  id: string
  scope: ModerationScope
  action: ModerationActionKind
  category: ModerationCategory | null
  reasonInternal: string
  reasonPublic: string
  actor: WorkOwner
  createdAt: string | null
  revokedAt: string | null
}

/** GET /api/admin/moderation（形状已由 lead 冻结）。 */
export type AdminModerationWork = {
  id: string
  title: string
  owner: WorkOwner
  state: WorkState
  archived: boolean
  takenDownAt: string | null
  latestAction: ModerationAction | null
}

export type AdminQuarantinedVersion = {
  workId: string
  workTitle: string
  versionId: string
  semver: string
  scanState: string
  findingsCount: number
  /** 恢复单版必须使用该治理动作 ID（§10.6）。 */
  actionId: string
  category: ModerationCategory | null
  reasonPublic: string
  quarantinedAt: string | null
}

export type AdminModerationOverview = {
  counts: { pendingAppeals: number; quarantinedVersions: number; takenDownWorks: number }
  works: AdminModerationWork[]
  quarantined: AdminQuarantinedVersion[]
}
