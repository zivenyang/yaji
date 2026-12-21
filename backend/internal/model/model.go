// Package model 定义数据库实体与对外 JSON 视图。
// 所有时间在 JSON 中为 UTC RFC3339；本包 init 将进程本地时区设为 UTC，
// 保证 pgx 解码 timestamptz 与 encoding/json 输出稳定为 Z 结尾。
package model

import (
	"encoding/json"
	"time"

	"yaji/internal/creation"
)

func init() {
	time.Local = time.UTC
}

// ---------- 数据库实体 ----------

type User struct {
	ID           string    `json:"id" db:"id"`
	Username     string    `json:"username" db:"username"`
	DisplayName  string    `json:"displayName" db:"display_name"`
	PasswordHash string    `json:"-" db:"password_hash"`
	Role         string    `json:"role" db:"role"`
	Status       string    `json:"status" db:"status"`
	CreatedAt    time.Time `json:"createdAt" db:"created_at"`
	UpdatedAt    time.Time `json:"updatedAt" db:"updated_at"`
}

type Session struct {
	ID        string     `db:"id"`
	UserID    string     `db:"user_id"`
	TokenHash string     `db:"token_hash"`
	CSRFToken string     `db:"csrf_token"`
	CreatedAt time.Time  `db:"created_at"`
	ExpiresAt time.Time  `db:"expires_at"`
	RevokedAt *time.Time `db:"revoked_at"`
}

type AuthSession struct {
	Session Session
	User    User
}

type OAuthClient struct {
	ID                      string    `db:"id"`
	ClientName              string    `db:"client_name"`
	RedirectURIs            []string  `db:"redirect_uris"`
	GrantTypes              []string  `db:"grant_types"`
	ResponseTypes           []string  `db:"response_types"`
	TokenEndpointAuthMethod string    `db:"token_endpoint_auth_method"`
	Scope                   string    `db:"scope"`
	CreatedAt               time.Time `db:"created_at"`
}

type OAuthToken struct {
	ID         string     `db:"id"`
	TokenHash  string     `db:"token_hash"`
	Kind       string     `db:"kind"`
	ClientID   string     `db:"client_id"`
	UserID     string     `db:"user_id"`
	Scope      string     `db:"scope"`
	FamilyID   string     `db:"family_id"`
	ExpiresAt  time.Time  `db:"expires_at"`
	RevokedAt  *time.Time `db:"revoked_at"`
	CreatedAt  time.Time  `db:"created_at"`
	ReplacedBy *string    `db:"replaced_by"`
	// Resource 是 RFC 8707 canonical resource；NULL 表示升级前实例 API 资源。
	Resource *string `db:"resource"`
	User     User    `json:"-"`
}

type OAuthCode struct {
	ID                  string     `db:"id"`
	CodeHash            string     `db:"code_hash"`
	ClientID            string     `db:"client_id"`
	UserID              string     `db:"user_id"`
	RedirectURI         string     `db:"redirect_uri"`
	Scope               string     `db:"scope"`
	CodeChallenge       string     `db:"code_challenge"`
	CodeChallengeMethod string     `db:"code_challenge_method"`
	ExpiresAt           time.Time  `db:"expires_at"`
	ConsumedAt          *time.Time `db:"consumed_at"`
	CreatedAt           time.Time  `db:"created_at"`
	// Resource 是 RFC 8707 canonical resource；NULL 表示升级前实例 API 资源。
	Resource *string `db:"resource"`
}

// Work 是 works 表的实体。
//
// 作品状态由三条正交轴表达：visibility（private/public）、archived_at（归档）、
// moderation_state（clear/taken_down）；默认/最新版本由 default_version_id /
// latest_version_id 两个只读指针表达，均由服务端维护，没有手动设置入口。
type Work struct {
	ID                  string     `db:"id"`
	OwnerID             string     `db:"owner_id"`
	Title               string     `db:"title"`
	Kind                *string    `db:"kind"` // 首个版本识别前为 null（kindStatus=pending）
	Summary             string     `db:"summary"`
	Visibility          string     `db:"visibility"`
	AllowFork           bool       `db:"allow_fork"`
	Featured            bool       `db:"featured"`
	Tags                []string   `db:"tags"`
	Cover               string     `db:"cover"`
	Environment         string     `db:"environment"`
	Network             string     `db:"network"`
	ForkedFromWorkID    *string    `db:"forked_from_work_id"`
	ForkedFromVersionID *string    `db:"forked_from_version_id"`
	Revision            int64      `db:"revision"`
	EverPublic          bool       `db:"ever_public"`
	PublishedAt         *time.Time `db:"published_at"`
	ArchivedAt          *time.Time `db:"archived_at"`
	// P1 发布治理与包标识字段。
	KindSource       string          `db:"kind_source"`
	KindConfidence   string          `db:"kind_confidence"`
	DocSubtype       *string         `db:"doc_subtype"`
	LegalDefaults    json.RawMessage `db:"legal_defaults"`
	ModerationState  string          `db:"moderation_state"`
	TakenDownAt      *time.Time      `db:"taken_down_at"`
	TakedownActionID *string         `db:"takedown_action_id"`
	IssuesEnabled    bool            `db:"issues_enabled"`
	IssuesVisibility string          `db:"issues_visibility"`
	AllowDownload    bool            `db:"allow_download"`
	ShowInstallCount bool            `db:"show_install_count"`
	Slug             *string         `db:"slug"`
	SlugLockedAt     *time.Time      `db:"slug_locked_at"`
	IsSample         bool            `db:"is_sample"`
	DefaultVersionID *string         `db:"default_version_id"`
	LatestVersionID  *string         `db:"latest_version_id"`
	ViewCount        int64           `db:"view_count"`
	InstallCount     int64           `db:"install_count"`
	CreatedAt        time.Time       `db:"created_at"`
	UpdatedAt        time.Time       `db:"updated_at"`
}

// KindStatus 返回对外类型状态：kind 尚未解析为 pending，否则 resolved（§4.9）。
func (w Work) KindStatus() string {
	if w.Kind == nil || *w.Kind == "" {
		return "pending"
	}
	return "resolved"
}

type FileMeta struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"contentType"`
}

// WorkVersion 是 work_versions 表的实体。
//
// 对外分发使用确定性 tarball（dist_sha256/dist_size/dist_format）与版本清单
// （manifest_sha256）；digest 仍是文件清单摘要。原始上传包字段已随 0008 删除。
type WorkVersion struct {
	ID                          string          `db:"id"`
	WorkID                      string          `db:"work_id"`
	Semver                      string          `db:"semver"`
	Notes                       string          `db:"notes"`
	Status                      string          `db:"status"`
	Digest                      string          `db:"digest"`
	FormatCheck                 string          `db:"format_check"`
	Prerelease                  bool            `db:"prerelease"`
	License                     json.RawMessage `db:"license"`
	LicenseSource               string          `db:"license_source"`
	Copyright                   json.RawMessage `db:"copyright"`
	LegalDetection              json.RawMessage `db:"legal_detection"`
	DistSHA256                  *string         `db:"dist_sha256"`
	DistSize                    *int64          `db:"dist_size"`
	ManifestSHA256              *string         `db:"manifest_sha256"`
	DistFormat                  string          `db:"dist_format"`
	ScanState                   string          `db:"scan_state"`
	ScanFindings                json.RawMessage `db:"scan_findings"`
	ScannedAt                   *time.Time      `db:"scanned_at"`
	SourceType                  string          `db:"source_type"`
	SourceLabel                 string          `db:"source_label"`
	SourceURL                   *string         `db:"source_url"`
	SourceCommit                *string         `db:"source_commit"`
	SourcePrivate               bool            `db:"source_private"`
	SourceProvider              string          `db:"source_provider"`
	SourceRef                   string          `db:"source_ref"`
	SourcePath                  string          `db:"source_path"`
	SourceAuthor                string          `db:"source_author"`
	SourceRetrievedAt           *time.Time      `db:"source_retrieved_at"`
	SupersedesVersionID         *string         `db:"supersedes_version_id"`
	LicenseConfirmation         json.RawMessage `db:"license_confirmation"`
	LicenseConfirmationRequired bool            `db:"license_confirmation_required"`
	PreviewEntry                *string         `db:"preview_entry"`
	Files                       []FileMeta      `db:"-"`
	FilesJSON                   []byte          `db:"files"`
	Requirements                []byte          `db:"requirements"`

	Relations []creation.Relation `db:"relations" json:"-"`
	Manifest  []byte              `db:"yaji_manifest"`

	Profile     creation.Profile `db:"profile"`
	CreatedAt   time.Time        `db:"created_at"`
	PublishedAt *time.Time       `db:"published_at"`
	WithdrawnAt *time.Time       `db:"withdrawn_at"`
	OperationID string           `db:"-"`
}

func (v *WorkVersion) Decode() {
	if len(v.FilesJSON) > 0 {
		_ = json.Unmarshal(v.FilesJSON, &v.Files)
	}
	if v.Files == nil {
		v.Files = []FileMeta{}
	}
}

type Approval struct {
	ID             string          `db:"id"`
	Action         string          `db:"action"`
	RequesterID    string          `db:"requester_id"`
	TargetType     string          `db:"target_type"`
	TargetID       string          `db:"target_id"`
	Payload        json.RawMessage `db:"payload"`
	Status         string          `db:"status"`
	Reason         *string         `db:"reason"`
	DecisionReason *string         `db:"decision_reason"`
	ExpiresAt      time.Time       `db:"expires_at"`
	CreatedAt      time.Time       `db:"created_at"`
	DecidedAt      *time.Time      `db:"decided_at"`
	ConsumedAt     *time.Time      `db:"consumed_at"`
	DecidedBy      *string         `db:"decided_by"`
}

type Audit struct {
	ID          string          `db:"id"`
	OperationID string          `db:"operation_id"`
	ActorID     *string         `db:"actor_id"`
	ActorType   string          `db:"actor_type"`
	ActorName   *string         `db:"actor_name"`
	Action      string          `db:"action"`
	TargetType  string          `db:"target_type"`
	TargetID    string          `db:"target_id"`
	Result      string          `db:"result"`
	Reason      *string         `db:"reason"`
	Meta        json.RawMessage `db:"meta"`
	CreatedAt   time.Time       `db:"created_at"`
}

type Operation struct {
	ID         string          `db:"id"`
	Action     string          `db:"action"`
	ActorID    *string         `db:"actor_id"`
	TargetType *string         `db:"target_type"`
	TargetID   *string         `db:"target_id"`
	Status     string          `db:"status"`
	Result     json.RawMessage `db:"result"`
	Error      json.RawMessage `db:"error"`
	CreatedAt  time.Time       `db:"created_at"`
	UpdatedAt  time.Time       `db:"updated_at"`
}

type Upload struct {
	ID             string  `db:"id"`
	OwnerID        string  `db:"owner_id"`
	Filename       string  `db:"filename"`
	ExpectedSize   int64   `db:"expected_size"`
	ExpectedSHA256 string  `db:"expected_sha256"`
	Status         string  `db:"status"`
	TokenHash      string  `db:"token_hash"`
	AccessTokenID  *string `db:"access_token_id"`
	StorageKey     string  `db:"storage_key"`
	ActualSHA256   *string `db:"actual_sha256"`
	ActualSize     *int64  `db:"actual_size"`
	// P1 上传模式：single（单文件 PUT）或 multipart（分片/续传）。
	Mode       string     `db:"mode"`
	PartSize   *int64     `db:"part_size"`
	PartCount  *int64     `db:"part_count"`
	ExpiresAt  time.Time  `db:"expires_at"`
	UploadedAt *time.Time `db:"uploaded_at"`
	UsedAt     *time.Time `db:"used_at"`
	CreatedAt  time.Time  `db:"created_at"`

	// 远程 MCP 候选：新建会话显式写入 legacy|put_grant；NULL 仅升级前存量行。
	TransferMode        *string    `db:"transfer_mode"`
	CompletionID        *string    `db:"completion_id"`
	CompletionExpiresAt *time.Time `db:"completion_expires_at"`
	CompletedSHA256     *string    `db:"completed_sha256"`
	CompletedSize       *int64     `db:"completed_size"`
	ConsumedVersionID   *string    `db:"consumed_version_id"`
	ConsumedAt          *time.Time `db:"consumed_at"`
	ConsumeOperationID  *string    `db:"consume_operation_id"`
	StateExpiresAt      *time.Time `db:"state_expires_at"`
	ClientID            *string    `db:"client_id"`
	FamilyID            *string    `db:"family_id"`
	Resource            *string    `db:"resource"`
}

// UploadSlot 是 put_grant 模式的已验收字节槽位；part_no=0 表示整包单槽。
type UploadSlot struct {
	UploadID   string    `db:"upload_id"`
	PartNo     int64     `db:"part_no"`
	Size       int64     `db:"size"`
	SHA256     string    `db:"sha256"`
	StorageKey string    `db:"storage_key"`
	GrantID    *string   `db:"grant_id"`
	CreatedAt  time.Time `db:"created_at"`
}

// UploadGrant 是限用途字节 PUT 授权。凭据本身只存 SHA-256。
type UploadGrant struct {
	ID             string     `db:"id"`
	TokenHash      string     `db:"token_hash"`
	UploadID       string     `db:"upload_id"`
	OwnerID        string     `db:"owner_id"`
	UserID         string     `db:"user_id"`
	ClientID       string     `db:"client_id"`
	AccessTokenID  string     `db:"access_token_id"`
	Resource       string     `db:"resource"`
	Target         string     `db:"target"`
	PartNo         int64      `db:"part_no"`
	Method         string     `db:"method"`
	ExpectedSize   int64      `db:"expected_size"`
	ExpectedSHA256 string     `db:"expected_sha256"`
	ExpiresAt      time.Time  `db:"expires_at"`
	CreatedAt      time.Time  `db:"created_at"`
	RevokedAt      *time.Time `db:"revoked_at"`
	ConsumedAt     *time.Time `db:"consumed_at"`
}

// UploadPart 是 upload_parts 表中的已收分片；complete 时校验连续性与摘要。
type UploadPart struct {
	UploadID   string    `db:"upload_id"`
	PartNo     int64     `db:"part_no"`
	Size       int64     `db:"size"`
	SHA256     string    `db:"sha256"`
	StorageKey string    `db:"storage_key"`
	UploadedAt time.Time `db:"uploaded_at"`
}

// Blob 是内容寻址对象元数据（blobs 表）。
// 物理 key 为 blobs/sha256/<aa>/<bb>/<sha256>；只做去重、引用计数与清理，不存业务可见性。
type Blob struct {
	SHA256      string    `db:"sha256"`
	Size        int64     `db:"size"`
	ContentType string    `db:"content_type"`
	RefCount    int64     `db:"ref_count"`
	CreatedAt   time.Time `db:"created_at"`
}

// WorkSlugAlias 是旧包名到作品的临时重定向记录（迁移/安全改名使用）。
type WorkSlugAlias struct {
	OwnerID   string    `db:"owner_id"`
	OldSlug   string    `db:"old_slug"`
	WorkID    string    `db:"work_id"`
	CreatedAt time.Time `db:"created_at"`
	ExpiresAt time.Time `db:"expires_at"`
}

// WorkModerationAction 是下架/恢复/隔离的审计事实。
// works.takedown_action_id 指向当前生效的作品级下架动作；恢复后置空或保留历史，以记录状态为准。
type WorkModerationAction struct {
	ID             string     `db:"id"`
	WorkID         string     `db:"work_id"`
	VersionID      *string    `db:"version_id"`
	Scope          string     `db:"scope"`
	Action         string     `db:"action"`
	Category       string     `db:"category"`
	ReasonInternal string     `db:"reason_internal"`
	ReasonPublic   string     `db:"reason_public"`
	ActorID        string     `db:"actor_id"`
	CreatedAt      time.Time  `db:"created_at"`
	RevokedAt      *time.Time `db:"revoked_at"`
	RevokedBy      *string    `db:"revoked_by"`
}

// WorkAppeal 是所有者对下架/隔离提出的申诉。
type WorkAppeal struct {
	ID             string     `db:"id"`
	WorkID         string     `db:"work_id"`
	ActionID       string     `db:"action_id"`
	OwnerID        string     `db:"owner_id"`
	Message        string     `db:"message"`
	Status         string     `db:"status"`
	DecisionReason *string    `db:"decision_reason"`
	DecidedBy      *string    `db:"decided_by"`
	DecidedAt      *time.Time `db:"decided_at"`
	CreatedAt      time.Time  `db:"created_at"`
}

// AnalyticsEvent 是原始统计事件（保留 30 天），不含原始 IP/UA/Cookie 等访客身份。
type AnalyticsEvent struct {
	ID         string    `db:"id"`
	WorkID     string    `db:"work_id"`
	VersionID  *string   `db:"version_id"`
	EventType  string    `db:"event_type"`
	VisitorKey string    `db:"visitor_key"`
	ActorID    *string   `db:"actor_id"`
	Source     string    `db:"source"`
	OccurredAt time.Time `db:"occurred_at"`
}

// AnalyticsSeen 是事件去重表：insert ... on conflict do nothing，按 bucket_date 清理。
type AnalyticsSeen struct {
	VisitorKey string    `db:"visitor_key"`
	WorkID     string    `db:"work_id"`
	EventType  string    `db:"event_type"`
	VersionID  string    `db:"version_id"`
	BucketDate time.Time `db:"bucket_date"`
}

// Ticket 同时用于下载票据与预览票据。
// IssuedVisibility 记录签发时作品可见性；SessionID/AccessTokenID 记录签发时
// 的会话或访问令牌，用于私有票据在退出/撤销后立即失效。
type Ticket struct {
	ID               string     `db:"id"`
	TokenHash        string     `db:"token_hash"`
	WorkID           string     `db:"work_id"`
	VersionID        string     `db:"version_id"`
	UserID           *string    `db:"user_id"`
	SessionID        *string    `db:"session_id"`
	AccessTokenID    *string    `db:"access_token_id"`
	IssuedVisibility string     `db:"issued_visibility"`
	ExpiresAt        time.Time  `db:"expires_at"`
	CreatedAt        time.Time  `db:"created_at"`
	RevokedAt        *time.Time `db:"revoked_at"`
}

// VersionEvidence 是版本验证证据的数据库实体。
type VersionEvidence struct {
	ID            string    `db:"id"`
	WorkID        string    `db:"work_id"`
	VersionID     string    `db:"version_id"`
	Client        string    `db:"client"`
	ClientVersion string    `db:"client_version"`
	Environment   string    `db:"environment"`
	Task          string    `db:"task"`
	Outcome       string    `db:"outcome"`
	Method        string    `db:"method"`
	RecordedBy    string    `db:"recorded_by"`
	RecordedAt    time.Time `db:"recorded_at"`
}

type Job struct {
	ID         string          `db:"id"`
	Kind       string          `db:"kind"`
	Status     string          `db:"status"`
	ActorID    *string         `db:"actor_id"`
	TargetID   *string         `db:"target_id"`
	CommitSHA  *string         `db:"commit_sha"`
	Error      *string         `db:"error"`
	Meta       json.RawMessage `db:"meta"`
	StartedAt  time.Time       `db:"started_at"`
	FinishedAt *time.Time      `db:"finished_at"`
}

// ---------- 对外视图 ----------

type UserView struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Role        string    `json:"role"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (u User) View() UserView {
	return UserView{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: u.Role, Status: u.Status, CreatedAt: u.CreatedAt}
}

type UserRef struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// UserProfileView 是用户空间的公开资料：身份、加入时间、社交计数与当前
// 查看者的关注关系。不包含邮箱、目录标识或其它登录凭据。
type UserProfileView struct {
	UserView
	Followers    int64 `json:"followers"`
	Following    int64 `json:"following"`
	PublicWorks  int64 `json:"publicWorks"`
	FollowedByMe bool  `json:"followedByMe"`
	IsSelf       bool  `json:"isSelf"`
}

// FollowingUserView 是“我正在关注的人”列表项。只返回公开可见的身份字段
// 与关注时间，不返回邮箱、目录标识或密码信息。
type FollowingUserView struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Role        string    `json:"role"`
	FollowedAt  time.Time `json:"followedAt"`
}

type InstanceView struct {
	ID                  string `json:"id"`
	Mode                string `json:"mode"`
	RegistrationEnabled bool   `json:"registrationEnabled"`
	LDAPEnabled         bool   `json:"ldapEnabled"`
	OIDCEnabled         bool   `json:"oidcEnabled"`
	PreviewEnabled      bool   `json:"previewEnabled"`
	// PublishReview 是实例首次公开审核模式：auto（默认放行）/ manual（保留审批）。
	PublishReview string `json:"publishReview"`
}

type ForkedFromView struct {
	WorkID    string `json:"workId"`
	VersionID string `json:"versionId"`
	Title     string `json:"title"`
	Author    string `json:"author"`
}

type Capabilities struct {
	CanFork         bool `json:"canFork"`
	CanEdit         bool `json:"canEdit"`
	CanPublish      bool `json:"canPublish"`
	CanArchive      bool `json:"canArchive"`
	CanManageIssues bool `json:"canManageIssues"`
	CanAppeal       bool `json:"canAppeal"`
}

// DistView 是版本确定性 tarball 的对外摘要；format 当前只有 tgz-v1。
type DistView struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Format string `json:"format"`
}

// WorkModerationView 是作品卡上的治理摘要。
type WorkModerationView struct {
	State string `json:"state"`
}

// WorkIssuesView 是作品卡上的 Issues 设置摘要；openCount 为当前 viewer 可见的 open Issue 数
// （P2 迁移 0013 起由 buildCards 批量填充）。
type WorkIssuesView struct {
	Enabled    bool   `json:"enabled"`
	Visibility string `json:"visibility"`
	OpenCount  int64  `json:"openCount"`
}

// LatestVersionView 是作品卡上的最新版本摘要，可能指向预发布版本；
// 它只用于展示与版本选择器提示，@latest 解析使用的是 defaultVersionId。
type LatestVersionView struct {
	ID         string `json:"id"`
	Semver     string `json:"semver"`
	Prerelease bool   `json:"prerelease"`
}

// VersionPreviewDerivative 是 Office 源文件转换后的只读 PDF 派生记录。
type VersionPreviewDerivative struct {
	VersionID  string    `db:"version_id"`
	SourcePath string    `db:"source_path"`
	Format     string    `db:"format"`
	Status     string    `db:"status"`
	PDFSHA256  *string   `db:"pdf_sha256"`
	PDFSize    *int64    `db:"pdf_size"`
	Pages      *int      `db:"pages"`
	ErrorCode  *string   `db:"error_code"`
	Attempts   int       `db:"attempts"`
	CreatedAt  time.Time `db:"created_at"`
	UpdatedAt  time.Time `db:"updated_at"`
}

// VersionPreviewPlan 是发布时生成的只读预览清单，不随版本 select * 一起读取。
type VersionPreviewPlan struct {
	VersionID  string          `db:"version_id"`
	Schema     int             `db:"schema"`
	Status     string          `db:"status"`
	Plan       json.RawMessage `db:"plan"`
	ComputedAt time.Time       `db:"computed_at"`
	ComputedBy string          `db:"computed_by"`
}

// WorkStatsView 是作品卡统计。views 是公开聚合值，仍不含个体访客字段。
type WorkStatsView struct {
	Views     *int64 `json:"views"`
	Installs  int64  `json:"installs"`
	Likes     int64  `json:"likes"`
	Bookmarks int64  `json:"bookmarks"`
	Forks     int64  `json:"forks"`
}

type WorkCard struct {
	Showcase         *creation.ShowcaseCard `json:"showcase,omitempty"`
	HasCapability    bool                   `json:"hasCapability"`
	ID               string                 `json:"id"`
	PackageName      string                 `json:"packageName"`
	Title            string                 `json:"title"`
	Kind             *string                `json:"kind"`
	KindStatus       string                 `json:"kindStatus"`
	KindSource       string                 `json:"kindSource"`
	KindConfidence   string                 `json:"kindConfidence"`
	DocSubtype       *string                `json:"docSubtype"`
	Summary          string                 `json:"summary"`
	Owner            UserRef                `json:"owner"`
	Visibility       string                 `json:"visibility"`
	State            string                 `json:"state"`
	AllowFork        bool                   `json:"allowFork"`
	AllowDownload    bool                   `json:"allowDownload"`
	ShowInstallCount bool                   `json:"showInstallCount"`
	Featured         bool                   `json:"featured"`
	DefaultVersionID *string                `json:"defaultVersionId"`
	LatestVersion    *LatestVersionView     `json:"latestVersion"`
	Issues           WorkIssuesView         `json:"issues"`
	License          json.RawMessage        `json:"license"`
	Copyright        json.RawMessage        `json:"copyright"`
	LicenseConflict  bool                   `json:"licenseConflict"`
	LicenseSource    string                 `json:"licenseSource"`
	Tags             []string               `json:"tags"`
	Cover            string                 `json:"cover"`
	CoverURL         string                 `json:"coverUrl,omitempty"`
	// Outcome 是类型化领域结果（applied/pending_approval）；由服务端应用层投影。
	Outcome          map[string]any     `json:"outcome,omitempty"`
	Environment      string             `json:"environment"`
	Network          string             `json:"network"`
	PublishedAt      *time.Time         `json:"publishedAt"`
	Archived         bool               `json:"archived"`
	ArchivedAt       *time.Time         `json:"archivedAt"`
	Moderation       WorkModerationView `json:"moderation"`
	Likes            int64              `json:"likes"`
	Liked            bool               `json:"liked"`
	Bookmarked       bool               `json:"bookmarked"`
	Stats            WorkStatsView      `json:"stats"`
	PreviewAvailable bool               `json:"previewAvailable"`
	ForkedFrom       *ForkedFromView    `json:"forkedFrom"`
	// DraftVersionCount 只对作品所有者返回，避免向公开卡片泄露未发布版本数量。
	DraftVersionCount int          `json:"draftVersionCount,omitempty"`
	Capabilities      Capabilities `json:"capabilities"`
	OperationID       string       `json:"operationId,omitempty"`
}

type VersionSourceView struct {
	Type              string     `json:"type"`
	Label             string     `json:"label"`
	Provider          string     `json:"provider,omitempty"`
	URL               *string    `json:"url,omitempty"`
	Ref               *string    `json:"ref,omitempty"`
	Commit            *string    `json:"commit,omitempty"`
	Path              string     `json:"path,omitempty"`
	Author            string     `json:"author,omitempty"`
	RetrievedAt       *time.Time `json:"retrievedAt,omitempty"`
	Private           bool       `json:"private"`
	URLVisibleToOwner *string    `json:"urlVisibleToOwner,omitempty"`
}

type VersionPreviewView struct {
	Kind      string  `json:"kind"`
	EntryPath *string `json:"entryPath"`
	URL       *string `json:"url,omitempty"`
}

type FileView struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"contentType"`
	Text        string `json:"text,omitempty"`
}

// EvidenceView 是版本验证证据的对外形态。
// 记录成功只代表有人记录过一次真实执行结果，不代表平台背书安全或客户端兼容。
type EvidenceView struct {
	ID               string    `json:"id"`
	Harness          string    `json:"harness"`
	HarnessVer       string    `json:"harnessVersion"`
	Environment      string    `json:"environment"`
	Task             string    `json:"task"`
	Outcome          string    `json:"outcome"`
	Method           string    `json:"method"`
	VerificationKind string    `json:"verificationKind,omitempty"`
	Number           *int      `json:"number,omitempty"`
	TaskID           string    `json:"taskId,omitempty"`
	RecordedBy       *UserRef  `json:"recordedBy"`
	Date             time.Time `json:"date"`
}

type VersionView struct {
	ID              string          `json:"id"`
	WorkID          string          `json:"workId"`
	Semver          string          `json:"semver"`
	Notes           string          `json:"notes"`
	Status          string          `json:"status"`
	Prerelease      bool            `json:"prerelease"`
	Digest          string          `json:"digest"`
	Dist            *DistView       `json:"dist,omitempty"`
	FormatCheck     string          `json:"formatCheck"`
	License         json.RawMessage `json:"license"`
	LicenseSource   string          `json:"licenseSource"`
	Copyright       json.RawMessage `json:"copyright"`
	LicenseConflict bool            `json:"licenseConflict"`
	// LegalDetection 自动发现证据只对所有者/Agent 返回，非所有者视图保持为空。
	LegalDetection              json.RawMessage    `json:"legalDetection,omitempty"`
	CreatedAt                   time.Time          `json:"createdAt"`
	PublishedAt                 *time.Time         `json:"publishedAt"`
	WithdrawnAt                 *time.Time         `json:"withdrawnAt,omitempty"`
	Source                      VersionSourceView  `json:"source"`
	LicenseConfirmation         json.RawMessage    `json:"licenseConfirmation,omitempty"`
	LicenseConfirmationRequired bool               `json:"licenseConfirmationRequired,omitempty"`
	SupersedesVersionID         *string            `json:"supersedesVersionId,omitempty"`
	Preview                     VersionPreviewView `json:"preview"`
	Files                       []FileView         `json:"files"`
	Requirements                any                `json:"requirements"`

	creation.Profile
	YajiManifest        any            `json:"yajiManifest"`
	Evidence            []EvidenceView `json:"evidence"`
	EvidenceUnavailable bool           `json:"evidenceUnavailable,omitempty"`
	OperationID         string         `json:"operationId,omitempty"`
}

type VersionSummary struct {
	ID                  string          `json:"id"`
	WorkID              string          `json:"workId"`
	Semver              string          `json:"semver"`
	Notes               string          `json:"notes"`
	Status              string          `json:"status"`
	Prerelease          bool            `json:"prerelease"`
	Digest              string          `json:"digest"`
	Dist                *DistView       `json:"dist,omitempty"`
	License             json.RawMessage `json:"license"`
	LicenseSource       string          `json:"licenseSource"`
	Copyright           json.RawMessage `json:"copyright"`
	LicenseConflict     bool            `json:"licenseConflict"`
	LicenseConfirmation json.RawMessage `json:"licenseConfirmation,omitempty"`
	Source              map[string]any  `json:"source,omitempty"`
	// IsDefault / IsLatest 由服务端按 SemVer 优先级计算，仅版本列表返回。
	IsDefault   bool       `json:"isDefault"`
	IsLatest    bool       `json:"isLatest"`
	CreatedAt   time.Time  `json:"createdAt"`
	PublishedAt *time.Time `json:"publishedAt"`
	WithdrawnAt *time.Time `json:"withdrawnAt,omitempty"`
}

type WorkDetail struct {
	Work    WorkCard     `json:"work"`
	Version *VersionView `json:"version"`
}

type ApprovalView struct {
	ID          string          `json:"id"`
	Action      string          `json:"action"`
	Requester   UserRef         `json:"requester"`
	TargetID    string          `json:"targetId"`
	TargetType  string          `json:"targetType"`
	Payload     json.RawMessage `json:"payload"`
	Status      string          `json:"status"`
	Reason      *string         `json:"reason,omitempty"`
	ExpiresAt   time.Time       `json:"expiresAt"`
	CreatedAt   time.Time       `json:"createdAt"`
	DecidedAt   *time.Time      `json:"decidedAt,omitempty"`
	ConsumedAt  *time.Time      `json:"consumedAt,omitempty"`
	OperationID string          `json:"operationId,omitempty"`
}

type AuditView struct {
	ID          string          `json:"id"`
	OperationID string          `json:"operationId"`
	Actor       *UserRef        `json:"actor"`
	Action      string          `json:"action"`
	TargetType  string          `json:"targetType"`
	TargetID    string          `json:"targetId"`
	Result      string          `json:"result"`
	Reason      *string         `json:"reason,omitempty"`
	Meta        json.RawMessage `json:"meta,omitempty"`
	CreatedAt   time.Time       `json:"createdAt"`
}

type OperationView struct {
	ID         string          `json:"id"`
	Action     string          `json:"action"`
	ActorID    *string         `json:"actorId"`
	TargetType *string         `json:"targetType"`
	TargetID   *string         `json:"targetId"`
	Status     string          `json:"status"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      json.RawMessage `json:"error,omitempty"`
	CreatedAt  time.Time       `json:"createdAt"`
	UpdatedAt  time.Time       `json:"updatedAt"`
	// Redacted 表示调用者仍可查看操作本身，但按当前授权/目标事实不能披露旧结果。
	Redacted bool `json:"redacted,omitempty"`
}

type UploadCreated struct {
	UploadID  string            `json:"uploadId"`
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt time.Time         `json:"expiresAt"`
}

type UploadStatus struct {
	UploadID  string    `json:"uploadId"`
	Filename  string    `json:"filename"`
	Status    string    `json:"status"`
	SHA256    *string   `json:"sha256"`
	Size      *int64    `json:"size"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type DownloadTicketView struct {
	URL       string    `json:"url"`
	SHA256    string    `json:"sha256"`
	Size      int64     `json:"size"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type PreviewTicketView struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Mode is host or path; the iframe sandbox must allow-same-origin only in host mode.
	Mode string `json:"mode"`
	// Viewer is web/pdf; Office derivatives are served as pdf.
	Viewer string `json:"viewer,omitempty"`
}

// BookmarkView 是作品级收藏项：收藏跟随作品，不锁定版本；
// readable/unavailableReason 描述作品当前是否仍可读。
type BookmarkView struct {
	Work              WorkCard  `json:"work"`
	BookmarkedAt      time.Time `json:"bookmarkedAt"`
	Readable          bool      `json:"readable"`
	UnavailableReason *string   `json:"unavailableReason,omitempty"`
}

type MemberView struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Role        string    `json:"role"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"createdAt"`
	Sessions    int64     `json:"sessions"`
}

type JobView struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	TargetID   *string         `json:"targetId"`
	Commit     *string         `json:"commit"`
	Error      *string         `json:"error"`
	Meta       json.RawMessage `json:"meta,omitempty"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
}

type OverviewView struct {
	PendingReports int64 `json:"pendingReports"`
	OpenQuality    int64 `json:"openQuality"`
	FailedJobs     int64 `json:"failedJobs"`
	ActiveMembers  int64 `json:"activeMembers"`
}

type IdentitiesView struct {
	Identities []IdentityView `json:"identities"`
}

type IdentityView struct {
	Provider    string     `json:"provider"`
	Available   bool       `json:"available"`
	Subject     *string    `json:"subject,omitempty"`
	Status      string     `json:"status"`
	Description string     `json:"description"`
	Directory   string     `json:"directory,omitempty"`
	Username    string     `json:"username,omitempty"`
	BoundAt     *time.Time `json:"boundAt,omitempty"`
	LastLoginAt *time.Time `json:"lastLoginAt,omitempty"`
}

// PublicSourceMeta 返回可写入公开 Registry manifest 的来源字段。
// 私有来源只保留 provider/commit/author；URL、ref、path 不进入公开面。
// 没有结构化来源的旧版本返回 nil，保持既有 manifest 字节不变。
func (v WorkVersion) PublicSourceMeta() map[string]any {
	if v.SourceProvider == "" && v.SourceURL == nil && v.SourceCommit == nil &&
		v.SourceAuthor == "" && v.SourceRef == "" && v.SourcePath == "" {
		return nil
	}
	m := map[string]any{}
	if v.SourceType != "" {
		m["type"] = v.SourceType
	}
	if v.SourceProvider != "" {
		m["provider"] = v.SourceProvider
	}
	if v.SourceLabel != "" && v.SourceProvider == "" {
		m["label"] = v.SourceLabel
	}
	if !v.SourcePrivate {
		if v.SourceURL != nil && *v.SourceURL != "" {
			m["url"] = *v.SourceURL
		}
		if v.SourceRef != "" {
			m["ref"] = v.SourceRef
		}
		if v.SourcePath != "" {
			m["path"] = v.SourcePath
		}
	}
	if v.SourceCommit != nil && *v.SourceCommit != "" {
		m["commit"] = *v.SourceCommit
	}
	if v.SourceAuthor != "" {
		m["author"] = v.SourceAuthor
	}
	if v.SourceRetrievedAt != nil {
		m["retrievedAt"] = v.SourceRetrievedAt.UTC().Format(time.RFC3339)
	}
	if len(m) == 0 {
		return nil
	}
	return m
}
