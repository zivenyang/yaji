package main

// 本文件是 R-03 故障注入钩子：只用于集成/CLI 负控，生产环境不得设置
// YAJI_BACKFILL_FAULT。通过包装对象存储模拟“提交后删除失败 / 回读失败”，
// 用来验证 CLI 在 dist 已写库但旧对象残留/不可回读时确实非零退出。
//
// 取值：
//   delete:<key 子串>  Delete 匹配子串的 key 返回错误（模拟提交后清理失败/中断）
//   get:<key 子串>     Get 匹配子串的 key 返回错误（模拟回读校验失败）

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"yaji/internal/storage"
)

type faultStore struct {
	storage.Store
	getSubstr    string
	deleteSubstr string
}

func (f *faultStore) Get(ctx context.Context, key string) ([]byte, error) {
	if f.getSubstr != "" && strings.Contains(key, f.getSubstr) {
		return nil, fmt.Errorf("注入故障：Get %s 不可达", key)
	}
	return f.Store.Get(ctx, key)
}

func (f *faultStore) Delete(ctx context.Context, key string) error {
	if f.deleteSubstr != "" && strings.Contains(key, f.deleteSubstr) {
		return errors.New("注入故障：Delete 失败")
	}
	return f.Store.Delete(ctx, key)
}

func wrapBackfillFaults(store storage.Store) storage.Store {
	spec := strings.TrimSpace(os.Getenv("YAJI_BACKFILL_FAULT"))
	if spec == "" {
		return store
	}
	kind, substr, ok := strings.Cut(spec, ":")
	if !ok || substr == "" {
		return store
	}
	switch kind {
	case "get":
		return &faultStore{Store: store, getSubstr: substr}
	case "delete":
		return &faultStore{Store: store, deleteSubstr: substr}
	default:
		return store
	}
}
