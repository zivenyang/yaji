package issues

import (
	"strings"
	"testing"
	"time"
)

func TestValidVerificationKind(t *testing.T) {
	for _, kind := range []string{"file_check", "isolated_run", "real_environment"} {
		if !ValidVerificationKind(kind) {
			t.Errorf("valid kind rejected: %q", kind)
		}
	}
	for _, kind := range []string{"", "manual", "automated", "passed"} {
		if ValidVerificationKind(kind) {
			t.Errorf("accepted a method or outcome as verification kind: %q", kind)
		}
	}
}

func TestValidateTitleBodyComment(t *testing.T) {
	if err := ValidateTitle("ab"); err != nil {
		t.Fatalf("2 字标题应合法: %v", err)
	}
	if err := ValidateTitle(strings.Repeat("题", 120)); err != nil {
		t.Fatalf("120 字标题应合法: %v", err)
	}
	for _, bad := range []string{"", "a", strings.Repeat("题", 121)} {
		if err := ValidateTitle(bad); err == nil {
			t.Fatalf("标题 %q 应非法", bad)
		}
	}
	if err := ValidateBody(""); err != nil {
		t.Fatalf("空正文应允许: %v", err)
	}
	if err := ValidateBody(strings.Repeat("体", 8000)); err != nil {
		t.Fatalf("8000 字正文应合法: %v", err)
	}
	if err := ValidateBody(strings.Repeat("体", 8001)); err == nil {
		t.Fatalf("8001 字正文应非法")
	}
	if err := ValidateCommentBody("评"); err != nil {
		t.Fatalf("1 字评论应合法: %v", err)
	}
	if err := ValidateCommentBody(""); err == nil {
		t.Fatalf("空评论应非法")
	}
	if err := ValidateCommentBody(strings.Repeat("评", 4001)); err == nil {
		t.Fatalf("4001 字评论应非法")
	}
	// 长度按 rune 计：120 个汉字合法（字节长 360）。
	if n := RuneLen(strings.Repeat("汉", 120)); n != 120 {
		t.Fatalf("RuneLen=%d", n)
	}
}

func TestValidateLabel(t *testing.T) {
	if err := ValidateLabel("bug", "d73a4a", "缺陷"); err != nil {
		t.Fatalf("合法标签: %v", err)
	}
	for _, c := range []string{"d73a4a", "A2EEEF", "000000", "ffffff"} {
		if err := ValidateLabel("x", c, ""); err != nil {
			t.Fatalf("颜色 %q 应合法: %v", c, err)
		}
	}
	for _, c := range []string{"", "12345", "1234567", "gggggg", "#d73a4a"} {
		if err := ValidateLabel("x", c, ""); err == nil {
			t.Fatalf("颜色 %q 应非法", c)
		}
	}
	if err := ValidateLabel("", "d73a4a", ""); err == nil {
		t.Fatalf("空标签名应非法")
	}
	if err := ValidateLabel(strings.Repeat("标", 31), "d73a4a", ""); err == nil {
		t.Fatalf("31 字标签名应非法")
	}
	if err := ValidateLabel("x", "d73a4a", strings.Repeat("描", 201)); err == nil {
		t.Fatalf("201 字描述应非法")
	}
}

func TestDefaultLabels(t *testing.T) {
	labels := DefaultLabels()
	if len(labels) != 3 {
		t.Fatalf("默认标签应为 3 个，实际 %d", len(labels))
	}
	want := map[string]string{"bug": "d73a4a", "enhancement": "a2eeef", "question": "d876e3"}
	for _, l := range labels {
		if c, ok := want[l.Name]; !ok || c != l.Color {
			t.Fatalf("默认标签 %q/%q 与预期不符", l.Name, l.Color)
		}
		if err := ValidateLabel(l.Name, l.Color, l.Description); err != nil {
			t.Fatalf("默认标签必须合法: %v", err)
		}
	}
}

func TestNextNumber(t *testing.T) {
	if got := NextNumber(0); got != 1 {
		t.Fatalf("空作品首个编号应为 1，实际 %d", got)
	}
	if got := NextNumber(41); got != 42 {
		t.Fatalf("最大编号 41 之后应为 42，实际 %d", got)
	}
}

func TestTransition(t *testing.T) {
	closed := "completed"
	state, reason, err := Transition(StateOpen, StateClosed, &closed)
	if err != nil || state != StateClosed || reason == nil || *reason != ReasonCompleted {
		t.Fatalf("open→closed(completed) 失败: %s %v %v", state, reason, err)
	}
	for _, r := range []string{ReasonCompleted, ReasonNotPlanned, ReasonDuplicate, ReasonInvalid} {
		rr := r
		if _, _, err := Transition(StateOpen, StateClosed, &rr); err != nil {
			t.Fatalf("合法关闭原因 %q 被拒: %v", r, err)
		}
	}
	state, reason, err = Transition(StateClosed, StateOpen, &closed)
	if err != nil || state != StateOpen || reason != nil {
		t.Fatalf("closed→open 必须清空 reason: %s %v %v", state, reason, err)
	}
	// 关闭已关闭：409 invalid_state。
	if _, _, err := Transition(StateClosed, StateClosed, &closed); err == nil || AsError(err).Code != "invalid_state" {
		t.Fatalf("关闭已关闭应 invalid_state，实际 %v", err)
	}
	// 重开未关闭：409 invalid_state。
	if _, _, err := Transition(StateOpen, StateOpen, nil); err == nil || AsError(err).Code != "invalid_state" {
		t.Fatalf("重开未关闭应 invalid_state，实际 %v", err)
	}
	// 关闭必须给 reason。
	if _, _, err := Transition(StateOpen, StateClosed, nil); err == nil || AsError(err).Code != "invalid" {
		t.Fatalf("缺少 reason 应 invalid，实际 %v", err)
	}
	empty := " "
	if _, _, err := Transition(StateOpen, StateClosed, &empty); err == nil || AsError(err).Code != "invalid" {
		t.Fatalf("空 reason 应 invalid，实际 %v", err)
	}
	bad := "wontfix"
	if _, _, err := Transition(StateOpen, StateClosed, &bad); err == nil || AsError(err).Code != "invalid" {
		t.Fatalf("非法 reason 应 invalid，实际 %v", err)
	}
	if _, _, err := Transition(StateOpen, "resolved", nil); err == nil || AsError(err).Code != "invalid" {
		t.Fatalf("非法目标状态应 invalid，实际 %v", err)
	}
}

func TestEffectivePublicMatrix(t *testing.T) {
	cases := []struct {
		name                     string
		workPublic, issuesPublic bool
		issueVisibility          string
		hidden, deleted          bool
		want                     bool
	}{
		{"全部公开", true, true, VisibilityPublic, false, false, true},
		{"私有作品", false, true, VisibilityPublic, false, false, false},
		{"作品 Issues 内部", true, false, VisibilityPublic, false, false, false},
		{"单条内部", true, true, VisibilityInternal, false, false, false},
		{"隐藏", true, true, VisibilityPublic, true, false, false},
		{"软删", true, true, VisibilityPublic, false, true, false},
		{"私有+内部", false, false, VisibilityInternal, false, false, false},
	}
	for _, c := range cases {
		if got := EffectivePublic(c.workPublic, c.issuesPublic, c.issueVisibility, c.hidden, c.deleted); got != c.want {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	if !HiddenVisibleTo(true, false) || !HiddenVisibleTo(false, true) || HiddenVisibleTo(false, false) {
		t.Fatalf("隐藏 Issue 仅所有者/管理员可读")
	}
}

func TestCommentAllowedAndProductRules(t *testing.T) {
	if !CommentAllowed(false, false, false) {
		t.Fatalf("未锁定任何人都可评论")
	}
	if CommentAllowed(true, false, false) {
		t.Fatalf("锁定后普通用户不可评论")
	}
	if !CommentAllowed(true, true, false) || !CommentAllowed(true, false, true) {
		t.Fatalf("锁定后所有者/管理员可评论")
	}
	if !CanEditContent("usr_a", "usr_a", false) {
		t.Fatalf("作者可编辑自己的 Issue")
	}
	if !CanEditContent("usr_a", "usr_owner", true) {
		t.Fatalf("所有者可编辑任意 Issue")
	}
	if CanEditContent("usr_a", "usr_b", false) {
		t.Fatalf("无关用户不可编辑")
	}
	if CanEditContent("usr_a", "", false) {
		t.Fatalf("匿名不可编辑")
	}
	if !CanChangeState("usr_a", "usr_a", false) || !CanChangeState("usr_a", "usr_owner", true) {
		t.Fatalf("作者/所有者可关闭重开")
	}
	if !CanDeleteComment("usr_a", "usr_a", false) || !CanDeleteComment("usr_x", "usr_owner", true) {
		t.Fatalf("评论作者/所有者可删除评论")
	}
	if CanDeleteComment("usr_a", "usr_b", false) {
		t.Fatalf("无关用户不可删除评论")
	}
}

func TestRateLimits(t *testing.T) {
	for _, n := range []int{0, 9} {
		if err := CheckIssueRateLimit(n); err != nil {
			t.Fatalf("计数 %d 不应限流: %v", n, err)
		}
	}
	err := CheckIssueRateLimit(10)
	if err == nil || AsError(err).Code != "rate_limited" || AsError(err).Status != 429 {
		t.Fatalf("第 11 个 Issue 应 429 rate_limited，实际 %v", err)
	}
	for _, n := range []int{0, 49} {
		if err := CheckCommentRateLimit(n); err != nil {
			t.Fatalf("评论计数 %d 不应限流: %v", n, err)
		}
	}
	if err := CheckCommentRateLimit(50); err == nil || AsError(err).Code != "rate_limited" {
		t.Fatalf("第 51 条评论应 429，实际 %v", err)
	}
}

func TestValidateFixedVersion(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	later := base.Add(24 * time.Hour)
	earlier := base.Add(-24 * time.Hour)
	pub := &VersionRef{ID: "ver_2", WorkID: "wk_1", Status: VersionStatusPublished, PublishedAt: &later}
	ctxPub := &VersionRef{ID: "ver_1", WorkID: "wk_1", Status: VersionStatusPublished, PublishedAt: &base}
	if err := ValidateFixedVersion("wk_1", pub, ctxPub); err != nil {
		t.Fatalf("同作品、已发布、晚于上下文应合法: %v", err)
	}
	// 无上下文版本：不要求排序。
	if err := ValidateFixedVersion("wk_1", pub, nil); err != nil {
		t.Fatalf("无上下文时应合法: %v", err)
	}
	// 上下文版本未发布（PublishedAt 为空）：不要求排序。
	if err := ValidateFixedVersion("wk_1", pub, &VersionRef{ID: "ver_0", WorkID: "wk_1", Status: "ready"}); err != nil {
		t.Fatalf("上下文无发布时间时应合法: %v", err)
	}
	// 早于上下文版本：409 invalid_state。
	before := &VersionRef{ID: "ver_0", WorkID: "wk_1", Status: VersionStatusPublished, PublishedAt: &earlier}
	if err := ValidateFixedVersion("wk_1", before, ctxPub); err == nil || AsError(err).Code != "invalid_state" {
		t.Fatalf("早于上下文应 invalid_state，实际 %v", err)
	}
	if err := ValidateFixedVersion("wk_1", &VersionRef{ID: "ver_2", WorkID: "wk_1", Status: "ready"}, nil); err == nil || AsError(err).Code != "invalid_state" {
		t.Fatalf("未发布版本应 invalid_state，实际 %v", err)
	}
	withdrawn := &VersionRef{ID: "ver_2", WorkID: "wk_1", Status: VersionStatusPublished, PublishedAt: &later, WithdrawnAt: &later}
	if err := ValidateFixedVersion("wk_1", withdrawn, nil); err == nil || AsError(err).Code != "invalid_state" {
		t.Fatalf("已撤回版本应 invalid_state，实际 %v", err)
	}
	if err := ValidateFixedVersion("wk_1", &VersionRef{ID: "ver_9", WorkID: "wk_2", Status: VersionStatusPublished}, nil); err == nil || AsError(err).Code != "invalid_state" {
		t.Fatalf("跨作品版本应 invalid_state，实际 %v", err)
	}
	if err := ValidateFixedVersion("wk_1", nil, nil); err == nil {
		t.Fatalf("空版本应拒绝")
	}
}

func TestValidateVersionContext(t *testing.T) {
	if err := ValidateVersionContext("wk_1", &VersionRef{ID: "ver_1", WorkID: "wk_1"}); err != nil {
		t.Fatalf("同作品上下文版本应合法: %v", err)
	}
	if err := ValidateVersionContext("wk_1", &VersionRef{ID: "ver_1", WorkID: "wk_2"}); err == nil {
		t.Fatalf("跨作品上下文版本应拒绝")
	}
	if err := ValidateVersionContext("wk_1", nil); err == nil {
		t.Fatalf("空上下文版本应拒绝")
	}
}

func TestDomainErrorMapping(t *testing.T) {
	cases := []struct {
		err    *Error
		code   string
		status int
	}{
		{ErrIssueNotFound(), "issue_not_found", 404},
		{ErrCommentNotFound(), "comment_not_found", 404},
		{ErrLabelNotFound(), "label_not_found", 404},
		{ErrVersionNotFound(), "version_not_found", 404},
		{ErrWorkNotFound(), "not_found", 404},
		{ErrIssueLocked(), "issue_locked", 409},
		{ErrIssuesDisabled(), "issues_disabled", 409},
		{ErrInvalidState("x"), "invalid_state", 409},
		{ErrWorkArchived(), "work_archived", 409},
		{ErrWorkTakenDown(), "work_taken_down", 410},
		{ErrRateLimited("x"), "rate_limited", 429},
		{ErrLabelExists(), "label_exists", 409},
		{ErrForbidden("x"), "forbidden", 403},
		{ErrInvalid("x"), "invalid", 400},
	}
	for _, c := range cases {
		if c.err.Code != c.code || c.err.Status != c.status {
			t.Fatalf("%+v 期望 %s/%d", c.err, c.code, c.status)
		}
		if AsError(c.err) == nil {
			t.Fatalf("AsError 未识别领域错误")
		}
	}
}

func TestMinimumVerification(t *testing.T) {
	levels := []string{"file_check", "isolated_run", "real_environment"}
	for i, actual := range levels {
		for j, minimum := range levels {
			proof := &AuthorVerification{VerificationKind: actual, Outcome: "passed"}
			if proof.MeetsMinimum(minimum) != (i >= j) {
				t.Errorf("%s vs %s", actual, minimum)
			}
			proof.Outcome = "failed"
			if proof.MeetsMinimum(minimum) {
				t.Errorf("failed %s met %s", actual, minimum)
			}
		}
	}
	var missing *AuthorVerification
	if missing.MeetsMinimum("file_check") || (&AuthorVerification{VerificationKind: "real_environment", Outcome: "passed"}).MeetsMinimum("unknown") {
		t.Fatal("missing proof or unknown minimum must not qualify")
	}
}
