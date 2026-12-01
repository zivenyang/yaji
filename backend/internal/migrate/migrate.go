// Package migrate [LEGACY 一次性工具] 落地 pre-P1 存量回填（docs/publish-model-redesign.md §4.12 / §7.2）。
//
// 仅由离线 CLI（cmd/yaji-backfill-p1）在升级窗口调用；P1 正常运行时/启动流程不调用本包。
// 旧布局 versions/<verId>/... 只在此处与 registry.MigrateLegacyVersion 中处理，运行时无回退。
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

// CheckComplete 判定回填是否真正完成：Failures 非空，或 apply 后仍有未迁移版本
// （-limit 截断/存储不可达/skip-storage）且未显式 AllowPartial，返回 ErrIncomplete。
// 这是命令退出码的唯一判定入口，便于独立测试（R-01/P1-07）；dry-run 不做剩余判定。
func CheckComplete(report *Report) error {
	if report == nil {
		return nil
	}
	if len(report.Failures) > 0 {
		return fmt.Errorf("%w: %d 项失败（详见回填摘要与日志）", ErrIncomplete, len(report.Failures))
	}
	if !report.DryRun && report.Storage.Remaining > 0 {
		// R-03：cleanup-only 的残留/校验失败不允许用 -allow-partial 豁免；
		// 只有普通分批回填可显式接受“本批未完成、稍后续跑”。
		if report.CleanupOnly || !report.AllowPartial {
			hint := "可重跑或显式 -allow-partial"
			if report.CleanupOnly {
				hint = "cleanup-only 不接受部分完成，请修复后重跑"
			}
			return fmt.Errorf("%w: 仍有 %d 个版本/旧对象未完成校验或清理（%s；未完成不得签发布）",
				ErrIncomplete, report.Storage.Remaining, hint)
		}
	}
	return nil
}

// Options 控制一次回填。
type Options struct {
	// DryRun=true 时只输出回填计划：元数据写入在事务内完成后回滚，对象存储零写入。
	// 注意（R-07）：cmd 在回填前仍会执行 db.Migrate（0008/0009 的 DDL 会落库）；
	// 严格“零写入”需要数据库已迁移到 0009，dry-run 只保证回填阶段零写入。
	DryRun bool
	// Limit 限制单次存储迁移的版本数（<=0 表示 500）。
	Limit int
	// SkipStorage=true 只回填元数据，不迁移旧对象；命令不会连接对象存储，也不会签“已完成”
	// （仍有未迁移版本时 CheckComplete 返回 ErrIncomplete，Registry/下载对它们不可用）。
	SkipStorage bool
	// AllowPartial=true 显式允许 -limit 截断后仍有剩余版本时以 0 退出（报告标记 Partial；
	// 不得据此签发布完成，命令也不会执行 schema 收紧）。
	AllowPartial bool
	// CleanupOnly=true 只对已有 dist 的版本重试旧对象清理（回读校验后删除残留）：
	// 用于上次迁移“分发包已写入但旧对象删除失败”后的幂等重跑；不统计 remaining。
	CleanupOnly bool
}

// Report 是回填摘要，可序列化为 JSON 交给 lead/QA 存档（不直接写 docs）。
type Report struct {
	DryRun       bool           `json:"dryRun"`
	AllowPartial bool           `json:"allowPartial,omitempty"`
	CleanupOnly  bool           `json:"cleanupOnly,omitempty"`
	GeneratedAt  time.Time      `json:"generatedAt"`
	Metadata     MetadataReport `json:"metadata"`
	Storage      StorageReport  `json:"storage"`
	Warnings     []string       `json:"warnings,omitempty"`
	Failures     []string       `json:"failures,omitempty"`
	// LegacyArchivedPrivatized 是 0010/P0-03 转换的存量归档作品清单（来自
	// p1_legacy_archived_privatized；仅当迁移已执行时存在）。
	LegacyArchivedPrivatized []string `json:"legacyArchivedPrivatized,omitempty"`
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
	Skipped        bool          `json:"skipped"`
	Migrated       int           `json:"migrated"`
	Verified       int           `json:"verified"`
	Deleted        int           `json:"deletedLegacyObjects"`
	Failed         int           `json:"failed"`
	Remaining      int64         `json:"remaining"`
	CleanupScanned int           `json:"cleanupScanned"`
	Residual       int           `json:"residualLegacyObjects"`
	Cursor         string        `json:"cursor,omitempty"`
	Items          []StorageItem `json:"items,omitempty"`
}

// StorageItem 是单个版本的存储迁移结果。
type StorageItem struct {
	VersionID      string   `json:"versionId"`
	WorkID         string   `json:"workId"`
	DistSHA256     string   `json:"distSha256,omitempty"`
	DistSize       int64    `json:"distSize,omitempty"`
	ManifestSHA256 string   `json:"manifestSha256,omitempty"`
	Verified       bool     `json:"verified"`
	RemovedLegacy  int      `json:"removedLegacyObjects"`
	Warnings       []string `json:"warnings,omitempty"`
}

// Runner 执行一次回填。
type Runner struct {
	store          *db.Store
	blob           storage.Store
	registry       *registry.Service
	opts           Options
	report         *Report
	apply          bool // 当前阶段是否写数据库（dry-run 事务内也为 true，但最终回滚）
	stateChecked   bool
	stateAvailable bool
}

// New 构造回填执行器。
func New(store *db.Store, blob storage.Store, cfg *config.Config, opts Options) *Runner {
	if opts.Limit <= 0 {
		opts.Limit = 500
	}
	if cfg == nil {
		cfg = &config.Config{InstanceID: "yaji-backfill", PublicOrigin: "http://localhost"}
	}
	var svc *registry.Service
	if blob != nil {
		svc = registry.New(cfg, store, blob)
	}
	return &Runner{store: store, blob: blob, registry: svc, opts: opts}
}

// Report 返回最近一次 Run 的摘要（即使 Run 返回错误也保留已完成阶段的结果）。
func (r *Runner) Report() *Report { return r.report }

// Run 执行回填。dry-run 使用“单事务 + 末尾回滚”，保证元数据零写入、对象存储零写入。
func (r *Runner) Run(ctx context.Context) error {
	r.report = &Report{DryRun: r.opts.DryRun, CleanupOnly: r.opts.CleanupOnly, GeneratedAt: time.Now().UTC()}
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
	// P0-03：0010 会把 0008 前存量归档作品转 private；回填摘要输出清单供运维复核/通知 owner。
	// 表不存在（例如只迁移到 0008 的早期测试库）时忽略。
	rows, err := db.All[struct {
		WorkID string `db:"work_id"`
	}](ctx, r.store, `select work_id from p1_legacy_archived_privatized order by work_id`)
	if err == nil {
		for _, row := range rows {
			r.report.LegacyArchivedPrivatized = append(r.report.LegacyArchivedPrivatized, row.WorkID)
		}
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

// ---------- 旧对象存储迁移 ----------

// storageSelection 是存储阶段本批选择的版本 ID。
type storageSelection struct {
	ID string `db:"id"`
}

// hasMigrationStateTable 检测 0011 状态表是否已部署；老库/部分迁移库降级为
// “按 dist 空 + 旧 key 实际存在”判定，保证命令仍可运行但不谎报完成。
func (r *Runner) hasMigrationStateTable(ctx context.Context) bool {
	if r.stateChecked {
		return r.stateAvailable
	}
	r.stateChecked = true
	var exists bool
	if err := r.store.QueryRow(ctx, `select to_regclass('p1_legacy_migration_state') is not null`).Scan(&exists); err == nil {
		r.stateAvailable = exists
	}
	return r.stateAvailable
}

// upsertMigrationState 持久化单个版本的回填状态（R-03）。
func (r *Runner) upsertMigrationState(ctx context.Context, versionID, status, lastError, distSHA, manifestSHA, cursor string, legacyTotal, legacyRemaining int, verified, cleaned bool) error {
	if !r.hasMigrationStateTable(ctx) {
		return nil
	}
	_, err := r.store.Exec(ctx, `insert into p1_legacy_migration_state
		(version_id,status,attempts,last_error,dist_sha256,manifest_sha256,legacy_keys_total,legacy_keys_remaining,cursor,verified_at,cleaned_at)
		values($1,$2,1,nullif($3,'')::text,nullif($4,'')::text,nullif($5,'')::text,$6,$7,nullif($8,'')::text,
		       case when $9 then now() else null end, case when $10 then now() else null end)
		on conflict (version_id) do update set
			status=excluded.status,
			attempts=p1_legacy_migration_state.attempts+1,
			last_error=excluded.last_error,
			dist_sha256=coalesce(excluded.dist_sha256,p1_legacy_migration_state.dist_sha256),
			manifest_sha256=coalesce(excluded.manifest_sha256,p1_legacy_migration_state.manifest_sha256),
			legacy_keys_total=greatest(p1_legacy_migration_state.legacy_keys_total,excluded.legacy_keys_total),
			legacy_keys_remaining=excluded.legacy_keys_remaining,
			cursor=excluded.cursor,
			verified_at=coalesce(excluded.verified_at,p1_legacy_migration_state.verified_at),
			cleaned_at=coalesce(excluded.cleaned_at,p1_legacy_migration_state.cleaned_at),
			updated_at=now()`,
		versionID, status, lastError, distSHA, manifestSHA, legacyTotal, legacyRemaining, cursor, verified, cleaned)
	if err != nil {
		return fmt.Errorf("写入回填状态失败（version=%s status=%s）: %w", versionID, status, err)
	}
	return nil
}

// legacyKeysForVersion 返回迁移前旧对象的 key 列表（package + 每个文件）。
func legacyKeysForVersion(version *model.WorkVersion) []string {
	keys := make([]string, 0, len(version.Files)+1)
	keys = append(keys, storage.PackageKey(version.ID))
	for _, f := range version.Files {
		keys = append(keys, storage.FileKey(version.ID, f.Path))
	}
	return keys
}

// existingLegacyKeys 实际回读对象存储，返回仍存在的旧 key 及数量（R-03 完成条件）。
func (r *Runner) existingLegacyKeys(ctx context.Context, keys []string) (int, []string, error) {
	if r.blob == nil {
		return len(keys), keys, nil
	}
	existing := make([]string, 0)
	for _, key := range keys {
		// storage.Store 没有 Head/Exists；用 Get 区分存在/不存在（迁移对象都很小，
		// 且完成判定需要实际回读字节，Get 结果同时可用于后续校验）。
		_, err := r.blob.Get(ctx, key)
		if err == nil {
			existing = append(existing, key)
			continue
		}
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		return 0, nil, fmt.Errorf("检查旧对象 %s 失败: %w", key, err)
	}
	return len(existing), existing, nil
}

// verifyVersionObjects 回读 dist/manifest/文件字节并校验 sha256/size（R-03 完成条件）。
func (r *Runner) verifyVersionObjects(ctx context.Context, version *model.WorkVersion) error {
	if r.blob == nil {
		return errors.New("对象存储不可用，无法回读校验")
	}
	if version.DistSHA256 == nil || version.DistSize == nil || version.ManifestSHA256 == nil {
		return fmt.Errorf("版本 %s 分发包字段不完整", version.ID)
	}
	distKey, ok := storage.BlobKey(*version.DistSHA256)
	if !ok {
		return fmt.Errorf("版本 %s dist 摘要非法", version.ID)
	}
	data, err := r.blob.Get(ctx, distKey)
	if err != nil {
		return fmt.Errorf("回读 tarball %s 失败: %w", *version.DistSHA256, err)
	}
	if int64(len(data)) != *version.DistSize {
		return fmt.Errorf("tarball 大小 %d 与元数据 %d 不一致", len(data), *version.DistSize)
	}
	if bare, ok := storage.BareSHA256(*version.DistSHA256); !ok || storage.SHA256Hex(data) != bare {
		return fmt.Errorf("tarball 字节 SHA-256 与元数据不一致")
	}
	manifestKey, ok := storage.ManifestKey(*version.ManifestSHA256)
	if !ok {
		return fmt.Errorf("版本 %s manifest 摘要非法", version.ID)
	}
	mdata, err := r.blob.Get(ctx, manifestKey)
	if err != nil {
		return fmt.Errorf("回读 manifest %s 失败: %w", *version.ManifestSHA256, err)
	}
	if bare, ok := storage.BareSHA256(*version.ManifestSHA256); !ok || storage.SHA256Hex(mdata) != bare {
		return fmt.Errorf("manifest 字节 SHA-256 与元数据不一致")
	}
	for _, meta := range version.Files {
		key, ok := storage.BlobKey(meta.SHA256)
		if !ok {
			return fmt.Errorf("文件 %s 摘要非法", meta.Path)
		}
		fdata, err := r.blob.Get(ctx, key)
		if err != nil {
			return fmt.Errorf("回读文件 %s 失败: %w", meta.Path, err)
		}
		if int64(len(fdata)) != meta.Size {
			return fmt.Errorf("文件 %s 大小 %d 与元数据 %d 不一致", meta.Path, len(fdata), meta.Size)
		}
		if bare, ok := storage.BareSHA256(meta.SHA256); !ok || storage.SHA256Hex(fdata) != bare {
			return fmt.Errorf("文件 %s 字节 SHA-256 与元数据不一致", meta.Path)
		}
	}
	return nil
}

// storageCompletion 计算真正的完成条件：无未迁移版本、状态机全部 done、
// 所有旧 key 实际不存在、已迁移版本字节可回读且摘要一致。
func (r *Runner) storageCompletion(ctx context.Context) (int64, []string, error) {
	var problems []string
	counted := map[string]bool{}
	remaining := int64(0)
	countVersion := func(id, reason string) {
		if counted[id] {
			return
		}
		counted[id] = true
		remaining++
		problems = append(problems, reason)
	}
	pendingNoState := int64(0)
	if r.hasMigrationStateTable(ctx) {
		if err := r.store.QueryRow(ctx, `select count(*) from work_versions v
			where (v.dist_sha256 is null or v.manifest_sha256 is null)
			  and not exists (select 1 from p1_legacy_migration_state s where s.version_id=v.id)`).Scan(&pendingNoState); err != nil {
			return 0, nil, err
		}
	} else {
		var err error
		pendingNoState, err = r.pendingStorageVersions(ctx)
		if err != nil {
			return 0, nil, err
		}
	}
	if pendingNoState > 0 {
		problems = append(problems, fmt.Sprintf("%d 个版本仍缺 dist/manifest", pendingNoState))
	}
	remaining += pendingNoState
	stateDone := map[string]bool{}
	if r.hasMigrationStateTable(ctx) {
		rows, err := db.All[struct {
			VersionID string `db:"version_id"`
			Status    string `db:"status"`
			LastError string `db:"last_error"`
		}](ctx, r.store, `select version_id,status,coalesce(last_error,'') as last_error from p1_legacy_migration_state where status <> 'done' order by version_id`)
		if err != nil {
			return 0, nil, err
		}
		for _, row := range rows {
			countVersion(row.VersionID, fmt.Sprintf("版本 %s 回填状态=%s %s", row.VersionID, row.Status, row.LastError))
		}
		doneRows, err := db.All[struct {
			VersionID string `db:"version_id"`
		}](ctx, r.store, `select version_id from p1_legacy_migration_state where status='done'`)
		if err != nil {
			return 0, nil, err
		}
		for _, row := range doneRows {
			stateDone[row.VersionID] = true
		}
	}
	// 扫描所有已有 dist 的版本：旧 key 必须实际为 0；已登记 done 的版本还要求回读字节一致。
	versions, err := db.All[model.WorkVersion](ctx, r.store, `select * from work_versions where dist_sha256 is not null order by created_at, id`)
	if err != nil {
		return 0, nil, err
	}
	var residualTotal int
	for i := range versions {
		v := &versions[i]
		v.Decode()
		keys := legacyKeysForVersion(v)
		residual, existing, err := r.existingLegacyKeys(ctx, keys)
		if err != nil {
			remaining++
			problems = append(problems, fmt.Sprintf("版本 %s 旧对象检查失败: %v", v.ID, err))
			continue
		}
		residualTotal += residual
		if residual > 0 {
			countVersion(v.ID, fmt.Sprintf("版本 %s 旧对象残留 %d 个: %s", v.ID, residual, strings.Join(existing, ", ")))
		}
		if stateDone[v.ID] {
			if err := r.verifyVersionObjects(ctx, v); err != nil {
				countVersion(v.ID, fmt.Sprintf("版本 %s 回读校验失败: %v", v.ID, err))
			}
		}
	}
	r.report.Storage.CleanupScanned = len(versions)
	r.report.Storage.Residual = residualTotal
	return remaining, problems, nil
}

// backfillStorage 执行旧对象迁移；R-03：完成判定不再只看 dist 是否为空，
// 而是“状态机 done + 旧 key 实际 0 + 回读字节校验通过”，失败一定非零。
func (r *Runner) backfillStorage(ctx context.Context, dryRun bool) error {
	pending, err := r.pendingStorageVersions(ctx)
	if err != nil {
		return fmt.Errorf("统计待迁移版本失败: %w", err)
	}
	if r.opts.SkipStorage {
		r.report.Storage = StorageReport{Skipped: true, Remaining: pending}
		if pending > 0 {
			r.report.Warnings = append(r.report.Warnings,
				fmt.Sprintf("skip-storage：%d 个版本的旧对象未迁移，Registry/下载不可用；存储可用后必须重跑，不得签发布完成", pending))
		}
		return nil
	}
	if r.registry == nil || r.blob == nil {
		return fmt.Errorf("存储迁移需要对象存储（当前未初始化）")
	}
	var rows []storageSelection
	if r.opts.CleanupOnly {
		// cleanup-only 需扫描所有已有 dist 的版本（包括历史上没有状态行、只剩残留旧 key 的版本），
		// 不能只看 dist 为空，否则“提交后中断”的残留会被误判完成。
		rows, err = db.All[storageSelection](ctx, r.store, `select id from work_versions
			where dist_sha256 is not null and manifest_sha256 is not null
			order by created_at, id`)
	} else if r.hasMigrationStateTable(ctx) {
		rows, err = db.All[storageSelection](ctx, r.store, `select id from work_versions
			where dist_sha256 is null or manifest_sha256 is null
			   or exists (select 1 from p1_legacy_migration_state s where s.version_id=work_versions.id and s.status <> 'done')
			order by created_at, id limit $1`, r.opts.Limit)
	} else {
		rows, err = db.All[storageSelection](ctx, r.store, `select id from work_versions
			where dist_sha256 is null or manifest_sha256 is null
			order by created_at, id limit $1`, r.opts.Limit)
	}
	if err != nil {
		return fmt.Errorf("查询待迁移版本失败: %w", err)
	}
	var failures []string
	lastCursor := ""
	for _, row := range rows {
		version, verr := db.One[model.WorkVersion](ctx, r.store, `select * from work_versions where id=$1`, row.ID)
		if verr != nil {
			r.report.Storage.Failed++
			failures = append(failures, fmt.Sprintf("版本 %s 读取失败: %v", row.ID, verr))
			continue
		}
		version.Decode()
		keys := legacyKeysForVersion(version)
		if dryRun {
			plan, perr := r.registry.MigrateLegacyVersion(ctx, row.ID, true)
			if perr != nil {
				r.report.Storage.Failed++
				failures = append(failures, fmt.Sprintf("版本 %s 存储迁移计划失败: %v", row.ID, perr))
				continue
			}
			r.report.Storage.Migrated++
			r.report.Storage.Verified += boolInt(plan.Verified)
			r.report.Storage.Deleted += plan.RemovedLegacy
			lastCursor = row.ID
			continue
		}
		if err := r.upsertMigrationState(ctx, row.ID, "pending", "", "", "", row.ID, len(keys), len(keys), false, false); err != nil {
			failures = append(failures, err.Error())
			r.report.Storage.Failed++
			continue
		}
		plan, perr := r.registry.MigrateLegacyVersion(ctx, row.ID, false)
		residual, existing, rerr := r.existingLegacyKeys(ctx, keys)
		if rerr != nil {
			r.report.Storage.Failed++
			failures = append(failures, fmt.Sprintf("版本 %s 旧对象检查失败: %v", row.ID, rerr))
			_ = r.upsertMigrationState(ctx, row.ID, "failed", rerr.Error(), "", "", row.ID, len(keys), len(keys), false, false)
			continue
		}
		if perr != nil {
			r.report.Storage.Failed++
			failures = append(failures, fmt.Sprintf("版本 %s 存储迁移失败: %v", row.ID, perr))
			_ = r.upsertMigrationState(ctx, row.ID, "failed", perr.Error(), "", "", row.ID, len(keys), residual, false, false)
			continue
		}
		if !plan.Verified {
			r.report.Storage.Failed++
			failures = append(failures, fmt.Sprintf("版本 %s 未完成回读字节校验（不得判完成）", row.ID))
			_ = r.upsertMigrationState(ctx, row.ID, "cleanup_pending", "未完成回读字节校验", "", "", row.ID, len(keys), residual, false, false)
			continue
		}
		if residual > 0 {
			r.report.Storage.Failed++
			failures = append(failures, fmt.Sprintf("版本 %s 旧对象仍残留 %d 个，已删除 %d 个: %s",
				row.ID, residual, plan.RemovedLegacy, strings.Join(existing, ", ")))
			_ = r.upsertMigrationState(ctx, row.ID, "cleanup_pending",
				fmt.Sprintf("旧对象残留 %d 个", residual), plan.DistSHA256, plan.ManifestSHA256, row.ID, len(keys), residual, true, false)
			continue
		}
		r.report.Storage.Migrated++
		r.report.Storage.Verified++
		r.report.Storage.Deleted += plan.RemovedLegacy
		r.report.Storage.Items = append(r.report.Storage.Items, StorageItem{
			VersionID: plan.VersionID, WorkID: plan.WorkID,
			DistSHA256: plan.DistSHA256, DistSize: plan.DistSize, ManifestSHA256: plan.ManifestSHA256,
			Verified: plan.Verified, RemovedLegacy: plan.RemovedLegacy, Warnings: plan.Warnings,
		})
		if uerr := r.upsertMigrationState(ctx, row.ID, "done", "", plan.DistSHA256, plan.ManifestSHA256, row.ID, len(keys), 0, true, true); uerr != nil {
			failures = append(failures, uerr.Error())
			r.report.Storage.Failed++
		}
		lastCursor = row.ID
	}
	r.report.Storage.Cursor = lastCursor
	if !dryRun && lastCursor != "" && r.hasMigrationStateTable(ctx) {
		if _, err := r.store.Exec(ctx, `update p1_migration_progress set cursor=$1, run_id=$2, updated_at=now() where name='legacy_storage'`,
			lastCursor, r.report.GeneratedAt.Format(time.RFC3339)); err != nil {
			failures = append(failures, fmt.Sprintf("更新回填游标失败: %v", err))
		}
	}
	if dryRun {
		remaining := pending - int64(len(rows))
		if remaining < 0 {
			remaining = 0
		}
		r.report.Storage.Remaining = remaining
	} else {
		remaining, problems, cerr := r.storageCompletion(ctx)
		if cerr != nil {
			return fmt.Errorf("回填完成判定失败（不能签完成）: %w", cerr)
		}
		r.report.Storage.Remaining = remaining
		if len(problems) > 0 {
			r.report.Warnings = append(r.report.Warnings, problems...)
		}
	}
	if len(failures) > 0 {
		r.report.Failures = append(r.report.Failures, failures...)
		return fmt.Errorf("有 %d 个版本未完成旧对象迁移/校验/清理（exit 非零，schema 不应收紧）", len(failures))
	}
	r.report.Storage.Failed += 0
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

// pendingStorageVersions 返回仍缺 dist/manifest 的版本数（剩余/未完成判定）。
func (r *Runner) pendingStorageVersions(ctx context.Context) (int64, error) {
	var n int64
	err := r.store.QueryRow(ctx, `select count(*) from work_versions
		where dist_sha256 is null or manifest_sha256 is null`).Scan(&n)
	return n, err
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
