package packages

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/packageid"
)

// ---------- 纯版本选择逻辑 ----------

func mkVersion(id, semverText string, prerelease bool) model.WorkVersion {
	return model.WorkVersion{ID: id, WorkID: "wk_1", Semver: semverText, Status: "published", Prerelease: prerelease}
}

func slicePtr(s string) *string { return &s }

func TestSelectVersionForRef(t *testing.T) {
	versions := []model.WorkVersion{
		mkVersion("ver_1", "1.2.0", false),
		mkVersion("ver_2", "1.3.0-rc.1", true),
		mkVersion("ver_3", "1.3.0-rc.2", true),
	}
	tests := []struct {
		name        string
		selector    string
		defaultID   *string
		wantID      string
		wantErrCode string
	}{
		{name: "空选择器等价 latest", selector: "", defaultID: slicePtr("ver_1"), wantID: "ver_1"},
		{name: "latest 取默认正式版", selector: "latest", defaultID: slicePtr("ver_1"), wantID: "ver_1"},
		{name: "latest 大小写不敏感", selector: "LATEST", defaultID: slicePtr("ver_1"), wantID: "ver_1"},
		{name: "无默认指针", selector: "latest", defaultID: nil, wantErrCode: CodeNoStableVersion},
		{name: "默认指针悬空", selector: "latest", defaultID: slicePtr("ver_missing"), wantErrCode: CodeNoStableVersion},
		{name: "默认指针指向预发布", selector: "latest", defaultID: slicePtr("ver_2"), wantErrCode: CodeNoStableVersion},
		{name: "next 取最高预发布", selector: "next", wantID: "ver_3"},
		{name: "精确版本", selector: "1.2.0", wantID: "ver_1"},
		{name: "精确版本带 v", selector: "v1.2.0", wantID: "ver_1"},
		{name: "精确预发布", selector: "1.3.0-rc.1", wantID: "ver_2"},
		{name: "不存在", selector: "9.9.9", wantErrCode: CodeVersionNotFound},
		{name: "非法选择器", selector: "beta", wantErrCode: CodeVersionNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SelectVersionForRef(versions, tt.defaultID, tt.selector)
			if tt.wantErrCode != "" {
				var verr *VersionError
				if !errors.As(err, &verr) || verr.Code != tt.wantErrCode {
					t.Fatalf("err = %v, want code %q", err, tt.wantErrCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("SelectVersionForRef error: %v", err)
			}
			if got.ID != tt.wantID {
				t.Fatalf("version = %s, want %s", got.ID, tt.wantID)
			}
		})
	}
}

func TestSelectVersionNoPrerelease(t *testing.T) {
	versions := []model.WorkVersion{mkVersion("ver_1", "1.2.0", false)}
	_, err := SelectVersionForRef(versions, slicePtr("ver_1"), "next")
	var verr *VersionError
	if !errors.As(err, &verr) || verr.Code != CodeNoPrerelease {
		t.Fatalf("无预发布应返回 no_prerelease，err=%v", err)
	}
}

func TestSelectVersionBuildMetadataStrict(t *testing.T) {
	// P0-04：精确版必须按完整规范化标识（含 build metadata）匹配，不回退优先级。
	versions := []model.WorkVersion{
		mkVersion("ver_first", "1.0.0+first", false),
		mkVersion("ver_second", "1.0.0+second", false),
	}
	for selector, wantID := range map[string]string{
		"1.0.0+first":  "ver_first",
		"v1.0.0+first": "ver_first",
		"1.0.0+second": "ver_second",
	} {
		got, err := SelectVersionForRef(versions, nil, selector)
		if err != nil || got.ID != wantID {
			t.Fatalf("SelectVersionForRef(%q) = %v, %v; want %s", selector, got, err, wantID)
		}
	}
	// 无 build 输入在多义时 404，不得命中任意一个 build 变体。
	if _, err := SelectVersionForRef(versions, nil, "1.0.0"); err == nil {
		t.Fatalf("无 build 输入不应命中 1.0.0+first/+second")
	} else {
		var verr *VersionError
		if !errors.As(err, &verr) || verr.Code != CodeVersionNotFound {
			t.Fatalf("应返回 version_not_found：%v", err)
		}
	}
	// 非法/不存在标识仍是 version_not_found。
	for _, selector := range []string{"1.0.0+build.5", "9.9.9", "version"} {
		if _, err := SelectVersionForRef(versions, nil, selector); err == nil {
			t.Fatalf("SelectVersionForRef(%q) 应返回 version_not_found", selector)
		}
	}
}

func TestDistTags(t *testing.T) {
	versions := []model.WorkVersion{
		mkVersion("ver_1", "1.2.0", false),
		mkVersion("ver_2", "1.3.0-rc.1", true),
		mkVersion("ver_3", "1.3.0-rc.2", true),
	}
	latest, next := DistTags(&versions[0], versions)
	if latest == nil || *latest != "1.2.0" {
		t.Fatalf("latest = %v", latest)
	}
	if next == nil || *next != "1.3.0-rc.2" {
		t.Fatalf("next = %v", next)
	}
	// 没有默认正式版：latest 为 null；没有预发布：next 为 null。
	latest, next = DistTags(nil, versions[:1])
	if latest != nil || next != nil {
		t.Fatalf("latest/next 应为 nil，got %v/%v", latest, next)
	}
	// 指针异常指向预发布时 latest 仍为 null（不静默采用）。
	latest, _ = DistTags(&versions[1], versions)
	if latest != nil {
		t.Fatalf("默认指针指向预发布时 latest 应为 nil")
	}
}

func TestSortPublishedVersions(t *testing.T) {
	now := time.Now()
	later := now.Add(time.Hour)
	versions := []model.WorkVersion{
		{ID: "ver_old", Semver: "1.9.0", PublishedAt: &now},
		{ID: "ver_new", Semver: "1.10.0", PublishedAt: &now},
		{ID: "ver_rc", Semver: "1.2.0-rc.1", PublishedAt: &now},
		{ID: "ver_tie_a", Semver: "1.2.0", PublishedAt: &now},
		{ID: "ver_tie_b", Semver: "1.2.0", PublishedAt: &later},
		{ID: "ver_bad", Semver: "not-semver"},
	}
	SortPublishedVersions(versions)
	want := []string{"ver_new", "ver_old", "ver_tie_b", "ver_tie_a", "ver_rc", "ver_bad"}
	for i, id := range want {
		if versions[i].ID != id {
			got := make([]string, 0, len(versions))
			for _, v := range versions {
				got = append(got, v.ID)
			}
			t.Fatalf("排序 = %v, want %v", got, want)
		}
	}
}

// ---------- Service（注入内存 Repository） ----------

type fakeRepo struct {
	users    map[string]*model.User
	works    []*model.Work
	versions map[string][]model.WorkVersion
	aliases  []Alias
}

func (f *fakeRepo) UserByUsername(_ context.Context, username string) (*model.User, error) {
	if u, ok := f.users[strings.ToLower(username)]; ok {
		return u, nil
	}
	return nil, db.ErrNotFound
}

func (f *fakeRepo) WorkByOwnerSlug(_ context.Context, ownerID, slug string) (*model.Work, error) {
	for _, w := range f.works {
		if w.OwnerID == ownerID && w.Slug != nil && strings.EqualFold(*w.Slug, slug) {
			return w, nil
		}
	}
	return nil, db.ErrNotFound
}

func (f *fakeRepo) PublishedVersions(_ context.Context, workID string) ([]model.WorkVersion, error) {
	versions := append([]model.WorkVersion(nil), f.versions[workID]...)
	SortPublishedVersions(versions)
	return versions, nil
}

func (f *fakeRepo) UnexpiredAliasByOwnerSlug(_ context.Context, ownerID, slug string) (*Alias, error) {
	for i := range f.aliases {
		a := &f.aliases[i]
		if strings.EqualFold(a.OldSlug, slug) {
			// fake 只存单 owner 别名，owner 作用域由调用方保证。
			return a, nil
		}
	}
	return nil, db.ErrNotFound
}

func (f *fakeRepo) SlugsByOwner(_ context.Context, ownerID string) ([]string, error) {
	var out []string
	for _, w := range f.works {
		if w.OwnerID == ownerID && w.Slug != nil && *w.Slug != "" {
			out = append(out, *w.Slug)
		}
	}
	return out, nil
}

func (f *fakeRepo) UnexpiredAliasSlugsByOwner(_ context.Context, _ string) ([]string, error) {
	out := make([]string, 0, len(f.aliases))
	for _, a := range f.aliases {
		out = append(out, a.OldSlug)
	}
	return out, nil
}

func newFixture() (*Service, *fakeRepo) {
	repo := &fakeRepo{
		users: map[string]*model.User{
			"linjian": {ID: "usr_owner", Username: "linjian", DisplayName: "林见"},
		},
		works: []*model.Work{{
			ID: "wk_1", OwnerID: "usr_owner", Title: "周报速写", Slug: slicePtr("weekly-notes"),
			Visibility: "public", ModerationState: "clear",
			DefaultVersionID: slicePtr("ver_1"), LatestVersionID: slicePtr("ver_2"),
		}},
		versions: map[string][]model.WorkVersion{
			"wk_1": {
				mkVersion("ver_1", "1.2.0", false),
				mkVersion("ver_2", "1.3.0-rc.1", true),
			},
		},
		aliases: []Alias{{
			OldSlug: "old-name", WorkID: "wk_1", CanonicalSlug: "weekly-notes", CanonicalOwner: "linjian",
		}},
	}
	return NewWithRepository(repo), repo
}

func TestPackageByName(t *testing.T) {
	svc, _ := newFixture()
	pack, err := svc.PackageByName(context.Background(), "LinJian", "Weekly-Notes")
	if err != nil {
		t.Fatalf("PackageByName error: %v", err)
	}
	if pack.Owner.Username != "linjian" || pack.CanonicalSlug != "weekly-notes" {
		t.Fatalf("canonical = %+v/%s", pack.Owner, pack.CanonicalSlug)
	}
	if len(pack.Versions) != 2 || pack.Versions[0].ID != "ver_2" {
		t.Fatalf("versions 应按 SemVer 降序：%+v", pack.Versions)
	}
	if pack.DefaultVersion == nil || pack.DefaultVersion.ID != "ver_1" {
		t.Fatalf("DefaultVersion = %+v", pack.DefaultVersion)
	}
	if pack.LatestVersion == nil || pack.LatestVersion.ID != "ver_2" {
		t.Fatalf("LatestVersion = %+v", pack.LatestVersion)
	}
	latestTag, nextTag := DistTags(pack.DefaultVersion, pack.Versions)
	if latestTag == nil || *latestTag != "1.2.0" || nextTag == nil || *nextTag != "1.3.0-rc.1" {
		t.Fatalf("distTags = %v/%v", latestTag, nextTag)
	}
}

func TestPackageByNameErrorsAndAlias(t *testing.T) {
	svc, _ := newFixture()
	if _, err := svc.PackageByName(context.Background(), "nobody", "weekly-notes"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未知 owner 应 ErrNotFound，err=%v", err)
	}
	if _, err := svc.PackageByName(context.Background(), "linjian", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未知 slug 应 ErrNotFound，err=%v", err)
	}
	pack, err := svc.PackageByName(context.Background(), "linjian", "old-name")
	var redirect *Redirect
	if !errors.As(err, &redirect) || pack != nil {
		t.Fatalf("别名应返回 Redirect，got %v %v", pack, err)
	}
	if redirect.Owner != "linjian" || redirect.Slug != "weekly-notes" || redirect.Selector != "" {
		t.Fatalf("redirect = %+v", redirect)
	}
	if redirect.TargetPath() != "/api/packages/linjian/weekly-notes" {
		t.Fatalf("TargetPath = %q", redirect.TargetPath())
	}
}

func TestResolve(t *testing.T) {
	svc, _ := newFixture()
	ctx := context.Background()
	if res, err := svc.Resolve(ctx, "linjian", "weekly-notes", "latest"); err != nil || res.Version.ID != "ver_1" {
		t.Fatalf("latest resolve = %+v, %v", res, err)
	}
	if res, err := svc.Resolve(ctx, "linjian", "weekly-notes", "next"); err != nil || res.Version.ID != "ver_2" {
		t.Fatalf("next resolve = %+v, %v", res, err)
	}
	if res, err := svc.Resolve(ctx, "linjian", "weekly-notes", "v1.2.0"); err != nil || res.Version.ID != "ver_1" {
		t.Fatalf("exact resolve = %+v, %v", res, err)
	}
	_, err := svc.Resolve(ctx, "linjian", "weekly-notes", "9.9.9")
	var verr *VersionError
	if !errors.As(err, &verr) || verr.Code != CodeVersionNotFound {
		t.Fatalf("不存在版本应 version_not_found，err=%v", err)
	}
	var redirect *Redirect
	if _, err = svc.Resolve(ctx, "linjian", "old-name", "next"); !errors.As(err, &redirect) || redirect.Selector != "next" {
		t.Fatalf("别名解析应保留 selector，err=%v", err)
	}
	if got := redirect.TargetPath(); got != "/api/packages/linjian/weekly-notes/next" {
		t.Fatalf("TargetPath = %q", got)
	}
}

func TestAvailability(t *testing.T) {
	svc, _ := newFixture()
	ctx := context.Background()
	// 同 owner 重名。
	avail, err := svc.Availability(ctx, "linjian", "weekly-notes")
	if err != nil {
		t.Fatalf("Availability error: %v", err)
	}
	if avail.Available || !avail.Taken {
		t.Fatalf("重名应不可用：%+v", avail)
	}
	if len(avail.Suggestions) == 0 || avail.Suggestions[0] != "weekly-notes-2" {
		t.Fatalf("建议 = %v", avail.Suggestions)
	}
	// 旧包名占用。
	avail, err = svc.Availability(ctx, "linjian", "old-name")
	if err != nil || avail.Available || !avail.Taken {
		t.Fatalf("旧包名应不可用：%+v %v", avail, err)
	}
	// 保留名。
	avail, err = svc.Availability(ctx, "linjian", "admin")
	if err != nil || avail.Available || !avail.Reserved {
		t.Fatalf("保留名应不可用：%+v %v", avail, err)
	}
	// 中文标题自动生成。
	avail, err = svc.Availability(ctx, "linjian", "周报速写 2")
	if err != nil {
		t.Fatalf("Availability error: %v", err)
	}
	if !avail.Generated || !avail.Available || avail.Slug != "zhou-bao-su-xie-2" {
		t.Fatalf("中文标题应生成 slug：%+v", avail)
	}
	// 无法映射的输入返回 packageid 错误。
	if _, err := svc.Availability(ctx, "linjian", "🎉"); packageid.CodeOf(err) == "" {
		t.Fatalf("无法映射的输入应返回 packageid 错误，err=%v", err)
	}
	if _, err := svc.Availability(ctx, "nobody", "weekly-notes"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未知 owner 应 ErrNotFound，err=%v", err)
	}
}

func TestAvailabilityReason(t *testing.T) {
	svc, _ := newFixture()
	avail, err := svc.Availability(context.Background(), "linjian", "brand-new")
	if err != nil {
		t.Fatalf("Availability error: %v", err)
	}
	if !avail.Available || avail.Reason != "slug 可用" {
		t.Fatalf("可用原因 = %+v", avail)
	}
}

// tombstoneFakeRepo 演示可选墓碑 Repository 扩展（0010 后 sqlRepository 实现）。
type tombstoneFakeRepo struct {
	*fakeRepo
	tombstones []Tombstone
}

func (f *tombstoneFakeRepo) TombstonesByOwner(_ context.Context, _ string) ([]Tombstone, error) {
	return f.tombstones, nil
}

func TestAvailabilityTombstone(t *testing.T) {
	_, base := newFixture()
	repo := &tombstoneFakeRepo{fakeRepo: base, tombstones: []Tombstone{
		{Slug: "deleted-name", ExpiresAt: time.Now().Add(30 * 24 * time.Hour)},
	}}
	svc := NewWithRepository(repo)
	avail, err := svc.Availability(context.Background(), "linjian", "deleted-name")
	if err != nil {
		t.Fatalf("Availability error: %v", err)
	}
	if avail.Available || !avail.Taken || !avail.Tombstone {
		t.Fatalf("墓碑期内 slug 应不可复用：%+v", avail)
	}
	if !strings.Contains(avail.Reason, "墓碑") {
		t.Fatalf("Reason 应说明墓碑期：%q", avail.Reason)
	}
	if len(avail.Suggestions) == 0 || avail.Suggestions[0] != "deleted-name-2" {
		t.Fatalf("应给可用候选：%v", avail.Suggestions)
	}
	// 未在墓碑列表中的 slug 不受影响。
	avail, err = svc.Availability(context.Background(), "linjian", "fresh-name")
	if err != nil || !avail.Available || avail.Tombstone {
		t.Fatalf("普通新 slug 应可用：%+v %v", avail, err)
	}
}

func TestPackageNameTTLConstants(t *testing.T) {
	// P1-09：别名重定向与删除墓碑统一 90 天；writer 侧需使用同一时长。
	if AliasTTL != 90*24*time.Hour || TombstoneTTL != 90*24*time.Hour {
		t.Fatalf("TTL 必须统一 90 天：alias=%v tombstone=%v", AliasTTL, TombstoneTTL)
	}
}
