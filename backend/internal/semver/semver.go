// Package semver 实现 SemVer 2.0 版本的解析、规范化与优先级比较。
//
// 设计依据：docs/publish-model-redesign.md §3.3.5（默认版本与预发布版本）。
// 包内只依赖标准库，供发布/安装/版本列表等纯逻辑复用，不感知数据库与 HTTP。
//
// 关键规则：
//   - 解析接受前导 v/V（设计 §4.2 迁移正则同样接受 v/V），规范化后不带前导 v；
//   - 保留 build metadata 供展示与回显，但 build metadata 不参与优先级比较；
//   - 比较按 SemVer 2.0 优先级：主次修订号逐段数值比较，预发布标识逐段比较，
//     无预发布版本高于同版本号的预发布版本（1.2.0 > 1.2.0-rc.1）；
//   - 核心版本号按 uint64 解析，超出上限视为非法，避免溢出与静默截断。
package semver

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrInvalid 是解析、规范化失败的基错误；调用方可使用 errors.Is 判断。
var ErrInvalid = errors.New("semver: 版本号不合法")

// Version 是解析后的 SemVer 版本。
//
// Pre 与 Build 均为点分隔后的标识符列表：Pre 为空表示正式版；
// Build 为空表示没有 build metadata。两者都保留原始大小写。
type Version struct {
	Major uint64
	Minor uint64
	Patch uint64
	Pre   []string
	Build []string
}

// IsPrerelease 报告版本是否带预发布后缀（如 1.2.0-rc.1）。
func (v Version) IsPrerelease() bool { return len(v.Pre) > 0 }

// String 返回规范化形式：去掉前导 v，保留预发布后缀与 build metadata。
func (v Version) String() string {
	var b strings.Builder
	b.WriteString(strconv.FormatUint(v.Major, 10))
	b.WriteByte('.')
	b.WriteString(strconv.FormatUint(v.Minor, 10))
	b.WriteByte('.')
	b.WriteString(strconv.FormatUint(v.Patch, 10))
	if len(v.Pre) > 0 {
		b.WriteByte('-')
		b.WriteString(strings.Join(v.Pre, "."))
	}
	if len(v.Build) > 0 {
		b.WriteByte('+')
		b.WriteString(strings.Join(v.Build, "."))
	}
	return b.String()
}

// Equal 报告两个版本优先级是否相同（忽略 build metadata）。
func (v Version) Equal(other Version) bool { return Compare(v, other) == 0 }

// invalid 包装带上下文的非法版本错误，保持 errors.Is(err, ErrInvalid) 成立。
func invalid(raw, reason string) error {
	return fmt.Errorf("%w: %q %s", ErrInvalid, raw, reason)
}

// Parse 解析 SemVer 2.0 版本号，接受可选前导 v/V。
//
// 严格校验 SemVer 2.0 语法：必须是 major.minor.patch 三段数字；
// 核心版本号不得有前导零；预发布标识符不得为空、只允许 ASCII 字母数字与连字符，
// 纯数字标识符不得有前导零；build metadata 标识符规则相同但允许数字前导零。
func Parse(input string) (Version, error) {
	raw := input
	if input == "" {
		return Version{}, invalid(raw, "版本号为空")
	}
	s := input
	// 设计 §4.2 的历史数据正则接受 v/V 前缀；规范化时统一去掉。
	if s[0] == 'v' || s[0] == 'V' {
		s = s[1:]
	}
	if s == "" {
		return Version{}, invalid(raw, "缺少版本号主体")
	}

	// 先剥离 build metadata：'+' 之后到结尾都是 build 标识符，且不允许再出现 '+'。
	var build []string
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		buildPart := s[idx+1:]
		s = s[:idx]
		if buildPart == "" {
			return Version{}, invalid(raw, "build metadata 为空")
		}
		parsed, err := splitIdentifiers(buildPart, true)
		if err != nil {
			return Version{}, invalid(raw, "build metadata 不合法："+err.Error())
		}
		build = parsed
	}

	// 再剥离预发布后缀：核心版本号不含 '-'，因此第一个 '-' 即分隔符。
	var pre []string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		prePart := s[idx+1:]
		s = s[:idx]
		if prePart == "" {
			return Version{}, invalid(raw, "预发布后缀为空")
		}
		parsed, err := splitIdentifiers(prePart, false)
		if err != nil {
			return Version{}, invalid(raw, "预发布后缀不合法："+err.Error())
		}
		pre = parsed
	}

	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Version{}, invalid(raw, "核心版本号必须是 major.minor.patch 三段")
	}
	numbers := make([]uint64, 3)
	for i, part := range parts {
		n, err := parseCoreNumber(part)
		if err != nil {
			return Version{}, invalid(raw, fmt.Sprintf("第 %d 段版本号不合法：%s", i+1, err.Error()))
		}
		numbers[i] = n
	}
	return Version{Major: numbers[0], Minor: numbers[1], Patch: numbers[2], Pre: pre, Build: build}, nil
}

// parseCoreNumber 解析核心版本号的一段数字：禁止前导零，超出 uint64 上限报错。
func parseCoreNumber(s string) (uint64, error) {
	if s == "" {
		return 0, errors.New("为空")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, errors.New("不允许前导零")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("必须是十进制数字")
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, errors.New("超出 uint64 上限")
	}
	return n, nil
}

// splitIdentifiers 按 '.' 拆分并校验预发布/build 标识符。
// build=true 时是 build metadata：允许纯数字标识符带前导零；
// build=false 时是预发布标识符：纯数字标识符不允许前导零（SemVer 2.0 规则 9）。
func splitIdentifiers(s string, build bool) ([]string, error) {
	parts := strings.Split(s, ".")
	out := make([]string, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil, errors.New("存在空标识符")
		}
		for j := 0; j < len(part); j++ {
			c := part[j]
			if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' {
				continue
			}
			return nil, fmt.Errorf("标识符 %q 含非法字符", part)
		}
		if !build && isAllDigits(part) && len(part) > 1 && part[0] == '0' {
			return nil, fmt.Errorf("预发布数字标识符 %q 不允许前导零", part)
		}
		out[i] = part
	}
	return out, nil
}

// isAllDigits 报告 s 是否全部由 ASCII 数字组成且非空。
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Compare 按 SemVer 2.0 优先级比较两个版本，忽略 build metadata。
// 返回 -1（a 优先级更低）、0（同优先级）、1（a 优先级更高）。
func Compare(a, b Version) int {
	if c := compareUint(a.Major, b.Major); c != 0 {
		return c
	}
	if c := compareUint(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := compareUint(a.Patch, b.Patch); c != 0 {
		return c
	}
	return comparePrerelease(a.Pre, b.Pre)
}

func compareUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// comparePrerelease 比较预发布标识符列表：无预发布者优先级更高；
// 逐段比较时数字标识符按数值比较且低于非数字标识符；
// 前缀完全相同时，标识符更多者优先级更高（SemVer 2.0 规则 11.4.4）。
func comparePrerelease(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := compareIdentifier(a[i], b[i]); c != 0 {
			return c
		}
	}
	return compareInt(len(a), len(b))
}

func compareIdentifier(a, b string) int {
	aNum := isAllDigits(a)
	bNum := isAllDigits(b)
	switch {
	case aNum && bNum:
		return compareNumericIdentifier(a, b)
	case aNum:
		return -1
	case bNum:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

// compareNumericIdentifier 按数值比较数字标识符。
// 逐位去前导零后先比长度再比字典序，避免大整数溢出（SemVer 未限制位数）。
func compareNumericIdentifier(a, b string) int {
	trimmedA := strings.TrimLeft(a, "0")
	trimmedB := strings.TrimLeft(b, "0")
	if trimmedA == "" {
		trimmedA = "0"
	}
	if trimmedB == "" {
		trimmedB = "0"
	}
	if len(trimmedA) != len(trimmedB) {
		return compareInt(len(trimmedA), len(trimmedB))
	}
	return strings.Compare(trimmedA, trimmedB)
}

// Normalize 返回规范化版本号：去掉前导 v/V，保留预发布后缀与 build metadata。
// 版本号非法时返回包装了 ErrInvalid 的错误。
func Normalize(input string) (string, error) {
	v, err := Parse(input)
	if err != nil {
		return "", err
	}
	return v.String(), nil
}

// CompareStrings 解析并比较两个版本号字符串，规则同 Compare。
func CompareStrings(a, b string) (int, error) {
	av, err := Parse(a)
	if err != nil {
		return 0, err
	}
	bv, err := Parse(b)
	if err != nil {
		return 0, err
	}
	return Compare(av, bv), nil
}

// Ref 是排序输入：版本号字符串、发布时间与 ID。
// 排序规则对应设计 §3.3.5：SemVer 优先级降序，同优先级按 published_at 降序、
// id 降序兜底，保证指针选择与列表排序确定且与上传/发布时间无关。
type Ref struct {
	Version     string
	PublishedAt *time.Time
	ID          string
}

// LessRef 报告 a 是否应排在 b 之前（优先级更高）。
//
// 版本号无法解析的 Ref 排在有效版本之后；若两者都非法，仍按 published_at/id
// 兜底排序，保证结果确定。调用方若需要严格的数据校验，应先用 Parse 校验。
func LessRef(a, b Ref) bool {
	av, aErr := Parse(a.Version)
	bv, bErr := Parse(b.Version)
	switch {
	case aErr != nil && bErr != nil:
		// 都非法，落到 published_at/id 兜底。
	case aErr != nil:
		return false
	case bErr != nil:
		return true
	default:
		if c := Compare(av, bv); c != 0 {
			return c > 0
		}
	}
	return lessTieBreak(a, b)
}

// lessTieBreak 按同优先级的兜底规则排序：published_at 降序（空值排后），再 id 降序。
func lessTieBreak(a, b Ref) bool {
	switch {
	case a.PublishedAt == nil && b.PublishedAt == nil:
		return a.ID > b.ID
	case a.PublishedAt == nil:
		return false
	case b.PublishedAt == nil:
		return true
	case !a.PublishedAt.Equal(*b.PublishedAt):
		return a.PublishedAt.After(*b.PublishedAt)
	default:
		return a.ID > b.ID
	}
}

// SortRefs 按 LessRef 原地稳定排序。
func SortRefs(refs []Ref) {
	sort.SliceStable(refs, func(i, j int) bool { return LessRef(refs[i], refs[j]) })
}

// CanonicalExact 返回用于“精确版本”比较的完整规范化标识：仅去除一个明确前导
// v/V（与 Parse 规则一致），保留 prerelease 与 build metadata。非法返回 false。
//
// 用途（P0-04）：`1.0.0+first` 与 `1.0.0+second` 是不同制品，精确解析必须按
// 完整字符串匹配；不得按 SemVer 优先级回退或忽略 build metadata。标签
// latest/next 仍按优先级选择，不经过本函数。
func CanonicalExact(input string) (string, bool) {
	v, err := Parse(strings.TrimSpace(input))
	if err != nil {
		return "", false
	}
	return v.String(), true
}

// ExactEqual 报告两个版本标识的完整规范化形式是否完全相等（含 build metadata）。
func ExactEqual(a, b string) bool {
	ca, ok := CanonicalExact(a)
	if !ok {
		return false
	}
	cb, ok := CanonicalExact(b)
	if !ok {
		return false
	}
	return ca == cb
}
