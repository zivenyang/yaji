package packages

import (
	"testing"

	"yaji/internal/model"
)

func TestNextUsesExplicitPrereleaseField(t *testing.T) {
	// P1-09：@next 只看显式 prerelease 字段，不用 SemVer 后缀兜底。
	versions := []model.WorkVersion{
		mkVersion("ver_suffix_stable", "1.2.0-rc.1", false), // 有后缀但显式正式版
		mkVersion("ver_flag_pre", "1.3.0", true),            // 无后缀但显式预发布
		mkVersion("ver_stable", "1.1.0", false),
	}
	got, err := SelectVersionForRef(versions, nil, "next")
	if err != nil || got.ID != "ver_flag_pre" {
		t.Fatalf("next 应取显式 prerelease=true 的版本：%v %v", got, err)
	}
	_, next := DistTags(&versions[2], versions)
	if next == nil || *next != "1.3.0" {
		t.Fatalf("distTags.next 应取显式预发布版本：%v", next)
	}
	// 全部显式正式版时即使有 semver 后缀也不返回 next。
	onlyStable := []model.WorkVersion{versions[0], versions[2]}
	if _, err := SelectVersionForRef(onlyStable, nil, "next"); err == nil {
		t.Fatalf("无显式 prerelease=true 时应 no_prerelease")
	}
}
