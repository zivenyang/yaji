// yaji-admin 提供受控的首次管理员初始化、只读迁移状态/计划与数据保留清理。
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
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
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

func main() {
	action := "bootstrap"
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		action = os.Args[1]
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	fs := flag.NewFlagSet("yaji-admin", flag.ExitOnError)
	route := fs.String("route", "", "M5 登记摘要")
	name := fs.String("username", "", "本地用户名，密码从标准输入读取")
	member := fs.String("member", "", "经核验的本站成员 ID")
	provider := fs.String("provider", "", "外部来源登记名")
	issuer := fs.String("issuer", "", "已核验的精确 issuer")
	from := fs.String("from", "", "transition-identity 迁移前模式 oidc 或 direct")
	to := fs.String("to", "", "transition-identity 目标模式 direct 或 oidc")
	subject := fs.String("subject", "", "已核验的外部主体，oiam 须为平台 UUID")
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
	case "clients", "m5-status", "m5-suspend", "m5-resume", "m5-bind", "m5-unbind", "write-status", "local-bootstrap", "local-create", "local-reset", "bind", "unbind", "transition-identity", "restore-admin-check", "bootstrap", "status", "migrate-status", "migrate-plan", "cleanup", "cleanup-uploads", "verify-storage":
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q；可用 clients、m5-status、m5-suspend、m5-resume、m5-bind、m5-unbind、write-status、local-bootstrap、local-create、local-reset、bind、unbind、transition-identity、restore-admin-check、bootstrap、status、migrate-status、migrate-plan、cleanup、cleanup-uploads、verify-storage\n", action)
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
	case "clients", "m5-status":
		query := `select json_build_object('stream',r.stream,'route',r.route,'client_id',r.client_id,'display_name',label,'issuer',issuer,'mode',mode,
 'instance_id',instance_id,'resource',resource,'profile',profile,'scope',scope,'write',false,'enabled',enabled,'suspended',suspended,
 'epoch',epoch,'kids',key_ids,'issuer_kids',issuer_kids,
 'ready',enabled and not suspended and valid_after<=clock_timestamp() and not blocked and received=head and coalesce(checked_at>clock_timestamp()-interval '125 seconds',false),'received',received,'head',head,'blocked',blocked,'attempted_at',attempted_at,'checked_at',checked_at,
 'next_missing',case when head>received then received+1 end,'recent_check',coalesce(checked_at>clock_timestamp()-interval '125 seconds',false),
 'active_tokens',(select count(*) from m5_tokens t where t.route=r.route and revoked_at is null and expires_at>clock_timestamp()))
 from m5_registrations r join m5_streams using(stream) order by mode,issuer,client_id`
		if action == "clients" {
			query = `select json_build_object('kind',kind,'client_id',client_id,'profile',profile,'enabled',enabled,'resource',resource,'route',route)
 from (
  select 'oauth' as kind,id as client_id,'authorization_code' as profile,true as enabled,'' as resource,'' as route from oauth_clients
  union all select 'read', client_id,profile,enabled,resource,'' from trusted_clients
  union all select 'reviewed_write',client_id,profile,enabled,resource,route from write_registrations
  union all select 'm5_read',client_id,profile,enabled and not suspended,resource,route from m5_registrations join m5_streams using(stream)
 ) clients order by kind,client_id,route`
		}
		rows, e := store.Query(ctx, query)
		if e != nil {
			logger.Error("读取 M5 登记失败，请核对迁移头")
			os.Exit(1)
		}
		defer rows.Close()
		for rows.Next() {
			var raw []byte
			if rows.Scan(&raw) != nil {
				os.Exit(1)
			}
			fmt.Println(string(raw))
		}
		if rows.Err() != nil {
			os.Exit(1)
		}
		return
	case "m5-suspend", "m5-resume":
		if auth.New(store, cfg).SuspendM5(ctx, *route, action == "m5-suspend") != nil {
			logger.Error("M5 状态变更失败，请核对登记摘要和当前状态")
			os.Exit(1)
		}
		fmt.Println("M5 登记状态已变更并审计")
		return
	case "m5-bind", "m5-unbind":
		if cfg.ConfigurePlatform() != nil || auth.New(store, cfg).MapM5(ctx, *member, *issuer, *subject, action == "m5-bind") != nil {
			logger.Error("请核对双边来源、主体和成员")
			os.Exit(1)
		}
		fmt.Println("双边绑定已变更并审计")
		return
	case "write-status":
		rows, e := store.Query(ctx, `select profile,client_id,enabled,epoch,received,head,blocked,coalesce(checked_at>clock_timestamp()-interval '125 seconds',false), (select count(*) from reviewed_steps s where s.route=r.route and state='pending') from write_registrations r order by profile,client_id`)
		if e != nil {
			logger.Error("读取写登记失败，请先核对迁移头")
			os.Exit(1)
		}
		defer rows.Close()
		for rows.Next() {
			values, e := rows.Values()
			if e != nil {
				os.Exit(1)
			}
			printJSON(map[string]any{"profile": values[0], "client_id": values[1], "enabled": values[2], "epoch": values[3], "received": values[4], "head": values[5], "blocked": values[6], "recent_check": values[7], "unresolved": values[8]})
		}
		if rows.Err() != nil {
			os.Exit(1)
		}
		return
	case "restore-admin-check":
		// Read-only, including when invoked by restore-cutover --dry-run.
		if cfg.ConfigurePlatform() != nil {
			logger.Error("恢复目标登录来源配置无效")
			os.Exit(1)
		}
		bindings, err := auth.New(store, cfg).AdminLoginDigests(ctx)
		if err != nil || len(bindings) == 0 {
			logger.Error("未找到符合当前网页登录策略的活跃管理员")
			os.Exit(1)
		}
		if *jsonOut {
			printJSON(bindings)
		} else {
			fmt.Println("管理员网页登录登记检查通过，仍须实际登录核验")
		}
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
		if action == "bootstrap" && *provider != "" {
			if err = cfg.ConfigurePlatform(); err == nil && *issuer == "" {
				err = auth.New(store, cfg).BootstrapProvider(ctx, *provider, *subject)
			} else {
				err = errors.New("仅指定 provider")
			}
			if err != nil {
				logger.Error("外部管理员初始化失败，请检查登记与主体")
				os.Exit(1)
			}
			fmt.Println("外部管理员已登记，登录仍需来源核验")
			return
		}
		if action == "transition-identity" {
			if fs.NArg() != 0 || *member == "" || *provider == "" || *issuer == "" || *subject == "" || *from == "" || *to == "" {
				logger.Error("迁移须指定 -member -provider -issuer -subject -from -to")
				os.Exit(2)
			}
			if cfg.ConfigurePlatform() != nil || auth.New(store, cfg).TransitionIdentity(ctx, *member, *provider, *issuer, *subject, *from, *to) != nil {
				logger.Error("身份迁移失败，请核对成员、来源登记、主体和迁移方向")
				os.Exit(1)
			}
			fmt.Println("身份迁移已审计，原绑定授权已撤销")
			return
		}
		if action == "bind" || action == "unbind" {
			err = cfg.ConfigurePlatform()
			if err == nil {
				err = auth.New(store, cfg).MapIdentity(ctx, *member, *provider, *subject, action == "bind")
			}
			if err != nil {
				logger.Error("绑定变更失败，请核对来源、成员及身份状态")
				os.Exit(1)
			}
			fmt.Println("身份变更已审计")
			return
		}
		if strings.HasPrefix(action, "local-") {
			raw, e := io.ReadAll(io.LimitReader(os.Stdin, 259))
			if e != nil || len(raw) >= 259 || os.Getenv("YAJI_LOCAL_LOGIN") != "true" {
				logger.Error("请显式启用本地登录并从标准输入提供密码")
				os.Exit(1)
			}
			cfg.LocalLogin = true
			if e = auth.New(store, cfg).ManageLocal(ctx, action, *name, strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")); e != nil {
				logger.Error("本地账号操作失败", "error", e)
				os.Exit(1)
			}
			fmt.Println("本地账号操作已完成")
			return
		}
		if os.Getenv("YAJI_OIAM_ENABLED") == "false" {
			logger.Error("未启用 oiam")
			os.Exit(1)
		}
		if err := bootstrap(ctx, store, *issuer, *subject); err != nil {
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

func bootstrap(ctx context.Context, store *db.Store, issuer, subject string) error {
	if !auth.ValidMember(issuer, subject) || issuer != os.Getenv("YAJI_OIAM_ISSUER") {
		return errors.New("需指定与 YAJI_OIAM_ISSUER 一致的 HTTPS issuer 及有效平台 UUID")
	}
	now := time.Now().UTC()
	opID := ids.New("op")
	var userID string
	err := store.InTransaction(ctx, func(txCtx context.Context) error {
		u, err := auth.Member(txCtx, store, issuer, subject)
		if err != nil {
			return err
		}
		userID = u.ID
		if _, err = store.Exec(txCtx, `update users set role='admin',updated_at=now() where id=$1`, userID); err != nil {
			return err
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
	fmt.Printf("已授予成员 %s 管理员角色，仍需平台准入并登录。\n", userID)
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
