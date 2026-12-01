package workstate

import (
	"errors"
	"testing"
	"time"

	"yaji/internal/semver"
)

func pubAt(offset time.Duration) *time.Time {
	base := time.Date(2026, time.November, 30, 10, 0, 0, 0, time.UTC).Add(offset)
	return &base
}

func versionRef(id, semverValue, status string, prerelease bool, publishedAt *time.Time) VersionRef {
	return VersionRef{
		ID:          id,
		WorkID:      "wk_test",
		Semver:      semverValue,
		Status:      status,
		Prerelease:  prerelease,
		PublishedAt: publishedAt,
	}
}

func TestSelectVersions(t *testing.T) {
	cases := []struct {
		name        string
		refs        []VersionRef
		wantDefault string
		wantLatest  string
		wantNext    string
	}{
		{
			name: "空输入",
		},
		{
			name: "只有未发布版本",
			refs: []VersionRef{
				versionRef("ver_draft", "1.0.0", VersionDraft, false, nil),
				versionRef("ver_ready", "1.1.0", VersionReady, false, nil),
				versionRef("ver_scan", "1.2.0", VersionValidating, false, nil),
			},
		},
		{
			name: "正式版与预发布并存",
			refs: []VersionRef{
				versionRef("ver_stable", "1.0.0", VersionPublished, false, pubAt(0)),
				versionRef("ver_candidate", "1.1.0-rc.1", VersionPublished, true, pubAt(time.Hour)),
			},
			wantDefault: "ver_stable",
			wantLatest:  "ver_candidate",
			wantNext:    "ver_candidate",
		},
		{
			name: "SemVer 优先级高于发布时间（后发的 1.0.1 不覆盖 2.0.0）",
			refs: []VersionRef{
				versionRef("ver_200", "2.0.0", VersionPublished, false, pubAt(-time.Hour)),
				versionRef("ver_101", "1.0.1", VersionPublished, false, pubAt(0)),
			},
			wantDefault: "ver_200",
			wantLatest:  "ver_200",
		},
		{
			name: "1.10.0 高于 1.9.0（不能按字符串排序）",
			refs: []VersionRef{
				versionRef("ver_19", "1.9.0", VersionPublished, false, pubAt(0)),
				versionRef("ver_110", "1.10.0", VersionPublished, false, pubAt(-time.Hour)),
			},
			wantDefault: "ver_110",
			wantLatest:  "ver_110",
		},
		{
			name: "默认版本被撤回时自动回退",
			refs: []VersionRef{
				versionRef("ver_withdrawn", "1.2.0", VersionWithdrawn, false, pubAt(0)),
				versionRef("ver_fallback", "1.1.0", VersionPublished, false, pubAt(-time.Hour)),
			},
			wantDefault: "ver_fallback",
			wantLatest:  "ver_fallback",
		},
		{
			name: "默认版本被隔离时自动回退到下一个正式版",
			refs: []VersionRef{
				versionRef("ver_quarantined", "1.2.0", VersionQuarantined, false, pubAt(0)),
				versionRef("ver_stable", "1.0.0", VersionPublished, false, pubAt(-2*time.Hour)),
				versionRef("ver_next", "1.1.0-rc.1", VersionPublished, true, pubAt(-time.Hour)),
			},
			wantDefault: "ver_stable",
			wantLatest:  "ver_next",
			wantNext:    "ver_next",
		},
		{
			name: "只有预发布版本时 default 为空",
			refs: []VersionRef{
				versionRef("ver_rc", "2.0.0-rc.1", VersionPublished, true, pubAt(0)),
			},
			wantLatest: "ver_rc",
			wantNext:   "ver_rc",
		},
		{
			name: "全部版本撤回或隔离时无版本可用",
			refs: []VersionRef{
				versionRef("ver_withdrawn", "2.0.0", VersionWithdrawn, false, pubAt(0)),
				versionRef("ver_quarantined", "1.0.0", VersionQuarantined, false, pubAt(-time.Hour)),
			},
		},
		{
			name: "同优先级按发布时间降序",
			refs: []VersionRef{
				versionRef("ver_early", "1.0.0", VersionPublished, false, pubAt(-time.Hour)),
				versionRef("ver_late", "1.0.0", VersionPublished, false, pubAt(0)),
			},
			wantDefault: "ver_late",
			wantLatest:  "ver_late",
		},
		{
			name: "同优先级同发布时间按 ID 降序",
			refs: []VersionRef{
				versionRef("ver_a", "1.0.0", VersionPublished, false, pubAt(0)),
				versionRef("ver_b", "1.0.0", VersionPublished, false, pubAt(0)),
			},
			wantDefault: "ver_b",
			wantLatest:  "ver_b",
		},
		{
			name: "v 前缀与无前缀同优先级，按发布时间兜底",
			refs: []VersionRef{
				versionRef("ver_plain", "1.0.0", VersionPublished, false, pubAt(0)),
				versionRef("ver_vprefix", "v1.0.0", VersionPublished, false, pubAt(time.Hour)),
			},
			wantDefault: "ver_vprefix",
			wantLatest:  "ver_vprefix",
		},
		{
			name: "非法 SemVer 不参与指针选择",
			refs: []VersionRef{
				versionRef("ver_bad", "not-a-version", VersionPublished, false, pubAt(time.Hour)),
				versionRef("ver_good", "1.0.0", VersionPublished, false, pubAt(0)),
			},
			wantDefault: "ver_good",
			wantLatest:  "ver_good",
		},
		{
			name: "default 只看 prerelease 标记而非 SemVer 后缀",
			refs: []VersionRef{
				versionRef("ver_flagged_stable", "1.3.0-rc.1", VersionPublished, false, pubAt(0)),
				versionRef("ver_lower", "1.2.0", VersionPublished, false, pubAt(-time.Hour)),
			},
			wantDefault: "ver_flagged_stable",
			wantLatest:  "ver_flagged_stable",
		},
		{
			name: "正式版高于同号预发布",
			refs: []VersionRef{
				versionRef("ver_rc", "1.2.0-rc.1", VersionPublished, true, pubAt(0)),
				versionRef("ver_release", "1.2.0", VersionPublished, false, pubAt(-time.Hour)),
			},
			wantDefault: "ver_release",
			wantLatest:  "ver_release",
			wantNext:    "ver_rc",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel := SelectVersions(tc.refs)
			if got := sel.DefaultID(); got != tc.wantDefault {
				t.Fatalf("default = %q，期望 %q", got, tc.wantDefault)
			}
			if got := sel.LatestID(); got != tc.wantLatest {
				t.Fatalf("latest = %q，期望 %q", got, tc.wantLatest)
			}
			if got := sel.NextID(); got != tc.wantNext {
				t.Fatalf("next = %q，期望 %q", got, tc.wantNext)
			}
			// 防御易错点：latest 的优先级不得低于 default。
			if sel.Default != nil && sel.Latest != nil {
				latestV, err := semver.Parse(sel.Latest.Semver)
				if err != nil {
					t.Fatalf("latest 版本号非法：%v", err)
				}
				defaultV, err := semver.Parse(sel.Default.Semver)
				if err != nil {
					t.Fatalf("default 版本号非法：%v", err)
				}
				if semver.Compare(latestV, defaultV) < 0 {
					t.Fatalf("latest 优先级 %q 低于 default %q", sel.Latest.Semver, sel.Default.Semver)
				}
			}
		})
	}
}

func TestResolveTag(t *testing.T) {
	refs := []VersionRef{
		versionRef("ver_stable", "1.0.0", VersionPublished, false, pubAt(0)),
		versionRef("ver_rc", "1.1.0-rc.1", VersionPublished, true, pubAt(time.Hour)),
	}
	sel := SelectVersions(refs)

	cases := []struct {
		tag        string
		wantID     string
		wantCode   string
		wantStatus int
	}{
		{tag: "@latest", wantID: "ver_stable"},
		{tag: "latest", wantID: "ver_stable"},
		{tag: "@next", wantID: "ver_rc"},
		{tag: "next", wantID: "ver_rc"},
		{tag: "1.0.0", wantCode: CodeVersionNotFound, wantStatus: 404},
		{tag: "", wantCode: CodeVersionNotFound, wantStatus: 404},
	}
	for _, tc := range cases {
		t.Run(tc.tag, func(t *testing.T) {
			ref, err := ResolveTag(sel, tc.tag)
			if tc.wantCode != "" {
				if err == nil || err.Code != tc.wantCode || err.HTTPStatus != tc.wantStatus {
					t.Fatalf("ResolveTag(%q) 错误 = %v，期望 %s(%d)", tc.tag, err, tc.wantCode, tc.wantStatus)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveTag(%q) 返回错误：%v", tc.tag, err)
			}
			if ref == nil || ref.ID != tc.wantID {
				t.Fatalf("ResolveTag(%q) = %v，期望 %q", tc.tag, ref, tc.wantID)
			}
		})
	}

	// 缺少正式版 / 预发布时的错误码。
	onlyPre := SelectVersions([]VersionRef{versionRef("ver_rc", "1.0.0-rc.1", VersionPublished, true, pubAt(0))})
	if _, err := ResolveTag(onlyPre, "@latest"); err == nil || err.Code != CodeNoStableVersion || err.HTTPStatus != 404 {
		t.Fatalf("缺少正式版应返回 no_stable_version(404)，实际：%v", err)
	}
	onlyStable := SelectVersions([]VersionRef{versionRef("ver_stable", "1.0.0", VersionPublished, false, pubAt(0))})
	if _, err := ResolveTag(onlyStable, "@next"); err == nil || err.Code != CodeNoPrerelease || err.HTTPStatus != 404 {
		t.Fatalf("缺少预发布应返回 no_prerelease(404)，实际：%v", err)
	}
	if !errors.Is(&Error{Code: CodeNoStableVersion}, &Error{Code: CodeNoStableVersion}) {
		t.Fatal("Error.Is 错误码比较失败")
	}
}

func TestPublicVisibilityError(t *testing.T) {
	cases := []struct {
		name     string
		refs     []VersionRef
		wantCode string
	}{
		{
			name: "存在已发布版本",
			refs: []VersionRef{
				versionRef("ver_published", "1.0.0", VersionPublished, false, pubAt(0)),
				versionRef("ver_ready", "1.1.0", VersionReady, false, nil),
			},
		},
		{
			name: "存在已发布预发布版本也满足",
			refs: []VersionRef{
				versionRef("ver_rc", "1.0.0-rc.1", VersionPublished, true, pubAt(0)),
			},
		},
		{
			name: "只有 ready 版本不满足",
			refs: []VersionRef{
				versionRef("ver_ready", "1.0.0", VersionReady, false, nil),
			},
			wantCode: CodeNoPublishedVersion,
		},
		{
			name: "版本全部撤回不满足",
			refs: []VersionRef{
				versionRef("ver_withdrawn", "1.0.0", VersionWithdrawn, false, pubAt(0)),
			},
			wantCode: CodeNoPublishedVersion,
		},
		{
			name:     "没有版本不满足",
			wantCode: CodeNoPublishedVersion,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertGuard(t, PublicVisibilityError(tc.refs), tc.wantCode, statusConflictForTest(tc.wantCode))
		})
	}
}

func statusConflictForTest(code string) int {
	if code == "" {
		return 0
	}
	return 409
}
