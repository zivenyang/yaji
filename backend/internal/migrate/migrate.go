// Package migrate 落地 P1-02 存量回填（docs/publish-model-redesign.md §4.12 / §7.2）。
//
// 回填内容：
//  1. work_versions.prerelease：按 SemVer 预发布后缀补齐；
//  2. works.kind / doc_subtype / kind_source：kind 为空时用 typedetect 识别最新版本文件清单；
//     doc 多文件且无预览入口回填 doc_subtype=collection；
//  3. works.slug：packageid 拼音/ASCII 生成 + 同 owner Deduplicate（-2/-3/短哈希），
//     已有发布版本的作品写 slug_locked_at=首次发布时间；
//  4. 旧对象存储：registry.MigrateLegacyVersion 把 versions/<verId>/... 迁移为确定性 tarball + blobs；
//  5. works.default_version_id / latest_version_id：workstate.SelectVersions 按 SemVer 重算。
//
// 设计约束：
//   - 默认 dry-run：dry-run 在单个事务里执行全部元数据写入并在最后回滚，因此计划看到的
//     是“回填后的世界”（后续阶段能读到前面阶段的结果），但不留下任何持久化变更；
//   - 可重复执行：所有阶段都只写入与目标值不同的行，第二次运行变更数应为 0；
//   - 不静默跳过：无法生成 slug、类型歧义、旧对象缺失等都进入 warnings/failures 并计数。
package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/packageid"
	"yaji/internal/registry"
	"yaji/internal/semver"
	"yaji/internal/storage"
	"yaji/internal/typedetect"
	"yaji/internal/workstate"
)

// errDryRunRollback 用于 dry-run 事务末尾回滚；不是真实失败。
var errDryRunRollback = errors.New("migrate: dry-run 回滚")

// ErrIncomplete 表示回填已执行但存在未完成项（如单个版本旧对象迁移失败）。
// cmd/yaji-backfill-p1 必须在打印摘要后检查该错误并返回非零退出码（R-01），
// 不得把“部分处理 + 有失败”当成成功。
var ErrIncomplete = errors.New("migrate: 回填未全部完成")

// CheckComplete 在回填报告存在 Failures 时返回聚合错误；无失败时返回 nil。
// 这是命令退出码的唯一判定入口，便于独立测试（R-01）。
func CheckComplete(report *Report) error {
	if report == nil || len(report.Failures) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %d 项失败（详见回填摘要与日志）", ErrIncomplete, len(report.Failures))
}

// Options 控制一次回填。
type Options struct {
	// DryRun=true 时只输出回填计划：元数据写入在事务内完成后回滚，对象存储零写入。
	// 注意（R-07）：cmd 在回填前仍会执行 db.Migrate（0008/0009 的 DDL 会落库）；
	// 严格“零写入”需要数据库已迁移到 0009，dry-run 只保证回填阶段零写入。
	DryRun bool
	// Limit 限制单次存储迁移的版本数（<=0 表示 500）。
	Limit int
	// SkipStorage=true 只回填元数据，不迁移旧对象（便于分步执行）。
	SkipStorage bool
}

// Report 是回填摘要，可序列化为 JSON 交给 lead/QA 存档（不直接写 docs）。
type Report struct {
	DryRun      bool           `json:"dryRun"`
	GeneratedAt time.Time      `json:"generatedAt"`
	Metadata    MetadataReport `json:"metadata"`
	Storage     StorageReport  `json:"storage"`
	Warnings    []string       `json:"warnings,omitempty"`
	Failures    []string       `json:"failures,omitempty"`
}

// MetadataReport 汇总元数据回填结果。
type MetadataReport struct {
	Prerelease         SetReport     `json:"prerelease"`
	Kinds              SetReport     `json:"kinds"`
	DocSubtype         SetReport     `json:"docSubtype"`
	Slugs              SlugReport    `json:"slugs"`
	Pointers           PointerReport `json:"pointers"`
	NullSlugsRemaining int64         `json:"nullSlugsRemaining"`
}

// SetReport 是“把若干行改成目标值”的通用结果。
type SetReport struct {
	Changed int      `json:"changed"`
	Items   []string `json:"items,omitempty"`
}

// SlugReport 是包名回填结果。
type SlugReport struct {
	Assigned   int          `json:"assigned"`
	Generated  int          `json:"generated"`
	Normalized int          `json:"normalized"`
	Locked     int          `json:"locked"`
	Items      []SlugChange `json:"items,omitempty"`
}

// SlugChange 是单个作品的包名变更。
type SlugChange struct {
	WorkID    string     `json:"workId"`
	OwnerID   string     `json:"ownerId"`
	Slug      string     `json:"slug"`
	Previous  *string    `json:"previous,omitempty"`
	Generated bool       `json:"generated"`
	LockedAt  *time.Time `json:"slugLockedAt,omitempty"`
}

// PointerReport 是默认/最新指针回填结果。
type PointerReport struct {
	Updated int             `json:"updated"`
	Cleared int             `json:"cleared"`
	Items   []PointerChange `json:"items,omitempty"`
}

// PointerChange 是单个作品指针的目标值。
type PointerChange struct {
	WorkID  string  `json:"workId"`
	Default *string `json:"defaultVersionId"`
	Latest  *string `json:"latestVersionId"`
}

// StorageReport 是旧对象存储迁移结果。
type StorageReport struct {
	Skipped  bool          `json:"skipped"`
	Migrated int           `json:"migrated"`
	Failed   int           `json:"failed"`
	Items    []StorageItem `json:"items,omitempty"`
}

// StorageItem 是单个版本的存储迁移结果。
type StorageItem struct {
	VersionID      string   `json:"versionId"`
	WorkID         string   `json:"workId"`
	DistSHA256     string   `json:"distSha256,omitempty"`
	DistSize       int64    `json:"distSize,omitempty"`
	ManifestSHA256 string   `json:"manifestSha256,omitempty"`
	RemovedLegacy  int      `json:"removedLegacyObjects"`
	Warnings       []string `json:"warnings,omitempty"`
}

// Runner 执行一次回填。
type Runner struct {
	store    *db.Store
	blob     storage.Store
	registry *registry.Service
	opts     Options
	report   *Report
	apply    bool // 当前阶段是否写数据库（dry-run 事务内也为 true，但最终回滚）
}

// New 构造回填执行器。
func New(store *db.Store, blob storage.Store, cfg *config.Config, opts Options) *Runner {
	if opts.Limit <= 0 {
		opts.Limit = 500
	}
	if cfg == nil {
		cfg = &config.Config{InstanceID: "yaji-backfill", PublicOrigin: "http://localhost"}
	}
	return &Runner{store: store, blob: blob, registry: registry.New(cfg, store, blob), opts: opts}
}

// Report 返回最近一次 Run 的摘要（即使 Run 返回错误也保留已完成阶段的结果）。
func (r *Runner) Report() *Report { return r.report }

// Run 执行回填。dry-run 使用“单事务 + 末尾回滚”，保证元数据零写入、对象存储零写入。
func (r *Runner) Run(ctx context.Context) error {
	r.report = &Report{DryRun: r.opts.DryRun, GeneratedAt: time.Now().UTC()}
	if r.opts.DryRun {
		r.apply = true
		err := r.store.InTransaction(ctx, func(txCtx context.Context) error {
			if err := r.runPhases(txCtx, true); err != nil {
				return err
			}
			return errDryRunRollback
		})
		if err != nil && !errors.Is(err, errDryRunRollback) {
			return err
		}
		if err == nil {
			return errors.New("migrate: dry-run 未触发回滚，拒绝继续")
		}
		r.finishReport(ctx)
		return nil
	}
	r.apply = true
	err := r.runPhases(ctx, false)
	r.finishReport(ctx)
	return err
}

// runPhases 按设计 §4.12 顺序执行：prerelease → kind → slug → 存储 → 指针。
func (r *Runner) runPhases(ctx context.Context, storageDryRun bool) error {
	if err := r.backfillPrerelease(ctx); err != nil {
		return fmt.Errorf("回填 prerelease 失败: %w", err)
	}
	if err := r.backfillKinds(ctx); err != nil {
		return fmt.Errorf("回填 kind/docSubtype 失败: %w", err)
	}
	if err := r.backfillSlugs(ctx); err != nil {
		return fmt.Errorf("回填 slug 失败: %w", err)
	}
	if err := r.backfillStorage(ctx, storageDryRun); err != nil {
		r.report.Failures = append(r.report.Failures, err.Error())
	}
	if err := r.backfillPointers(ctx); err != nil {
		return fmt.Errorf("回填 default/latest 指针失败: %w", err)
	}
	return nil
}

// finishReport 统计剩余空 slug，供命令输出与收紧判断。
func (r *Runner) finishReport(ctx context.Context) {
	if r.report == nil {
		return
	}
	var nulls int64
	if err := r.store.QueryRow(ctx, `select count(*) from works where slug is null or btrim(slug)=''`).Scan(&nulls); err == nil {
		r.report.Metadata.NullSlugsRemaining = nulls
	}
}

// ---------- prerelease ----------

type prereleaseRow struct {
	ID         string `db:"id"`
	Semver     string `db:"semver"`
	Prerelease bool   `db:"prerelease"`
}

// planPrerelease 返回需要标记为预发布的版本 ID（带 SemVer 预发布后缀且当前为正式版）。
func planPrerelease(rows []prereleaseRow) []string {
	var ids []string
	for _, row := range rows {
		if row.Prerelease {
			continue
		}
		parsed, err := semver.Parse(row.Semver)
		if err != nil {
			continue
		}
		if parsed.IsPrerelease() {
			ids = append(ids, row.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

func (r *Runner) backfillPrerelease(ctx context.Context) error {
	rows, err := db.All[prereleaseRow](ctx, r.store,
		`select id,semver,prerelease from work_versions where prerelease = false order by id`)
	if err != nil {
		return err
	}
	ids := planPrerelease(rows)
	r.report.Metadata.Prerelease = SetReport{Changed: len(ids), Items: ids}
	if len(ids) == 0 || !r.apply {
		return nil
	}
	if _, err := r.store.Exec(ctx, `update work_versions set prerelease = true where id = any($1)`, ids); err != nil {
		return err
	}
	return nil
}

// ---------- kind / docSubtype ----------

type kindWorkRow struct {
	ID           string  `db:"id"`
	Kind         *string `db:"kind"`
	DocSubtype   *string `db:"doc_subtype"`
	FilesJSON    []byte  `db:"files"`
	PreviewEntry *string `db:"preview_entry"`
}

// kindAssignment 是单个作品的类型回填目标。
type kindAssignment struct {
	WorkID     string
	Kind       string
	KindSource string
	Confidence string
	DocSubtype *string
}

// planKinds 对 kind 为空的文档用 typedetect 识别；歧义/无法识别时保留 pending 并给出候选。
func planKinds(rows []kindWorkRow) ([]kindAssignment, []string) {
	var out []kindAssignment
	var warnings []string
	for _, row := range rows {
		if row.Kind != nil && *row.Kind != "" {
			continue // 已解析作品由 docSubtype 分支处理
		}
		var files []model.FileMeta
		if len(row.FilesJSON) > 0 {
			_ = json.Unmarshal(row.FilesJSON, &files)
		}
		entries := make([]typedetect.FileEntry, 0, len(files))
		for _, f := range files {
			entries = append(entries, typedetect.FileEntry{Path: f.Path, Size: f.Size})
		}
		det := typedetect.Detect(entries, typedetect.Manifest{})
		if det.Kind == "" || det.Ambiguous {
			candidates := make([]string, 0, len(det.Candidates))
			for _, c := range det.Candidates {
				candidates = append(candidates, c.Kind)
			}
			warnings = append(warnings, fmt.Sprintf("作品 %s 类型未解析：%s（候选 %v）", row.ID, det.Reason, candidates))
			continue
		}
		var subtype *string
		if det.DocSubtype != "" {
			s := det.DocSubtype
			subtype = &s
		}
		out = append(out, kindAssignment{
			WorkID: row.ID, Kind: det.Kind, KindSource: det.KindSource,
			Confidence: det.KindConfidence, DocSubtype: subtype,
		})
	}
	return out, warnings
}

// planDocSubtype 按 §7.2 回填：kind=doc 且多文件且无预览入口 → collection。
func planDocSubtype(filesCount int, previewEntry *string) (string, bool) {
	if filesCount > 1 && (previewEntry == nil || strings.TrimSpace(*previewEntry) == "") {
		return "collection", true
	}
	return "", false
}

func (r *Runner) backfillKinds(ctx context.Context) error {
	rows, err := db.All[kindWorkRow](ctx, r.store, `
		select w.id, w.kind, w.doc_subtype, v.files, v.preview_entry
		from works w
		left join lateral (
			select files, preview_entry from work_versions
			where work_id = w.id
			order by (status = 'published') desc, created_at desc limit 1
		) v on true
		where w.kind is null or (w.kind = 'doc' and w.doc_subtype is null)
		order by w.id`)
	if err != nil {
		return err
	}
	assignments, warnings := planKinds(rows)
	r.report.Warnings = append(r.report.Warnings, warnings...)
	for _, a := range assignments {
		if a.Kind == "" || strings.TrimSpace(a.Kind) == "" {
			continue
		}
		if r.apply {
			if _, err := r.store.Exec(ctx, `update works set kind=$2, kind_source=$3, kind_confidence=$4, doc_subtype=coalesce($5, doc_subtype) where id=$1`,
				a.WorkID, a.Kind, a.KindSource, a.Confidence, a.DocSubtype); err != nil {
				return err
			}
		}
		r.report.Metadata.Kinds.Changed++
		r.report.Metadata.Kinds.Items = append(r.report.Metadata.Kinds.Items, fmt.Sprintf("%s→%s(%s/%s)", a.WorkID, a.Kind, a.KindSource, a.Confidence))
	}
	// doc/collection 回填（kind 已为 doc 且 doc_subtype 为空）。
	for _, row := range rows {
		if row.Kind == nil || *row.Kind != "doc" || row.DocSubtype != nil {
			continue
		}
		var files []model.FileMeta
		if len(row.FilesJSON) > 0 {
			_ = json.Unmarshal(row.FilesJSON, &files)
		}
		subtype, ok := planDocSubtype(len(files), row.PreviewEntry)
		if !ok {
			continue
		}
		if r.apply {
			if _, err := r.store.Exec(ctx, `update works set doc_subtype=$2 where id=$1`, row.ID, subtype); err != nil {
				return err
			}
		}
		r.report.Metadata.DocSubtype.Changed++
		r.report.Metadata.DocSubtype.Items = append(r.report.Metadata.DocSubtype.Items, row.ID+"→"+subtype)
	}
	return nil
}

// ---------- slug ----------

type slugWorkRow struct {
	ID               string     `db:"id"`
	OwnerID          string     `db:"owner_id"`
	Title            string     `db:"title"`
	Slug             *string    `db:"slug"`
	SlugLockedAt     *time.Time `db:"slug_locked_at"`
	FirstPublishedAt *time.Time `db:"first_published_at"`
}

type slugAssignment struct {
	WorkID    string
	OwnerID   string
	Slug      string
	Previous  *string
	Generated bool
	LockedAt  *time.Time
}

// planSlugs 为没有 slug 的作品生成同 owner 内唯一的包名；已有合法 slug 只做小写归一与锁时间补齐。
// 返回 assignments 与 warnings；无法生成的标题使用 packageid.FallbackSlug 兜底。
//
// 注意（R-05）：0009 的 works_slug_format_check 会在回填命令之前执行；如果存量已有非法/大写 slug，
// 0009 会整文件失败回滚，而本函数对非法已有 slug 只记 warning、不会自动改名。升级前需人工/脚本修正
// 非法 slug（或按别名规则改名），不能依赖 0009 自动修复。
func planSlugs(rows []slugWorkRow, taken map[string]map[string]bool) ([]slugAssignment, []string) {
	var assignments []slugAssignment
	var warnings []string
	for _, row := range rows {
		ownerTaken := taken[row.OwnerID]
		if ownerTaken == nil {
			ownerTaken = map[string]bool{}
			taken[row.OwnerID] = ownerTaken
		}
		var lockedAt *time.Time
		if row.FirstPublishedAt != nil && row.SlugLockedAt == nil {
			lockedAt = row.FirstPublishedAt
		}
		if row.Slug != nil && strings.TrimSpace(*row.Slug) != "" {
			slug := strings.ToLower(strings.TrimSpace(*row.Slug))
			if err := packageid.ValidateSlug(slug); err != nil {
				// 已有 slug 非法时不做静默改名：交给人工/别名流程处理。
				warnings = append(warnings, fmt.Sprintf("作品 %s 已有 slug %q 不合法，已跳过: %v", row.ID, *row.Slug, err))
				ownerTaken[slug] = true
				continue
			}
			ownerTaken[slug] = true
			if slug != *row.Slug || lockedAt != nil {
				assignments = append(assignments, slugAssignment{
					WorkID: row.ID, OwnerID: row.OwnerID, Slug: slug, Previous: row.Slug, LockedAt: lockedAt,
				})
			}
			continue
		}
		base, err := packageid.SlugFromTitle(row.Title)
		if err != nil || strings.TrimSpace(base) == "" {
			fallback := packageid.FallbackSlug(row.ID)
			warnings = append(warnings, fmt.Sprintf("作品 %s 标题 %q 无法转写为 slug，使用兜底 %s", row.ID, row.Title, fallback))
			base = fallback
		}
		dedup, derr := packageid.Deduplicate(base, packageid.DedupOptions{Taken: slugKeys(ownerTaken)})
		if derr != nil {
			warnings = append(warnings, fmt.Sprintf("作品 %s 生成 slug 失败（标题 %q）: %v", row.ID, row.Title, derr))
			continue
		}
		ownerTaken[dedup.Slug] = true
		assignments = append(assignments, slugAssignment{
			WorkID: row.ID, OwnerID: row.OwnerID, Slug: dedup.Slug, Generated: true,
			LockedAt: row.FirstPublishedAt,
		})
	}
	return assignments, warnings
}

func slugKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (r *Runner) backfillSlugs(ctx context.Context) error {
	rows, err := db.All[slugWorkRow](ctx, r.store, `
		select w.id, w.owner_id, w.title, w.slug, w.slug_locked_at,
		       (select min(v.published_at) from work_versions v
		        where v.work_id = w.id and v.status = 'published') as first_published_at
		from works w order by w.owner_id, w.created_at, w.id`)
	if err != nil {
		return err
	}
	taken := map[string]map[string]bool{}
	existing, err := db.All[struct {
		OwnerID string `db:"owner_id"`
		Slug    string `db:"slug"`
	}](ctx, r.store, `select owner_id, lower(slug) as slug from works where slug is not null`)
	if err != nil {
		return err
	}
	for _, row := range existing {
		ownerTaken := taken[row.OwnerID]
		if ownerTaken == nil {
			ownerTaken = map[string]bool{}
			taken[row.OwnerID] = ownerTaken
		}
		ownerTaken[row.Slug] = true
	}
	aliases, err := db.All[struct {
		OwnerID string `db:"owner_id"`
		Slug    string `db:"slug"`
	}](ctx, r.store, `select owner_id, lower(old_slug) as slug from work_slug_aliases where expires_at > now()`)
	if err != nil {
		return err
	}
	for _, row := range aliases {
		ownerTaken := taken[row.OwnerID]
		if ownerTaken == nil {
			ownerTaken = map[string]bool{}
			taken[row.OwnerID] = ownerTaken
		}
		ownerTaken[row.Slug] = true
	}
	assignments, warnings := planSlugs(rows, taken)
	r.report.Warnings = append(r.report.Warnings, warnings...)
	for _, a := range assignments {
		if r.apply {
			if _, err := r.store.Exec(ctx, `update works
				set slug=$2, slug_locked_at=coalesce(slug_locked_at, $3)
				where id=$1`, a.WorkID, a.Slug, a.LockedAt); err != nil {
				return fmt.Errorf("写入作品 %s 的 slug %q 失败（可能同 owner 重名）: %w", a.WorkID, a.Slug, err)
			}
		}
		r.report.Metadata.Slugs.Assigned++
		if a.Generated {
			r.report.Metadata.Slugs.Generated++
		}
		if !a.Generated && a.Previous != nil && *a.Previous != a.Slug {
			r.report.Metadata.Slugs.Normalized++
		}
		if a.LockedAt != nil {
			r.report.Metadata.Slugs.Locked++
		}
		r.report.Metadata.Slugs.Items = append(r.report.Metadata.Slugs.Items, SlugChange{
			WorkID: a.WorkID, OwnerID: a.OwnerID, Slug: a.Slug, Previous: a.Previous,
			Generated: a.Generated, LockedAt: a.LockedAt,
		})
	}
	return nil
}

// ---------- default / latest 指针 ----------

type workPointerRow struct {
	ID               string  `db:"id"`
	DefaultVersionID *string `db:"default_version_id"`
	LatestVersionID  *string `db:"latest_version_id"`
}

type pointerVersionRow struct {
	ID          string     `db:"id"`
	WorkID      string     `db:"work_id"`
	Semver      string     `db:"semver"`
	Status      string     `db:"status"`
	Prerelease  bool       `db:"prerelease"`
	PublishedAt *time.Time `db:"published_at"`
}

// planPointers 对每个作品按已发布版本重算 default/latest；没有正式版时 default 为 null。
func planPointers(works []workPointerRow, versionsByWork map[string][]workstate.VersionRef) []PointerChange {
	changes := make([]PointerChange, 0, len(works))
	for _, w := range works {
		sel := workstate.SelectVersions(versionsByWork[w.ID])
		defaultID := sel.DefaultID()
		latestID := sel.LatestID()
		currentDefault, currentLatest := "", ""
		if w.DefaultVersionID != nil {
			currentDefault = *w.DefaultVersionID
		}
		if w.LatestVersionID != nil {
			currentLatest = *w.LatestVersionID
		}
		if defaultID == currentDefault && latestID == currentLatest {
			continue
		}
		change := PointerChange{WorkID: w.ID}
		if defaultID != "" {
			id := defaultID
			change.Default = &id
		}
		if latestID != "" {
			id := latestID
			change.Latest = &id
		}
		changes = append(changes, change)
	}
	return changes
}

func (r *Runner) backfillPointers(ctx context.Context) error {
	works, err := db.All[workPointerRow](ctx, r.store, `select id, default_version_id, latest_version_id from works order by id`)
	if err != nil {
		return err
	}
	versions, err := db.All[pointerVersionRow](ctx, r.store,
		`select id, work_id, semver, status, prerelease, published_at from work_versions where status = 'published' order by work_id, published_at desc, id desc`)
	if err != nil {
		return err
	}
	byWork := make(map[string][]workstate.VersionRef, len(works))
	for _, v := range versions {
		byWork[v.WorkID] = append(byWork[v.WorkID], workstate.VersionRef{
			ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Status: v.Status,
			Prerelease: v.Prerelease, PublishedAt: v.PublishedAt,
		})
	}
	changes := planPointers(works, byWork)
	for _, c := range changes {
		if r.apply {
			if _, err := r.store.Exec(ctx, `update works set default_version_id=$2, latest_version_id=$3 where id=$1`,
				c.WorkID, c.Default, c.Latest); err != nil {
				return err
			}
		}
		r.report.Metadata.Pointers.Updated++
		if c.Default == nil && c.Latest == nil {
			r.report.Metadata.Pointers.Cleared++
		}
		r.report.Metadata.Pointers.Items = append(r.report.Metadata.Pointers.Items, c)
	}
	return nil
}

// ---------- 旧对象存储迁移 ----------

func (r *Runner) backfillStorage(ctx context.Context, dryRun bool) error {
	if r.opts.SkipStorage {
		r.report.Storage = StorageReport{Skipped: true}
		return nil
	}
	ids, err := db.All[struct {
		ID string `db:"id"`
	}](ctx, r.store, `select id from work_versions
		where dist_sha256 is null or manifest_sha256 is null
		order by created_at asc, id asc limit $1`, r.opts.Limit)
	if err != nil {
		return fmt.Errorf("查询待迁移版本失败: %w", err)
	}
	var failures []string
	for _, row := range ids {
		report, err := r.registry.MigrateLegacyVersion(ctx, row.ID, dryRun)
		if err != nil {
			r.report.Storage.Failed++
			failures = append(failures, fmt.Sprintf("版本 %s 存储迁移失败: %v", row.ID, err))
			continue
		}
		r.report.Storage.Migrated++
		r.report.Storage.Items = append(r.report.Storage.Items, StorageItem{
			VersionID: report.VersionID, WorkID: report.WorkID,
			DistSHA256: report.DistSHA256, DistSize: report.DistSize, ManifestSHA256: report.ManifestSHA256,
			RemovedLegacy: len(report.LegacyKeys), Warnings: report.Warnings,
		})
	}
	if len(failures) > 0 {
		for _, f := range failures {
			r.report.Failures = append(r.report.Failures, f)
		}
		return fmt.Errorf("有 %d 个版本的旧对象存储迁移失败", len(failures))
	}
	return nil
}

// TightenSchema 在 slug 回填完成后执行与 0009 相同的 not null 收紧（幂等）。
// 0009 迁移在仍有空 slug 时会跳过 not null（避免阻塞部署），因此回填命令负责最终收紧。
func TightenSchema(ctx context.Context, store *db.Store) error {
	var nulls int64
	if err := store.QueryRow(ctx, `select count(*) from works where slug is null or btrim(slug)=''`).Scan(&nulls); err != nil {
		return err
	}
	if nulls > 0 {
		return fmt.Errorf("仍有 %d 个作品 slug 为空，拒绝收紧 schema（请检查上方 warnings/failures）", nulls)
	}
	if _, err := store.Exec(ctx, `alter table works alter column slug set not null`); err != nil {
		return fmt.Errorf("设置 works.slug not null 失败: %w", err)
	}
	return nil
}
