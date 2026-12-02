// Package storage 封装对象存储。生产使用 RustFS 的 S3 兼容接口；测试用内存实现。
package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// ErrNotFound 表示对象不存在。
var ErrNotFound = errors.New("object not found")

// Store 是制品对象的最小接口。所有读取结果都在内存中（首版单包上限 10MiB）。
type Store interface {
	EnsureBucket(ctx context.Context) error
	// BucketHealth 是只读存活探测：确认 bucket 存在/可访问，不创建、不写入。
	// 与 Get 的 404 归一不同：bucket 缺失/无权限必须返回错误，供 /healthz 区分“缺桶”与“缺 key”。
	BucketHealth(ctx context.Context) error
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
	Copy(ctx context.Context, srcKey, dstKey, contentType string) error
}

// S3 是 RustFS/AWS S3 实现。使用 path-style，私桶，不生成公开 URL。
type S3 struct {
	client *s3.Client
	bucket string
}

// NewS3 创建 S3 客户端。
func NewS3(ctx context.Context, endpoint, accessKey, secretKey, bucket, region string) (*S3, error) {
	if region == "" {
		region = "us-east-1"
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKey, secretKey, "")),
	)
	if err != nil {
		return nil, fmt.Errorf("初始化 S3 配置失败: %w", err)
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})
	return &S3{client: client, bucket: bucket}, nil
}

// BucketHealth 只做 HeadBucket 只读探测（不创建桶），供健康检查区分桶级/对象级失败。
func (s *S3) BucketHealth(ctx context.Context) error {
	if _, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)}); err != nil {
		return fmt.Errorf("bucket 健康探测失败: %w", err)
	}
	return nil
}

// EnsureBucket 自动创建私有 bucket（HeadBucket -> CreateBucket）。RustFS 默认私有。
func (s *S3) EnsureBucket(ctx context.Context) error {
	if _, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)}); err == nil {
		return nil
	}
	_, err := s.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(s.bucket)})
	if err != nil {
		var already *types.BucketAlreadyOwnedByYou
		var exists *types.BucketAlreadyExists
		if errors.As(err, &already) || errors.As(err, &exists) {
			return nil
		}
		return fmt.Errorf("创建 S3 bucket %q 失败: %w", s.bucket, err)
	}
	return nil
}

func (s *S3) Put(ctx context.Context, key string, data []byte, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		Body:          bytes.NewReader(data),
		ContentLength: aws.Int64(int64(len(data))),
		ContentType:   aws.String(contentType),
	})
	if err != nil {
		return fmt.Errorf("写入对象存储失败: %w", err)
	}
	return nil
}

// MaxObjectReadBytes 是单对象读取上限。S-01 裁决允许最大 100 MiB 制品；
// 预留少量包结构/元数据开销，避免 32 MiB 旧截断导致大包读取失败。
const MaxObjectReadBytes = 128 << 20

func (s *S3) Get(ctx context.Context, key string) ([]byte, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(key),
	})
	if err != nil {
		var nsk *types.NoSuchKey
		var nf *types.NotFound
		if errors.As(err, &nsk) || errors.As(err, &nf) || strings.Contains(err.Error(), "StatusCode: 404") {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("读取对象存储失败: %w", err)
	}
	defer out.Body.Close()
	data, err := io.ReadAll(io.LimitReader(out.Body, MaxObjectReadBytes))
	if err != nil {
		return nil, fmt.Errorf("读取对象存储内容失败: %w", err)
	}
	return data, nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		return fmt.Errorf("删除对象失败: %w", err)
	}
	return nil
}

// Copy 使用 Get+Put 实现，避免不同 S3 兼容实现对 CopySource 编码的差异。
func (s *S3) Copy(ctx context.Context, srcKey, dstKey, contentType string) error {
	data, err := s.Get(ctx, srcKey)
	if err != nil {
		return err
	}
	return s.Put(ctx, dstKey, data, contentType)
}

// Memory 是测试用实现，不计入生产拓扑。
type Memory struct {
	mu      sync.RWMutex
	objects map[string]memoryObject
}

type memoryObject struct {
	data        []byte
	contentType string
}

func NewMemory() *Memory { return &Memory{objects: map[string]memoryObject{}} }

func (m *Memory) EnsureBucket(context.Context) error { return nil }

// BucketHealth 内存实现恒可用。
func (m *Memory) BucketHealth(context.Context) error { return nil }

func (m *Memory) Put(_ context.Context, key string, data []byte, contentType string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := append([]byte(nil), data...)
	m.objects[key] = memoryObject{data: cp, contentType: contentType}
	return nil
}

func (m *Memory) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	o, ok := m.objects[key]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), o.data...), nil
}

func (m *Memory) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

func (m *Memory) Copy(ctx context.Context, srcKey, dstKey, contentType string) error {
	data, err := m.Get(ctx, srcKey)
	if err != nil {
		return err
	}
	return m.Put(ctx, dstKey, data, contentType)
}

// Keys 返回全部键（测试断言用）。
func (m *Memory) Keys() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.objects))
	for k := range m.objects {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// PackageKey / FileKey 统一对象键约定。路径本身已在制品校验中拒绝穿越。
func PackageKey(versionID string) string    { return "versions/" + versionID + "/package" }
func FileKey(versionID, path string) string { return "versions/" + versionID + "/files/" + path }
func UploadKey(uploadID string) string      { return "uploads/" + uploadID + "/package" }
