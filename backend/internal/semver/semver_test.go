package semver

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestParseValid(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		major     uint64
		minor     uint64
		patch     uint64
		pre       []string
		build     []string
		normalize string
	}{
		{name: "三段基础", input: "1.2.3", major: 1, minor: 2, patch: 3, normalize: "1.2.3"},
		{name: "小写 v 前缀", input: "v1.2.3", major: 1, minor: 2, patch: 3, normalize: "1.2.3"},
		{name: "大写 V 前缀", input: "V1.2.3", major: 1, minor: 2, patch: 3, normalize: "1.2.3"},
		{name: "0.x", input: "0.9.0", major: 0, minor: 9, patch: 0, normalize: "0.9.0"},
		{name: "0.0.0", input: "0.0.0", normalize: "0.0.0"},
		{name: "多位修订号", input: "1.10.20", major: 1, minor: 10, patch: 20, normalize: "1.10.20"},
		{
			name: "预发布", input: "1.2.3-alpha.1", major: 1, minor: 2, patch: 3,
			pre: []string{"alpha", "1"}, normalize: "1.2.3-alpha.1",
		},
		{
			name: "v 前缀候选版", input: "v1.2.0-rc.1", major: 1, minor: 2, patch: 0,
			pre: []string{"rc", "1"}, normalize: "1.2.0-rc.1",
		},
		{
			name: "build metadata", input: "1.2.3+build.7", major: 1, minor: 2, patch: 3,
			build: []string{"build", "7"}, normalize: "1.2.3+build.7",
		},
		{
			name: "预发布加 build", input: "1.2.3-rc.1+build.007", major: 1, minor: 2, patch: 3,
			pre: []string{"rc", "1"}, build: []string{"build", "007"}, normalize: "1.2.3-rc.1+build.007",
		},
		{
			name: "字母数字预发布", input: "1.0.0-alpha1", major: 1,
			pre: []string{"alpha1"}, normalize: "1.0.0-alpha1",
		},
		{
			name: "连字符预发布", input: "1.0.0-alpha-beta", major: 1,
			pre: []string{"alpha-beta"}, normalize: "1.0.0-alpha-beta",
		},
		{
			name: "uint64 上限", input: "18446744073709551615.0.0",
			major: 18446744073709551615, normalize: "18446744073709551615.0.0",
		},
		{
			name: "预发布数字标识符可超 uint64（不影响核心解析）", input: "1.0.0-99999999999999999999999999",
			major: 1, pre: []string{"99999999999999999999999999"}, normalize: "1.0.0-99999999999999999999999999",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := Parse(tc.input)
			if err != nil {
				t.Fatalf("Parse(%q) 返回错误：%v", tc.input, err)
			}
			if v.Major != tc.major || v.Minor != tc.minor || v.Patch != tc.patch {
				t.Fatalf("Parse(%q) 核心版本 = %d.%d.%d，期望 %d.%d.%d",
					tc.input, v.Major, v.Minor, v.Patch, tc.major, tc.minor, tc.patch)
			}
			if !slices.Equal(v.Pre, tc.pre) {
				t.Fatalf("Parse(%q) 预发布 = %v，期望 %v", tc.input, v.Pre, tc.pre)
			}
			if !slices.Equal(v.Build, tc.build) {
				t.Fatalf("Parse(%q) build = %v，期望 %v", tc.input, v.Build, tc.build)
			}
			if got := v.String(); got != tc.normalize {
				t.Fatalf("Parse(%q).String() = %q，期望 %q", tc.input, got, tc.normalize)
			}
			normalized, err := Normalize(tc.input)
			if err != nil {
				t.Fatalf("Normalize(%q) 返回错误：%v", tc.input, err)
			}
			if normalized != tc.normalize {
				t.Fatalf("Normalize(%q) = %q，期望 %q", tc.input, normalized, tc.normalize)
			}
		})
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{name: "空字符串", input: ""},
		{name: "只有 v", input: "v"},
		{name: "两段", input: "1.2"},
		{name: "一段", input: "1"},
		{name: "四段", input: "1.2.3.4"},
		{name: "主版本前导零", input: "01.2.3"},
		{name: "次版本前导零", input: "1.02.3"},
		{name: "修订号前导零", input: "1.2.03"},
		{name: "预发布为空", input: "1.2.3-"},
		{name: "build 为空", input: "1.2.3+"},
		{name: "预发布空标识符", input: "1.2.3-alpha..1"},
		{name: "build 空标识符", input: "1.2.3+build..1"},
		{name: "预发布数字前导零", input: "1.2.3-01"},
		{name: "预发布下划线", input: "1.2.3-alpha_1"},
		{name: "build 下划线", input: "1.2.3+build_1"},
		{name: "预发布中文", input: "1.2.3-候选"},
		{name: "多个加号", input: "1.2.3+build+extra"},
		{name: "前导空格", input: " 1.2.3"},
		{name: "尾随空格", input: "1.2.3 "},
		{name: "换行", input: "1.2.3\n"},
		{name: "非数字主版本", input: "a.b.c"},
		{name: "核心版本超出 uint64", input: "18446744073709551616.0.0"},
		{name: "反向 v 后缀", input: "1.2.3v"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.input); err == nil {
				t.Fatalf("Parse(%q) 期望错误，实际通过", tc.input)
			} else if !errors.Is(err, ErrInvalid) {
				t.Fatalf("Parse(%q) 错误未包装 ErrInvalid：%v", tc.input, err)
			}
			if _, err := Normalize(tc.input); err == nil {
				t.Fatalf("Normalize(%q) 期望错误，实际通过", tc.input)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		name string
		a    string
		b    string
		want int
	}{
		{name: "主版本优先", a: "2.0.0", b: "1.9.9", want: 1},
		{name: "1.10.0 大于 1.9.0（不能按字符串排序）", a: "1.10.0", b: "1.9.0", want: 1},
		{name: "修订号 10 大于 9", a: "1.2.10", b: "1.2.9", want: 1},
		{name: "正式版高于同版本预发布", a: "1.2.0", b: "1.2.0-rc.1", want: 1},
		{name: "候选版低于正式版", a: "1.2.0-rc.1", b: "1.2.0", want: -1},
		{name: "build metadata 不参与比较", a: "1.2.3+aaa", b: "1.2.3+zzz", want: 0},
		{name: "v 前缀与无前缀同优先级", a: "v1.2.3", b: "1.2.3", want: 0},
		{name: "预发布前缀更短者更低", a: "1.0.0-alpha", b: "1.0.0-alpha.1", want: -1},
		{name: "数字标识符低于字母标识符", a: "1.0.0-1", b: "1.0.0-alpha", want: -1},
		{name: "数字标识符按数值比较", a: "1.0.0-beta.2", b: "1.0.0-beta.11", want: -1},
		{name: "rc 递增", a: "1.0.0-rc.1", b: "1.0.0-rc.2", want: -1},
		{name: "0.x 数字比较", a: "0.9.0", b: "0.10.0", want: -1},
		{name: "预发布相同忽略 build", a: "1.0.0-alpha+1", b: "1.0.0-alpha+2", want: 0},
		{name: "0.0.0 最小", a: "0.0.0", b: "0.0.1", want: -1},
		{name: "大数字不溢出", a: "18446744073709551615.0.0", b: "18446744073709551614.0.0", want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			av, err := Parse(tc.a)
			if err != nil {
				t.Fatalf("Parse(%q)：%v", tc.a, err)
			}
			bv, err := Parse(tc.b)
			if err != nil {
				t.Fatalf("Parse(%q)：%v", tc.b, err)
			}
			if got := Compare(av, bv); got != tc.want {
				t.Fatalf("Compare(%q, %q) = %d，期望 %d", tc.a, tc.b, got, tc.want)
			}
			if got := Compare(bv, av); got != -tc.want {
				t.Fatalf("Compare(%q, %q) = %d，期望 %d（反向）", tc.b, tc.a, got, -tc.want)
			}
			if got, err := CompareStrings(tc.a, tc.b); err != nil || got != tc.want {
				t.Fatalf("CompareStrings(%q, %q) = %d, %v，期望 %d, nil", tc.a, tc.b, got, err, tc.want)
			}
			if wantEqual := tc.want == 0; av.Equal(bv) != wantEqual {
				t.Fatalf("Equal(%q, %q) = %v，期望 %v", tc.a, tc.b, av.Equal(bv), wantEqual)
			}
		})
	}
	if _, err := CompareStrings("1.2.3", "bad"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("CompareStrings 对非法输入应返回 ErrInvalid，实际：%v", err)
	}
}

func TestIsPrerelease(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{input: "1.2.3", want: false},
		{input: "1.2.3+build.1", want: false},
		{input: "1.2.3-rc.1", want: true},
		{input: "1.2.0-alpha", want: true},
	}
	for _, tc := range cases {
		v, err := Parse(tc.input)
		if err != nil {
			t.Fatalf("Parse(%q)：%v", tc.input, err)
		}
		if got := v.IsPrerelease(); got != tc.want {
			t.Fatalf("Parse(%q).IsPrerelease() = %v，期望 %v", tc.input, got, tc.want)
		}
	}
}

func TestSortRefs(t *testing.T) {
	base := time.Date(2026, time.November, 30, 10, 0, 0, 0, time.UTC)
	later := base.Add(2 * time.Hour)
	earlier := base.Add(-time.Hour)

	refs := []Ref{
		{Version: "1.9.0", PublishedAt: &later, ID: "ver_019"},     // 晚发布但 SemVer 低于 1.10.0
		{Version: "1.10.0", PublishedAt: &earlier, ID: "ver_110"},  // 优先级高于 1.9.0
		{Version: "1.2.0-rc.1", PublishedAt: &later, ID: "ver_rc"}, // 低于 1.2.0
		{Version: "1.2.0", PublishedAt: &base, ID: "ver_120a"},
		{Version: "1.2.0", PublishedAt: &base, ID: "ver_120b"}, // 同优先级同时间，ID 降序 b 在前
		{Version: "2.0.0", PublishedAt: &earlier, ID: "ver_200"},
		{Version: "1.0.0", PublishedAt: nil, ID: "ver_nil"}, // 同优先级空发布时间排后
		{Version: "1.0.0", PublishedAt: &later, ID: "ver_time"},
		{Version: "not-a-version", PublishedAt: &later, ID: "ver_bad"}, // 非法版本排最后
	}
	SortRefs(refs)

	wantOrder := []string{
		"ver_200", "ver_110", "ver_019", "ver_120b", "ver_120a", "ver_rc",
		"ver_time", "ver_nil", "ver_bad",
	}
	for i, want := range wantOrder {
		if refs[i].ID != want {
			ids := make([]string, len(refs))
			for j := range refs {
				ids[j] = refs[j].ID
			}
			t.Fatalf("SortRefs 结果 = %v，期望 %v", ids, wantOrder)
		}
	}

	// LessRef 的方向语义：优先级更高者排在前。
	high := Ref{Version: "2.0.0", ID: "a"}
	low := Ref{Version: "1.0.0", ID: "b"}
	if !LessRef(high, low) {
		t.Fatal("LessRef(2.0.0, 1.0.0) 应为 true")
	}
	if LessRef(low, high) {
		t.Fatal("LessRef(1.0.0, 2.0.0) 应为 false")
	}
	timeRef := Ref{Version: "1.0.0", PublishedAt: &base, ID: "a"}
	noTimeRef := Ref{Version: "1.0.0", PublishedAt: nil, ID: "b"}
	if !LessRef(timeRef, noTimeRef) {
		t.Fatal("同优先级时有发布时间者应排前")
	}
}

func TestCanonicalExact(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"1.0.0+first", "1.0.0+first", true},
		{"v1.0.0+first", "1.0.0+first", true},
		{"V1.2.0-rc.1+build.5", "1.2.0-rc.1+build.5", true},
		{"1.0.0", "1.0.0", true},
		{" 1.0.0+First ", "1.0.0+First", true}, // build metadata 大小写保留（SemVer 标识符区分大小写）
		{"1.0", "", false},
		{"01.0.0", "", false},
		{"latest", "", false},
		{"", "", false},
	}
	for _, tt := range cases {
		got, ok := CanonicalExact(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Fatalf("CanonicalExact(%q) = %q,%v want %q,%v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
	if !ExactEqual("v1.0.0+first", "1.0.0+first") {
		t.Fatalf("v 前缀规范后应相等")
	}
	if ExactEqual("1.0.0+first", "1.0.0+second") || ExactEqual("1.0.0", "1.0.0+first") {
		t.Fatalf("build metadata 必须参与精确比较")
	}
}
