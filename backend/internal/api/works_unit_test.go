package api

import (
	"errors"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

func actor(id string) *auth.Actor {
	return &auth.Actor{User: model.User{ID: id, Role: "member", Status: "active"}, AuthType: auth.AuthCookie}
}

func TestCanReadWorkAndVersion(t *testing.T) {
	private := &model.Work{ID: "wk_1", OwnerID: "usr_owner", Visibility: "private"}
	public := &model.Work{ID: "wk_2", OwnerID: "usr_owner", Visibility: "public"}
	owner := actor("usr_owner")
	stranger := actor("usr_other")
	admin := &auth.Actor{User: model.User{ID: "usr_admin", Role: "admin", Status: "active"}, AuthType: auth.AuthCookie}
	if canReadWork(nil, private) || canReadWork(stranger, private) || canReadWork(admin, private) {
		t.Fatal("私有作品只应对所有者可读，管理员也不能借此读私有内容")
	}
	if !canReadWork(owner, private) || !canReadWork(nil, public) {
		t.Fatal("公开作品应任何人可读，私有作品所有者可读")
	}
	published := &model.Version{ID: "ver_1", WorkID: "wk_2", Status: "published"}
	withdrawn := &model.Version{ID: "ver_2", WorkID: "wk_2", Status: "withdrawn"}
	ready := &model.Version{ID: "ver_3", WorkID: "wk_1", Status: "ready"}
	if !canReadVersion(nil, public, published) {
		t.Fatal("公开作品已发布版本应可读")
	}
	if canReadVersion(nil, public, withdrawn) {
		t.Fatal("已撤回版本不应对其他用户可读")
	}
	if canReadVersion(stranger, private, published) {
		t.Fatal("私有作品版本不应对非所有者可读")
	}
	if !canReadVersion(owner, private, ready) {
		t.Fatal("所有者应可读自己作品的 ready 版本")
	}
}

func TestValidateTags(t *testing.T) {
	if _, err := validateTags([]string{"a", "b", "c", "d", "e", "f"}); err == nil {
		t.Fatal("超过 5 个标签应失败")
	}
	got, err := validateTags([]string{" 效率 ", "效率", ""})
	if err != nil || len(got) != 1 || got[0] != "效率" {
		t.Fatalf("标签规范化错误: %v %v", got, err)
	}
}

func TestParseDependenciesRejectsNonString(t *testing.T) {
	_, err := parseDependenciesJSON(`[{"name": 1}]`)
	if err == nil {
		t.Fatal("依赖字段不是字符串应失败")
	}
	out, err := parseDependenciesJSON(`[{"kind":"yaji","name":"weekly-notes","version":"v1.2.0"}]`)
	if err != nil || len(out) == 0 {
		t.Fatalf("合法依赖失败: %v", err)
	}
	if out, err := parseTaskSpecJSON(`{"goal":"x"}`); err != nil || len(out) == 0 {
		t.Fatalf("taskSpec 失败: %v", err)
	}
	if _, err := parseTaskSpecJSON(`[1]`); err == nil {
		t.Fatal("taskSpec 必须是对象")
	}
}

func TestExplicitVersionSelectorNeverFallsBack(t *testing.T) {
	// 纯函数层面验证：空字符串与非法格式都不应被当成“未传”。
	valid := func(sel string) bool { return isVersionID(sel) || semverRe.MatchString(sel) }
	if valid("") || valid("   ") || valid("latest") {
		t.Fatal("非法 version 选择器不应被视为合法")
	}
	if !valid("v1.2.0") || !valid("ver_abc") {
		t.Fatal("合法 semver/版本 ID 应通过")
	}
}

func TestValidationHelpers(t *testing.T) {
	if err := validateReason("x", 2); err == nil {
		t.Fatal("过短理由应失败")
	}
	if err := validateUsername("ab"); err == nil {
		t.Fatal("过短用户名应失败")
	}
	if err := validateUsername("linjian"); err != nil {
		t.Fatal("合法用户名失败")
	}
	if err := validateDisplayName("林见"); err != nil {
		t.Fatal("合法显示名失败")
	}
	var ae *httpx.APIError
	if !errors.As(httpx.Err(400, "invalid", "x"), &ae) {
		t.Fatal("APIError 应可被 errors.As 识别")
	}
}
