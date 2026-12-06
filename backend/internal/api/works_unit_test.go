package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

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
	archivedPublic := &model.Work{ID: "wk_3", OwnerID: "usr_owner", Visibility: "public", ArchivedAt: &time.Time{}}
	takenDownPublic := &model.Work{ID: "wk_4", OwnerID: "usr_owner", Visibility: "public", ModerationState: "taken_down"}
	owner := actor("usr_owner")
	stranger := actor("usr_other")
	admin := &auth.Actor{User: model.User{ID: "usr_admin", Role: "admin", Status: "active"}, AuthType: auth.AuthCookie}

	// 有效状态矩阵：公开（含归档）所有人可读；下架/私有仅所有者；管理员无额外读权。
	cases := []struct {
		name  string
		work  *model.Work
		guest bool
		other bool
		owner bool
		admin bool
	}{
		{"公开活跃", public, true, true, true, true},
		{"公开归档", archivedPublic, true, true, true, true},
		{"公开下架（管理员治理只读）", takenDownPublic, false, false, true, true},
		{"私有", private, false, false, true, false},
	}
	for _, tc := range cases {
		if got := canReadWork(nil, tc.work); got != tc.guest {
			t.Fatalf("%s 匿名读 = %v，期望 %v", tc.name, got, tc.guest)
		}
		if got := canReadWork(stranger, tc.work); got != tc.other {
			t.Fatalf("%s 其他用户读 = %v，期望 %v", tc.name, got, tc.other)
		}
		if got := canReadWork(owner, tc.work); got != tc.owner {
			t.Fatalf("%s 所有者读 = %v，期望 %v", tc.name, got, tc.owner)
		}
		if got := canReadWork(admin, tc.work); got != tc.admin {
			t.Fatalf("%s 管理员读 = %v，期望 %v", tc.name, got, tc.admin)
		}
	}
	// 版本读：公开作品（含归档）的 published 版本可读；撤回/隔离/未发布仅 owner。
	published := &model.WorkVersion{ID: "ver_1", WorkID: archivedPublic.ID, Status: "published"}
	withdrawn := &model.WorkVersion{ID: "ver_2", WorkID: public.ID, Status: "withdrawn"}
	quarantined := &model.WorkVersion{ID: "ver_3", WorkID: public.ID, Status: "quarantined"}
	ready := &model.WorkVersion{ID: "ver_4", WorkID: private.ID, Status: "ready"}
	if !canReadVersion(nil, archivedPublic, published) {
		t.Fatal("归档公开作品的已发布版本应可读")
	}
	if canReadVersion(nil, public, withdrawn) {
		t.Fatal("已撤回版本不应对其他用户可读")
	}
	if canReadVersion(stranger, public, quarantined) {
		t.Fatal("隔离版本不应对非所有者可读")
	}
	if canReadVersion(stranger, private, ready) {
		t.Fatal("私有作品版本不应对非所有者可读")
	}
	if !canReadVersion(owner, private, ready) {
		t.Fatal("所有者应可读自己作品的 ready 版本")
	}
	if canReadVersion(nil, takenDownPublic, published) {
		t.Fatal("下架作品版本不应对匿名可读")
	}
	if !canReadVersion(admin, takenDownPublic, published) {
		t.Fatal("管理员治理只读应可读公开下架作品的已发布版本")
	}
}

func TestWorkStateDerivation(t *testing.T) {
	cases := []struct {
		name string
		work model.Work
		want string
	}{
		{"活跃", model.Work{Visibility: "private"}, "active"},
		{"归档", model.Work{Visibility: "public", ArchivedAt: &time.Time{}}, "archived"},
		{"下架覆盖归档", model.Work{Visibility: "public", ArchivedAt: &time.Time{}, ModerationState: "taken_down"}, "taken_down"},
		{"私有下架仍为下架", model.Work{Visibility: "private", ModerationState: "taken_down"}, "taken_down"},
	}
	for _, tc := range cases {
		if got := workState(&tc.work); got != tc.want {
			t.Fatalf("%s workState = %q，期望 %q", tc.name, got, tc.want)
		}
	}
}

func TestParsePrereleaseFlag(t *testing.T) {
	cases := []struct {
		raw     string
		semver  string
		want    bool
		wantErr bool
	}{
		{"", "1.2.3", false, false},
		{"", "1.2.3-rc.1", true, false},
		{"true", "1.2.3", true, false},
		{"false", "1.2.3-rc.1", false, false},
		{"maybe", "1.2.3", false, true},
	}
	for _, tc := range cases {
		got, err := parsePrereleaseFlag(tc.raw, tc.semver)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Fatalf("parsePrereleaseFlag(%q,%q) = %v,%v，期望 %v,err=%v", tc.raw, tc.semver, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestSlugSuffixWithinLimit(t *testing.T) {
	base := strings.Repeat("a", 64)
	got := withSlugSuffix(base, "-2")
	if len(got) > 64 || !strings.HasSuffix(got, "-2") {
		t.Fatalf("slug 后缀超长或格式错误: %q len=%d", got, len(got))
	}
	if got := withSlugSuffix("weekly-notes", "-2"); got != "weekly-notes-2" {
		t.Fatalf("slug 后缀结果错误: %q", got)
	}
}

func TestLegalConfirmationRequired(t *testing.T) {
	conflictDetection := json.RawMessage(`{"license":{"conflict":true,"confidence":"high"}}`)
	lowConfidence := json.RawMessage(`{"license":{"conflict":false,"confidence":"low"}}`)
	cases := []struct {
		name     string
		versions []model.WorkVersion
		want     bool
	}{
		{
			name: "冲突且未确认需要确认",
			versions: []model.WorkVersion{{
				ID: "ver_1", WorkID: "wk_1", Status: "published", Semver: "1.0.0",
				LicenseSource: "detected", LegalDetection: conflictDetection,
			}},
			want: true,
		},
		{
			name: "低置信度且未确认需要确认",
			versions: []model.WorkVersion{{
				ID: "ver_1", Status: "published", Semver: "1.0.0",
				LicenseSource: "detected", LegalDetection: lowConfidence,
			}},
			want: true,
		},
		{
			name: "作者已确认不需要",
			versions: []model.WorkVersion{{
				ID: "ver_1", Status: "published", Semver: "1.0.0",
				LicenseSource: "user", LegalDetection: conflictDetection,
			}},
			want: false,
		},
		{
			name:     "无检测数据不需要",
			versions: []model.WorkVersion{{ID: "ver_1", Status: "published", Semver: "1.0.0"}},
			want:     false,
		},
		{
			name:     "没有已发布版本不需要",
			versions: []model.WorkVersion{{ID: "ver_1", Status: "ready", Semver: "1.0.0"}},
			want:     false,
		},
	}
	for _, tc := range cases {
		if got := legalConfirmationRequired(tc.versions); got != tc.want {
			t.Fatalf("%s legalConfirmationRequired = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}

func TestSortVersionsSemverDesc(t *testing.T) {
	later := time.Date(2026, time.November, 30, 10, 0, 0, 0, time.UTC)
	versions := []model.WorkVersion{
		{ID: "ver_19", Semver: "1.9.0", PublishedAt: &later},
		{ID: "ver_110", Semver: "v1.10.0", PublishedAt: &later},
		{ID: "ver_rc", Semver: "1.2.0-rc.1", PublishedAt: &later},
		{ID: "ver_release", Semver: "1.2.0", PublishedAt: &later},
		{ID: "ver_bad", Semver: "not-semver"},
	}
	sortVersionsSemverDesc(versions)
	want := []string{"ver_110", "ver_19", "ver_release", "ver_rc", "ver_bad"}
	for i, id := range want {
		if versions[i].ID != id {
			got := make([]string, len(versions))
			for j := range versions {
				got[j] = versions[j].ID
			}
			t.Fatalf("版本排序 = %v，期望 %v", got, want)
		}
	}
}

func TestValidateLegalJSONObject(t *testing.T) {
	if _, err := validateLegalJSONObject(json.RawMessage(`[1]`), "license", 1024); err == nil {
		t.Fatal("数组不是合法对象")
	}
	if _, err := validateLegalJSONObject(json.RawMessage(`{"kind":"spdx"}`), "license", 1024); err != nil {
		t.Fatalf("合法对象失败: %v", err)
	}
	if _, err := validateLegalJSONObject(json.RawMessage(`{"a":"`+strings.Repeat("x", 2000)+`"}`), "license", 1024); err == nil {
		t.Fatal("超长对象应失败")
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
	// 纯函数层面验证：空字符串、@tag 与非法格式都不应被当成“未传”，固定链接不回退。
	valid := func(sel string) bool { return isVersionID(sel) || isSemverSelector(sel) }
	if valid("") || valid("   ") || valid("latest") || valid("@latest") || valid("@next") {
		t.Fatal("非法 version 选择器不应被视为合法")
	}
	if !valid("v1.2.0") || !valid("1.2.0-rc.1") || !valid("ver_abc") {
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

// TestLegalPublishStatusUnspecifiedNotBlocking 验证 §3.3.8/§8.2 的公开法务守卫口径：
// 包内没有任何协议发现（默认 unspecified）时只提示、不阻断公开；协议冲突、
// 低置信度候选或多持有人等需要作者裁决的情况才要求确认。
func TestLegalPublishStatusUnspecifiedNotBlocking(t *testing.T) {
	detection := func(license string, copyright string) json.RawMessage {
		return json.RawMessage(`{"needsConfirmation":true,"license":` + license + `,"copyright":` + copyright + `}`)
	}
	cases := []struct {
		name     string
		source   string
		det      json.RawMessage
		needs    bool
		conflict bool
	}{
		{
			name:   "未发现协议不阻断公开",
			source: "default",
			det:    detection(`{"source":"none","confidence":"low","suggested":{"kind":"unspecified"}}`, `{"source":"none","confidence":"low"}`),
			needs:  false,
		},
		{
			name:     "清单与 LICENSE 冲突需要确认",
			source:   "detected",
			det:      detection(`{"source":"license_file","confidence":"high","conflict":true,"candidates":[{"id":"MIT"},{"id":"Apache-2.0"}]}`, `{"source":"none","confidence":"low"}`),
			needs:    true,
			conflict: true,
		},
		{
			name:   "低置信度候选需要确认",
			source: "detected",
			det:    detection(`{"source":"license_file","confidence":"low","candidates":[{"id":"custom"}]}`, `{"source":"none","confidence":"low"}`),
			needs:  true,
		},
		{
			name:   "作者已确认不阻断",
			source: "user",
			det:    detection(`{"source":"license_file","confidence":"low"}`, `{"source":"none","confidence":"low"}`),
			needs:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := model.WorkVersion{
				ID: "ver_1", WorkID: "wk_1", Semver: "1.0.0", Status: "published",
				LicenseSource: tc.source, LegalDetection: tc.det,
			}
			needs, conflict, _ := legalPublishStatus([]model.WorkVersion{v})
			if needs != tc.needs || conflict != tc.conflict {
				t.Fatalf("needs=%v conflict=%v，期望 needs=%v conflict=%v", needs, conflict, tc.needs, tc.conflict)
			}
		})
	}
}

// TestWorkCardNullShape 锁定契约 §10.2 的空值语义：WorkCard 的可选字段必须存在且为 null，
// 不能因 omitempty 整体缺失（Agent/第三方客户端依赖稳定形状）。
func TestWorkCardNullShape(t *testing.T) {
	card := model.WorkCard{
		ID: "wk_1", PackageName: "@linjian/x", Title: "x", Visibility: "public", State: "active",
	}
	raw, err := json.Marshal(card)
	if err != nil {
		t.Fatalf("序列化 WorkCard 失败: %v", err)
	}
	for _, field := range []string{`"archivedAt":null`, `"license":null`, `"copyright":null`, `"stats":{"views":null`} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("WorkCard 缺少契约要求的空值字段 %s：%s", field, raw)
		}
	}
}

func TestSuggestNextSemver(t *testing.T) {
	cases := []struct {
		name     string
		versions []model.WorkVersion
		want     string
	}{
		{name: "no versions", want: "1.0.0"},
		{
			name: "patch after latest stable, skip occupied draft",
			versions: []model.WorkVersion{
				{Semver: "1.2.0", Status: "published"},
				{Semver: "1.2.1", Status: "ready"},
				{Semver: "1.3.0-rc.1", Status: "published"},
			},
			want: "1.2.2",
		},
		{
			name: "prerelease only suggests core stable",
			versions: []model.WorkVersion{
				{Semver: "1.3.0-rc.1", Status: "published"},
			},
			want: "1.3.0",
		},
		{
			name: "no published uses highest draft",
			versions: []model.WorkVersion{
				{Semver: "0.9.0", Status: "ready"},
			},
			want: "0.9.1",
		},
		{
			name: "case insensitive occupied",
			versions: []model.WorkVersion{
				{Semver: "1.0.0", Status: "published"},
				{Semver: "1.0.1", Status: "ready"},
			},
			want: "1.0.2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := suggestNextSemver(tc.versions); got != tc.want {
				t.Fatalf("suggestNextSemver = %q, want %q", got, tc.want)
			}
		})
	}
}
