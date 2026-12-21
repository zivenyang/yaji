// Typed view of the P1 publish/governance contract.
//
// Design source: docs/publish-model-redesign.md §4.9/§5.1/§5.5 and
// docs/artifact-registry.md. The Go service is the source of truth; these
// types describe the JSON the Web app consumes and never invent local state.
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

export type GalleryEntry = { kind: WorkKind | null; workId: string; versionId: string; title: string; author: string; cover: string; reason?: string }
export type Recommendation = { work: WorkCard; reason: string; sourceTitle?: string }
export type Gallery = { items?: GalleryEntry[]; themes?: { tag: string; count: number }[] }
export type UserProfile = User & {
  avatar?: string
  artRevision?: number
  pick?: GalleryEntry | null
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
  /** 公开聚合浏览量；历史响应可能为 null，调用方按可选值处理。 */
  views: number | null
  /** showInstallCount=false 且非 owner 时为 null。 */
  installs: number | null
  likes: number
  bookmarks: number
  forks: number
}

/** GET /api/works/{workId}/stats 公开聚合（§6.4）。 */
export type WorkStatsResponse = {
  likes: number
  bookmarks: number
  forks: number
  /** showInstallCount=false 且非 owner/admin 时为 null；调用方不得把 null 显示成 0。 */
  installs: number | null
  views: number | null
  comments: number
  installCountVisible: boolean
}

export type WorkCard = {
  showcase: (Showcase & { exampleCount?: number }) | null
  hasCapability: boolean
  id: string
  title: string
  /** 稳定包名 `@owner/slug`；识别完成前可能为 null。 */
  packageName: string | null
  /** 首个版本分析前可为 null（kindStatus=pending）。 */
  kind: WorkKind | null
  /** 当前公开固定版能力卡上的任务，用于方法发现结果。 */
  methodTask?: string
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
  coverUrl?: string | null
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
  /** 仅所有者接口返回；公开卡片为 0。 */
  draftVersionCount: number
  capabilities: WorkCapabilities
}

export type VersionSource = {
  type: string
  label: string
  provider?: string
  url: string | null
  ref?: string | null
  commit: string | null
  path?: string
  author?: string
  retrievedAt?: string | null
  private?: boolean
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

export type ShowcaseExample = { label?: string; before: string; after: string }
export type Showcase = { headline: string; examples?: ShowcaseExample[] }
export type Capability = { task: string; input: string; output: string; usage: string }
export type RelationKind = 'depends_on' | 'created_with' | 'derived_from' | 'showcase_of' | 'inspired_by'
export type VersionRelation = { kind: RelationKind; versionId: string; optional?: boolean }
export type ReuseReference = {
  origin: string; workId: string; versionId: string; methodVersionId: string
  exampleNumber?: number; part?: number
}
export type CreationDeclaration = { capability?: Capability; showcase?: Showcase; relations?: VersionRelation[]; reuse?: ReuseReference }
export type RelatedVersion = VersionRelation & {
  workId: string; semver: string; title: string; author: string; packageName: string
  task?: string; canUse: boolean; sha256?: string
  authorId?: string; cover?: string; workKind?: WorkKind; exampleNumber?: number; exampleLabel?: string; part?: number
}
export type CreationRecipe = {
  canReuse: boolean; picked: boolean
  workId: string; versionId: string; canUse: boolean
  sources: RelatedVersion[]; examples: RelatedVersion[]
  dependencies: { items: RelatedVersion[]; missingRequired: number; missingOptional: number }
}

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
  /** 作者对协议冲突/低置信度的确认记录；发布后不可覆盖。 */
  licenseConfirmation?: Record<string, unknown> | null
  /** 服务端要求发布前确认协议；历史版本可能缺省。 */
  licenseConfirmationRequired?: boolean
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
  capability: Capability | null
  yajiManifest: unknown
  evidence: Record<string, unknown>[]
  evidenceUnavailable?: boolean
  showcase: Showcase | null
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

export type Page<T> = { items: T[]; nextCursor: string | null; /** 仅 owner：建议的下一个 SemVer（无前导 v）。 */ nextSemver?: string | null }

export type WorksQuery = {
  q?: string
  creation?: 'result' | 'method'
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
  /** 内置模板/title；自定义图片创建后上传。 */
  cover?: string
  allowFork?: boolean
}

export type WorkPatch = {
  title?: string
  summary?: string
  tags?: string[]
  /** 内置模板/title；自定义图片仍走封面接口。 */
  cover?: string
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

export type GitImportInput = {
  creation?: CreationDeclaration
  url: string
  ref?: string
  subdir?: string
  semver: string
  notes: string
  previewEntry?: string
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
  creation?: CreationDeclaration
  requirements?: unknown
  sourceProvider?: string
  sourceUrl?: string
  sourceRef?: string
  sourceCommit?: string
  sourcePath?: string
  sourceAuthor?: string
  sourceVisibility?: 'public' | 'private'
  sourceRetrievedAt?: string
}

export type UpdateVersionInput = {
  semver?: string
  notes?: string
  previewEntry?: string
  prerelease?: boolean
  license?: LicenseDeclaration | null
  copyright?: CopyrightDeclaration | null
  sourceProvider?: string
  sourceUrl?: string
  sourceRef?: string
  sourceCommit?: string
  sourcePath?: string
  sourceAuthor?: string
  sourceVisibility?: 'public' | 'private'
  sourceRetrievedAt?: string
}

export type ReissueVersionInput = {
  semver?: string
  notes?: string
  license?: LicenseDeclaration | null
  copyright?: CopyrightDeclaration | null
  licenseReason?: string
  publish?: boolean
  sourceProvider?: string
  sourceUrl?: string
  sourceRef?: string
  sourceCommit?: string
  sourcePath?: string
  sourceAuthor?: string
  sourceVisibility?: 'public' | 'private'
  sourceRetrievedAt?: string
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

export type PreviewTicket = { url: string; expiresAt: string | null; mode: 'host' | 'path'; viewer: 'web' | 'pdf' }
export type LikeResult = { liked: boolean; count: number }
export type FollowResult = { followed: boolean; followers: number }

/**
 * P2 人的公开引用：Issue 作者/指派者/评论作者、举报管理员视图等。
 * 服务端只返回定位与显示名；Web 不自行拼身份。
 */
export type PersonRef = { id: string; displayName: string }

// ---- issues（P2 契约：docs/publish-model-p2-plan.md §2.1 / §3.1） -----------

export type IssueState = 'open' | 'closed'
export type IssueStateReason = 'completed' | 'not_planned' | 'duplicate' | 'invalid'
export type IssueVisibility = 'public' | 'internal'
export type IssueEventType =
  | 'opened' | 'edited' | 'closed' | 'reopened' | 'locked' | 'unlocked'
  | 'labeled' | 'unlabeled' | 'assigned' | 'unassigned' | 'hidden' | 'unhidden' | 'deleted'

/** 服务端按当前会话给出；Web 只读不猜，缺省一律按不可操作。 */
export type IssueCapabilities = {
  canEdit: boolean
  canComment: boolean
  canClose: boolean
  canReopen: boolean
  canLock: boolean
  canManage: boolean
  canDelete: boolean
  canSetVisibility: boolean
}

export type IssueLabel = {
  id: string
  name: string
  color: string
  description: string
}

/** 列表项与详情共用 `issue`（§2.1）。 */
export type Issue = {
  id: string
  workId: string
  number: number
  title: string
  body: string
  author: PersonRef
  state: IssueState
  stateReason: IssueStateReason | null
  visibility: IssueVisibility
  locked: boolean
  versionContextId: string | null
  fixedVersionId: string | null
  authorVerification?: {
    versionId: string
    verificationKind: 'file_check' | 'isolated_run' | 'real_environment'
    outcome: 'passed' | 'failed'
    recordedAt: string
  } | null
  labels: IssueLabel[]
  assignees: PersonRef[]
  commentCount: number
  hidden: boolean
  /** 仅管理员表示会返回隐藏理由；公开面/参与者没有该字段。 */
  hiddenReason: string | null
  createdAt: string | null
  updatedAt: string | null
  editedAt: string | null
  closedAt: string | null
  closedBy: PersonRef | null
  capabilities: IssueCapabilities
  /** 列表接口可附带作品标题（Studio「我提交的/待办」展示用）；以 workId 为准。 */
  work?: { id: string; title: string } | null
}

export type IssueComment = {
  id: string
  issueId: string
  author: PersonRef
  body: string
  createdAt: string | null
  editedAt: string | null
}

/** `issue_events` 一行；payload 记录前后值，UI 只按类型/白名单字段展示。 */
export type IssueTimelineEntry = {
  id: string
  type: IssueEventType | string
  actor: PersonRef | null
  payload: Record<string, unknown>
  createdAt: string | null
}

/** Links and notes are projections of targets still visible to this reader. */
export type IssueDetail = {
  sourceTopics: { id: string }[]
  fix?: { versionId: string; semver: string; prerelease: boolean; publishedAt: string | null; notes: string }
  issue: Issue
  comments: IssueComment[]
  timeline: IssueTimelineEntry[]
}

export type IssueListQuery = {
  state?: IssueState
  label?: string
  author?: string
  limit?: number
  cursor?: string
}

/** 列表额外给出 open/closed 计数，用于筛选器上的真实数字。 */
export type IssueListResponse = Page<Issue> & {
  openCount: number
  closedCount: number
}

export type CreateIssueInput = {
  title: string
  body: string
  visibility?: IssueVisibility
  versionContextId?: string
}

type ActionState = {
  visibility: 'public' | 'private'
  issuesVisibility: IssueVisibility
  versionStatus: VersionStatus
  publiclyVisible: boolean
  publicVersionIds: string[]
  defaultVersionId: string | null
  latestVersionId: string | null
  issueState?: IssueState
  fixedVersionId?: string
}

export type ActionPreview = {
  workTitle: string
  issueUpdatedAt?: string
  actorId: string
  workId: string
  versionId: string
  semver: string
  digest: string
  action: 'publish' | 'share' | 'resolve'
  number?: number
  issueId?: string
  sourceTopics?: Array<{ id: string }>
  authorVerification?: Issue['authorVerification']
  current: ActionState
  ifApplied?: ActionState
  allowed: boolean
  effect: 'immediate' | 'unchanged' | 'blocked' | 'pending_approval'
  blockers: string[]
  missingScopes: string[]
  approvalRequired: boolean
  replacesApprovalId?: string
  snapshot?: string
}

export type UpdateIssueInput = {
  expectedSnapshot?: string
  title?: string
  body?: string
  state?: IssueState
  stateReason?: IssueStateReason
  locked?: boolean
  labels?: string[]
  assignees?: string[]
  visibility?: IssueVisibility
  fixedVersionId?: string | null
  deleted?: true
}

export type CreateLabelInput = { name: string; color: string; description?: string }
export type UpdateLabelInput = Partial<CreateLabelInput>

// ---- work topics（作品话题） -----------------------------------------------
export type TopicAuthor = { id: string; displayName: string }
export type TopicWorkCard = {
  kind: WorkKind | null
  workId: string
  versionId: string
  title: string
  author: string
  authorId: string
  cover: string
  semver: string
}
export type TopicWorkCardInput = Pick<TopicWorkCard, 'workId' | 'versionId'>
export type WorkTopic = {
  id: string; workId: string; body: string; author: TopicAuthor; createdAt: string; updatedAt: string
  replyCount: number; isCreator: boolean; hidden: boolean; workCard?: TopicWorkCard
}
export type TopicReply = {
  id: string; topicId: string; body: string; author: TopicAuthor; createdAt: string; isCreator: boolean; workCard?: TopicWorkCard
}
export type LinkedIssue = Pick<Issue, 'id' | 'number' | 'title' | 'state'> & { fixedVersionId?: string }
export type WorkTopicDetail = {
  topic: WorkTopic
  replies: TopicReply[]
  linkedIssues: LinkedIssue[]
  canManageIssues: boolean
}
export type TopicIssueInput =
  | { action: 'create'; title: string; body?: string; versionContextId?: string; confirmed: true }
  | { action: 'link' | 'unlink'; number: number; issueId: string; confirmed: true }
export type TopicIssueReceipt = {
  action: TopicIssueInput['action']; topicId: string; workId: string; issueId: string; number: number; operationId?: string
}
export type TopicTargetType = 'work' | 'topic' | 'topic_reply'

// ---- reports（P2 契约 §2.2 / §3.1；提交者视图绝不包含内部字段） -----------

export type ReportCategory =
  | 'illegal' | 'malware' | 'privacy' | 'copyright' | 'harassment'
  | 'hate' | 'spam' | 'impersonation' | 'other'
export type ReportStatus = 'open' | 'reviewing' | 'resolved' | 'dismissed'

/** 提交者/公开面形状：没有 reporter、internalReason 或 handledBy。 */
export type Report = {
  id: string
  targetType: TopicTargetType
  targetId: string | null
  targetTopicId: string | null
  work: { id: string; title: string }
  versionId: string | null
  category: ReportCategory
  detail: string
  status: ReportStatus
  /** 对提交者可见的处置结果说明。 */
  resolution: string | null
  createdAt: string | null
  updatedAt: string | null
  handledAt: string | null
}

/** 管理端条目额外含 reporter/internalReason/handledBy（§2.2）。 */
export type AdminReport = Report & {
  reporter: PersonRef
  internalReason: string | null
  handledBy: PersonRef | null
}

export type AdminReportQuery = {
  status?: ReportStatus
  category?: ReportCategory
  workId?: string
  limit?: number
  cursor?: string
}

export type SubmitReportInput = {
  targetType?: TopicTargetType
  targetId?: string
  category: ReportCategory
  detail: string
  versionId?: string
}

export type DecideReportInput = {
  decision: 'reviewing' | 'resolved' | 'dismissed'
  internalReason: string
  resolution?: string
}

export type ModerateIssueInput = { action: 'hide' | 'unhide'; reason: string }

// ---- notifications（P2 契约 §2.3） -----------------------------------------

export const communityCardTypes = ['first_reuse', 'new_reuse', 'followed_release', 'related_release', 'creator_featured'] as const
export const communityTypes = [...communityCardTypes, 'topic_reply', 'topic_resolved'] as const
export type CommunityType = typeof communityTypes[number]
export type NotificationWork = GalleryEntry & { authorId: string; semver: string }
export type NotificationType =
  | CommunityType
  | 'issue_opened' | 'issue_commented' | 'issue_closed' | 'issue_fixed' | 'issue_assigned'
  | 'takedown' | 'restored' | 'appeal_decided' | 'quarantined'

/**
 * 白名单 payload。服务端只允许这些字段；映射层也只保留这些字段，
 * 即使响应意外包含举报人/内部理由也不会进入 UI 状态。
 */
export type NotificationPayload = {
  topicId?: string
  replyId?: string
  semver?: string
  workId?: string
  issueId?: string
  issueNumber?: number
  commentId?: string
  actionId?: string
  versionId?: string
  sourceVersionId?: string
  stateReason?: string
  title?: string
  actorDisplayName?: string
}

export type Notification = {
  id: string
  /** 已知类型用 NotificationType；未知值保留原字符串，由 UI 显示「未知通知」。 */
  type: NotificationType | string
  workId: string | null
  /** 通知 WorkRef 的标题（公开定位信息，不含私有来源）。 */
  workTitle: string | null
  issueId: string | null
  issueNumber: number | null
  actorDisplayName: string | null
  payload: NotificationPayload
  community?: { result: NotificationWork; source?: NotificationWork; note?: string }
  readAt: string | null
  createdAt: string | null
}

export type NotificationListResponse = Page<Notification> & { unreadCount: number }

export type MarkNotificationsReadInput = { ids?: string[]; all?: boolean }
export type MarkNotificationsReadResult = { updated: number; unreadCount: number }

// ---- admin mirror health（P2 契约 §7.3） -----------------------------------

/** GET /api/admin/mirror：未配置时只有 `{configured:false}`，不伪造健康值。 */
export type MirrorHealth = {
  configured: boolean
  url: string | null
  healthy: boolean
  mode: string | null
  staleItems: number | null
  lastSyncAt: string | null
  lastError: string | null
  checkedAt: string | null
}

// ---- /api/me（P2 破坏性计数：feedbackSubmitted → issuesSubmitted/reportsSubmitted） --

export type MeStats = {
  works: number
  publishedVersions: number
  likesReceived: number
  bookmarks: number
  issuesSubmitted: number
  reportsSubmitted: number
}
export type MeProfile = User & { stats: MeStats }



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

/**
 * 后台总览计数（P2 §6）：默认没有「首次公开审批」；
 * manual 模式才额外返回 pendingApprovals。
 */
export type ReleaseFunnel = {
  days: number
  worksCreated: number
  withVersion: number
  published: number
  public: number
}

export type AdminOverview = {
  openReports: number
  openIssues: number
  unreadNotifications: number
  openAppeals: number
  quarantinedVersions: number
  failedJobs: number
  activeMembers: number
  pendingApprovals: number | null
  funnel?: ReleaseFunnel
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

// ---- P3 analytics（docs/publish-model-p3-plan.md §6 / §8） ------------------

/** API 只接受 7d/30d/90d；其他值返回 400 invalid_range。 */
export type AnalyticsRange = '7d' | '30d' | '90d'

/** 冻结的十项日聚合指标；所有响应共用。 */
export type AnalyticsTotals = {
  views: number
  viewers: number
  previews: number
  installs: number
  installers: number
  forks: number
  likes: number
  bookmarks: number
  issuesOpened: number
  comments: number
}

/** series/recent 的每日一行；日期为 UTC 自然日 YYYY-MM-DD。 */
export type AnalyticsDay = AnalyticsTotals & { day: string }

/** 分母为 0 时为 null；Web 不把 null 显示成 0。 */
export type AnalyticsConversion = {
  installsPerView: number | null
  installersPerViewer: number | null
}

/** GET /api/me/analytics 的 works 行（含 0 数据作品）。 */
export type AccountAnalyticsWork = AnalyticsTotals & {
  workId: string
  title: string
  packageName: string | null
  visibility: WorkVisibility
  archived: boolean
  moderation: ModerationState
  showInstallCount: boolean
}

/** GET /api/me/analytics?range=7d|30d|90d（§6.1）。 */
export type AccountAnalytics = {
  range: AnalyticsRange
  timezone: 'UTC'
  generatedAt: string
  /** 尚未完成首次聚合时为 null；页面不伪造实时。 */
  dataThrough: string | null
  lastAggregatedAt: string | null
  totals: AnalyticsTotals
  conversion: AnalyticsConversion
  /** 长度 = 7/30/90，按 day 升序零填充。 */
  series: AnalyticsDay[]
  /** owner 全部作品，按 installs desc、views desc、title asc。 */
  works: AccountAnalyticsWork[]
}

/** GET /api/works/{workId}/analytics 的 work 头（§6.2）。 */
export type WorkAnalyticsWork = {
  id: string
  title: string
  packageName: string | null
  visibility: WorkVisibility
  archived: boolean
  moderation: ModerationState
  showInstallCount: boolean
}

export type WorkAnalyticsVersion = {
  versionId: string
  semver: string
  prerelease: boolean
  status: VersionStatus
  views: number
  installs: number
  installers: number
}

export type AnalyticsReferrer = {
  source: string
  views: number
  viewers: number
}

/** GET /api/works/{workId}/analytics?range=7d|30d|90d（§6.2）。 */
export type WorkAnalytics = {
  range: AnalyticsRange
  timezone: 'UTC'
  generatedAt: string
  dataThrough: string | null
  lastAggregatedAt: string | null
  work: WorkAnalyticsWork
  totals: AnalyticsTotals
  series: AnalyticsDay[]
  /** 含未发布版本；最多 100，按 installs desc、views desc、semver desc。 */
  versions: WorkAnalyticsVersion[]
  /** Top 10，按 views desc、source asc。 */
  referrers: AnalyticsReferrer[]
  /** 固定 30 行，与 range 无关，零填充。 */
  recent: AnalyticsDay[]
}
