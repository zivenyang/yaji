package dist

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ManifestSchema 是版本清单的固定 schema 标识。
const ManifestSchema = "yaji/package-manifest/v1"

// Manifest 是版本清单：由服务端根据文件清单与版本元数据生成，作者不能自定义。
// 只含版本文件，不含 tarball 自身，避免自引用。
type Manifest struct {
	Schema    string          `json:"schema"`
	Package   string          `json:"package"`
	Version   string          `json:"version"`
	Kind      string          `json:"kind"`
	Dist      DistRef         `json:"dist"`
	Files     []FileRef       `json:"files"`
	License   json.RawMessage `json:"license,omitempty"`
	Copyright json.RawMessage `json:"copyright,omitempty"`
	Source    json.RawMessage `json:"source,omitempty"`
	Tool      string          `json:"tool"`
}

// DistRef 是 tarball 摘要引用；SHA256 使用对外统一的 "sha256:<hex>" 形式。
type DistRef struct {
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	ContentType string `json:"contentType"`
	Format      string `json:"format"`
}

// BuildManifest 用确定性 Result 与已排序文件生成清单，并返回规范化 JSON 与摘要。
// files 的摘要按路径升序写入，保证同一组文件得到同一 manifest_sha256。
func BuildManifest(d *Result, pkg, version, kind string, files []File, license, copyright json.RawMessage, source ...json.RawMessage) ([]byte, string, error) {
	if d == nil {
		return nil, "", fmt.Errorf("dist: 缺少 tarball 结果")
	}
	if pkg == "" || version == "" || kind == "" {
		return nil, "", fmt.Errorf("dist: 清单缺少 package/version/kind")
	}
	refs := make([]FileRef, 0, len(files))
	for _, f := range files {
		ref := Ref(f)
		ref.SHA256 = prefixed(ref.SHA256)
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Path < refs[j].Path })
	m := Manifest{
		Schema:  ManifestSchema,
		Package: pkg,
		Version: version,
		Kind:    kind,
		Dist: DistRef{
			SHA256:      prefixed(d.SHA256),
			Size:        d.Size,
			ContentType: ContentType,
			Format:      d.Format,
		},
		Files:     refs,
		License:   normalizeRaw(license),
		Copyright: normalizeRaw(copyright),
		Tool:      ToolVersion,
	}
	if len(source) > 0 {
		m.Source = normalizeRaw(source[0])
	}
	body, err := EncodeManifest(m)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(body)
	return body, hex.EncodeToString(sum[:]), nil
}

// EncodeManifest 输出规范化 JSON：字段顺序固定、不转义 HTML、无多余空白。
func EncodeManifest(m Manifest) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, fmt.Errorf("dist: 编码清单失败: %w", err)
	}
	// json.Encoder 追加一个换行；去掉它保证摘要只由内容决定。
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// prefixed 把裸 hex 摘要规范化为 "sha256:<hex>"；已带前缀则原样返回。
func prefixed(digest string) string {
	if strings.HasPrefix(digest, "sha256:") {
		return digest
	}
	return "sha256:" + digest
}

// normalizeRaw 把空 JSON 视作未声明字段，避免 "null" 进入清单摘要。
func normalizeRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	return raw
}
