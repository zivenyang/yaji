package registry_test

// P4 孤儿对象扫描集成测试：验证 R-03 数据安全边界——
// S3 对象存在但 blobs 缺行时，只有在“版本实际引用次数为 0”时才允许 -execute 删除；
// 仍被 dist/manifest/files 引用的对象永远保留并显式报告，避免丢失唯一字节副本。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"yaji/internal/ids"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

func digestOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestScanOrphansNeverDeletesReferencedObjects(t *testing.T) {
	store := newIsolatedStore(t)
	ctx := context.Background()
	nonce := strings.TrimPrefix(ids.New("t"), "t_")
	memory := storage.NewMemory()

	orphanDigest := digestOf("orphan-bytes-" + nonce)
	fileDigest := digestOf("file-bytes-" + nonce)
	manifestDigest := digestOf("manifest-bytes-" + nonce)
	distDigest := digestOf("dist-bytes-" + nonce)
	distSize := int64(len("dist-bytes-" + nonce))
	orphanKey, _ := storage.BlobKey(orphanDigest)
	fileKey, _ := storage.BlobKey(fileDigest)
	manifestKey, _ := storage.ManifestKey(manifestDigest)
	distKey, _ := storage.BlobKey(distDigest)
	for key, body := range map[string]string{
		orphanKey: "orphan", fileKey: "file", manifestKey: "manifest", distKey: "dist-bytes-" + nonce,
	} {
		if err := memory.Put(ctx, key, []byte(body), "application/octet-stream"); err != nil {
			t.Fatalf("写对象 %s 失败: %v", key, err)
		}
	}

	userID := "usr_orphan_" + nonce
	workID := "wk_orphan_" + nonce
	versionID := "ver_orphan_" + nonce
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users (id, username, display_name, issuer,subject, role, status, created_at, updated_at)
		values ($1,$2,'孤儿扫描测试','https://test.invalid',gen_random_uuid(),'member','active',now(),now())`, userID, "orphan"+nonce); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works (id, owner_id, title, visibility, slug, created_at, updated_at)
		values ($1,$2,'孤儿扫描作品','private',$3,now(),now())`, workID, userID, "orphan-"+nonce); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	// 版本引用 manifest 与 file，但 blobs 表故意不建行（模拟历史/恢复不完整）。
	if _, err := store.Exec(ctx, `insert into work_versions
		(id, work_id, semver, status, digest, dist_sha256, dist_size, manifest_sha256, files, created_at)
		values ($1,$2,'1.0.0','published','sha256:test',$3,$4,$5,$6::jsonb,now())`,
		versionID, workID, distDigest, distSize, manifestDigest, `[{"path":"a.txt","size":4,"sha256":"`+fileDigest+`"}]`); err != nil {
		t.Fatalf("插入版本失败: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `delete from works where id=$1`, workID)
		_, _ = store.Exec(context.Background(), `delete from users where id=$1`, userID)
	})

	oldTime := now.Add(-48 * time.Hour)
	lister := func(ctx context.Context, prefix string) ([]registry.ObjectInfo, bool, error) {
		var out []registry.ObjectInfo
		for _, key := range memory.Keys() {
			if !strings.HasPrefix(key, prefix) {
				continue
			}
			out = append(out, registry.ObjectInfo{Key: key, LastModified: oldTime})
		}
		return out, false, nil
	}
	blobs := registry.NewBlobs(memory, store)

	dry, err := blobs.ScanOrphans(ctx, lister, registry.OrphanScanOptions{
		DryRun: true, Grace: time.Hour, Now: now,
	})
	if err != nil {
		t.Fatalf("dry-run 孤儿扫描失败: %v", err)
	}
	if len(dry.Orphans) != 4 {
		t.Fatalf("孤儿候选=%d，期望 4（一个真孤儿 + 三个仍被引用）: %+v", len(dry.Orphans), dry.Orphans)
	}
	byDigest := map[string]registry.OrphanObject{}
	for _, o := range dry.Orphans {
		byDigest[o.SHA256] = o
	}
	if o := byDigest[orphanDigest]; !o.Deletable {
		t.Fatalf("无引用孤儿对象应可删除: %+v", o)
	}
	for _, digest := range []string{fileDigest, manifestDigest, distDigest} {
		o, ok := byDigest[digest]
		if !ok {
			t.Fatalf("仍被引用的 %s 未进入孤儿候选报告", digest)
		}
		if o.Deletable {
			t.Fatalf("仍被版本引用的对象 %s 不应标记可删除: %+v", digest, o)
		}
		if !strings.Contains(o.Reason, "仍被版本引用") {
			t.Fatalf("对象 %s 缺少“仍被引用”原因: %q", digest, o.Reason)
		}
	}
	if !containsString(dry.RefCountMissing, fileDigest) || !containsString(dry.RefCountMissing, manifestDigest) || !containsString(dry.RefCountMissing, distDigest) {
		t.Fatalf("RefCountMissing 未报告被引用但缺行摘要: %+v", dry.RefCountMissing)
	}
	if !containsString(dry.MissingManifests, manifestDigest) {
		t.Fatalf("MissingManifests 未报告 manifest 缺行: %+v", dry.MissingManifests)
	}

	// -execute：只允许删除真正的无引用孤儿，仍被引用的对象必须保留。
	exec, err := blobs.ScanOrphans(ctx, lister, registry.OrphanScanOptions{
		DryRun: false, Grace: time.Hour, Now: now,
	})
	if err != nil {
		t.Fatalf("execute 孤儿扫描失败: %v", err)
	}
	if len(exec.Deleted) != 1 || exec.Deleted[0] != orphanKey {
		t.Fatalf("execute 删除列表=%v，期望仅 %s", exec.Deleted, orphanKey)
	}
	if _, err := memory.Get(ctx, orphanKey); err == nil {
		t.Fatal("无引用孤儿对象应被删除")
	}
	for _, key := range []string{fileKey, manifestKey, distKey} {
		if _, err := memory.Get(ctx, key); err != nil {
			t.Fatalf("仍被引用的对象 %s 被误删: %v", key, err)
		}
	}
	if !containsString(exec.SkippedReferenced, fileDigest) || !containsString(exec.SkippedReferenced, manifestDigest) || !containsString(exec.SkippedReferenced, distDigest) {
		t.Fatalf("execute 未报告跳过的引用对象: %+v", exec.SkippedReferenced)
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
