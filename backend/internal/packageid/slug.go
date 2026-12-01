package packageid

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const (
	// MaxSlugLength 是 slug 的最大长度（字符），与 artifact-registry §0.2 一致。
	MaxSlugLength = 64
	// MinOwnerLength / MaxOwnerLength 是 owner（username）长度约束。
	MinOwnerLength = 3
	MaxOwnerLength = 32
	// ShortHashLength 是去重兜底短哈希长度。
	ShortHashLength = 4

	defaultSuffixLimit = 99 // 数字后缀最多尝试到 -99
	defaultHashSalts   = 16 // 4 位短哈希最多尝试 16 个盐值
	minDedupMaxLength  = 8  // DedupOptions.MaxLength 的内部下限，避免后缀把 slug 挤空
)

var (
	slugRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	ownerRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)
	// slugLooseRe 只校验字符构成，不限长度；去重入口允许超长基准再按词边界截断。
	slugLooseRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
)

// foldWidth 把全角 ASCII（！-～）与全角空格折成半角，便于中文标题里混入的全角字母/数字参与识别。
func foldWidth(r rune) rune {
	switch {
	case r == '\u3000':
		return ' '
	case r >= '\uFF01' && r <= '\uFF5E':
		return r - 0xFEE0
	}
	return r
}

func isASCIILetterOrDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// ShortHash 返回 seed 的 4 位十六进制短哈希，用于重名兜底后缀。
func ShortHash(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])[:ShortHashLength]
}

// SlugFromTitle 由作品标题生成规范 slug。
//
// 规则（artifact-registry §0.2）：
//   - ASCII 字母/数字转小写并保留；空白、标点、其他非汉字字符作为分隔符；
//   - 汉字使用内置离线拼音词典的默认读音，去声调、小写，ü 统一写作 v；
//   - 混合文本保留 ASCII 部分，如 `AI 周报` → `ai-zhou-bao`；
//   - 分隔符统一为 `-`，超过 64 字符在词边界截断。
//
// 标题完全无法映射（纯 emoji、空标题等）时返回 *Error；调用方可使用
// FallbackSlug 生成带短哈希的兜底名字，再交给 Deduplicate 保证唯一。
func SlugFromTitle(title string) (string, error) {
	if strings.TrimSpace(title) == "" {
		return "", codeError(CodeEmptyTitle, "title", title, "标题为空，无法生成 slug")
	}
	var (
		tokens []string
		ascii  strings.Builder
	)
	flush := func() {
		if ascii.Len() > 0 {
			tokens = append(tokens, ascii.String())
			ascii.Reset()
		}
	}
	for _, raw := range title {
		r := foldWidth(raw)
		if isASCIILetterOrDigit(r) {
			ascii.WriteByte(byte(unicode.ToLower(r)))
			continue
		}
		// 汉字（以及词典覆盖的 CJK 符号）逐字转默认读音，每个音节单独成词。
		// 多音字取词典默认（首个）读音，不做词义消歧——与 §0.2 “多音字取词典默认读音”一致。
		if py, ok := pinyinDict[r]; ok && py != "" {
			flush()
			tokens = append(tokens, py)
			continue
		}
		// 其余字符（空白、标点、emoji、非汉字文字）一律作为分隔符丢弃。
		flush()
	}
	flush()
	if len(tokens) == 0 {
		return "", codeError(CodeUnmappableTitle, "title", title,
			"标题中没有可转写的 ASCII 字母、数字或汉字，请手动指定 slug")
	}
	slug := strings.Trim(truncateSlugWords(strings.Join(tokens, "-"), MaxSlugLength), "-._")
	if slug == "" {
		return "", codeError(CodeUnmappableTitle, "title", title, "标题转写后为空，请手动指定 slug")
	}
	return slug, nil
}

// FallbackSlug 在标题无法转写时生成确定性的兜底 slug（如 `package-1a2b`）。
// 它只保证格式与确定性，不保证唯一；调用方仍需 Deduplicate。
func FallbackSlug(seed string) string {
	s := ShortHash(strings.TrimSpace(seed))
	if s == "" {
		s = ShortHash("work")
	}
	return "package-" + s
}

// truncateSlugWords 在词边界（分隔符）截断 slug，避免把单个词截成半个音节。
// 若最近的词边界过于靠前（不足一半长度），退化为硬截断。
func truncateSlugWords(slug string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(slug) <= max {
		return slug
	}
	cut := slug[:max]
	if i := strings.LastIndexByte(cut, '-'); i > max/2 {
		cut = cut[:i]
	}
	cut = strings.TrimRight(cut, "-._")
	return cut
}

// normalizeSlugLoose 与 NormalizeSlug 相同，但不限制长度，供去重/可用性检查先截断后使用。
func normalizeSlugLoose(raw string) (string, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		b.WriteRune(foldWidth(r))
	}
	slug := strings.ToLower(b.String())
	if slug == "" {
		return "", codeError(CodeEmptyInput, "slug", raw, "slug 不能为空")
	}
	if !slugLooseRe.MatchString(slug) {
		return "", codeError(CodeInvalidSlug, "slug", slug,
			"slug 只能由 ASCII 小写字母、数字与 ._- 组成，首字符必须是字母或数字")
	}
	return slug, nil
}

// NormalizeSlug 规范化并校验 slug：去首尾空白、全角转半角、转小写。
// 合法字符为 ASCII 小写字母、数字与 `._-`，首字符必须是字母或数字。
func NormalizeSlug(raw string) (string, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		b.WriteRune(foldWidth(r))
	}
	slug := strings.ToLower(b.String())
	if slug == "" {
		return "", codeError(CodeEmptyInput, "slug", raw, "slug 不能为空")
	}
	if err := ValidateSlug(slug); err != nil {
		return "", err
	}
	return slug, nil
}

// ValidateSlug 校验已经是规范形式的 slug。
func ValidateSlug(slug string) error {
	if slug == "" {
		return codeError(CodeEmptyInput, "slug", slug, "slug 不能为空")
	}
	if !slugRe.MatchString(slug) {
		return codeError(CodeInvalidSlug, "slug", slug,
			"slug 只能由 ASCII 小写字母、数字与 ._- 组成，首字符必须是字母或数字，最长 64 字符（中文请先由标题生成）")
	}
	return nil
}

// IsValidSlug 判断 slug 是否合法（不做大小写归一）。
func IsValidSlug(slug string) bool { return slugRe.MatchString(slug) }

// NormalizeOwner 规范化并校验 owner（现有 username，大小写不敏感、存储小写）。
func NormalizeOwner(raw string) (string, error) {
	owner := strings.ToLower(strings.TrimSpace(raw))
	if owner == "" {
		return "", codeError(CodeEmptyInput, "owner", raw, "owner 不能为空")
	}
	if !ownerRe.MatchString(owner) {
		return "", codeError(CodeInvalidOwner, "owner", raw,
			"owner 只能是 3–32 位 ASCII 小写字母、数字与 ._-，首字符必须是字母或数字")
	}
	return owner, nil
}

// ValidateOwner 校验已经是规范形式的 owner。
func ValidateOwner(owner string) error {
	if owner == "" {
		return codeError(CodeEmptyInput, "owner", owner, "owner 不能为空")
	}
	if !ownerRe.MatchString(owner) {
		return codeError(CodeInvalidOwner, "owner", owner,
			"owner 只能是 3–32 位 ASCII 小写字母、数字与 ._-，首字符必须是字母或数字")
	}
	return nil
}

// IsValidOwner 判断 owner 是否合法（不做大小写归一）。
func IsValidOwner(owner string) bool { return ownerRe.MatchString(owner) }

// CheckOwnerAvailable 校验 owner 可用于发布：语法合法且不是平台保留作用域。
// 返回规范化后的 owner。
func CheckOwnerAvailable(raw string) (string, error) {
	owner, err := NormalizeOwner(raw)
	if err != nil {
		return "", err
	}
	if IsReservedScope(owner) {
		return "", codeError(CodeReservedScope, "owner", raw,
			"@"+owner+" 是平台保留作用域，不分配给用户包")
	}
	return owner, nil
}

// DedupOptions 是重名去重与可用性检查的调用方输入。
type DedupOptions struct {
	// Taken 是同一 owner 下已被占用的 slug（现有作品、别名、墓碑），大小写不敏感。
	// 不同 owner 之间互不影响，调用方只需传入当前 owner 的名字集合。
	Taken []string
	// Reserved 是平台额外保留的 slug（内置保留名之外，如运营配置）。大小写不敏感。
	Reserved []string
	// MaxLength 可收紧 slug 长度上限（测试或特殊场景用），默认且最大为 MaxSlugLength。
	MaxLength int
	// SuffixLimit 数字后缀尝试上限，默认 99（即尝试 -2…-99）。
	SuffixLimit int
}

func (o DedupOptions) maxLength() int {
	if o.MaxLength <= 0 || o.MaxLength > MaxSlugLength {
		return MaxSlugLength
	}
	if o.MaxLength < minDedupMaxLength {
		return minDedupMaxLength
	}
	return o.MaxLength
}

func (o DedupOptions) suffixLimit() int {
	if o.SuffixLimit <= 0 {
		return defaultSuffixLimit
	}
	return o.SuffixLimit
}

// takenSet 构造大小写不敏感的名字集合：内置保留名 + 调用方保留名 + 已占用名。
func (o DedupOptions) takenSet() map[string]struct{} {
	set := make(map[string]struct{}, len(o.Taken)+len(reservedSlugs)+len(o.Reserved))
	for _, s := range reservedSlugs {
		set[s] = struct{}{}
	}
	for _, list := range [][]string{o.Reserved, o.Taken} {
		for _, s := range list {
			s = strings.ToLower(strings.TrimSpace(s))
			if s != "" {
				set[s] = struct{}{}
			}
		}
	}
	return set
}

// DedupResult 描述去重后的最终名字及追加内容，便于调用方写审计与提示。
type DedupResult struct {
	Slug          string // 最终可用的 slug
	Base          string // 截断后的基准 slug（不含后缀）
	NumericSuffix int    // 数字后缀；0 表示没有追加
	ShortHash     string // 4 位短哈希；空表示没有追加
	Truncated     bool   // 基准 slug 是否因超长被截断
}

type slugCandidate struct {
	slug          string
	numericSuffix int
	shortHash     string
}

// candidateSequence 按设计顺序生成候选：基准 → -2/-3… → 4 位短哈希。
func candidateSequence(base string, max, suffixLimit int) []slugCandidate {
	seq := make([]slugCandidate, 0, suffixLimit+defaultHashSalts)
	seq = append(seq, slugCandidate{slug: base})
	for n := 2; n <= suffixLimit; n++ {
		seq = append(seq, slugCandidate{
			slug:          withSuffix(base, "-"+strconv.Itoa(n), max),
			numericSuffix: n,
		})
	}
	for salt := 0; salt < defaultHashSalts; salt++ {
		h := ShortHash(base + "#" + strconv.Itoa(salt))
		seq = append(seq, slugCandidate{
			slug:      withSuffix(base, "-"+h, max),
			shortHash: h,
		})
	}
	return seq
}

// withSuffix 在 base 后追加 suffix；若超长则先把 base 在词边界截短到预算内。
func withSuffix(base, suffix string, max int) string {
	budget := max - len(suffix)
	if budget <= 0 {
		// 极端小上限：保留后缀本身，保证格式合法（调用方 MaxLength 有下限保护）。
		trimmed := strings.TrimLeft(suffix, "-._")
		if trimmed == "" {
			return "pkg"
		}
		return trimmed
	}
	short := truncateSlugWords(base, budget)
	short = strings.TrimRight(short, "-._")
	if short == "" {
		short = strings.TrimLeft(suffix, "-._")
		return short
	}
	return short + suffix
}

// Deduplicate 在同 owner 已占用名字集合内为 base 生成唯一 slug。
//
// 冲突时依次追加 `-2`、`-3`…，仍冲突追加 4 位短哈希；超过长度上限时在词边界截断。
// 内置平台保留 slug 与 opts.Reserved 始终视为已占用。
func Deduplicate(base string, opts DedupOptions) (DedupResult, error) {
	normalized, err := normalizeSlugLoose(base)
	if err != nil {
		return DedupResult{}, err
	}
	max := opts.maxLength()
	trimmedBase := strings.TrimRight(truncateSlugWords(normalized, max), "-._")
	if trimmedBase == "" {
		return DedupResult{}, codeError(CodeInvalidSlug, "slug", base, "slug 截断后为空，请使用更短的标题")
	}
	taken := opts.takenSet()
	for _, cand := range candidateSequence(trimmedBase, max, opts.suffixLimit()) {
		if _, clash := taken[strings.ToLower(cand.slug)]; clash {
			continue
		}
		return DedupResult{
			Slug:          cand.slug,
			Base:          trimmedBase,
			NumericSuffix: cand.numericSuffix,
			ShortHash:     cand.shortHash,
			Truncated:     trimmedBase != normalized,
		}, nil
	}
	return DedupResult{}, codeError(CodeDedupExhausted, "slug", base,
		"重名候选已用尽，请让作者手动指定 slug")
}

// SuggestForBase 为已规范化的 base 生成最多 limit 个可用候选（含 base 本身，若可用）。
func SuggestForBase(base string, opts DedupOptions, limit int) ([]string, error) {
	normalized, err := normalizeSlugLoose(base)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 3
	}
	max := opts.maxLength()
	trimmedBase := strings.TrimRight(truncateSlugWords(normalized, max), "-._")
	if trimmedBase == "" {
		return nil, codeError(CodeInvalidSlug, "slug", base, "slug 截断后为空，请使用更短的标题")
	}
	taken := opts.takenSet()
	out := make([]string, 0, limit)
	seen := make(map[string]struct{}, limit)
	for _, cand := range candidateSequence(trimmedBase, max, opts.suffixLimit()) {
		key := strings.ToLower(cand.slug)
		if _, clash := taken[key]; clash {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, cand.slug)
		if len(out) >= limit {
			break
		}
	}
	if len(out) == 0 {
		return nil, codeError(CodeDedupExhausted, "slug", base, "没有可用的重名候选")
	}
	return out, nil
}

// SuggestNames 由标题生成去重后的候选名字（供可用性检查与发布页提示）。
func SuggestNames(title string, opts DedupOptions, limit int) ([]string, error) {
	base, err := SlugFromTitle(title)
	if err != nil {
		return nil, err
	}
	return SuggestForBase(base, opts, limit)
}

// Availability 是 slug 可用性检查结果（artifact-registry §0.6 availability 端点可直接使用）。
type Availability struct {
	Requested   string   // 原始输入
	Slug        string   // 归一化/生成后的 slug
	Base        string   // 截断后的基准 slug
	Generated   bool     // 输入不是合法 slug，是否由标题/名称自动生成
	Available   bool     // Slug 是否可直接使用
	Reserved    bool     // 是否命中平台保留名
	Taken       bool     // 是否被现有作品/别名/墓碑占用（不含保留名）
	Suggestions []string // 最多 3 个可用候选（含 Slug 本身，若可用）
}

// CheckAvailability 检查用户输入的 slug（或中文标题）是否可用，并给出替代候选。
// 输入不是合法 slug 时按标题转写规则先生成 slug（Generated=true）。
func CheckAvailability(raw string, opts DedupOptions) (Availability, error) {
	avail := Availability{Requested: raw}
	normalized, err := normalizeSlugLoose(raw)
	if err != nil {
		generated, genErr := SlugFromTitle(raw)
		if genErr != nil {
			// 返回原始输入的错误分类（例如 invalid_slug），而不是转写错误。
			return Availability{}, err
		}
		normalized = generated
		avail.Generated = true
	}
	max := opts.maxLength()
	avail.Base = strings.TrimRight(truncateSlugWords(normalized, max), "-._")
	avail.Slug = avail.Base
	avail.Reserved = IsReservedSlug(normalized)
	avail.Taken = isTaken(normalized, opts.Taken)
	avail.Available = !avail.Reserved && !avail.Taken
	suggestions, err := SuggestForBase(normalized, opts, 3)
	if err == nil {
		avail.Suggestions = suggestions
	}
	return avail, nil
}

// isTaken 判断 slug 是否在调用方给定的已占用集合中（大小写不敏感）。
func isTaken(slug string, taken []string) bool {
	slug = strings.ToLower(strings.TrimSpace(slug))
	for _, s := range taken {
		if strings.ToLower(strings.TrimSpace(s)) == slug {
			return true
		}
	}
	return false
}

// ReservedSlugs 返回内置保留 slug 的副本（调用方不得修改返回值影响包状态）。
func ReservedSlugs() []string {
	out := make([]string, len(reservedSlugs))
	copy(out, reservedSlugs)
	return out
}

// IsReservedSlug 判断 slug 是否是平台保留名（仅用于平台页面，不分配给用户包）。
func IsReservedSlug(slug string) bool {
	_, ok := reservedSlugSet[strings.ToLower(strings.TrimSpace(slug))]
	return ok
}

// reservedSlugs 是平台保留 slug（与 artifact-registry §0.2 “保留 slug 仅用于平台页面”对应）。
// 这里覆盖常见平台路由、功能页与静态资源名，防止作品包名与站点路径冲突。
var reservedSlugs = []string{
	"about", "admin", "agents", "api", "apps", "assets", "auth", "blog",
	"bookmarks", "browse", "categories", "collections", "create", "dashboard",
	"discover", "docs", "download", "downloads", "explore", "favorites",
	"favicon.ico", "feed", "help", "home", "index", "issues", "login", "logout",
	"mcp", "me", "new", "notifications", "official", "org", "orgs", "packages",
	"plugins", "pricing", "privacy", "prompts", "public", "register", "registry",
	"robots.txt", "search", "security", "settings", "signup", "sitemap.xml",
	"sites", "skills", "static", "studio", "system", "tags", "terms",
	"trending", "user", "users", "works", "yaji",
}

var reservedSlugSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(reservedSlugs))
	for _, s := range reservedSlugs {
		set[s] = struct{}{}
	}
	return set
}()

// ReservedScopes 返回平台保留作用域（@yaji/@admin/@system/@official）的副本。
func ReservedScopes() []string {
	out := make([]string, len(reservedScopes))
	copy(out, reservedScopes)
	return out
}

// IsReservedScope 判断 owner 是否是平台保留作用域（大小写不敏感）。
func IsReservedScope(owner string) bool {
	owner = strings.ToLower(strings.TrimSpace(owner))
	for _, s := range reservedScopes {
		if s == owner {
			return true
		}
	}
	return false
}

var reservedScopes = []string{"admin", "official", "system", "yaji"}
