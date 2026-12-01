package packageid_test

import (
	"strings"
	"testing"

	"yaji/internal/packageid"
)

func TestSlugFromTitle(t *testing.T) {
	tests := []struct {
		name  string
		title string
		want  string
	}{
		// 验收词：中文标题 → 离线拼音 slug
		{"中文周报", "周报速写", "zhou-bao-su-xie"},
		{"中文城市", "城市索引", "cheng-shi-suo-yin"},
		{"混合AI", "AI 周报", "ai-zhou-bao"},
		{"混合无空格", "AI周报", "ai-zhou-bao"},
		{"全角混排", "ＡＩ 周报", "ai-zhou-bao"},
		// 多音字按词典默认读音（§0.2：多音字取词典默认读音）
		{"多音字重庆", "重庆", "zhong-qing"},
		{"多音字银行", "银行", "yin-xing"},
		{"多音字长大", "长大", "zhang-da"},
		// ü 统一写作 v
		{"u-umlaut", "女绿", "nv-lv"},
		{"旅行", "旅行", "lv-xing"},
		{"策略", "策略", "ce-lve"},
		// ASCII 与标点
		{"英文标题", "Weekly Notes", "weekly-notes"},
		{"英文感叹号", "Hello, World!", "hello-world"},
		{"大写归一", "MY  PACKAGE", "my-package"},
		{"符号分隔", "C++ 指南", "c-zhi-nan"},
		{"重复分隔符", "a -- b", "a-b"},
		{"数字保留", "Version 2 Notes", "version-2-notes"},
		{"下划线与点", "my_tool.v2", "my-tool-v2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := packageid.SlugFromTitle(tt.title)
			if err != nil {
				t.Fatalf("SlugFromTitle(%q) error: %v", tt.title, err)
			}
			if got != tt.want {
				t.Fatalf("SlugFromTitle(%q) = %q, want %q", tt.title, got, tt.want)
			}
		})
	}
}

func TestSlugFromTitleTruncatesAtWordBoundary(t *testing.T) {
	title := "one-two-three-four-five-six-seven-eight-nine-ten-eleven-twelve-thirteen"
	want := "one-two-three-four-five-six-seven-eight-nine-ten-eleven-twelve" // 62 字符，在 -thirteen 前截断
	got, err := packageid.SlugFromTitle(title)
	if err != nil {
		t.Fatalf("SlugFromTitle error: %v", err)
	}
	if got != want {
		t.Fatalf("got %q (len=%d), want %q (len=%d)", got, len(got), want, len(want))
	}
	if len(got) > packageid.MaxSlugLength {
		t.Fatalf("slug 超过 %d 字符：%d", packageid.MaxSlugLength, len(got))
	}
}

func TestSlugFromTitleLongSingleWord(t *testing.T) {
	got, err := packageid.SlugFromTitle(strings.Repeat("a", 100))
	if err != nil {
		t.Fatalf("SlugFromTitle error: %v", err)
	}
	if len(got) != packageid.MaxSlugLength {
		t.Fatalf("单长词应硬截断为 %d 字符，got %d", packageid.MaxSlugLength, len(got))
	}
}

func TestSlugFromTitleErrors(t *testing.T) {
	tests := []struct {
		name  string
		title string
		code  packageid.ErrorCode
	}{
		{"空标题", "   ", packageid.CodeEmptyTitle},
		{"emoji", "🎉🎉", packageid.CodeUnmappableTitle},
		{"纯标点", "---!!!", packageid.CodeUnmappableTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := packageid.SlugFromTitle(tt.title)
			if err == nil {
				t.Fatalf("SlugFromTitle(%q) 应返回错误", tt.title)
			}
			if code := packageid.CodeOf(err); code != tt.code {
				t.Fatalf("错误分类 = %q, want %q（err=%v）", code, tt.code, err)
			}
		})
	}
}

func TestFallbackSlug(t *testing.T) {
	a := packageid.FallbackSlug("作品标题")
	b := packageid.FallbackSlug("作品标题")
	if a != b {
		t.Fatalf("FallbackSlug 应确定性：%q != %q", a, b)
	}
	if !packageid.IsValidSlug(a) {
		t.Fatalf("FallbackSlug 返回非法 slug：%q", a)
	}
	if packageid.FallbackSlug("另一个") == a {
		t.Fatalf("不同 seed 应生成不同兜底 slug")
	}
}

func TestNormalizeSlug(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr packageid.ErrorCode
	}{
		{"小写归一", "  My-Package  ", "my-package", ""},
		{"全角归一", "ＡＢＣ－１２３", "abc-123", ""},
		{"合法下划线", "a_b", "a_b", ""},
		{"空", " ", "", packageid.CodeEmptyInput},
		{"中文", "周报", "", packageid.CodeInvalidSlug},
		{"首字符分隔符", "-abc", "", packageid.CodeInvalidSlug},
		{"空格", "my package", "", packageid.CodeInvalidSlug},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := packageid.NormalizeSlug(tt.raw)
			if tt.wantErr != "" {
				if err == nil || packageid.CodeOf(err) != tt.wantErr {
					t.Fatalf("NormalizeSlug(%q) err = %v, want code %q", tt.raw, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeSlug(%q) error: %v", tt.raw, err)
			}
			if got != tt.want {
				t.Fatalf("NormalizeSlug(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestOwnerValidationAndReserved(t *testing.T) {
	if _, err := packageid.NormalizeOwner("LinJian"); err != nil {
		t.Fatalf("NormalizeOwner 大小写归一失败: %v", err)
	}
	for _, bad := range []string{"", "ab", "lin jian", "-abc", "a" + strings.Repeat("b", 40)} {
		if _, err := packageid.NormalizeOwner(bad); err == nil {
			t.Fatalf("NormalizeOwner(%q) 应返回错误", bad)
		}
	}
	for _, scope := range []string{"yaji", "admin", "system", "official", "YAJI"} {
		if !packageid.IsReservedScope(scope) {
			t.Fatalf("IsReservedScope(%q) = false", scope)
		}
	}
	if packageid.IsReservedScope("linjian") {
		t.Fatalf("普通 owner 不应命中保留作用域")
	}
	if _, err := packageid.CheckOwnerAvailable("Yaji"); err == nil || packageid.CodeOf(err) != packageid.CodeReservedScope {
		t.Fatalf("CheckOwnerAvailable(@yaji) 应返回 reserved_scope，err=%v", err)
	}
	owner, err := packageid.CheckOwnerAvailable("LinJian")
	if err != nil || owner != "linjian" {
		t.Fatalf("CheckOwnerAvailable 失败：owner=%q err=%v", owner, err)
	}
	if len(packageid.ReservedScopes()) != 4 {
		t.Fatalf("保留作用域应为 4 个，got %v", packageid.ReservedScopes())
	}
}

func TestReservedSlugs(t *testing.T) {
	if !packageid.IsReservedSlug("Admin") {
		t.Fatalf("Admin 应为保留名")
	}
	if packageid.IsReservedSlug("my-notes") {
		t.Fatalf("普通 slug 不应命中保留名")
	}
	// 返回副本，调用方修改不影响内置表。
	list := packageid.ReservedSlugs()
	if len(list) == 0 {
		t.Fatalf("保留名列表不应为空")
	}
	list[0] = "mutated"
	if packageid.IsReservedSlug("mutated") {
		t.Fatalf("ReservedSlugs 应返回副本")
	}
}

func TestDeduplicate(t *testing.T) {
	tests := []struct {
		name      string
		base      string
		taken     []string
		want      string
		wantNum   int
		wantHash  bool
		wantTrunc bool
	}{
		{name: "无冲突", base: "weekly-notes", want: "weekly-notes"},
		{name: "大小写不敏感", base: "weekly-notes", taken: []string{"WEEKLY-NOTES"}, want: "weekly-notes-2", wantNum: 2},
		{name: "连续占用", base: "notes", taken: []string{"notes", "notes-2"}, want: "notes-3", wantNum: 3},
		{name: "保留名", base: "admin", want: "admin-2", wantNum: 2},
		{name: "空占用忽略", base: "notes", taken: []string{"", "  "}, want: "notes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := packageid.Deduplicate(tt.base, packageid.DedupOptions{Taken: tt.taken})
			if err != nil {
				t.Fatalf("Deduplicate error: %v", err)
			}
			if got.Slug != tt.want {
				t.Fatalf("Slug = %q, want %q", got.Slug, tt.want)
			}
			if got.NumericSuffix != tt.wantNum {
				t.Fatalf("NumericSuffix = %d, want %d", got.NumericSuffix, tt.wantNum)
			}
			if (got.ShortHash != "") != tt.wantHash {
				t.Fatalf("ShortHash = %q", got.ShortHash)
			}
		})
	}
}

func TestDeduplicateTruncatesAndSuffixes(t *testing.T) {
	base := "one-two-three-four-five-six-seven-eight-nine-ten-eleven-twelve-thirteen"
	taken := []string{"one-two-three-four-five-six-seven-eight-nine-ten-eleven-twelve"}
	got, err := packageid.Deduplicate(base, packageid.DedupOptions{Taken: taken})
	if err != nil {
		t.Fatalf("Deduplicate error: %v", err)
	}
	want := "one-two-three-four-five-six-seven-eight-nine-ten-eleven-twelve-2"
	if got.Slug != want {
		t.Fatalf("Slug = %q, want %q", got.Slug, want)
	}
	if len(got.Slug) > packageid.MaxSlugLength {
		t.Fatalf("slug 超长：%d", len(got.Slug))
	}
	if !got.Truncated {
		t.Fatalf("Truncated 应为 true")
	}
}

func TestDeduplicateShortHashFallback(t *testing.T) {
	base := "weekly-notes"
	taken := []string{base, base + "-2"}
	got, err := packageid.Deduplicate(base, packageid.DedupOptions{Taken: taken, SuffixLimit: 2})
	if err != nil {
		t.Fatalf("Deduplicate error: %v", err)
	}
	wantHash := packageid.ShortHash(base + "#0")
	if got.ShortHash != wantHash {
		t.Fatalf("ShortHash = %q, want %q", got.ShortHash, wantHash)
	}
	if !strings.HasSuffix(got.Slug, "-"+wantHash) {
		t.Fatalf("Slug = %q, 应以 -%s 结尾", got.Slug, wantHash)
	}
	if !packageid.IsValidSlug(got.Slug) {
		t.Fatalf("Slug 非法：%q", got.Slug)
	}
	if got.NumericSuffix != 0 {
		t.Fatalf("NumericSuffix = %d, want 0", got.NumericSuffix)
	}
}

func TestDeduplicateErrors(t *testing.T) {
	if _, err := packageid.Deduplicate("周报", packageid.DedupOptions{}); err == nil {
		t.Fatalf("非法 base 应报错")
	}
	// 数字后缀与 16 个哈希盐都被占用时应报 dedup_exhausted。
	base := "busy-name"
	taken := []string{base}
	for n := 2; n <= 2; n++ {
		taken = append(taken, base+"-2")
	}
	for salt := 0; salt < 16; salt++ {
		taken = append(taken, base+"-"+packageid.ShortHash(base+"#"+itoa(salt)))
	}
	_, err := packageid.Deduplicate(base, packageid.DedupOptions{Taken: taken, SuffixLimit: 2})
	if err == nil || packageid.CodeOf(err) != packageid.CodeDedupExhausted {
		t.Fatalf("应返回 dedup_exhausted，err=%v", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestSuggestAndAvailability(t *testing.T) {
	opts := packageid.DedupOptions{Taken: []string{"zhou-bao-su-xie", "zhou-bao-su-xie-2"}}
	suggestions, err := packageid.SuggestNames("周报速写", opts, 2)
	if err != nil {
		t.Fatalf("SuggestNames error: %v", err)
	}
	want := []string{"zhou-bao-su-xie-3", "zhou-bao-su-xie-4"}
	if len(suggestions) != 2 || suggestions[0] != want[0] || suggestions[1] != want[1] {
		t.Fatalf("SuggestNames = %v, want %v", suggestions, want)
	}

	avail, err := packageid.CheckAvailability("周报速写", packageid.DedupOptions{})
	if err != nil {
		t.Fatalf("CheckAvailability error: %v", err)
	}
	if !avail.Generated || avail.Slug != "zhou-bao-su-xie" || !avail.Available {
		t.Fatalf("CheckAvailability = %+v", avail)
	}

	avail, err = packageid.CheckAvailability("Admin", packageid.DedupOptions{})
	if err != nil {
		t.Fatalf("CheckAvailability error: %v", err)
	}
	if !avail.Reserved || avail.Available || avail.Slug != "admin" {
		t.Fatalf("保留名可用性结果错误：%+v", avail)
	}
	if len(avail.Suggestions) == 0 || avail.Suggestions[0] != "admin-2" {
		t.Fatalf("保留名应给出可用建议，got %v", avail.Suggestions)
	}

	avail, err = packageid.CheckAvailability("My Notes", packageid.DedupOptions{})
	if err != nil || !avail.Generated || avail.Slug != "my-notes" {
		t.Fatalf("非 slug 输入应由标题生成：%+v err=%v", avail, err)
	}

	if _, err := packageid.CheckAvailability("🎉", packageid.DedupOptions{}); err == nil {
		t.Fatalf("无法转写且非法 slug 的输入应报错")
	}
}
