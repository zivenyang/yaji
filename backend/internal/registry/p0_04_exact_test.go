package registry

import (
	"net/http"
	"testing"
	"time"

	"yaji/internal/config"
	"yaji/internal/model"
)

// selectorForTest 构造仅用于 selectVersion 的白盒 Service（该方法不访问 DB/Cfg）。
func selectorForTest(t *testing.T) *Service {
	t.Helper()
	return &Service{Cfg: &config.Config{InstanceID: "test"}}
}

// P0-04：Registry 精确版必须按完整规范化标识（含 build metadata）严格匹配，
// 不得按 SemVer 优先级回退；tags 仍按优先级选择。
func TestSelectVersionExactBuildMetadataStrict(t *testing.T) {
	now := time.Now().UTC()
	first := testVersion("ver_first", "1.0.0+first", false, "published", &now)
	second := testVersion("ver_second", "1.0.0+second", false, "published", &now)
	versions := []model.WorkVersion{first, second}
	s := selectorForTest(t)
	cases := []struct {
		selector string
		wantID   string
		wantCode string
	}{
		{"1.0.0+first", "ver_first", ""},
		{"v1.0.0+first", "ver_first", ""},
		{"1.0.0+second", "ver_second", ""},
		{"1.0.0", "", "version_not_found"}, // 无 build 输入多义 → 404
		{"1.1.0", "", "version_not_found"},
		{"1.0.0+third", "", "version_not_found"},
	}
	for _, tc := range cases {
		got, ae := s.selectVersion(testPublicWork(), versions, tc.selector)
		if tc.wantCode != "" {
			if ae == nil || ae.Code != tc.wantCode || ae.HTTPStatus != http.StatusNotFound {
				t.Fatalf("selectVersion(%q) = %v, want %s/404", tc.selector, ae, tc.wantCode)
			}
			continue
		}
		if ae != nil || got == nil || got.ID != tc.wantID {
			t.Fatalf("selectVersion(%q) = %+v/%v, want %s", tc.selector, got, ae, tc.wantID)
		}
	}
	// +first 被撤回（publishedVersions 过滤后）不得回退到 +second。
	onlySecond := []model.WorkVersion{second}
	if _, ae := s.selectVersion(testPublicWork(), onlySecond, "1.0.0+first"); ae == nil || ae.Code != "version_not_found" {
		t.Fatalf("撤回的 build 变体不应回退到 +second")
	}
}

// P1-09：@next 只看显式 prerelease 字段，不用 SemVer 后缀兜底。
func TestSelectVersionNextExplicitPrerelease(t *testing.T) {
	s := selectorForTest(t)
	now := time.Now().UTC()
	suffixStable := testVersion("ver_suffix_stable", "1.2.0-rc.1", false, "published", &now)
	flagPre := testVersion("ver_flag_pre", "1.3.0", true, "published", &now)
	stable := testVersion("ver_stable", "1.1.0", false, "published", &now)
	versions := []model.WorkVersion{suffixStable, flagPre, stable}
	got, ae := s.selectVersion(testPublicWork(), versions, "next")
	if ae != nil || got == nil || got.ID != "ver_flag_pre" {
		t.Fatalf("next 应取显式 prerelease=true：%v/%v", got, ae)
	}
	if _, ae := s.selectVersion(testPublicWork(), []model.WorkVersion{suffixStable, stable}, "next"); ae == nil || ae.Code != "no_prerelease" {
		t.Fatalf("无显式 prerelease=true 时应 no_prerelease")
	}
}
