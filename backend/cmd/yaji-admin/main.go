// yaji-admin 提供受控的首次管理员初始化、只读迁移状态/计划与数据保留清理。
//
// 不存在默认管理员密码：密码必须由操作员通过文件或 stdin 提供，只用于本次
// Argon2id 哈希；重复执行不会创建第二个管理员。正式运行配置不自动 seed。
//
// 子命令（默认 bootstrap）：
//
//	bootstrap        首次管理员初始化（会执行待应用迁移）
//	status           列出管理员账号（会执行待应用迁移）
//	migrate-status   只读迁移状态（不执行迁移、不建表；-json / -require-current）
//	migrate-plan     只读迁移计划（不执行迁移；列出已应用/待应用/校验和/预计语句）
//	cleanup          数据保留清理（默认 dry-run；-execute 才删除）
//	cleanup-uploads  远程 MCP 上传生命周期清退：过期会话/消费回执/PUT 授权/暂存台账
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/stats"
	"yaji/internal/storage"
)

var usernameRe = func(v string) bool {
	return len(v) >= 3 && len(v) <= 32 && strings.Trim(v, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") == ""
}

func main() {
	action := "bootstrap"
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		action = os.Args[1]
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	fs := flag.NewFlagSet("yaji-admin", flag.ExitOnError)
	passwordFile := fs.String("password-file", os.Getenv("YAJI_ADMIN_PASSWORD_FILE"), "包含初始管理员密码的文件（推荐；也可用 stdin）")
	username := fs.String("username", envOr("YAJI_ADMIN_USERNAME", "admin"), "初始管理员用户名")
	displayName := fs.String("display-name", envOr("YAJI_ADMIN_DISPLAY_NAME", "雅集管理员"), "初始管理员显示名")
	migrationTimeout := fs.Duration("timeout", db.ResolveMigrationTimeout(0), "迁移执行总超时（默认取 YAJI_MIGRATION_TIMEOUT 或 5m）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出（migrate-plan/migrate-status/cleanup）")
	requireCurrent := fs.Bool("require-current", false, "migrate-status：有待应用/历史异常时以退出码 3 结束（升级预检用）")
	execute := fs.Bool("execute", false, "cleanup：真正删除（默认 dry-run，只统计）")
	notificationsDays := fs.Int("notifications-retention-days", 180, "cleanup：通知保留天数；0=跳过；默认只清理已读通知")
	includeUnread := fs.Bool("notifications-include-unread", false, "cleanup：未读通知也按保留期清理（危险，默认关闭）")
	auditDays := fs.Int("audit-retention-days", 0, "cleanup：审计保留天数；0=不清理；显式启用必须 >=365")
	ticketGrace := fs.Duration("ticket-grace", 24*time.Hour, "cleanup：票据过期后的额外保留期")
	uploadGrace := fs.Duration("upload-grace", 24*time.Hour, "cleanup：上传过期后的额外保留期")
	limit := fs.Int("limit", 200, "cleanup：每类本次最多处理条数（1–1000）；verify-storage：最多核对版本数")
	objectLimit := fs.Int("object-limit", 500, "verify-storage：本次最多回读的对象数（dist/manifest/files）")
	reportPath := fs.String("report", "", "cleanup：把报告 JSON 写到指定路径")
	_ = fs.Parse(os.Args[1:])
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	switch action {
	case "bootstrap", "status", "migrate-status", "migrate-plan", "cleanup", "cleanup-uploads", "verify-storage":
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q；可用 bootstrap、status、migrate-status、migrate-plan、cleanup、cleanup-uploads、verify-storage\n", action)
		os.Exit(2)
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Error("读取配置失败（命令需要与 yajid 相同的数据库配置）", "error", err)
		os.Exit(1)
	}
	timeout := *migrationTimeout
	ctxTimeout := 2 * time.Minute
	if action == "bootstrap" || action == "status" || action == "migrate-plan" || action == "migrate-status" {
		if timeout > 0 {
			ctxTimeout = timeout + time.Minute
		}
	} else if action == "cleanup" || action == "cleanup-uploads" {
		ctxTimeout = 5 * time.Minute
	} else if action == "verify-storage" {
		ctxTimeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), ctxTimeout)
	defer cancel()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("连接 PostgreSQL 失败", "error", err)
		os.Exit(1)
	}
	defer store.Close()

	switch action {
	case "migrate-plan":
		// 只读：不得在此之前自动迁移（dry-run 必须在零写状态观察真实库）。
		plan, err := db.PlanMigrations(ctx, store)
		if err != nil {
			logger.Error("读取迁移计划失败", "error", err)
			os.Exit(1)
		}
		if *jsonOut {
			printJSON(plan)
		} else {
			printPlan(plan)
		}
	case "migrate-status":
		status, err := db.ReadMigrationStatus(ctx, store)
		if err != nil {
			logger.Error("读取迁移状态失败", "error", err)
			os.Exit(1)
		}
		if *jsonOut {
			printJSON(status)
		} else {
			printStatus(status)
		}
		if *requireCurrent && !status.Healthy() {
			fmt.Fprintln(os.Stderr, "迁移状态不是最新/完整（-require-current 要求 head 一致且历史无异常）")
			os.Exit(3)
		}
	case "verify-storage":
		// 只读：不迁移、不写库、不写对象存储；用于备份恢复后固定版本对象 SHA-256 核对。
		report, err := verifyStorage(ctx, store, cfg, *limit, *objectLimit)
		if err != nil {
			logger.Error("存储核对失败", "error", err)
			os.Exit(1)
		}
		if *jsonOut {
			printJSON(report)
		} else {
			printStorageVerify(report)
		}
		if !report.ok() {
			logger.Error("存储核对发现问题", "failures", len(report.Failures), "missingBlobRows", len(report.MissingBlobRows), "refCountZero", len(report.RefCountZero))
			os.Exit(1)
		}
	case "cleanup-uploads":
		var blob storage.Store
		if *execute {
			s3store, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
			if err != nil {
				logger.Error("对象存储不可用，无法执行上传清理", "error", err)
				os.Exit(1)
			}
			blob = s3store
		}
		if err := runCleanupUploads(ctx, store, blob, *execute, *uploadGrace, *limit, *jsonOut); err != nil {
			logger.Error("上传生命周期清理失败", "error", err)
			os.Exit(1)
		}
	case "cleanup":
		if err := runCleanup(ctx, cfg, store, stats.RetentionOptions{
			DryRun:                     !*execute,
			NotificationRetentionDays:  *notificationsDays,
			IncludeUnreadNotifications: *includeUnread,
			AuditRetentionDays:         *auditDays,
			TicketGrace:                *ticketGrace,
			UploadGrace:                *uploadGrace,
			Limit:                      *limit,
		}, *reportPath, *jsonOut, logger); err != nil {
			logger.Error("保留清理失败", "error", err)
			os.Exit(1)
		}
	default:
		// bootstrap/status 保持既有语义：先迁移到 head 再执行。
		if err := db.MigrateWithOptions(ctx, store, db.MigrateOptions{Timeout: timeout}); err != nil {
			logger.Error("执行迁移失败", "error", err)
			os.Exit(1)
		}
		if action == "status" {
			if err := status(ctx, store); err != nil {
				logger.Error("读取管理员状态失败", "error", err)
				os.Exit(1)
			}
			return
		}
		if err := bootstrap(ctx, store, *username, *displayName, *passwordFile); err != nil {
			logger.Error("首次管理员初始化失败", "error", err)
			os.Exit(1)
		}
	}
}

func runCleanup(ctx context.Context, cfg *config.Config, store *db.Store, opts stats.RetentionOptions, reportPath string, jsonOut bool, logger *slog.Logger) error {
	// 未 -execute 时绝不连接 S3/删除对象；-execute 时对象存储不可用也只跳过 uploads 类，
	// 其余数据库保留清理继续（失败不破坏主业务）。
	var blob storage.Store
	if !opts.DryRun {
		s3store, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
		if err != nil {
			logger.Warn("对象存储不可用：本次跳过过期上传对象回收，其余类别继续", "error", err)
		} else {
			blob = s3store
		}
	}
	report, err := stats.CleanupRetention(ctx, store, blob, opts)
	if jsonOut || reportPath != "" {
		if reportPath != "" {
			if werr := writeJSONFile(reportPath, report); werr != nil {
				return werr
			}
		}
	}
	if jsonOut {
		printJSON(report)
	} else {
		printRetentionReport(report)
	}
	return err
}

func printPlan(plan *db.MigrationPlan) {
	fmt.Printf("迁移计划（DRY-RUN，只读，不写库）timeout=%s\n", plan.Timeout)
	fmt.Printf("  head=%d appliedHead=%d upToDate=%t schemaMigrations=%t lockHeld=%t\n",
		plan.Head, plan.AppliedHead, plan.UpToDate, plan.SchemaMigrationsExists, plan.MigrationLockHeld)
	if len(plan.Pending) > 0 {
		fmt.Println("  待应用：")
		for _, f := range plan.Pending {
			fmt.Printf("    %03d %-40s statements=%-3d size=%-8d sha256=%s\n", f.Version, f.Name, f.Statements, f.SizeBytes, f.SHA256)
		}
	} else {
		fmt.Println("  待应用：无")
	}
	checksumOK := 0
	for _, f := range plan.Applied {
		if f.ChecksumMatches != nil && *f.ChecksumMatches {
			checksumOK++
		}
	}
	fmt.Printf("  已应用=%d（校验和一致=%d 未记录=%d 不一致=%d 文件名不一致=%d）\n",
		len(plan.Applied), checksumOK, len(plan.UnrecordedChecksums), len(plan.ChecksumMismatches), len(plan.NameMismatches))
	if len(plan.UnknownApplied) > 0 {
		fmt.Printf("  未知已应用版本（当前程序无文件）：%v\n", plan.UnknownApplied)
	}
	for _, w := range plan.Warnings {
		fmt.Printf("  WARN %s\n", w)
	}
}

func printStatus(status *db.MigrationStatus) {
	fmt.Printf("迁移状态：head=%d appliedHead=%d pending=%d upToDate=%t healthy=%t schemaMigrations=%t lockHeld=%t timeout=%s\n",
		status.Head, status.AppliedHead, status.Pending, status.UpToDate, status.Healthy(),
		status.SchemaMigrationsExists, status.MigrationLockHeld, status.Timeout)
	if status.LastAppliedAt != nil {
		fmt.Printf("  lastAppliedAt=%s\n", status.LastAppliedAt.Format(time.RFC3339))
	}
	if len(status.ChecksumMismatches) > 0 {
		fmt.Printf("  校验和不一致版本（历史被改写，禁止继续）：%v\n", status.ChecksumMismatches)
	}
	if len(status.NameMismatches) > 0 {
		fmt.Printf("  文件名与记录不一致版本：%v\n", status.NameMismatches)
	}
	if len(status.UnknownApplied) > 0 {
		fmt.Printf("  未知已应用版本（可能降级运行）：%v\n", status.UnknownApplied)
	}
	if len(status.UnrecordedChecksums) > 0 {
		fmt.Printf("  尚未记录校验和的版本（下次迁移自动回填）：%v\n", status.UnrecordedChecksums)
	}
}

func printRetentionReport(report stats.RetentionReport) {
	mode := "DRY-RUN（未删除）"
	if !report.DryRun {
		mode = "EXECUTE"
	}
	fmt.Printf("数据保留清理：%s\n", mode)
	if report.LockSkipped {
		fmt.Println("  另一个保留清理正在运行（advisory lock 被占用），本次跳过")
		return
	}
	for _, c := range []stats.RetentionCategoryResult{report.Notifications, report.Audit, report.Tickets, report.Uploads} {
		if !c.Enabled {
			fmt.Printf("  %-13s 已禁用/跳过\n", c.Job)
			continue
		}
		state := "dry-run 候选"
		if !report.DryRun {
			state = "已删除"
		}
		fmt.Printf("  %-13s cutoff=%s 候选=%d %s=%d 失败=%d 剩余=%d",
			c.Job, c.Cutoff.Format(time.RFC3339), c.Candidates, state, c.Deleted, c.Failed, c.Remaining)
		if c.Error != "" {
			fmt.Printf(" error=%s", c.Error)
		}
		fmt.Println()
	}
	for _, failure := range report.Failures {
		fmt.Printf("  FAIL %s\n", failure)
	}
}

func printStorageVerify(report *storageVerifyReport) {
	fmt.Printf("存储核对（只读）：版本=%d 对象=%d 失败=%d 缺 blobs 行=%d ref_count=0=%d\n",
		report.VersionsChecked, report.ObjectsChecked, len(report.Failures), len(report.MissingBlobRows), len(report.RefCountZero))
	for _, failure := range report.Failures {
		fmt.Printf("  FAIL %s\n", failure)
	}
	if report.ok() {
		fmt.Println("  固定版本 dist/manifest/文件对象 SHA-256、大小、blobs 引用行全部一致。")
	}
}

func bootstrap(ctx context.Context, store *db.Store, username, displayName, passwordFile string) error {
	username = strings.TrimSpace(username)
	displayName = strings.TrimSpace(displayName)
	if !usernameRe(username) {
		return errors.New("管理员用户名必须为 3–32 位字母、数字、下划线、点或连字符")
	}
	if n := len([]rune(displayName)); n < 1 || n > 40 {
		return errors.New("管理员显示名必须为 1–40 个字符")
	}
	var adminCount int
	if err := store.QueryRow(ctx, `select count(*) from users where role='admin'`).Scan(&adminCount); err != nil {
		return fmt.Errorf("读取管理员数量失败: %w", err)
	}
	if adminCount > 0 {
		fmt.Println("已存在管理员账号，未创建任何新账号（初始化命令幂等）。如需新增管理员，请使用既有管理员在后台操作。")
		return nil
	}
	var existing int
	if err := store.QueryRow(ctx, `select count(*) from users where lower(username)=lower($1)`, username).Scan(&existing); err != nil {
		return fmt.Errorf("检查用户名失败: %w", err)
	}
	if existing > 0 {
		return fmt.Errorf("用户名 %q 已被普通账号占用；请换一个管理员用户名，不能用初始化提升既有账号", username)
	}
	password, err := readPassword(passwordFile)
	if err != nil {
		return err
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("生成密码哈希失败: %w", err)
	}
	now := time.Now().UTC()
	userID := ids.New("usr")
	opID := ids.New("op")
	err = store.InTransaction(ctx, func(txCtx context.Context) error {
		if _, err := store.Exec(txCtx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
			values($1,$2,$3,$4,'admin','active',$5,$5)`, userID, username, displayName, hash, now); err != nil {
			return fmt.Errorf("创建管理员失败: %w", err)
		}
		if _, err := store.Exec(txCtx, `insert into operations(id,action,actor_id,status,created_at,updated_at)
			values($1,'admin.bootstrap',null,'succeeded',$2,$2)`, opID, now); err != nil {
			return fmt.Errorf("写操作记录失败: %w", err)
		}
		if _, err := store.Exec(txCtx, `insert into audit(id,operation_id,actor_id,actor_type,action,target_type,target_id,result,meta,created_at)
			values($1,$2,null,'system','admin.bootstrap','user',$3,'success','{"source":"yaji-admin"}',$4)`,
			ids.New("aud"), opID, userID, now); err != nil {
			return fmt.Errorf("写审计失败: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Printf("首次管理员已初始化：%s（%s）。密码未打印、未写入日志。\n", username, userID)
	fmt.Println("请立即通过受控渠道交付凭据，并在首次登录后按部署策略轮换。")
	return nil
}

func status(ctx context.Context, store *db.Store) error {
	rows, err := store.Query(ctx, `select username, display_name, status, created_at from users where role='admin' order by created_at`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var username, display, state string
		var created time.Time
		if err := rows.Scan(&username, &display, &state, &created); err != nil {
			return err
		}
		found = true
		fmt.Printf("管理员 %s（%s）状态=%s 创建于 %s\n", username, display, state, created.UTC().Format(time.RFC3339))
	}
	if !found {
		fmt.Println("当前没有管理员账号。")
	}
	return rows.Err()
}

func readPassword(path string) (string, error) {
	var raw []byte
	var err error
	if strings.TrimSpace(path) != "" {
		raw, err = os.ReadFile(strings.TrimSpace(path))
		if err != nil {
			return "", fmt.Errorf("读取管理员密码文件失败: %w", err)
		}
	} else {
		fmt.Fprintln(os.Stderr, "从 stdin 读取初始管理员密码（不会回显）：")
		reader := bufio.NewReader(os.Stdin)
		line, rerr := reader.ReadString('\n')
		if rerr != nil && line == "" {
			return "", fmt.Errorf("读取管理员密码失败: %w", rerr)
		}
		raw = []byte(line)
	}
	password := strings.TrimRight(string(raw), "\r\n")
	if strings.TrimSpace(password) == "" {
		return "", errors.New("管理员密码为空；拒绝使用默认密码")
	}
	return password, nil
}

func validatePassword(v string) error {
	if len(v) < 10 || len(v) > 200 {
		return errors.New("管理员密码长度必须为 10–200 个字符")
	}
	return nil
}

func printJSON(v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Printf("%+v\n", v)
		return
	}
	fmt.Printf("%s\n", data)
}

func writeJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化报告失败: %w", err)
	}
	if err := os.WriteFile(path, data, 0o640); err != nil {
		return fmt.Errorf("写入报告 %s 失败: %w", path, err)
	}
	return nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
