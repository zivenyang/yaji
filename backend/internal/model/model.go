// Package model 定义数据库实体与对外 JSON 视图。
// 所有时间在 JSON 中为 UTC RFC3339；本包 init 将进程本地时区设为 UTC，
// 保证 pgx 解码 timestamptz 与 encoding/json 输出稳定为 Z 结尾。
package model

import (
	"encoding/json"
	"time"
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
	User       User       `json:"-"`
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
}

type Work struct {
	ID                   string     `db:"id"`
	OwnerID              string     `db:"owner_id"`
	Title                string     `db:"title"`
	Kind                 string     `db:"kind"`
	Summary              string     `db:"summary"`
	Visibility           string     `db:"visibility"`
	AllowFork            bool       `db:"allow_fork"`
	Featured             bool       `db:"featured"`
	RecommendedVersionID *string    `db:"recommended_version_id"`
	Tags                 []string   `db:"tags"`
	Cover                string     `db:"cover"`
	Environment          string     `db:"environment"`
	Network              string     `db:"network"`
	ForkedFromWorkID     *string    `db:"forked_from_work_id"`
	ForkedFromVersionID  *string    `db:"forked_from_version_id"`
	Revision             int64      `db:"revision"`
	EverPublic           bool       `db:"ever_public"`
	PublishedAt          *time.Time `db:"published_at"`
	ArchivedAt           *time.Time `db:"archived_at"`
	CreatedAt            time.Time  `db:"created_at"`
	UpdatedAt            time.Time  `db:"updated_at"`
}

type FileMeta struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"contentType"`
}

type Version struct {
	ID            string  `db:"id"`
	WorkID        string  `db:"work_id"`
	Semver        string  `db:"semver"`
	Notes         string  `db:"notes"`
	Status        string  `db:"status"`
	Digest        string  `db:"digest"`
	PackageSHA256 string  `db:"package_sha256"`
	FormatCheck   string  `db:"format_check"`
	SourceType    string  `db:"source_type"`
	SourceLabel   string  `db:"source_label"`
	SourceURL     *string `db:"source_url"`
	SourceCommit  *string `db:"source_commit"`
	SourcePrivate bool    `db:"source_private"`
	PreviewEntry  *string `db:"preview_entry"`
	// PackageFilename/PackageContentType 保存上传时的原始包文件名与内容类型；
	// 旧版本为空时下载接口回退到 Title-Semver.zip 与 application/octet-stream。
	PackageFilename    *string    `db:"package_filename"`
	PackageContentType *string    `db:"package_content_type"`
	Files              []FileMeta `db:"-"`
	FilesJSON          []byte     `db:"files"`
	Requirements       []byte     `db:"requirements"`
	Dependencies       []byte     `db:"dependencies"`
	Manifest           []byte     `db:"yaji_manifest"`
	TaskSpec           []byte     `db:"task_spec"`
	StoragePrefix      string     `db:"storage_prefix"`
	CreatedAt          time.Time  `db:"created_at"`
	PublishedAt        *time.Time `db:"published_at"`
	WithdrawnAt        *time.Time `db:"withdrawn_at"`
	OperationID        string     `db:"-"`
}

func (v *Version) Decode() {
	if len(v.FilesJSON) > 0 {
		_ = json.Unmarshal(v.FilesJSON, &v.Files)
	}
	if v.Files == nil {
		v.Files = []FileMeta{}
	}
}

type Feedback struct {
	ID             string     `db:"id"`
	WorkID         string     `db:"work_id"`
	VersionID      string     `db:"version_id"`
	Kind           string     `db:"kind"`
	ReporterID     string     `db:"reporter_id"`
	AssigneeID     *string    `db:"assignee_id"`
	Title          string     `db:"title"`
	Expected       string     `db:"expected"`
	Actual         string     `db:"actual"`
	Environment    string     `db:"environment"`
	Status         string     `db:"status"`
	InternalReason *string    `db:"internal_reason"`
	ResolutionExpl *string    `db:"resolution_explanation"`
	FixedVersionID *string    `db:"fixed_version_id"`
	ResolvedAt     *time.Time `db:"resolved_at"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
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
	ID             string     `db:"id"`
	OwnerID        string     `db:"owner_id"`
	Filename       string     `db:"filename"`
	ExpectedSize   int64      `db:"expected_size"`
	ExpectedSHA256 string     `db:"expected_sha256"`
	Status         string     `db:"status"`
	TokenHash      string     `db:"token_hash"`
	AccessTokenID  *string    `db:"access_token_id"`
	StorageKey     string     `db:"storage_key"`
	ActualSHA256   *string    `db:"actual_sha256"`
	ActualSize     *int64     `db:"actual_size"`
	ExpiresAt      time.Time  `db:"expires_at"`
	UploadedAt     *time.Time `db:"uploaded_at"`
	UsedAt         *time.Time `db:"used_at"`
	CreatedAt      time.Time  `db:"created_at"`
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
}

type ForkedFromView struct {
	WorkID    string `json:"workId"`
	VersionID string `json:"versionId"`
	Title     string `json:"title"`
	Author    string `json:"author"`
}

type Capabilities struct {
	CanFork    bool `json:"canFork"`
	CanEdit    bool `json:"canEdit"`
	CanPublish bool `json:"canPublish"`
}

type WorkCard struct {
	ID                   string          `json:"id"`
	Title                string          `json:"title"`
	Kind                 string          `json:"kind"`
	Summary              string          `json:"summary"`
	Owner                UserRef         `json:"owner"`
	Visibility           string          `json:"visibility"`
	AllowFork            bool            `json:"allowFork"`
	Featured             bool            `json:"featured"`
	RecommendedVersionID *string         `json:"recommendedVersionId"`
	VisibleVersionID     *string         `json:"visibleVersionId"`
	Tags                 []string        `json:"tags"`
	Cover                string          `json:"cover"`
	Environment          string          `json:"environment"`
	Network              string          `json:"network"`
	PublishedAt          *time.Time      `json:"publishedAt"`
	Likes                int64           `json:"likes"`
	Liked                bool            `json:"liked"`
	Bookmarked           bool            `json:"bookmarked"`
	Archived             bool            `json:"archived"`
	PreviewAvailable     bool            `json:"previewAvailable"`
	ForkedFrom           *ForkedFromView `json:"forkedFrom"`
	Capabilities         Capabilities    `json:"capabilities"`
	OperationID          string          `json:"operationId,omitempty"`
}

type VersionSourceView struct {
	Type              string  `json:"type"`
	Label             string  `json:"label"`
	Commit            *string `json:"commit"`
	URLVisibleToOwner *string `json:"urlVisibleToOwner,omitempty"`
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
	ID          string    `json:"id"`
	Harness     string    `json:"harness"`
	HarnessVer  string    `json:"harnessVersion"`
	Environment string    `json:"environment"`
	Task        string    `json:"task"`
	Outcome     string    `json:"outcome"`
	Method      string    `json:"method"`
	RecordedBy  *UserRef  `json:"recordedBy"`
	Date        time.Time `json:"date"`
}

type VersionView struct {
	ID            string             `json:"id"`
	WorkID        string             `json:"workId"`
	Semver        string             `json:"semver"`
	Notes         string             `json:"notes"`
	Status        string             `json:"status"`
	Digest        string             `json:"digest"`
	PackageSHA256 string             `json:"packageSha256"`
	FormatCheck   string             `json:"formatCheck"`
	CreatedAt     time.Time          `json:"createdAt"`
	PublishedAt   *time.Time         `json:"publishedAt"`
	WithdrawnAt   *time.Time         `json:"withdrawnAt,omitempty"`
	Source        VersionSourceView  `json:"source"`
	Preview       VersionPreviewView `json:"preview"`
	Files         []FileView         `json:"files"`
	Requirements  any                `json:"requirements"`
	Dependencies  any                `json:"dependencies"`
	YajiManifest  any                `json:"yajiManifest"`
	TaskSpec      any                `json:"taskSpec"`
	Evidence      []EvidenceView     `json:"evidence"`
	OperationID   string             `json:"operationId,omitempty"`
}

type VersionSummary struct {
	ID            string     `json:"id"`
	WorkID        string     `json:"workId"`
	Semver        string     `json:"semver"`
	Notes         string     `json:"notes"`
	Status        string     `json:"status"`
	Digest        string     `json:"digest"`
	PackageSHA256 string     `json:"packageSha256"`
	CreatedAt     time.Time  `json:"createdAt"`
	PublishedAt   *time.Time `json:"publishedAt"`
	WithdrawnAt   *time.Time `json:"withdrawnAt,omitempty"`
}

type WorkDetail struct {
	Work    WorkCard     `json:"work"`
	Version *VersionView `json:"version"`
}

type FeedbackResolutionView struct {
	Explanation    string     `json:"explanation"`
	FixedVersionID *string    `json:"fixedVersionId,omitempty"`
	FixedVersion   *string    `json:"fixedVersion,omitempty"`
	At             *time.Time `json:"at,omitempty"`
}

type FeedbackWorkRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type FeedbackView struct {
	ID             string                  `json:"id"`
	Kind           string                  `json:"kind"`
	Work           FeedbackWorkRef         `json:"work"`
	VersionID      string                  `json:"versionId"`
	Reporter       UserRef                 `json:"reporter"`
	Assignee       *UserRef                `json:"assignee"`
	Title          string                  `json:"title"`
	Expected       string                  `json:"expected"`
	Actual         string                  `json:"actual"`
	Environment    string                  `json:"environment,omitempty"`
	Status         string                  `json:"status"`
	Resolution     *FeedbackResolutionView `json:"resolution,omitempty"`
	CreatedAt      time.Time               `json:"createdAt"`
	UpdatedAt      time.Time               `json:"updatedAt"`
	CanReply       bool                    `json:"canReply"`
	InternalReason *string                 `json:"internalReason,omitempty"`
	OperationID    string                  `json:"operationId,omitempty"`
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
}

type BookmarkView struct {
	Work              WorkCard `json:"work"`
	VersionID         string   `json:"versionId"`
	VersionStatus     *string  `json:"versionStatus"`
	Readable          bool     `json:"readable"`
	UnavailableReason *string  `json:"unavailableReason,omitempty"`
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

type StatsView struct {
	Works             int64 `json:"works"`
	PublishedVersions int64 `json:"publishedVersions"`
	LikesReceived     int64 `json:"likesReceived"`
	Bookmarks         int64 `json:"bookmarks"`
	FeedbackSubmitted int64 `json:"feedbackSubmitted"`
}

type MeView struct {
	User  UserView  `json:"user"`
	Stats StatsView `json:"stats"`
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
