package storage

import (
	"context"
	"testing"
)

// Memory 实现的 BucketHealth 恒可用；S3 实现走只读 HeadBucket（集成环境验证）。
func TestMemoryBucketHealth(t *testing.T) {
	m := NewMemory()
	if err := m.BucketHealth(context.Background()); err != nil {
		t.Fatalf("Memory BucketHealth 应恒可用: %v", err)
	}
}
