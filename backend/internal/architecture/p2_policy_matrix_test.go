package architecture_test

// P2 策略矩阵（架构门禁的一部分，docs/publish-model-p2-plan.md §4）：
// 冻结 Issue/Report/Notification 的读、写、管理、缓存与错误码边界，防止入口各自解释。
// 本测试只依赖 internal/policy 纯包，不需要 DB/HTTP；真实入口矩阵由 API 集成测试覆盖。

import (
	"testing"

	"yaji/internal/policy"
)

var (
	anon        = policy.GuestViewer()
	user        = policy.UserViewer("usr_reader", []string{"yaji:read", "yaji:feedback"})
	participant = policy.UserViewer("usr_participant", []string{"yaji:read", "yaji:feedback"})
	owner       = policy.UserViewer("usr_owner", []string{"yaji:read", "yaji:feedback", "yaji:publish"})
	admin       = policy.AdminViewer("usr_admin", []string{"yaji:read", "yaji:admin"})
	// 管理员评论仍需 feedback scope（最小权限；管理角色不自动获得业务 scope）。
	adminFeedback = policy.AdminViewer("usr_admin", []string{"yaji:read", "yaji:admin", "yaji:feedback"})
)

func publicWork(issuesVisibility string, enabled bool) policy.WorkFacts {
	return policy.WorkFactsForIssues(
		policy.WorkFactsFrom("wk_1", "usr_owner", "public", "clear", false, true, true),
		enabled, issuesVisibility)
}

func privateWork() policy.WorkFacts {
	return policy.WorkFactsForIssues(
		policy.WorkFactsFrom("wk_1", "usr_owner", "private", "clear", false, true, true),
		true, "internal")
}

func archivedWork() policy.WorkFacts {
	return policy.WorkFactsForIssues(
		policy.WorkFactsFrom("wk_1", "usr_owner", "public", "clear", true, true, true),
		true, "public")
}

func takenDownWork() policy.WorkFacts {
	return policy.WorkFactsForIssues(
		policy.WorkFactsFrom("wk_1", "usr_owner", "public", "taken_down", false, true, true),
		true, "public")
}

func issueFacts(visibility string) policy.IssueFacts {
	return policy.IssueFacts{
		ID: "iss_1", WorkID: "wk_1", AuthorID: "usr_author",
		Visibility: visibility, State: "open",
	}
}

func assertDecision(t *testing.T, name string, d policy.Decision, allowed bool, code string) {
	t.Helper()
	if d.Allowed != allowed {
		t.Fatalf("%s: 期望 allowed=%v，实际 %v（code=%s msg=%s）", name, allowed, d.Allowed, d.ErrorCode, d.Message)
	}
	if code != "" && d.ErrorCode != code {
		t.Fatalf("%s: 期望错误码 %s，实际 %s", name, code, d.ErrorCode)
	}
	if !allowed {
		if d.Cache != policy.CachePrivateNoStore || d.Vary != policy.VaryIdentity {
			t.Fatalf("%s: 拒绝响应必须 private,no-store + Vary，实际 cache=%q vary=%q", name, d.Cache, d.Vary)
		}
	}
}

func TestP2IssueReadMatrix(t *testing.T) {
	publicIssue := issueFacts("public")
	internalIssue := issueFacts("internal")
	hiddenIssue := issueFacts("public")
	hiddenIssue.Hidden = true
	participantFact := issueFacts("internal")
	participantFact.Participant = true

	t.Run("匿名公开面可读且公共缓存", func(t *testing.T) {
		d := policy.EvaluateIssue(anon, publicWork("public", true), publicIssue, policy.ActionReadIssue)
		assertDecision(t, "anon public", d, true, "")
		if d.Cache != policy.CachePublic30s || d.Vary != "" {
			t.Fatalf("匿名 effective public 应为 public,30s 且无 Vary，实际 %q/%q", d.Cache, d.Vary)
		}
	})
	t.Run("匿名内部 404", func(t *testing.T) {
		assertDecision(t, "anon internal", policy.EvaluateIssue(anon, publicWork("internal", true), internalIssue, policy.ActionReadIssue), false, "issue_not_found")
	})
	t.Run("非参与者登录内部 404", func(t *testing.T) {
		assertDecision(t, "user internal", policy.EvaluateIssue(user, publicWork("internal", true), internalIssue, policy.ActionReadIssue), false, "issue_not_found")
	})
	t.Run("参与者内部可读 private,no-store", func(t *testing.T) {
		d := policy.EvaluateIssue(participant, publicWork("internal", true), participantFact, policy.ActionReadIssue)
		assertDecision(t, "participant internal", d, true, "")
		if d.Cache != policy.CachePrivateNoStore || d.Vary != policy.VaryIdentity {
			t.Fatalf("参与者内部读必须 private,no-store + Vary，实际 %q/%q", d.Cache, d.Vary)
		}
	})
	t.Run("owner 私有作品可读", func(t *testing.T) {
		d := policy.EvaluateIssue(owner, privateWork(), internalIssue, policy.ActionReadIssue)
		assertDecision(t, "owner private", d, true, "")
		if d.Cache != policy.CachePrivateNoStore {
			t.Fatalf("owner 读必须 private,no-store")
		}
	})
	t.Run("匿名私有作品 404", func(t *testing.T) {
		assertDecision(t, "anon private", policy.EvaluateIssue(anon, privateWork(), internalIssue, policy.ActionReadIssue), false, "not_found")
	})
	t.Run("下架作品公开面 410", func(t *testing.T) {
		assertDecision(t, "anon takedown", policy.EvaluateIssue(anon, takenDownWork(), publicIssue, policy.ActionReadIssue), false, "work_taken_down")
	})
	t.Run("hidden 仅 owner/admin 可读", func(t *testing.T) {
		hidden := issueFacts("public")
		hidden.Hidden = true
		assertDecision(t, "user hidden", policy.EvaluateIssue(user, publicWork("public", true), hidden, policy.ActionReadIssue), false, "issue_not_found")
		assertDecision(t, "owner hidden", policy.EvaluateIssue(owner, publicWork("public", true), hidden, policy.ActionReadIssue), true, "")
		assertDecision(t, "admin hidden", policy.EvaluateIssue(admin, publicWork("public", true), hidden, policy.ActionReadIssue), true, "")
		// 仅角色为 admin、但凭证没有 yaji:admin 时不得读取隐藏内容/隐藏理由。
		adminReadOnly := policy.AdminViewer("usr_admin_read", []string{"yaji:read"})
		assertDecision(t, "admin read-scope hidden", policy.EvaluateIssue(adminReadOnly, publicWork("public", true), hidden, policy.ActionReadIssue), false, "issue_not_found")
		// admin_moderate 混合态：作品 issues_visibility=internal 时 effective internal，管理员 404。
		assertDecision(t, "admin moderate effective internal", policy.EvaluateIssue(admin, publicWork("internal", true), publicIssue, policy.ActionAdminModerateIssue), false, "not_found")
	})
	t.Run("admin 不可读 effective internal", func(t *testing.T) {
		assertDecision(t, "admin internal", policy.EvaluateIssue(admin, publicWork("internal", true), publicIssue, policy.ActionReadIssue), false, "issue_not_found")
	})
	t.Run("issues off 非参与者 404、owner 可读", func(t *testing.T) {
		assertDecision(t, "user off", policy.EvaluateIssue(user, publicWork("public", false), publicIssue, policy.ActionReadIssue), false, "issue_not_found")
		assertDecision(t, "owner off", policy.EvaluateIssue(owner, publicWork("public", false), publicIssue, policy.ActionReadIssue), true, "")
	})
}

func TestP2IssueListMatrix(t *testing.T) {
	t.Run("匿名公开面 public30", func(t *testing.T) {
		d := policy.EvaluateIssueList(anon, publicWork("public", true), false)
		assertDecision(t, "anon list public", d, true, "")
		if d.Cache != policy.CachePublic30s {
			t.Fatalf("匿名公开列表应为 public,30s，实际 %q", d.Cache)
		}
	})
	t.Run("匿名内部 404", func(t *testing.T) {
		assertDecision(t, "anon list internal", policy.EvaluateIssueList(anon, publicWork("internal", true), false), false, "issue_not_found")
	})
	t.Run("参与者内部列表可读", func(t *testing.T) {
		assertDecision(t, "participant list internal", policy.EvaluateIssueList(participant, publicWork("internal", true), true), true, "")
	})
	t.Run("issues off 非参与者 404", func(t *testing.T) {
		assertDecision(t, "user list off", policy.EvaluateIssueList(user, publicWork("public", false), false), false, "issue_not_found")
	})
}

func TestP2IssueWriteMatrix(t *testing.T) {
	t.Run("匿名写 401", func(t *testing.T) {
		assertDecision(t, "anon create", policy.EvaluateIssue(anon, publicWork("public", true), policy.IssueFacts{Visibility: "public"}, policy.ActionWriteIssue), false, "unauthorized")
	})
	t.Run("公开作品登录创建", func(t *testing.T) {
		assertDecision(t, "user create", policy.EvaluateIssue(user, publicWork("public", true), policy.IssueFacts{Visibility: "public"}, policy.ActionWriteIssue), true, "")
	})
	t.Run("私有作品非 owner 404", func(t *testing.T) {
		assertDecision(t, "user create private", policy.EvaluateIssue(user, privateWork(), policy.IssueFacts{Visibility: "internal"}, policy.ActionWriteIssue), false, "not_found")
	})
	t.Run("私有作品不能公开 Issue", func(t *testing.T) {
		assertDecision(t, "owner public issue on private", policy.EvaluateIssue(owner, privateWork(), policy.IssueFacts{Visibility: "public"}, policy.ActionWriteIssue), false, "invalid")
	})
	t.Run("归档写 409、下架 410", func(t *testing.T) {
		assertDecision(t, "archived create", policy.EvaluateIssue(owner, archivedWork(), policy.IssueFacts{Visibility: "public"}, policy.ActionWriteIssue), false, "work_archived")
		assertDecision(t, "takedown create", policy.EvaluateIssue(owner, takenDownWork(), policy.IssueFacts{Visibility: "public"}, policy.ActionWriteIssue), false, "work_taken_down")
	})
	t.Run("issues off 只阻断新建，允许关闭既有", func(t *testing.T) {
		assertDecision(t, "off create", policy.EvaluateIssue(owner, publicWork("public", false), policy.IssueFacts{Visibility: "public"}, policy.ActionWriteIssue), false, "issues_disabled")
		assertDecision(t, "off close existing", policy.EvaluateIssue(owner, publicWork("public", false), issueFacts("public"), policy.ActionWriteIssue), true, "")
	})
}

func TestP2CommentAndModerateMatrix(t *testing.T) {
	locked := issueFacts("public")
	locked.Locked = true
	t.Run("锁定评论 409，owner/admin 例外", func(t *testing.T) {
		assertDecision(t, "user locked", policy.EvaluateIssue(user, publicWork("public", true), locked, policy.ActionWriteComment), false, "issue_locked")
		assertDecision(t, "owner locked", policy.EvaluateIssue(owner, publicWork("public", true), locked, policy.ActionWriteComment), true, "")
		assertDecision(t, "admin locked no feedback scope", policy.EvaluateIssue(admin, publicWork("public", true), locked, policy.ActionWriteComment), false, "insufficient_scope")
		assertDecision(t, "admin locked", policy.EvaluateIssue(adminFeedback, publicWork("public", true), locked, policy.ActionWriteComment), true, "")
	})
	t.Run("issues off 评论 409", func(t *testing.T) {
		assertDecision(t, "off comment", policy.EvaluateIssue(user, publicWork("public", false), issueFacts("public"), policy.ActionWriteComment), false, "issues_disabled")
	})
	t.Run("所有者产品管理 vs 管理员违规处置", func(t *testing.T) {
		assertDecision(t, "owner moderate", policy.EvaluateIssue(owner, publicWork("public", true), issueFacts("public"), policy.ActionModerateIssue), true, "")
		assertDecision(t, "user moderate", policy.EvaluateIssue(user, publicWork("public", true), issueFacts("public"), policy.ActionModerateIssue), false, "forbidden")
		assertDecision(t, "admin product decision", policy.EvaluateIssue(admin, publicWork("public", true), issueFacts("public"), policy.ActionModerateIssue), false, "forbidden")
		assertDecision(t, "admin abuse", policy.EvaluateIssue(admin, publicWork("public", true), issueFacts("public"), policy.ActionAdminModerateIssue), true, "")
		assertDecision(t, "user abuse", policy.EvaluateIssue(user, publicWork("public", true), issueFacts("public"), policy.ActionAdminModerateIssue), false, "forbidden")
	})
}

func TestP2ReportNotificationMatrix(t *testing.T) {
	own := policy.ReportFacts{ID: "rpt_1", WorkID: "wk_1", ReporterID: "usr_reader", Status: "open"}
	t.Run("举报提交者本人可读，他人 404", func(t *testing.T) {
		d := policy.EvaluateReport(user, own, policy.ActionReadReport)
		assertDecision(t, "reporter", d, true, "")
		if d.Cache != policy.CachePrivateNoStore {
			t.Fatalf("举报读必须 private,no-store")
		}
		assertDecision(t, "other", policy.EvaluateReport(policy.UserViewer("usr_x", nil), own, policy.ActionReadReport), false, "report_not_found")
		assertDecision(t, "admin", policy.EvaluateReport(admin, own, policy.ActionReadReport), true, "")
	})
	t.Run("举报写 401/200", func(t *testing.T) {
		assertDecision(t, "anon report", policy.EvaluateReport(anon, own, policy.ActionWriteReport), false, "unauthorized")
		assertDecision(t, "user report", policy.EvaluateReport(user, own, policy.ActionWriteReport), true, "")
	})
	t.Run("举报终态不可重复处置", func(t *testing.T) {
		closed := own
		closed.Status = "dismissed"
		assertDecision(t, "terminal", policy.EvaluateReport(admin, closed, policy.ActionAdminReport), false, "report_not_open")
	})
	t.Run("通知仅本人可读", func(t *testing.T) {
		assertDecision(t, "self notification", policy.EvaluateNotification(user, "usr_reader", policy.ActionReadNotification), true, "")
		assertDecision(t, "other notification", policy.EvaluateNotification(user, "usr_other", policy.ActionReadNotification), false, "not_found")
		assertDecision(t, "anon notification", policy.EvaluateNotification(anon, "usr_reader", policy.ActionReadNotification), false, "not_found")
	})
	t.Run("镜像健康 admin only", func(t *testing.T) {
		assertDecision(t, "admin mirror", policy.EvaluateAdminMirror(admin), true, "")
		assertDecision(t, "user mirror", policy.EvaluateAdminMirror(user), false, "forbidden")
	})
}
