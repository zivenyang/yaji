package seed

import (
	"context"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"time"

	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/storage"
)

//go:embed agentfixture/SKILL.md
var weeklySkill []byte

//go:embed agentfixture/weekly.py
var weeklyRenderer []byte

// AgentAcceptance is explicit test-only seeding, not the standard dev seed.
// Both fixtures start genuinely broken and have no pre-recorded feedback/evidence.
func AgentAcceptance(ctx context.Context, cfg *config.Config, client string) error {
	if client != "claude" && client != "codex" {
		return fmt.Errorf("--agent-acceptance must be claude or codex")
	}
	if cfg.Mode != "intranet" || cfg.DevSeed ||
		!agentFixtureTarget(cfg.DatabaseURL, "/yaji_agent_"+client+"_test") ||
		!agentFixtureTarget(cfg.S3Endpoint, "") || cfg.S3Bucket != "yaji-agent-"+client+"-test" {
		return fmt.Errorf("agent fixture requires a dedicated loopback DB and bucket for %s; normal dev seed must be off", client)
	}
	issuer, subject := os.Getenv("YAJI_OIAM_ISSUER"), os.Getenv("YAJI_AGENT_OWNER_SUBJECT")
	if !auth.ValidMember(issuer, subject) {
		return fmt.Errorf("agent fixture requires YAJI_OIAM_ISSUER and YAJI_AGENT_OWNER_SUBJECT")
	}
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := db.Migrate(ctx, store); err != nil {
		return err
	}
	blob, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
	if err != nil {
		return err
	}
	if err := blob.EnsureBucket(ctx); err != nil {
		return err
	}
	var owner *model.User
	if err = store.InTransaction(ctx, func(ctx context.Context) error {
		var e error
		owner, e = auth.Member(ctx, store, issuer, subject)
		if e != nil {
			return e
		}
		if owner.Role != "member" || owner.Status != "active" {
			return fmt.Errorf("agent fixture requires an active ordinary owner")
		}
		return nil
	}); err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, fixture := range []struct{ slug, title, visibility string }{
		{"weekly", "周报速写", "public"},
		{"privateweekly", "周报速写 · 私有传输样本", "private"},
	} {
		workID := ids.Stable("wk", client+fixture.slug)
		sv := seedVersion{Semver: "v1.2.0", Filename: "weekly-notes.zip", Notes: "仅合成周报验收，固定原始快照", PublishedAt: now,
			Files: []artifacts.SourceFile{{Path: "SKILL.md", Data: weeklySkill}, {Path: "weekly.py", Data: weeklyRenderer}}}
		sw := seedWork{ID: workID, Slug: fixture.slug, Title: fixture.title, Kind: "skill", Owner: owner.ID,
			Summary: "用本地脚本把合成记录整理成可校验的周报。", Tags: []string{"合成验收"}, Visibility: fixture.visibility, Versions: []seedVersion{sv}}
		var conflicts bool
		if err = store.QueryRow(ctx, `select exists(select from works where id=$1 and owner_id<>$2)`, workID, owner.ID).Scan(&conflicts); err != nil || conflicts {
			return fmt.Errorf("fixture owner mismatch or unavailable")
		}
		if _, _, _, err := ensureWork(ctx, store, blob, sw, now); err != nil {
			return err
		}
		versionID := seedVersionID(workID, sv.Semver)
		v, err := db.One[model.WorkVersion](ctx, store, `select * from work_versions where id=$1`, versionID)
		if err != nil {
			return err
		}
		if v.DistSHA256 == nil {
			return fmt.Errorf("fixture dist missing")
		}
		fmt.Printf("fixture=%s work=%s version=%s digest=%s distSha256=%s\n", fixture.slug, workID, versionID, v.Digest, *v.DistSHA256)
	}
	return nil
}

func agentFixtureTarget(raw, path string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		return false
	}
	return u.Path == path && (path == "" || u.Scheme == "postgres" || u.Scheme == "postgresql")
}
