// Package ids 生成带前缀的随机 ID，避免把数据库自增暴露给外部。
package ids

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

// New 返回形如 "wk_1a2b3c..." 的 ID。前缀不含下划线。
func New(prefix string) string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand 失败: %v", err))
	}
	// base32 无填充，小写，保持 ID 简洁且 URL 安全。
	out := make([]byte, 0, 20)
	for i := 0; i < len(b); i += 5 {
		var chunk uint64
		n := 0
		for j := 0; j < 5 && i+j < len(b); j++ {
			chunk = chunk<<8 | uint64(b[i+j])
			n++
		}
		bits := n * 8
		for bits >= 5 {
			bits -= 5
			out = append(out, alphabet[(chunk>>uint(bits))&31])
		}
		if bits > 0 {
			out = append(out, alphabet[(chunk<<uint(5-bits))&31])
		}
	}
	return prefix + "_" + string(out)
}

// Token 生成 base64url 随机令牌。n 为原始字节数。
// HexToken returns a lowercase DNS-safe label (hex), for host-mode preview tickets.
func HexToken(n int) string {
	return hex.EncodeToString(RandomBytes(n))
}

func Token(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand 失败: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// RandomBytes 生成随机字节。
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand 失败: %v", err))
	}
	return b
}

// Stable 返回用于开发 seed 的确定性 ID，仅 seed 使用。
func Stable(prefix, name string) string { return prefix + "_seed" + name }
