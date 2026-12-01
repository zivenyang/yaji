package packageid

import (
	"fmt"
	"time"
)

// NameKind 是调用方注入的名字占用类型。
type NameKind string

const (
	// NameKindWork 现有作品占用的规范 slug。
	NameKindWork NameKind = "work"
	// NameKindAlias 改名后保留的旧 slug，指向新的规范 slug。
	NameKindAlias NameKind = "alias"
	// NameKindTombstone 删除作品后的墓碑名，墓碑期内不可复用。
	NameKindTombstone NameKind = "tombstone"
)

// Valid 判断 NameKind 是否为已知类型。
func (k NameKind) Valid() bool {
	switch k {
	case NameKindWork, NameKindAlias, NameKindTombstone:
		return true
	}
	return false
}

// ExistingName 是调用方注入的一条名字占用事实（来自 works / work_slug_aliases / 墓碑表）。
// 本包不访问数据库，调用方负责按 owner 过滤；不同 owner 可以同名。
type ExistingName struct {
	Slug            string    // 已占用的 slug（大小写不敏感）
	Kind            NameKind  // 占用类型
	CanonicalSlug   string    // Kind=alias 时指向的规范 slug
	WorkID          string    // 关联作品 ID（便于 handler 返回已占用作品）
	ReleasableAfter time.Time // Kind=tombstone 时可释放时间；零值表示只能由管理员手动释放
}

// NameState 是名字解析结果状态。
type NameState string

const (
	// NameStateAvailable 名字可用（没有作品、别名或在有效期内的墓碑占用）。
	NameStateAvailable NameState = "available"
	// NameStateTaken 名字已被现有作品占用。
	NameStateTaken NameState = "taken"
	// NameStateAlias 名字是改名后的旧 slug，应重定向到规范 slug。
	NameStateAlias NameState = "alias"
	// NameStateTombstone 名字处于墓碑期，尚不可复用。
	NameStateTombstone NameState = "tombstone"
)

// NameQuery 是一次名字判定所需的全部输入。Now 为零值时按当前时间处理；
// 纯函数测试建议显式注入 Now 与墓碑时间。
type NameQuery struct {
	Owner string // 可选：用于生成 RedirectRef；为空时不生成完整包引用
	Slug  string // 待判定的 slug
	Names []ExistingName
	Now   time.Time
}

// NameResolution 是名字判定结果，供 availability 端点与发布流程直接使用。
type NameResolution struct {
	State           NameState  // available / taken / alias / tombstone
	Owner           string     // 规范化后的 owner（可能为空）
	Slug            string     // 规范化后的请求 slug
	CanonicalSlug   string     // alias 时的新 slug
	RedirectRef     string     // alias 时完整 @owner/new-slug（缺 owner 时为空）
	WorkID          string     // taken/tombstone 时关联作品 ID
	ReleasableAfter *time.Time // tombstone 时可释放时间（零值墓碑为 nil）
	Reason          string     // 中文可读原因，可直接给 UI/Agent
}

// ResolveName 根据调用方注入的名字事实判定可用性、墓碑与别名重定向。
//
// 规则（artifact-registry §0.4）：
//   - 墓碑期内（Now < ReleasableAfter）不可被他人复用；
//   - 墓碑到期后视为可用；
//   - 改名旧 slug 返回 alias + 规范 slug（调用方返回 308 / redirectedTo）；
//   - 解析旧 slug 时不得静默把它分配给其他作品。
func ResolveName(q NameQuery) (NameResolution, error) {
	slug, err := NormalizeSlug(q.Slug)
	if err != nil {
		return NameResolution{}, err
	}
	res := NameResolution{Slug: slug}
	if q.Owner != "" {
		owner, err := NormalizeOwner(q.Owner)
		if err != nil {
			return NameResolution{}, err
		}
		res.Owner = owner
	}
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	var (
		tombstone *ExistingName
		work      *ExistingName
		alias     *ExistingName
	)
	for i := range q.Names {
		name := q.Names[i]
		nameSlug := name.Slug
		if normalized, normErr := NormalizeSlug(nameSlug); normErr == nil {
			nameSlug = normalized
		} else {
			continue
		}
		if nameSlug != slug {
			continue
		}
		switch name.Kind {
		case NameKindWork:
			if work == nil {
				work = &q.Names[i]
			}
		case NameKindAlias:
			if alias == nil {
				alias = &q.Names[i]
			}
		case NameKindTombstone:
			if tombstone == nil {
				tombstone = &q.Names[i]
				continue
			}
			// 多条墓碑取最晚释放时间，避免提前放行。
			if name.ReleasableAfter.After(tombstone.ReleasableAfter) {
				tombstone = &q.Names[i]
			}
		}
	}
	if alias != nil && alias.CanonicalSlug != "" {
		canonical, err := NormalizeSlug(alias.CanonicalSlug)
		if err != nil {
			return NameResolution{}, fmt.Errorf("packageid: 别名 %q 指向非法 slug %q: %w", slug, alias.CanonicalSlug, err)
		}
		if canonical != slug {
			res.State = NameStateAlias
			res.CanonicalSlug = canonical
			res.WorkID = alias.WorkID
			if res.Owner != "" {
				res.RedirectRef = "@" + res.Owner + "/" + canonical
			}
			res.Reason = "旧 slug 已重定向到 " + canonical + "，请使用规范包名，不要缓存旧名"
			return res, nil
		}
	}
	if work != nil {
		res.State = NameStateTaken
		res.WorkID = work.WorkID
		res.Reason = "slug 已被现有作品占用"
		return res, nil
	}
	if tombstone != nil {
		if !tombstone.ReleasableAfter.IsZero() && !now.Before(tombstone.ReleasableAfter) {
			res.State = NameStateAvailable
			res.Reason = "墓碑期已结束，slug 可复用（如需立即释放仍建议管理员确认）"
			return res, nil
		}
		res.State = NameStateTombstone
		res.WorkID = tombstone.WorkID
		if !tombstone.ReleasableAfter.IsZero() {
			t := tombstone.ReleasableAfter
			res.ReleasableAfter = &t
			res.Reason = "works 已删除，slug 处于墓碑期，到 " + t.Format("2006-01-02") + " 后可复用"
		} else {
			res.Reason = "works 已删除，slug 处于墓碑期，需管理员释放后才可复用"
		}
		return res, nil
	}
	res.State = NameStateAvailable
	res.Reason = "slug 可用"
	return res, nil
}
