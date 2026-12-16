// Package access 是运行时访问边界：把认证身份与数据库行投影为策略内核输入，
// 并集中作品、版本与票据的读取/写入判定。
//
// 约束：
//   - 只依赖 auth/model/policy/workstate，不依赖 HTTP、SQL、存储或具体传输；
//   - HTTP、MCP、Registry、Preview、通知等入口不得各自复制 Viewer/Facts 适配；
//   - 授权结论仍由 internal/policy 唯一给出，本包不复制策略规则。
//
// 静态守卫见 internal/architecture：policy 事实/视角构造与 workstate 细粒度
// 守卫只允许出现在本包与 policy/workstate 自身。
package access

import (
	"yaji/internal/auth"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/workstate"
)

// ---------- 认证身份 -> 策略视角 ----------

// FromActor 把请求级 actor 映射为策略视角。
//
// scope 语义必须与 auth.Actor.HasScope 完全一致：Cookie 会话隐含
// read/social/feedback/publish；Bearer 只认令牌显式 scope。管理员角色本身不授予
// yaji:admin（Bearer 仍需显式 scope），但 Cookie 管理员的 HasScope 会返回 true，
// 本函数必须与之一致。它是运行时唯一 actor 适配点，避免各入口出现两套 viewer 语义。
func FromActor(a *auth.Actor) policy.Viewer {
	if a == nil {
		return Anonymous()
	}
	scopes := make([]string, 0, 5)
	for _, scope := range []string{
		auth.ScopeRead, auth.ScopeSocial, auth.ScopeFeedback, auth.ScopePublish, auth.ScopeAdmin,
	} {
		if a.HasScope(scope) {
			scopes = append(scopes, scope)
		}
	}
	if a.IsAdmin() {
		return policy.AdminViewer(a.ID(), scopes)
	}
	return policy.UserViewer(a.ID(), scopes)
}

// Anonymous 返回无凭据的公开视角。
func Anonymous() policy.Viewer { return policy.GuestViewer() }

// User 返回已持久化用户的视角（用于通知投递等无请求上下文场景）。
func User(userID string, scopes []string) policy.Viewer {
	return policy.UserViewer(userID, scopes)
}

// Admin 返回管理员视角（用于通知投递等无请求上下文场景）。
func Admin(userID string, scopes []string) policy.Viewer {
	return policy.AdminViewer(userID, scopes)
}

// TicketUser 返回票据绑定用户的视角。票据只证明“某个用户”，不携带 scope；
// 预览判定只区分匿名/非匿名，因此不在此处虚构 scope。
func TicketUser(userID string) policy.Viewer {
	return policy.UserViewer(userID, nil)
}

// ---------- 数据库行 -> 策略事实 ----------

// WorkFacts 从作品原始列构造策略事实。用于 join 行没有完整 model.Work 的入口。
func WorkFacts(id, ownerID, visibility, moderation string, archived, allowDownload, allowFork bool) policy.WorkFacts {
	return policy.WorkFactsFrom(id, ownerID, visibility, moderation, archived, allowDownload, allowFork)
}

// Work 把作品行投影为策略事实。
func Work(w *model.Work) policy.WorkFacts {
	if w == nil {
		return policy.WorkFacts{}
	}
	return WorkFacts(w.ID, w.OwnerID, w.Visibility, w.ModerationState,
		w.ArchivedAt != nil, w.AllowDownload, w.AllowFork)
}

// versionFacts 从版本原始列构造策略事实；法务/扫描由 versionpipe 唯一解析。
func versionFacts(id, status, licenseSource string, legalDetection, scanFindings []byte, scanState string, hasDist bool) policy.VersionFacts {
	return policy.VersionFactsFrom(id, status, licenseSource, legalDetection, scanFindings, scanState, hasDist)
}

// Version 把版本行投影为策略事实。
func Version(v *model.WorkVersion) policy.VersionFacts {
	if v == nil {
		return policy.VersionFacts{}
	}
	return versionFacts(v.ID, v.Status, v.LicenseSource, v.LegalDetection,
		v.ScanFindings, v.ScanState, v.DistSHA256 != nil)
}

// IssueWork 在作品事实之上补全真实 Issues 设置（安全缺省见 policy.WorkFactsForIssues）。
func IssueWork(w *model.Work) policy.WorkFacts {
	if w == nil {
		return policy.WorkFacts{}
	}
	return policy.WorkFactsForIssues(Work(w), w.IssuesEnabled, w.IssuesVisibility)
}

// ---------- 数据库行 -> 领域状态输入 ----------

// WorkState 把作品行投影为 workstate 状态机输入（仅用于状态/选择算法，不用于授权）。
func WorkState(w *model.Work) workstate.Work {
	if w == nil {
		return workstate.Work{}
	}
	return workstate.Work{ID: w.ID, OwnerID: w.OwnerID, Visibility: w.Visibility,
		Archived: w.ArchivedAt != nil, ModerationState: w.ModerationState}
}

// VersionRef 把版本行投影为 workstate 版本引用（选择/排序算法输入）。
func VersionRef(v *model.WorkVersion) workstate.VersionRef {
	if v == nil {
		return workstate.VersionRef{}
	}
	f := Version(v)
	return workstate.VersionRef{ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Status: v.Status,
		Prerelease: v.Prerelease, PublishedAt: v.PublishedAt, LicenseSource: v.LicenseSource,
		LegalConflict: f.LegalConflict, LegalNeedsConfirmation: f.LegalNeeds,
		LicenseConfidence: f.LicenseConfidence, ScanBlocked: f.ScanBlocked}
}

// EffectiveState 返回作品三轴派生状态。
func EffectiveState(w *model.Work) workstate.State {
	return workstate.EffectiveState(WorkState(w))
}

// PubliclyVisible 报告作品当前是否处于公开可读状态（不含版本暴露判定）。
func PubliclyVisible(w *model.Work) bool {
	return EffectiveState(w).IsPublicVisible()
}

// AllowsFork is the work-level prerequisite for a private copy. Callers also
// check the requested version before copying or returning a previous result.
func AllowsFork(w *model.Work) bool {
	return w != nil && w.AllowFork && PubliclyVisible(w)
}

// ---------- 公开表示/版本选择 ----------

// ExposeVersion 报告版本是否可出现在公开表示中（工作公开 + 版本暴露规则）。
func ExposeVersion(w *model.Work, v *model.WorkVersion) bool {
	return policy.ExposeVersion(Work(w), Version(v))
}

// ExposeVersionRef 判定工作区轻量版本引用（workstate.VersionRef）是否可公开暴露。
func ExposeVersionRef(w *model.Work, ref workstate.VersionRef) bool {
	return policy.ExposeVersion(Work(w), policy.VersionFacts{
		ID: ref.ID, Status: ref.Status, LicenseSource: ref.LicenseSource,
		LegalConflict: ref.LegalConflict, LegalNeeds: ref.LegalNeedsConfirmation,
		LicenseConfidence: ref.LicenseConfidence, ScanBlocked: ref.ScanBlocked,
	})
}

// ExposableVersions 过滤出可公开暴露的版本，保持输入顺序。
func ExposableVersions(w *model.Work, versions []model.WorkVersion) []model.WorkVersion {
	wf := Work(w)
	out := make([]model.WorkVersion, 0, len(versions))
	for i := range versions {
		if policy.ExposeVersion(wf, Version(&versions[i])) {
			out = append(out, versions[i])
		}
	}
	return out
}

// Selection 在可公开暴露版本上重算 default/latest/@next（排序算法复用 workstate）。
func Selection(w *model.Work, versions []model.WorkVersion) workstate.Selection {
	eligible := ExposableVersions(w, versions)
	refs := make([]workstate.VersionRef, 0, len(eligible))
	for i := range eligible {
		refs = append(refs, VersionRef(&eligible[i]))
	}
	return workstate.SelectVersions(refs)
}

// PublicExposableVersions 是匿名公开包面（packages/Registry）的版本过滤；
// 作品级事实固定为 public/clear，因为调用方只处理公开作品。
func PublicExposableVersions(versions []model.WorkVersion) []model.WorkVersion {
	wf := policy.WorkFacts{Visibility: workstate.VisibilityPublic, Moderation: workstate.ModerationClear}
	out := make([]model.WorkVersion, 0, len(versions))
	for i := range versions {
		if policy.ExposeVersion(wf, Version(&versions[i])) {
			out = append(out, versions[i])
		}
	}
	return out
}

// ---------- 常用读取判定 ----------

// ReadWork 判定作品级元数据可读性。
func ReadWork(v policy.Viewer, w *model.Work) policy.Decision {
	return policy.Evaluate(v, Work(w), nil, policy.ActionReadMetadata)
}

// ReadVersion 判定固定版本元数据可读性。
func ReadVersion(v policy.Viewer, w *model.Work, ver *model.WorkVersion) policy.Decision {
	facts := Version(ver)
	return policy.Evaluate(v, Work(w), &facts, policy.ActionReadMetadata)
}

// Bytes 判定下载字节可取性（按版本作用域）。
func Bytes(v policy.Viewer, w *model.Work, ver *model.WorkVersion) policy.Decision {
	return policy.EvaluateBytes(v, Work(w), Version(ver))
}

// BytesTicket 判定下载票据兑换的字节可取性（缓存恒 private,no-store）。
func BytesTicket(v policy.Viewer, w *model.Work, ver *model.WorkVersion) policy.Decision {
	return policy.EvaluateBytesTicket(v, Work(w), Version(ver))
}

// BytesPackage 判定包 API 固定版 dist 的字节可取性。
func BytesPackage(v policy.Viewer, w *model.Work, ver *model.WorkVersion) policy.Decision {
	return policy.EvaluateBytesPackage(v, Work(w), Version(ver))
}

// Preview 判定预览可取性。
func Preview(v policy.Viewer, w *model.Work, ver *model.WorkVersion) policy.Decision {
	return policy.EvaluatePreview(v, Work(w), Version(ver))
}

// PackageVersionRead 判定公开包解析的版本元数据可读性。
func PackageVersionRead(v policy.Viewer, w *model.Work, ver *model.WorkVersion) policy.Decision {
	return policy.EvaluatePackageVersionRead(v, Work(w), Version(ver))
}

// WorkAnalytics 判定作品运营统计可读性。
func WorkAnalytics(v policy.Viewer, w *model.Work) policy.Decision {
	return policy.EvaluateWorkAnalytics(v, Work(w))
}

// ListCache 返回列表响应缓存结论。
func ListCache(v policy.Viewer) policy.Decision { return policy.CacheForList(v) }

// ---------- 写入判定 ----------

// WriteWork 判定作品级写动作：管理员治理动作走 admin 通道，其余走 owner+状态机。
// 调用方仍需先完成 scope 中间件校验（与现有 HTTP 入口一致）。
// 仅覆盖 owner/admin 作品级动作；Issue/评论等社交写动作必须走 policy.EvaluateIssue。
func WriteWork(v policy.Viewer, w *model.Work, action workstate.Action) policy.Decision {
	switch action {
	case workstate.ActionAdminTakedownWork, workstate.ActionAdminRestoreWork:
		return policy.EvaluateAdminWrite(v, Work(w), nil, action)
	default:
		return policy.EvaluateDomainWorkWrite(v, Work(w), action)
	}
}

// WriteVersion 判定版本级写动作：管理员隔离/恢复走 admin 通道，其余走 owner+状态机。
func WriteVersion(v policy.Viewer, w *model.Work, ver *model.WorkVersion, action workstate.Action) policy.Decision {
	facts := Version(ver)
	switch action {
	case workstate.ActionAdminQuarantineVersion, workstate.ActionAdminRestoreVersion:
		return policy.EvaluateAdminWrite(v, Work(w), &facts, action)
	default:
		return policy.EvaluateDomainVersionWrite(v, Work(w), facts, action)
	}
}
