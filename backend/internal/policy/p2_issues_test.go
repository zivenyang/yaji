package policy

import "testing"

// ---------- P2 事实 fixture ----------

func p2PublicWork() WorkFacts {
	return WorkFactsForIssues(publicWork(), true, IssuesVisibilityPublic)
}

func p2InternalWork() WorkFacts {
	return WorkFactsForIssues(publicWork(), true, IssuesVisibilityInternal)
}

func p2ArchivedWork() WorkFacts {
	return WorkFactsForIssues(archivedWork(), true, IssuesVisibilityPublic)
}

func p2TakenDownWork() WorkFacts {
	return WorkFactsForIssues(takenDownWork(), true, IssuesVisibilityPublic)
}

func p2DisabledWork() WorkFacts {
	return WorkFactsForIssues(publicWork(), false, IssuesVisibilityPublic)
}

func p2PrivateWork() WorkFacts {
	return WorkFactsForIssues(privateWork(), true, IssuesVisibilityInternal)
}

func p2PublicIssue() IssueFacts {
	return IssueFacts{ID: "iss_1", WorkID: "wk_1", AuthorID: "usr_author", Visibility: IssuesVisibilityPublic, State: "open"}
}

func p2InternalIssue() IssueFacts {
	f := p2PublicIssue()
	f.Visibility = IssuesVisibilityInternal
	return f
}

func p2Viewer() Viewer { return UserViewer("usr_reader", []string{"yaji:feedback"}) }
func p2Owner() Viewer  { return UserViewer("usr_owner", []string{"yaji:feedback"}) }
func p2Author() Viewer { return UserViewer("usr_author", []string{"yaji:feedback"}) }
func p2Admin() Viewer {
	return AdminViewer("usr_admin", []string{"yaji:read", "yaji:admin", "yaji:feedback"})
}
func p2AdminNoScope() Viewer {
	return AdminViewer("usr_admin", []string{"yaji:read"})
}

// TestWorkFactsIssuesDefaults 验证 P2 §4 的安全默认与覆盖 helper。
func TestWorkFactsIssuesDefaults(t *testing.T) {
	base := WorkFactsFrom("wk_1", "usr_owner", "public", "clear", false, true, true)
	if !base.IssuesEnabled || base.IssuesVisibility != IssuesVisibilityInternal {
		t.Fatalf("WorkFactsFrom 缺省应为 enabled=true/internal，实际 %+v", base)
	}
	got := WorkFactsForIssues(base, false, IssuesVisibilityPublic)
	if got.IssuesEnabled || got.IssuesVisibility != IssuesVisibilityPublic {
		t.Fatalf("WorkFactsForIssues 覆盖失败: %+v", got)
	}
	// 非法/空 visibility 失败关闭为 internal。
	for _, raw := range []string{"", "PUBLIC", "unknown"} {
		if got := WorkFactsForIssues(base, true, raw); got.IssuesVisibility != IssuesVisibilityInternal {
			t.Fatalf("非法 visibility=%q 应归一为 internal，实际 %q", raw, got.IssuesVisibility)
		}
	}
}

// TestEvaluateIssueReadMatrix 覆盖公开/内部/私有/归档/下架/隐藏/删除/参与者/管理员边界。
func TestEvaluateIssueReadMatrix(t *testing.T) {
	owner := p2Owner()
	participantFacts := p2InternalIssue()
	participantFacts.Participant = true
	hiddenPublic := p2PublicIssue()
	hiddenPublic.Hidden = true
	hiddenInternal := participantFacts
	hiddenInternal.Hidden = true
	deleted := p2PublicIssue()
	deleted.Deleted = true
	participantHidden := p2PublicIssue()
	participantHidden.Participant = true
	participantHidden.Hidden = true

	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		facts   IssueFacts
		allowed bool
		code    string
		cache   CachePolicy
		vary    string
	}{
		{"匿名 effective public 详情 public30", GuestViewer(), p2PublicWork(), p2PublicIssue(), true, "", CachePublic30s, ""},
		{"登录读 effective public 私有缓存", p2Viewer(), p2PublicWork(), p2PublicIssue(), true, "", CachePrivateNoStore, VaryIdentity},
		{"匿名公开作品但 issues_visibility=internal 404", GuestViewer(), p2InternalWork(), p2PublicIssue(), false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"匿名私有作品 404 不泄露", GuestViewer(), p2PrivateWork(), p2InternalIssue(), false, codeNotFound, CachePrivateNoStore, VaryIdentity},
		{"匿名下架作品 410", GuestViewer(), p2TakenDownWork(), p2PublicIssue(), false, codeWorkTakenDown, CachePrivateNoStore, VaryIdentity},
		{"归档作品公开 Issue 仍可读", GuestViewer(), p2ArchivedWork(), p2PublicIssue(), true, "", CachePublic30s, ""},
		{"内部 Issue 参与者可读", p2Viewer(), p2InternalWork(), participantFacts, true, "", CachePrivateNoStore, VaryIdentity},
		{"内部 Issue 非参与者 404", p2Viewer(), p2InternalWork(), p2InternalIssue(), false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"内部 Issue 管理员也不可读", p2Admin(), p2InternalWork(), p2InternalIssue(), false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"owner 可读内部 Issue", owner, p2InternalWork(), p2InternalIssue(), true, "", CachePrivateNoStore, VaryIdentity},
		{"owner 可读隐藏 Issue", owner, p2PublicWork(), hiddenPublic, true, "", CachePrivateNoStore, VaryIdentity},
		{"owner 不可读已删除 Issue（404 issue_not_found）", owner, p2PublicWork(), deleted, false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"隐藏 Issue 公开面 404", GuestViewer(), p2PublicWork(), hiddenPublic, false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"隐藏 Issue 参与者 404", p2Viewer(), p2PublicWork(), participantHidden, false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"隐藏 Issue 管理员可读（公开作品公开 Issue）", p2Admin(), p2PublicWork(), hiddenPublic, true, "", CachePrivateNoStore, VaryIdentity},
		{"隐藏内部 Issue 管理员不可读", p2Admin(), p2InternalWork(), hiddenInternal, false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"管理员可读下架作品的公开 Issue（治理读）", p2Admin(), p2TakenDownWork(), p2PublicIssue(), true, "", CachePrivateNoStore, VaryIdentity},
		{"管理员不可读私有作品 Issue", p2Admin(), p2PrivateWork(), p2InternalIssue(), false, codeNotFound, CachePrivateNoStore, VaryIdentity},
		{"管理员不可读 effective internal（公开作品 issues_visibility=internal）", p2Admin(), p2InternalWork(), p2PublicIssue(), false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"Issues 关闭后 owner 仍可读历史 Issue", owner, p2DisabledWork(), p2PublicIssue(), true, "", CachePrivateNoStore, VaryIdentity},
		{"Issues 关闭后参与者仍可读内部历史 Issue", p2Viewer(), p2DisabledWork(), func() IssueFacts { f := p2InternalIssue(); f.Participant = true; return f }(), true, "", CachePrivateNoStore, VaryIdentity},
		{"Issues 关闭后匿名 404（不暴露历史讨论）", GuestViewer(), p2DisabledWork(), p2PublicIssue(), false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
		{"Issues 关闭后管理员也不可读", p2Admin(), p2DisabledWork(), p2PublicIssue(), false, codeIssueNotFound, CachePrivateNoStore, VaryIdentity},
	}
	for _, tc := range cases {
		d := EvaluateIssue(tc.viewer, tc.work, tc.facts, ActionReadIssue)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
			t.Fatalf("%s: allowed=%v code=%q，期望 %v/%q", tc.name, d.Allowed, d.ErrorCode, tc.allowed, tc.code)
		}
		if tc.allowed && (d.Cache != tc.cache || d.Vary != tc.vary) {
			t.Fatalf("%s: cache=%q vary=%q，期望 %q/%q", tc.name, d.Cache, d.Vary, tc.cache, tc.vary)
		}
	}
}

// TestEvaluateIssueListMatrix 验证列表入口（无单条事实）的作品级判定与缓存。
func TestEvaluateIssueListMatrix(t *testing.T) {
	if d := EvaluateIssueList(GuestViewer(), p2PublicWork(), false); !d.Allowed || d.Cache != CachePublic30s || d.Vary != "" {
		t.Fatalf("匿名公开 Issue 列表应 public30 无 Vary: %+v", d)
	}
	if d := EvaluateIssue(GuestViewer(), p2PublicWork(), IssueFacts{}, ActionReadIssue); d.Allowed != true || d.Cache != CachePublic30s {
		t.Fatalf("空 IssueFacts read_issue 应与 EvaluateIssueList 等价: %+v", d)
	}
	if d := EvaluateIssueList(p2Viewer(), p2PublicWork(), false); !d.Allowed || d.Cache != CachePrivateNoStore || d.Vary != VaryIdentity {
		t.Fatalf("登录列表应 private,no-store+Vary: %+v", d)
	}
	// 内部 Issue 面：匿名/非参与者 404，避免 200 空列表泄露“存在内部讨论”。
	if d := EvaluateIssueList(GuestViewer(), p2InternalWork(), false); d.Allowed || d.ErrorCode != codeIssueNotFound {
		t.Fatalf("匿名 internal 面列表应 404（不得 200 空列表）: %+v", d)
	}
	if d := EvaluateIssueList(p2Viewer(), p2InternalWork(), false); d.Allowed || d.ErrorCode != codeIssueNotFound {
		t.Fatalf("非参与者 internal 面列表应 404: %+v", d)
	}
	// 参与者/owner 可读内部面列表，响应 private,no-store。
	if d := EvaluateIssueList(p2Viewer(), p2InternalWork(), true); !d.Allowed || d.Cache != CachePrivateNoStore || d.Vary != VaryIdentity {
		t.Fatalf("参与者 internal 面列表应允许 private,no-store+Vary: %+v", d)
	}
	if d := EvaluateIssueList(p2Owner(), p2PrivateWork(), false); !d.Allowed || d.Cache != CachePrivateNoStore {
		t.Fatalf("owner 私有列表应允许 private,no-store: %+v", d)
	}
	if d := EvaluateIssueList(GuestViewer(), p2PrivateWork(), false); d.Allowed || d.ErrorCode != codeNotFound {
		t.Fatalf("匿名私有作品列表应 404: %+v", d)
	}
	if d := EvaluateIssueList(GuestViewer(), p2TakenDownWork(), false); d.Allowed || d.ErrorCode != codeWorkTakenDown {
		t.Fatalf("匿名下架作品列表应 410: %+v", d)
	}
	// Issues 关闭：公开面列表对匿名 404；owner/参与者仍可读历史讨论。
	if d := EvaluateIssueList(GuestViewer(), p2DisabledWork(), false); d.Allowed || d.ErrorCode != codeIssueNotFound {
		t.Fatalf("Issues 关闭后匿名列表应 404: %+v", d)
	}
	if d := EvaluateIssueList(p2Owner(), p2DisabledWork(), false); !d.Allowed || d.Cache != CachePrivateNoStore {
		t.Fatalf("Issues 关闭后 owner 列表应允许 private,no-store: %+v", d)
	}
	if d := EvaluateIssueList(p2Viewer(), p2DisabledWork(), true); !d.Allowed || d.Cache != CachePrivateNoStore {
		t.Fatalf("Issues 关闭后参与者列表应允许 private,no-store: %+v", d)
	}
}

// TestEvaluateIssueWriteMatrix 覆盖 write_issue 的登录/scope/可见性/生命周期/开关。
func TestEvaluateIssueWriteMatrix(t *testing.T) {
	noScope := UserViewer("usr_reader", []string{"yaji:read"})
	publicRequest := p2PublicIssue()
	publicRequest.ID = "" // 新建请求只携带期望可见性
	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		facts   IssueFacts
		allowed bool
		code    string
		status  int
	}{
		{"匿名 401 unauthorized", GuestViewer(), p2PublicWork(), IssueFacts{}, false, codeUnauthorized, 401},
		{"缺 feedback scope 403", noScope, p2PublicWork(), IssueFacts{}, false, codeInsufficientScope, 403},
		{"登录用户公开作品可建 Issue", p2Viewer(), p2PublicWork(), IssueFacts{}, true, "", 0},
		{"owner 私有作品可建 internal Issue", p2Owner(), p2PrivateWork(), IssueFacts{}, true, "", 0},
		{"非 owner 私有作品 404", p2Viewer(), p2PrivateWork(), IssueFacts{}, false, codeNotFound, 404},
		{"私有作品请求公开 Issue 400 invalid", p2Owner(), p2PrivateWork(), publicRequest, false, codeInvalid, 400},
		{"归档 409 work_archived", p2Owner(), p2ArchivedWork(), IssueFacts{}, false, codeWorkArchived, 409},
		{"下架 410 work_taken_down（owner 也拒绝）", p2Owner(), p2TakenDownWork(), IssueFacts{}, false, codeWorkTakenDown, 410},
		{"issues_enabled=false 新建 409", p2Owner(), p2DisabledWork(), IssueFacts{}, false, codeIssuesDisabled, 409},
		{"issues_enabled=false 既有 Issue 编辑/关闭仍允许", p2Owner(), p2DisabledWork(), p2PublicIssue(), true, "", 0},
		{"issues_enabled=false 非 owner 既有 Issue 编辑（公开作品）仍允许", p2Viewer(), p2DisabledWork(), p2PublicIssue(), true, "", 0},
		{"管理员也需 feedback scope", p2AdminNoScope(), p2PublicWork(), IssueFacts{}, false, codeInsufficientScope, 403},
	}
	for _, tc := range cases {
		d := EvaluateIssue(tc.viewer, tc.work, tc.facts, ActionWriteIssue)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
			t.Fatalf("%s: allowed=%v code=%q，期望 %v/%q", tc.name, d.Allowed, d.ErrorCode, tc.allowed, tc.code)
		}
		if !tc.allowed && tc.status != 0 && d.HTTPStatus != tc.status {
			t.Fatalf("%s: status=%d，期望 %d", tc.name, d.HTTPStatus, tc.status)
		}
		if tc.allowed && (d.Cache != CachePrivateNoStore || d.Vary != VaryIdentity) {
			t.Fatalf("%s: 写响应应 private,no-store+Vary: %+v", tc.name, d)
		}
	}
}

// TestEvaluateCommentWriteMatrix 覆盖评论的锁定/隐藏/参与者/生命周期。
func TestEvaluateCommentWriteMatrix(t *testing.T) {
	locked := p2PublicIssue()
	locked.Locked = true
	lockedInternal := p2InternalIssue()
	lockedInternal.Locked = true
	participantInternal := p2InternalIssue()
	participantInternal.Participant = true
	hidden := p2PublicIssue()
	hidden.Hidden = true
	deleted := p2PublicIssue()
	deleted.Deleted = true
	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		facts   IssueFacts
		allowed bool
		code    string
	}{
		{"匿名 401", GuestViewer(), p2PublicWork(), p2PublicIssue(), false, codeUnauthorized},
		{"登录用户可在公开 Issue 评论", p2Viewer(), p2PublicWork(), p2PublicIssue(), true, ""},
		{"内部 Issue 参与者可评论", p2Viewer(), p2InternalWork(), participantInternal, true, ""},
		{"内部 Issue 非参与者 404", p2Viewer(), p2InternalWork(), p2InternalIssue(), false, codeIssueNotFound},
		{"锁定后普通用户 409 issue_locked", p2Viewer(), p2PublicWork(), locked, false, codeIssueLocked},
		{"锁定后 owner 可评论", p2Owner(), p2PublicWork(), locked, true, ""},
		{"锁定后管理员可评论公开 Issue", p2Admin(), p2PublicWork(), locked, true, ""},
		{"锁定后管理员不可评论内部 Issue", p2Admin(), p2InternalWork(), lockedInternal, false, codeIssueNotFound},
		{"归档 409", p2Viewer(), p2ArchivedWork(), p2PublicIssue(), false, codeWorkArchived},
		{"下架 410（owner 也拒绝）", p2Owner(), p2TakenDownWork(), p2PublicIssue(), false, codeWorkTakenDown},
		{"隐藏 Issue 参与者 404", p2Viewer(), p2PublicWork(), hidden, false, codeIssueNotFound},
		{"隐藏 Issue owner 可评论", p2Owner(), p2PublicWork(), hidden, true, ""},
		{"已删除 Issue 404", p2Owner(), p2PublicWork(), deleted, false, codeIssueNotFound},
		{"私有作品非 owner 404", p2Viewer(), p2PrivateWork(), p2InternalIssue(), false, codeNotFound},
		{"Issues 关闭后评论 409（owner 也拒绝）", p2Owner(), p2DisabledWork(), p2PublicIssue(), false, codeIssuesDisabled},
		{"Issues 关闭后评论 409（参与者）", p2Viewer(), p2DisabledWork(), participantInternal, false, codeIssuesDisabled},
	}
	for _, tc := range cases {
		d := EvaluateIssue(tc.viewer, tc.work, tc.facts, ActionWriteComment)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
			t.Fatalf("%s: allowed=%v code=%q，期望 %v/%q", tc.name, d.Allowed, d.ErrorCode, tc.allowed, tc.code)
		}
	}
}

// TestEvaluateModerateIssueMatrix 覆盖 owner 产品管理与 admin 边界。
func TestEvaluateModerateIssueMatrix(t *testing.T) {
	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		allowed bool
		code    string
	}{
		{"匿名 401", GuestViewer(), p2PublicWork(), false, codeUnauthorized},
		{"owner 活跃作品可管理", p2Owner(), p2PublicWork(), true, ""},
		{"owner 私有作品可管理", p2Owner(), p2PrivateWork(), true, ""},
		{"非 owner 403", p2Viewer(), p2PublicWork(), false, codeForbidden},
		{"管理员不得用 owner 动作", p2Admin(), p2PublicWork(), false, codeForbidden},
		{"归档 409", p2Owner(), p2ArchivedWork(), false, codeWorkArchived},
		{"下架 410", p2Owner(), p2TakenDownWork(), false, codeWorkTakenDown},
	}
	for _, tc := range cases {
		d := EvaluateIssue(tc.viewer, tc.work, p2PublicIssue(), ActionModerateIssue)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
			t.Fatalf("%s: allowed=%v code=%q，期望 %v/%q", tc.name, d.Allowed, d.ErrorCode, tc.allowed, tc.code)
		}
	}
}

// TestEvaluateAdminModerateIssueMatrix 覆盖管理员违规处置边界（含 hidden/unhide）。
func TestEvaluateAdminModerateIssueMatrix(t *testing.T) {
	hidden := p2PublicIssue()
	hidden.Hidden = true
	deleted := p2PublicIssue()
	deleted.Deleted = true
	internal := p2InternalIssue()
	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		facts   IssueFacts
		allowed bool
		code    string
	}{
		{"admin+scope 公开 Issue 可处置", p2Admin(), p2PublicWork(), p2PublicIssue(), true, ""},
		{"admin+scope 隐藏 Issue 可 unhide", p2Admin(), p2PublicWork(), hidden, true, ""},
		{"admin 缺 admin scope 403", p2AdminNoScope(), p2PublicWork(), p2PublicIssue(), false, codeForbidden},
		{"普通用户 403", p2Viewer(), p2PublicWork(), p2PublicIssue(), false, codeForbidden},
		{"匿名 403", GuestViewer(), p2PublicWork(), p2PublicIssue(), false, codeForbidden},
		{"私有作品 404", p2Admin(), p2PrivateWork(), internal, false, codeNotFound},
		{"内部 Issue 404 不可治罪", p2Admin(), p2InternalWork(), internal, false, codeNotFound},
		{"已删除 Issue 404", p2Admin(), p2PublicWork(), deleted, false, codeNotFound},
	}
	for _, tc := range cases {
		d := EvaluateIssue(tc.viewer, tc.work, tc.facts, ActionAdminModerateIssue)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
			t.Fatalf("%s: allowed=%v code=%q，期望 %v/%q", tc.name, d.Allowed, d.ErrorCode, tc.allowed, tc.code)
		}
		if tc.allowed && d.Cache != CachePrivateNoStore {
			t.Fatalf("%s: 管理员处置响应必须 private,no-store: %+v", tc.name, d)
		}
	}
}

// TestEvaluateReportMatrix 覆盖举报隐私：本人/管理员/终态/scope。
func TestEvaluateReportMatrix(t *testing.T) {
	own := ReportFacts{ID: "rpt_1", WorkID: "wk_1", ReporterID: "usr_reporter", Status: ReportStatusOpen}
	stranger := UserViewer("usr_other", []string{"yaji:feedback"})
	reporter := UserViewer("usr_reporter", []string{"yaji:feedback"})

	// read：本人 / admin+scope；其余 404（包括 admin 缺 scope）。
	if d := EvaluateReport(reporter, own, ActionReadReport); !d.Allowed || d.Cache != CachePrivateNoStore || d.Vary != VaryIdentity {
		t.Fatalf("提交者读自己的举报应允许且 private,no-store: %+v", d)
	}
	if d := EvaluateReport(stranger, own, ActionReadReport); d.Allowed || d.ErrorCode != codeReportNotFound {
		t.Fatalf("非本人读举报应 404 report_not_found: %+v", d)
	}
	if d := EvaluateReport(p2Admin(), own, ActionReadReport); !d.Allowed || d.Cache != CachePrivateNoStore {
		t.Fatalf("管理员读举报应允许 private,no-store: %+v", d)
	}
	if d := EvaluateReport(p2AdminNoScope(), own, ActionReadReport); d.Allowed || d.ErrorCode != codeReportNotFound {
		t.Fatalf("管理员缺 admin scope 读举报应 404: %+v", d)
	}
	if d := EvaluateReport(GuestViewer(), own, ActionReadReport); d.Allowed || d.ErrorCode != codeReportNotFound {
		t.Fatalf("匿名读举报应 404: %+v", d)
	}

	// write：登录 + feedback scope。
	if d := EvaluateReport(GuestViewer(), ReportFacts{}, ActionWriteReport); d.Allowed || d.ErrorCode != codeUnauthorized || d.HTTPStatus != 401 {
		t.Fatalf("匿名举报应 401: %+v", d)
	}
	if d := EvaluateReport(UserViewer("usr_1", []string{"yaji:read"}), ReportFacts{}, ActionWriteReport); d.Allowed || d.ErrorCode != codeInsufficientScope {
		t.Fatalf("缺 feedback scope 应 403 insufficient_scope: %+v", d)
	}
	if d := EvaluateReport(reporter, ReportFacts{}, ActionWriteReport); !d.Allowed || d.Cache != CachePrivateNoStore {
		t.Fatalf("登录+scope 举报应允许 private,no-store: %+v", d)
	}

	// admin_report：admin+scope；终态 409 report_not_open。
	if d := EvaluateReport(GuestViewer(), own, ActionAdminReport); d.Allowed || d.ErrorCode != codeForbidden {
		t.Fatalf("匿名 admin_report 应 403: %+v", d)
	}
	if d := EvaluateReport(p2AdminNoScope(), own, ActionAdminReport); d.Allowed || d.ErrorCode != codeForbidden {
		t.Fatalf("缺 admin scope 应 403: %+v", d)
	}
	if d := EvaluateReport(p2Admin(), own, ActionAdminReport); !d.Allowed {
		t.Fatalf("admin+scope 处置 open 举报应允许: %+v", d)
	}
	reviewing := own
	reviewing.Status = ReportStatusReviewing
	if d := EvaluateReport(p2Admin(), reviewing, ActionAdminReport); !d.Allowed {
		t.Fatalf("reviewing 可继续处置: %+v", d)
	}
	for _, terminal := range []string{ReportStatusResolved, ReportStatusDismissed} {
		f := own
		f.Status = terminal
		if d := EvaluateReport(p2Admin(), f, ActionAdminReport); d.Allowed || d.ErrorCode != codeReportNotOpen || d.HTTPStatus != 409 {
			t.Fatalf("终态 %s 应 409 report_not_open: %+v", terminal, d)
		}
	}
}

// TestEvaluateNotificationMatrix 覆盖通知只能本人读取/标记。
func TestEvaluateNotificationMatrix(t *testing.T) {
	me := UserViewer("usr_me", []string{"yaji:read"})
	other := UserViewer("usr_other", []string{"yaji:read"})
	if d := EvaluateNotification(me, "usr_me", ActionReadNotification); !d.Allowed || d.Cache != CachePrivateNoStore || d.Vary != VaryIdentity {
		t.Fatalf("本人通知应允许 private,no-store: %+v", d)
	}
	if d := EvaluateNotification(other, "usr_me", ActionReadNotification); d.Allowed || d.ErrorCode != codeNotFound || d.HTTPStatus != 404 {
		t.Fatalf("他人通知应 404 不泄露存在性: %+v", d)
	}
	if d := EvaluateNotification(GuestViewer(), "usr_me", ActionReadNotification); d.Allowed || d.ErrorCode != codeNotFound {
		t.Fatalf("匿名读通知应 404: %+v", d)
	}
	if d := EvaluateNotification(p2Admin(), "usr_me", ActionReadNotification); d.Allowed || d.ErrorCode != codeNotFound {
		t.Fatalf("管理员也不能读他人通知: %+v", d)
	}
	if d := EvaluateNotification(me, "", ActionReadNotification); d.Allowed || d.ErrorCode != codeNotFound {
		t.Fatalf("空 owner 应 404: %+v", d)
	}
	if d := EvaluateNotification(me, "usr_me", Action("bogus")); d.Allowed || d.ErrorCode != codeInvalidState {
		t.Fatalf("未知通知动作应 400: %+v", d)
	}
}

// TestEvaluateAdminMirror 覆盖镜像健康摘要的 admin+scope 边界。
func TestEvaluateAdminMirror(t *testing.T) {
	if d := EvaluateAdminMirror(p2Admin()); !d.Allowed || d.Cache != CachePrivateNoStore || d.Vary != VaryIdentity {
		t.Fatalf("admin+scope 镜像摘要应允许 private,no-store: %+v", d)
	}
	for _, v := range []Viewer{p2AdminNoScope(), p2Viewer(), GuestViewer()} {
		if d := EvaluateAdminMirror(v); d.Allowed || d.HTTPStatus != 403 || d.ErrorCode != codeForbidden {
			t.Fatalf("非 admin/缺 scope 应 403: viewer=%+v decision=%+v", v, d)
		}
	}
}

// TestEvaluateIssueUnknownAction 覆盖未知动作失败关闭。
func TestEvaluateIssueUnknownAction(t *testing.T) {
	if d := EvaluateIssue(GuestViewer(), p2PublicWork(), p2PublicIssue(), Action("nope")); d.Allowed || d.HTTPStatus != 400 {
		t.Fatalf("未知 Issue 动作应 400: %+v", d)
	}
	if d := EvaluateReport(p2Viewer(), ReportFacts{}, Action("nope")); d.Allowed || d.HTTPStatus != 400 {
		t.Fatalf("未知举报动作应 400: %+v", d)
	}
}

func TestReportPrivateTargetDeniedForAdminAndSubmit(t *testing.T) {
	admin := Viewer{UserID: "usr_admin", Role: "admin", Scopes: []string{"yaji:admin", "yaji:feedback"}}
	member := Viewer{UserID: "usr_member", Scopes: []string{"yaji:feedback"}}
	private := ReportFacts{ID: "rep_1", WorkID: "wk_1", ReporterID: "usr_reporter", Status: "open", WorkVisibility: "private"}
	if d := EvaluateReport(admin, private, ActionReadReport); d.Allowed || d.ErrorCode != "report_not_found" {
		t.Fatalf("管理员不能读私有作品举报: %+v", d)
	}
	if d := EvaluateReport(admin, private, ActionAdminReport); d.Allowed || d.ErrorCode != "report_not_found" {
		t.Fatalf("管理员不能处置私有作品举报: %+v", d)
	}
	if d := EvaluateReport(member, private, ActionWriteReport); d.Allowed || d.ErrorCode != "report_not_found" {
		t.Fatalf("私有作品不能提交举报: %+v", d)
	}
	public := private
	public.WorkVisibility = "public"
	if d := EvaluateReport(member, public, ActionWriteReport); !d.Allowed {
		t.Fatalf("公开作品应允许提交举报: %+v", d)
	}
	if d := EvaluateReport(admin, public, ActionAdminReport); !d.Allowed {
		t.Fatalf("管理员应能处置公开作品举报: %+v", d)
	}
}
