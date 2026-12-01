package packageid_test

import (
	"testing"
	"time"

	"yaji/internal/packageid"
)

func ts(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestResolveName(t *testing.T) {
	now := ts("2026-12-01")
	tests := []struct {
		name          string
		query         packageid.NameQuery
		wantState     packageid.NameState
		wantCanonical string
		wantRedirect  string
		wantWorkID    string
	}{
		{
			name:      "可用",
			query:     packageid.NameQuery{Slug: "New-Notes"},
			wantState: packageid.NameStateAvailable,
		},
		{
			name: "作品占用",
			query: packageid.NameQuery{Slug: "weekly-notes", Now: now, Names: []packageid.ExistingName{
				{Slug: "Weekly-Notes", Kind: packageid.NameKindWork, WorkID: "wk_1"},
			}},
			wantState:  packageid.NameStateTaken,
			wantWorkID: "wk_1",
		},
		{
			name: "别名重定向",
			query: packageid.NameQuery{Owner: "LinJian", Slug: "old-name", Now: now, Names: []packageid.ExistingName{
				{Slug: "old-name", Kind: packageid.NameKindAlias, CanonicalSlug: "New-Name", WorkID: "wk_2"},
			}},
			wantState:     packageid.NameStateAlias,
			wantCanonical: "new-name",
			wantRedirect:  "@linjian/new-name",
			wantWorkID:    "wk_2",
		},
		{
			name: "墓碑期内",
			query: packageid.NameQuery{Slug: "deleted-name", Now: now, Names: []packageid.ExistingName{
				{Slug: "deleted-name", Kind: packageid.NameKindTombstone, WorkID: "wk_3", ReleasableAfter: ts("2027-01-01")},
			}},
			wantState:  packageid.NameStateTombstone,
			wantWorkID: "wk_3",
		},
		{
			name: "墓碑已过期",
			query: packageid.NameQuery{Slug: "deleted-name", Now: now, Names: []packageid.ExistingName{
				{Slug: "deleted-name", Kind: packageid.NameKindTombstone, ReleasableAfter: ts("2026-11-01")},
			}},
			wantState: packageid.NameStateAvailable,
		},
		{
			name: "永久墓碑",
			query: packageid.NameQuery{Slug: "locked-name", Now: now, Names: []packageid.ExistingName{
				{Slug: "locked-name", Kind: packageid.NameKindTombstone},
			}},
			wantState: packageid.NameStateTombstone,
		},
		{
			name: "墓碑晚者为准",
			query: packageid.NameQuery{Slug: "multi", Now: now, Names: []packageid.ExistingName{
				{Slug: "multi", Kind: packageid.NameKindTombstone, ReleasableAfter: ts("2026-11-01")},
				{Slug: "multi", Kind: packageid.NameKindTombstone, ReleasableAfter: ts("2027-06-01")},
			}},
			wantState: packageid.NameStateTombstone,
		},
		{
			name: "忽略其他slug",
			query: packageid.NameQuery{Slug: "free", Now: now, Names: []packageid.ExistingName{
				{Slug: "other", Kind: packageid.NameKindWork, WorkID: "wk_9"},
			}},
			wantState: packageid.NameStateAvailable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := packageid.ResolveName(tt.query)
			if err != nil {
				t.Fatalf("ResolveName error: %v", err)
			}
			if got.State != tt.wantState {
				t.Fatalf("State = %q, want %q (reason=%s)", got.State, tt.wantState, got.Reason)
			}
			if got.CanonicalSlug != tt.wantCanonical {
				t.Fatalf("CanonicalSlug = %q, want %q", got.CanonicalSlug, tt.wantCanonical)
			}
			if got.RedirectRef != tt.wantRedirect {
				t.Fatalf("RedirectRef = %q, want %q", got.RedirectRef, tt.wantRedirect)
			}
			if got.WorkID != tt.wantWorkID {
				t.Fatalf("WorkID = %q, want %q", got.WorkID, tt.wantWorkID)
			}
			if got.Reason == "" {
				t.Fatalf("Reason 不应为空")
			}
		})
	}
}

func TestResolveNameTombstoneReleasableAfter(t *testing.T) {
	got, err := packageid.ResolveName(packageid.NameQuery{
		Slug: "gone",
		Now:  ts("2026-11-30"),
		Names: []packageid.ExistingName{
			{Slug: "gone", Kind: packageid.NameKindTombstone, ReleasableAfter: ts("2026-12-31")},
		},
	})
	if err != nil {
		t.Fatalf("ResolveName error: %v", err)
	}
	if got.ReleasableAfter == nil || !got.ReleasableAfter.Equal(ts("2026-12-31")) {
		t.Fatalf("ReleasableAfter = %v", got.ReleasableAfter)
	}
}

func TestResolveNameErrors(t *testing.T) {
	if _, err := packageid.ResolveName(packageid.NameQuery{Slug: "中文"}); err == nil {
		t.Fatalf("非法 slug 应报错")
	}
	if _, err := packageid.ResolveName(packageid.NameQuery{Owner: "x", Slug: "name"}); err == nil {
		t.Fatalf("非法 owner 应报错")
	}
	if _, err := packageid.ResolveName(packageid.NameQuery{
		Slug: "old",
		Names: []packageid.ExistingName{
			{Slug: "old", Kind: packageid.NameKindAlias, CanonicalSlug: "中文"},
		},
	}); err == nil {
		t.Fatalf("别名指向非法 slug 应报错")
	}
}

func TestNameKindValid(t *testing.T) {
	for _, kind := range []packageid.NameKind{
		packageid.NameKindWork, packageid.NameKindAlias, packageid.NameKindTombstone,
	} {
		if !kind.Valid() {
			t.Fatalf("%q 应为合法类型", kind)
		}
	}
	if packageid.NameKind("bogus").Valid() {
		t.Fatalf("未知类型应为非法")
	}
}
