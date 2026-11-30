// yaji-admin 提供受控的首次管理员初始化与只读状态检查。
//
// 不存在默认管理员密码：密码必须由操作员通过文件或 stdin 提供，只用于本次
// Argon2id 哈希；重复执行不会创建第二个管理员。正式运行配置不自动 seed。
package main

import (
	"bufio"
	"context"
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
	_ = fs.Parse(os.Args[1:])
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("读取配置失败（初始化命令需要与 yajid 相同的数据库配置）", "error", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("连接 PostgreSQL 失败", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	if err := db.Migrate(ctx, store); err != nil {
		logger.Error("执行迁移失败", "error", err)
		os.Exit(1)
	}

	switch action {
	case "bootstrap":
		if err := bootstrap(ctx, store, *username, *displayName, *passwordFile); err != nil {
			logger.Error("首次管理员初始化失败", "error", err)
			os.Exit(1)
		}
	case "status":
		if err := status(ctx, store); err != nil {
			logger.Error("读取管理员状态失败", "error", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q；可用 bootstrap 或 status\n", action)
		os.Exit(2)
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

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}
