package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// dbTags 返回结构体上所有 db tag（跳过 "-"）。
func dbTags(v any) map[string]bool {
	out := map[string]bool{}
	t := reflect.TypeOf(v)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("db")
		if tag == "" || tag == "-" {
			continue
		}
		out[strings.Split(tag, ",")[0]] = true
	}
	return out
}

// TestWorkColumnsMatchMigration 守护 works 实体与 0008 迁移后的列集合一致：
// select * 查询要求实体覆盖全部列（pgx RowToStructByNameLax 不允许行里出现实体没有的列），
// 且已删除的旧列不得再出现（不保留兼容读）。
func TestWorkColumnsMatchMigration(t *testing.T) {
	tags := dbTags(Work{})
	for _, col := range []string{
		"kind_source", "kind_confidence", "doc_subtype", "legal_defaults",
		"moderation_state", "taken_down_at", "takedown_action_id",
		"issues_enabled", "issues_visibility", "allow_download", "show_install_count",
		"slug", "slug_locked_at", "default_version_id", "latest_version_id",
		"view_count", "install_count", "archived_at",
	} {
		if !tags[col] {
			t.Errorf("Work 缺少 db tag %q", col)
		}
	}
	if tags["recommended_version_id"] {
		t.Error("Work 不得保留已删除的 recommended_version_id")
	}
}

// TestWorkVersionColumnsMatchMigration 守护 work_versions 实体与 0008 迁移一致：
// 旧包字段同批删除，新列（预发布/法务/扫描/dist）必须有 db tag。
func TestWorkVersionColumnsMatchMigration(t *testing.T) {
	tags := dbTags(WorkVersion{})
	for _, col := range []string{
		"prerelease", "license", "license_source", "copyright", "legal_detection",
		"dist_sha256", "dist_size", "manifest_sha256", "dist_format",
		"scan_state", "scan_findings", "scanned_at",
	} {
		if !tags[col] {
			t.Errorf("WorkVersion 缺少 db tag %q", col)
		}
	}
	for _, removed := range []string{
		"package_sha256", "package_filename", "package_content_type", "storage_prefix",
	} {
		if tags[removed] {
			t.Errorf("WorkVersion 不得保留已删除的旧包字段 %q", removed)
		}
	}
}

// TestUploadAndNewTablesColumns 校验 uploads 扩展与新表实体字段名。
func TestUploadAndNewTablesColumns(t *testing.T) {
	upload := dbTags(Upload{})
	for _, col := range []string{"mode", "part_size", "part_count"} {
		if !upload[col] {
			t.Errorf("Upload 缺少 db tag %q", col)
		}
	}
	for name, want := range map[string]map[string]bool{
		"UploadPart":           dbTags(UploadPart{}),
		"Blob":                 dbTags(Blob{}),
		"WorkSlugAlias":        dbTags(WorkSlugAlias{}),
		"WorkModerationAction": dbTags(WorkModerationAction{}),
		"WorkAppeal":           dbTags(WorkAppeal{}),
		"AnalyticsEvent":       dbTags(AnalyticsEvent{}),
		"AnalyticsSeen":        dbTags(AnalyticsSeen{}),
	} {
		if len(want) == 0 {
			t.Errorf("%s 没有 db tag", name)
		}
	}
}

// TestWorkKindStatus 校验 kindStatus：类型未解析（kind=NULL）为 pending，否则 resolved。
func TestWorkKindStatus(t *testing.T) {
	if got := (Work{}).KindStatus(); got != "pending" {
		t.Fatalf("kind=NULL 应为 pending，实际 %q", got)
	}
	empty := ""
	if got := (Work{Kind: &empty}).KindStatus(); got != "pending" {
		t.Fatalf("kind='' 应为 pending，实际 %q", got)
	}
	doc := "doc"
	if got := (Work{Kind: &doc}).KindStatus(); got != "resolved" {
		t.Fatalf("kind=doc 应为 resolved，实际 %q", got)
	}
}

// TestWorkVersionDecode 校验 files JSONB 解码：有内容解析、无内容返回空数组而不是 nil。
func TestWorkVersionDecode(t *testing.T) {
	var v WorkVersion
	v.Decode()
	if v.Files == nil || len(v.Files) != 0 {
		t.Fatalf("空 files 应解码为空数组，实际 %#v", v.Files)
	}
	v = WorkVersion{FilesJSON: []byte(`[{"path":"SKILL.md","size":12,"sha256":"sha256:ab","contentType":"text/markdown"}]`)}
	v.Decode()
	if len(v.Files) != 1 || v.Files[0].Path != "SKILL.md" {
		t.Fatalf("files 解码失败: %#v", v.Files)
	}
}

// TestWorkCardJSONShape 校验 §5.1 作品卡新字段名，并确认旧字段已移除。
func TestWorkCardJSONShape(t *testing.T) {
	kind := "doc"
	sub := "collection"
	def := "ver_1"
	card := WorkCard{
		ID: "wk_1", PackageName: "@linjian/weekly-notes", Kind: &kind, KindStatus: "resolved",
		KindSource: "auto", DocSubtype: &sub, Visibility: "public", State: "archived",
		DefaultVersionID: &def, LatestVersion: &LatestVersionView{ID: "ver_2", Semver: "v1.3.0-rc.1", Prerelease: true},
		Issues:     WorkIssuesView{Enabled: true, Visibility: "public"},
		Moderation: WorkModerationView{State: "clear"},
		Stats:      WorkStatsView{Installs: 3, Likes: 2},
		Archived:   true, PublishedAt: ptrTime(time.Now()), ArchivedAt: ptrTime(time.Now()),
	}
	raw, err := json.Marshal(card)
	if err != nil {
		t.Fatalf("marshal WorkCard: %v", err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal WorkCard: %v", err)
	}
	for _, key := range []string{
		"packageName", "kindStatus", "kindSource", "docSubtype", "state", "archivedAt",
		"moderation", "defaultVersionId", "latestVersion", "issues", "stats", "licenseConflict", "licenseSource",
	} {
		if _, ok := got[key]; !ok {
			t.Errorf("作品卡缺少 JSON 字段 %q", key)
		}
	}
	for _, removed := range []string{"recommendedVersionId", "visibleVersionId", "packageSha256"} {
		if _, ok := got[removed]; ok {
			t.Errorf("作品卡不得再输出已删除字段 %q", removed)
		}
	}
	if gotName := "@linjian/weekly-notes"; mustString(t, got["packageName"]) != gotName {
		t.Errorf("packageName 不匹配: %s", got["packageName"])
	}
}

// TestVersionViewsJSONShape 校验版本视图的 dist/法务/预发布字段，并确认旧 packageSha256 已删除。
func TestVersionViewsJSONShape(t *testing.T) {
	vv := VersionView{
		ID: "ver_1", Semver: "v1.2.0", Prerelease: true,
		Dist:          &DistView{SHA256: "sha256:abc", Size: 12, Format: "tgz-v1"},
		License:       json.RawMessage(`{"kind":"spdx","id":"MIT"}`),
		Copyright:     json.RawMessage(`{"holder":"林见"}`),
		LicenseSource: "user",
	}
	raw, err := json.Marshal(vv)
	if err != nil {
		t.Fatalf("marshal VersionView: %v", err)
	}
	var got map[string]json.RawMessage
	_ = json.Unmarshal(raw, &got)
	for _, key := range []string{"prerelease", "dist", "license", "copyright", "licenseConflict", "licenseSource"} {
		if _, ok := got[key]; !ok {
			t.Errorf("VersionView 缺少 JSON 字段 %q", key)
		}
	}
	if _, ok := got["packageSha256"]; ok {
		t.Error("VersionView 不得再输出 packageSha256")
	}

	sum := VersionSummary{ID: "ver_1", IsDefault: true, IsLatest: false}
	raw, _ = json.Marshal(sum)
	got = map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &got)
	if _, ok := got["isDefault"]; !ok {
		t.Error("VersionSummary 缺少 isDefault")
	}
	if _, ok := got["isLatest"]; !ok {
		t.Error("VersionSummary 缺少 isLatest")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func mustString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("json 字符串解析失败: %v", err)
	}
	return s
}
