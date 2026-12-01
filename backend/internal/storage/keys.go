package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// P1 内容寻址对象布局（docs/registry-storage-mirror.md §2）：
//
//	blobs/sha256/<aa>/<bb>/<sha256>            # 文件、tarball、图片等所有字节
//	manifests/sha256/<aa>/<bb>/<sha256>.json  # 版本清单
//	tmp/uploads/<uploadId>/...                # 上传暂存，完成后清理
//
// 物理 key 不含 owner/slug/version：重命名安全、可去重、可安全镜像、无路径穿越。
const (
	BlobPrefix      = "blobs/sha256/"
	ManifestPrefix  = "manifests/sha256/"
	TmpUploadPrefix = "tmp/uploads/"
)

// CanonicalSHA256 把摘要规范化为对外/数据库统一的 "sha256:<64位小写hex>" 形式。
// 接受带前缀或不带前缀的输入；非法时返回 false。
func CanonicalSHA256(digest string) (string, bool) {
	bare, ok := BareSHA256(digest)
	if !ok {
		return "", false
	}
	return "sha256:" + bare, true
}

// BareSHA256 提取小写裸 hex 摘要（不带 "sha256:" 前缀）。
// 用于对象 key、manifest JSON（dist 包约定为裸 hex）与摘要比对。
func BareSHA256(digest string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(digest))
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) != sha256.Size*2 {
		return "", false
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", false
	}
	return s, true
}

// SHA256Hex 计算字节的裸 hex SHA-256。
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ContentAddressedKey 拼接 <prefix><aa>/<bb>/<hex><suffix>；摘要非法时返回 false。
func ContentAddressedKey(prefix, digest, suffix string) (string, bool) {
	bare, ok := BareSHA256(digest)
	if !ok {
		return "", false
	}
	return prefix + bare[0:2] + "/" + bare[2:4] + "/" + bare + suffix, true
}

// BlobKey 返回内容寻址 blob key：blobs/sha256/<aa>/<bb>/<sha256>。
func BlobKey(digest string) (string, bool) { return ContentAddressedKey(BlobPrefix, digest, "") }

// ManifestKey 返回版本清单 key：manifests/sha256/<aa>/<bb>/<sha256>.json。
func ManifestKey(digest string) (string, bool) {
	return ContentAddressedKey(ManifestPrefix, digest, ".json")
}

// TmpUploadKey 返回上传暂存 key：tmp/uploads/<uploadId>/<name>。
// uploadId 由服务端生成（ids.New），name 只允许单段文件名；调用方负责校验。
func TmpUploadKey(uploadID, name string) string {
	if name == "" {
		return TmpUploadPrefix + uploadID
	}
	return TmpUploadPrefix + uploadID + "/" + name
}
