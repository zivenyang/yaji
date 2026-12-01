package workstate

import "testing"

// assertGuard 断言守卫结果：wantCode 为空表示应允许（nil）。
func assertGuard(t *testing.T, err *Error, wantCode string, wantStatus int) {
	t.Helper()
	if wantCode == "" {
		if err != nil {
			t.Fatalf("期望允许，实际返回错误：%v", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("期望错误码 %s，实际允许", wantCode)
	}
	if err.Code != wantCode {
		t.Fatalf("错误码 = %s，期望 %s（message=%s）", err.Code, wantCode, err.Message)
	}
	if wantStatus != 0 && err.HTTPStatus != wantStatus {
		t.Fatalf("HTTP 状态 = %d，期望 %d", err.HTTPStatus, wantStatus)
	}
}

func makeVer(status string) Version {
	return Version{ID: "ver_test", WorkID: "wk_test", Semver: "1.0.0", Status: status}
}

func TestGuardWorkAction(t *testing.T) {
	cases := []struct {
		name       string
		work       Work
		action     Action
		viewer     Viewer
		wantCode   string
		wantStatus int
	}{
		// 活跃作品：所有者可写、他人不可写。
		{name: "所有者编辑公开活跃作品", work: publicActive, action: ActionEditWork, viewer: owner},
		{name: "所有者编辑私有活跃作品", work: privateActive, action: ActionEditWork, viewer: owner},
		{name: "登录用户编辑作品被拒", work: publicActive, action: ActionEditWork, viewer: other, wantCode: CodeForbidden, wantStatus: 403},
		{name: "管理员不能替作者编辑", work: publicActive, action: ActionEditWork, viewer: admin, wantCode: CodeForbidden, wantStatus: 403},
		{name: "所有者转可见性", work: publicActive, action: ActionChangeVisibility, viewer: owner},
		{name: "所有者创建版本", work: privateActive, action: ActionCreateVersion, viewer: owner},
		{name: "登录用户创建 Issue", work: publicActive, action: ActionCreateIssue, viewer: other},
		{name: "匿名用户创建 Issue 被拒", work: publicActive, action: ActionCreateIssue, viewer: guest, wantCode: CodeForbidden, wantStatus: 403},
		{name: "登录用户评论 Issue", work: publicActive, action: ActionCommentIssue, viewer: other},

		// 归档作品：除解档/删除外全部停止（设计 §3.4）。
		{name: "归档作品编辑被拒", work: publicArchived, action: ActionEditWork, viewer: owner, wantCode: CodeWorkArchived, wantStatus: 409},
		{name: "归档作品转可见性被拒", work: publicArchived, action: ActionChangeVisibility, viewer: owner, wantCode: CodeWorkArchived, wantStatus: 409},
		{name: "归档作品创建版本被拒", work: publicArchived, action: ActionCreateVersion, viewer: owner, wantCode: CodeWorkArchived, wantStatus: 409},
		{name: "归档作品发布版本动作被拒", work: publicArchived, action: ActionPublishVersion, viewer: owner, wantCode: CodeInvalid, wantStatus: 400},
		{name: "归档作品新建 Issue 被拒", work: publicArchived, action: ActionCreateIssue, viewer: other, wantCode: CodeWorkArchived, wantStatus: 409},
		{name: "归档作品评论被拒", work: publicArchived, action: ActionCommentIssue, viewer: owner, wantCode: CodeWorkArchived, wantStatus: 409},
		{name: "归档作品重复归档被拒", work: publicArchived, action: ActionArchiveWork, viewer: owner, wantCode: CodeWorkArchived, wantStatus: 409},
		{name: "归档作品可解档", work: publicArchived, action: ActionUnarchiveWork, viewer: owner},
		{name: "归档作品可删除", work: publicArchived, action: ActionDeleteWork, viewer: owner},
		{name: "私有归档作品编辑被拒", work: privateArchived, action: ActionEditWork, viewer: owner, wantCode: CodeWorkArchived, wantStatus: 409},
		{name: "未归档作品不能解档", work: publicActive, action: ActionUnarchiveWork, viewer: owner, wantCode: CodeInvalidState, wantStatus: 409},

		// 下架作品：仅删除/申诉为所有者可用（设计 §3.5.3）。
		{name: "下架作品编辑被拒", work: publicTakenDown, action: ActionEditWork, viewer: owner, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "下架作品转私有被拒", work: publicTakenDown, action: ActionChangeVisibility, viewer: owner, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "下架作品归档被拒", work: publicTakenDown, action: ActionArchiveWork, viewer: owner, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "下架作品解档被拒", work: publicTakenDown, action: ActionUnarchiveWork, viewer: owner, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "下架作品创建版本被拒", work: publicTakenDown, action: ActionCreateVersion, viewer: owner, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "下架作品新建 Issue 被拒", work: publicTakenDown, action: ActionCreateIssue, viewer: other, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "下架作品可删除", work: publicTakenDown, action: ActionDeleteWork, viewer: owner},
		{name: "下架作品可申诉", work: publicTakenDown, action: ActionAppealWork, viewer: owner},
		{name: "未下架作品不能申诉", work: publicActive, action: ActionAppealWork, viewer: owner, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "私有下架作品编辑被拒", work: privateTakenDown, action: ActionEditWork, viewer: owner, wantCode: CodeWorkTakenDown, wantStatus: 410},

		// 治理动作：管理员下架/恢复不受归档限制；恢复要求下架态。
		{name: "管理员下架活跃作品", work: publicActive, action: ActionAdminTakedownWork, viewer: admin},
		{name: "管理员下架归档作品（下架覆盖归档）", work: publicArchived, action: ActionAdminTakedownWork, viewer: admin},
		{name: "管理员恢复下架作品", work: publicTakenDown, action: ActionAdminRestoreWork, viewer: admin},
		{name: "管理员恢复归档下架作品", work: makeWork(VisibilityPublic, true, ModerationTakenDown), action: ActionAdminRestoreWork, viewer: admin},
		{name: "管理员恢复未下架作品被判非法状态", work: publicActive, action: ActionAdminRestoreWork, viewer: admin, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "所有者不能执行管理员下架", work: publicActive, action: ActionAdminTakedownWork, viewer: owner, wantCode: CodeForbidden, wantStatus: 403},
		{name: "登录用户不能执行管理员恢复", work: publicTakenDown, action: ActionAdminRestoreWork, viewer: other, wantCode: CodeForbidden, wantStatus: 403},

		// 守卫层级与未知动作。
		{name: "作品守卫不接受版本发布动作", work: publicActive, action: ActionPublishVersion, viewer: owner, wantCode: CodeInvalid, wantStatus: 400},
		{name: "未知作品动作", work: publicActive, action: Action("work.unknown"), viewer: owner, wantCode: CodeInvalid, wantStatus: 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertGuard(t, GuardWorkAction(tc.work, tc.action, tc.viewer), tc.wantCode, tc.wantStatus)
		})
	}
}

func TestGuardVersionAction(t *testing.T) {
	cases := []struct {
		name       string
		work       Work
		version    Version
		action     Action
		viewer     Viewer
		wantCode   string
		wantStatus int
	}{
		// 发布：仅所有者、ready 可发布，published 幂等，quarantined 拒绝。
		{name: "所有者发布 ready 版本", work: publicActive, version: makeVer(VersionReady), action: ActionPublishVersion, viewer: owner},
		{name: "重复发布 published 版本幂等", work: publicActive, version: makeVer(VersionPublished), action: ActionPublishVersion, viewer: owner},
		{name: "发布隔离版本被拒", work: publicActive, version: makeVer(VersionQuarantined), action: ActionPublishVersion, viewer: owner, wantCode: CodeWorkQuarantined, wantStatus: 409},
		{name: "发布已撤回版本被拒", work: publicActive, version: makeVer(VersionWithdrawn), action: ActionPublishVersion, viewer: owner, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "发布草稿版本被拒", work: publicActive, version: makeVer(VersionDraft), action: ActionPublishVersion, viewer: owner, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "非所有者不能发布", work: publicActive, version: makeVer(VersionReady), action: ActionPublishVersion, viewer: other, wantCode: CodeForbidden, wantStatus: 403},
		{name: "管理员不能替作者发布", work: publicActive, version: makeVer(VersionReady), action: ActionPublishVersion, viewer: admin, wantCode: CodeForbidden, wantStatus: 403},
		{name: "归档作品不能发布", work: publicArchived, version: makeVer(VersionReady), action: ActionPublishVersion, viewer: owner, wantCode: CodeWorkArchived, wantStatus: 409},
		{name: "下架作品不能发布", work: publicTakenDown, version: makeVer(VersionReady), action: ActionPublishVersion, viewer: owner, wantCode: CodeWorkTakenDown, wantStatus: 410},

		// 撤回：published 可撤回、withdrawn 幂等、隔离版本拒绝。
		{name: "所有者撤回 published 版本", work: publicActive, version: makeVer(VersionPublished), action: ActionWithdrawVersion, viewer: owner},
		{name: "重复撤回 withdrawn 版本幂等", work: publicActive, version: makeVer(VersionWithdrawn), action: ActionWithdrawVersion, viewer: owner},
		{name: "撤回隔离版本被拒", work: publicActive, version: makeVer(VersionQuarantined), action: ActionWithdrawVersion, viewer: owner, wantCode: CodeWorkQuarantined, wantStatus: 409},
		{name: "撤回 ready 版本被拒", work: publicActive, version: makeVer(VersionReady), action: ActionWithdrawVersion, viewer: owner, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "非所有者不能撤回", work: publicActive, version: makeVer(VersionPublished), action: ActionWithdrawVersion, viewer: other, wantCode: CodeForbidden, wantStatus: 403},
		{name: "归档作品不能撤回", work: publicArchived, version: makeVer(VersionPublished), action: ActionWithdrawVersion, viewer: owner, wantCode: CodeWorkArchived, wantStatus: 409},

		// 管理员隔离/恢复单版。
		{name: "管理员隔离 published 版本", work: publicActive, version: makeVer(VersionPublished), action: ActionAdminQuarantineVersion, viewer: admin},
		{name: "管理员隔离 ready 版本被拒（仅已发布可隔离）", work: publicActive, version: makeVer(VersionReady), action: ActionAdminQuarantineVersion, viewer: admin, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "管理员重复隔离幂等", work: publicActive, version: makeVer(VersionQuarantined), action: ActionAdminQuarantineVersion, viewer: admin},
		{name: "管理员隔离 withdrawn 版本被拒", work: publicActive, version: makeVer(VersionWithdrawn), action: ActionAdminQuarantineVersion, viewer: admin, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "管理员隔离归档作品版本（治理不受归档限制）", work: publicArchived, version: makeVer(VersionPublished), action: ActionAdminQuarantineVersion, viewer: admin},
		{name: "管理员恢复隔离版本", work: publicActive, version: makeVer(VersionQuarantined), action: ActionAdminRestoreVersion, viewer: admin},
		{name: "管理员不能恢复撤回版本（D-02 不可复活）", work: publicActive, version: makeVer(VersionWithdrawn), action: ActionAdminRestoreVersion, viewer: admin, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "管理员恢复 published 版本幂等", work: publicActive, version: makeVer(VersionPublished), action: ActionAdminRestoreVersion, viewer: admin},
		{name: "管理员恢复草稿版本被拒", work: publicActive, version: makeVer(VersionDraft), action: ActionAdminRestoreVersion, viewer: admin, wantCode: CodeInvalidState, wantStatus: 409},
		{name: "所有者不能执行隔离", work: publicActive, version: makeVer(VersionPublished), action: ActionAdminQuarantineVersion, viewer: owner, wantCode: CodeForbidden, wantStatus: 403},

		// 守卫层级与未知动作。
		{name: "版本守卫不接受作品编辑动作", work: publicActive, version: makeVer(VersionPublished), action: ActionEditWork, viewer: owner, wantCode: CodeInvalid, wantStatus: 400},
		{name: "未知版本动作", work: publicActive, version: makeVer(VersionPublished), action: Action("version.unknown"), viewer: owner, wantCode: CodeInvalid, wantStatus: 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertGuard(t, GuardVersionAction(tc.work, tc.version, tc.action, tc.viewer), tc.wantCode, tc.wantStatus)
		})
	}
}

// TestCanTransition 覆盖 6×6 全部状态组合，并把非法迁移逐条固化。
func TestCanTransition(t *testing.T) {
	statuses := []string{
		VersionDraft, VersionValidating, VersionReady,
		VersionPublished, VersionWithdrawn, VersionQuarantined,
	}
	allowed := map[string][]string{
		VersionDraft:       {VersionDraft, VersionValidating},
		VersionValidating:  {VersionValidating, VersionReady, VersionDraft},
		VersionReady:       {VersionReady, VersionPublished},
		VersionPublished:   {VersionPublished, VersionWithdrawn, VersionQuarantined},
		VersionWithdrawn:   {VersionWithdrawn},
		VersionQuarantined: {VersionQuarantined, VersionPublished, VersionWithdrawn},
	}
	for _, from := range statuses {
		for _, to := range statuses {
			want := false
			for _, candidate := range allowed[from] {
				if candidate == to {
					want = true
					break
				}
			}
			if got := CanTransition(from, to); got != want {
				t.Fatalf("CanTransition(%q, %q) = %v，期望 %v", from, to, got, want)
			}
		}
	}

	// 明确点出设计中最容易写错的非法迁移。
	illegal := [][2]string{
		{VersionPublished, VersionReady},
		{VersionPublished, VersionDraft},
		{VersionPublished, VersionValidating},
		{VersionWithdrawn, VersionReady},
		{VersionQuarantined, VersionReady},
		{VersionReady, VersionWithdrawn},
		{VersionReady, VersionQuarantined},
		{VersionDraft, VersionReady},
		{VersionDraft, VersionPublished},
		{VersionValidating, VersionPublished},
		{VersionWithdrawn, VersionDraft},
		{VersionWithdrawn, VersionPublished},
	}
	for _, pair := range illegal {
		if CanTransition(pair[0], pair[1]) {
			t.Fatalf("CanTransition(%q, %q) 期望非法", pair[0], pair[1])
		}
		if err := TransitionError(pair[0], pair[1]); err == nil || err.Code != CodeInvalidState || err.HTTPStatus != 409 {
			t.Fatalf("TransitionError(%q, %q) = %v，期望 invalid_state(409)", pair[0], pair[1], err)
		}
	}

	// 关键允许迁移：published → quarantined → withdrawn/published（设计 §4.2）。
	for _, pair := range [][2]string{
		{VersionPublished, VersionQuarantined},
		{VersionQuarantined, VersionPublished},
		{VersionQuarantined, VersionWithdrawn},
		{VersionDraft, VersionValidating},
		{VersionValidating, VersionReady},
		{VersionReady, VersionPublished},
	} {
		if !CanTransition(pair[0], pair[1]) {
			t.Fatalf("CanTransition(%q, %q) 期望允许", pair[0], pair[1])
		}
		if err := TransitionError(pair[0], pair[1]); err != nil {
			t.Fatalf("TransitionError(%q, %q) = %v，期望 nil", pair[0], pair[1], err)
		}
	}

	// 未知状态与自身迁移。
	for _, status := range statuses {
		if !IsVersionStatus(status) {
			t.Fatalf("IsVersionStatus(%q) 期望 true", status)
		}
		if !CanTransition(status, status) {
			t.Fatalf("同状态迁移 %q → %q 应视为幂等允许", status, status)
		}
	}
	for _, unknown := range []string{"", "bogus", "deleted"} {
		if IsVersionStatus(unknown) {
			t.Fatalf("IsVersionStatus(%q) 期望 false", unknown)
		}
		if CanTransition(unknown, VersionPublished) || CanTransition(VersionPublished, unknown) {
			t.Fatalf("未知状态 %q 不应参与迁移", unknown)
		}
	}
}
