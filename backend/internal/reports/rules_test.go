package reports

import (
	"net/http"
	"strings"
	"testing"
)

func TestValidateSubmit(t *testing.T) {
	for _, cat := range Categories() {
		if !ValidCategory(cat) {
			t.Fatalf("分类 %q 应合法", cat)
		}
		if err := ValidateSubmit(cat, strings.Repeat("详", 10)); err != nil {
			t.Fatalf("合法分类 %q 被拒: %v", cat, err)
		}
	}
	if err := ValidateSubmit("other", strings.Repeat("详", 4000)); err != nil {
		t.Fatalf("4000 字详情应合法: %v", err)
	}
	for _, bad := range []struct {
		cat, detail string
	}{
		{"", strings.Repeat("详", 10)},
		{"unknown", strings.Repeat("详", 10)},
		{"other", "太短"},
		{"other", strings.Repeat("详", 4001)},
	} {
		if err := ValidateSubmit(bad.cat, bad.detail); err == nil {
			t.Fatalf("分类 %q 详情长度 %d 应非法", bad.cat, RuneLen(bad.detail))
		}
	}
	if ValidCategory("quality") {
		t.Fatalf("quality 不是举报分类")
	}
}

func TestValidateDecision(t *testing.T) {
	if err := ValidateDecision(DecisionReviewing, "开始调查", ""); err != nil {
		t.Fatalf("reviewing 只需内部理由: %v", err)
	}
	if err := ValidateDecision(DecisionResolved, "确认侵权", "已删除侵权版本"); err != nil {
		t.Fatalf("resolved 合法: %v", err)
	}
	if err := ValidateDecision(DecisionDismissed, "证据不足", "维持现状"); err != nil {
		t.Fatalf("dismissed 合法: %v", err)
	}
	for _, c := range []struct{ d, r, res string }{
		{DecisionReviewing, "", ""},
		{DecisionReviewing, strings.Repeat("理", 401), ""},
		{DecisionResolved, "有理由", ""},
		{DecisionResolved, "", "有结果"},
		{DecisionDismissed, "理由", strings.Repeat("结", 401)},
		{"", "理由", "结果"},
		{"accept", "理由", "结果"},
	} {
		if err := ValidateDecision(c.d, c.r, c.res); err == nil {
			t.Fatalf("decision %q reason %q resolution %q 应非法", c.d, c.r, c.res)
		}
	}
}

func TestTransition(t *testing.T) {
	for _, decision := range []string{DecisionReviewing, DecisionResolved, DecisionDismissed} {
		got, err := Transition(StatusOpen, decision)
		if err != nil || got != decision {
			t.Fatalf("open→%s 失败: %s %v", decision, got, err)
		}
	}
	for _, decision := range []string{DecisionResolved, DecisionDismissed} {
		got, err := Transition(StatusReviewing, decision)
		if err != nil || got != decision {
			t.Fatalf("reviewing→%s 失败: %s %v", decision, got, err)
		}
	}
	// 终态再次处置必须 409 report_not_open。
	for _, terminal := range []string{StatusResolved, StatusDismissed} {
		for _, decision := range []string{DecisionReviewing, DecisionResolved, DecisionDismissed} {
			_, err := Transition(terminal, decision)
			if err == nil || AsError(err).Code != "report_not_open" || AsError(err).Status != http.StatusConflict {
				t.Fatalf("%s→%s 应 409 report_not_open，实际 %v", terminal, decision, err)
			}
		}
	}
	if _, err := Transition(StatusReviewing, DecisionReviewing); err == nil || AsError(err).Code != "report_not_open" {
		t.Fatalf("reviewing→reviewing 应 report_not_open，实际 %v", err)
	}
	if _, err := Transition(StatusOpen, "resolved_"); err == nil || AsError(err).Code != "invalid" {
		t.Fatalf("未知 decision 应 invalid，实际 %v", err)
	}
}

func TestIsTerminal(t *testing.T) {
	if IsTerminal(StatusOpen) || IsTerminal(StatusReviewing) {
		t.Fatalf("open/reviewing 不是终态")
	}
	if !IsTerminal(StatusResolved) || !IsTerminal(StatusDismissed) {
		t.Fatalf("resolved/dismissed 是终态")
	}
}

func TestPrivacyRules(t *testing.T) {
	// 提交者只能读自己；管理员需要 admin 角色 + yaji:admin scope；匿名/他人不可读。
	if !CanRead("usr_a", "usr_a", false, false) {
		t.Fatalf("提交者应可读自己的举报")
	}
	if CanRead("usr_a", "usr_b", false, false) {
		t.Fatalf("其他普通用户不可读举报")
	}
	if CanRead("usr_a", "", false, false) {
		t.Fatalf("匿名不可读举报")
	}
	if CanRead("usr_a", "usr_admin", true, false) {
		t.Fatalf("admin 角色但无 yaji:admin scope 不可读举报")
	}
	if !CanRead("usr_a", "usr_admin", true, true) {
		t.Fatalf("admin 角色 + yaji:admin scope 可读举报")
	}
	if !ReporterViewHidesInternal(false, false) {
		t.Fatalf("提交者表示必须裁剪内部理由")
	}
	if !ReporterViewHidesInternal(true, false) {
		t.Fatalf("admin 角色但无 scope 的表示也必须裁剪内部理由")
	}
	if ReporterViewHidesInternal(true, true) {
		t.Fatalf("管理员表示可包含内部理由")
	}
}

func TestDomainErrorCodes(t *testing.T) {
	cases := []struct {
		err    *Error
		code   string
		status int
	}{
		{ErrInvalid("x"), "invalid", 400},
		{ErrReportNotFound(), "report_not_found", 404},
		{ErrReportNotOpen("x"), "report_not_open", 409},
		{ErrForbidden("x"), "forbidden", 403},
		{ErrVersionNotFound(), "version_not_found", 404},
	}
	for _, c := range cases {
		if c.err.Code != c.code || c.err.Status != c.status {
			t.Fatalf("%+v 期望 %s/%d", c.err, c.code, c.status)
		}
		if AsError(c.err) == nil {
			t.Fatalf("AsError 未识别举报领域错误")
		}
	}
}
