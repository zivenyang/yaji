package mirror

import (
	"encoding/json"
	"fmt"
	"strings"
)

// manifestDoc 是 yaji/package-manifest/v1 的镜像侧解析子集。
type manifestDoc struct {
	Schema  string `json:"schema"`
	Package string `json:"package"`
	Version string `json:"version"`
	Dist    struct {
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	} `json:"dist"`
	Files []struct {
		Path   string `json:"path"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
}

// parseManifest 解析并校验版本清单，提取 dist 摘要与逐文件摘要供离线校验。
func parseManifest(body []byte) (*manifestInfo, error) {
	var doc manifestDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: manifest JSON 解析失败: %v", errUpstreamPayload, err)
	}
	if strings.TrimSpace(doc.Schema) != "" && doc.Schema != "yaji/package-manifest/v1" {
		return nil, fmt.Errorf("%w: 未知 manifest schema %q", errUpstreamPayload, doc.Schema)
	}
	version := strings.TrimSpace(doc.Version)
	if version == "" {
		return nil, fmt.Errorf("%w: manifest 缺少 version", errUpstreamPayload)
	}
	distDigest, err := normalizeDigest(doc.Dist.SHA256)
	if err != nil {
		return nil, fmt.Errorf("%w: manifest dist.sha256 不合法：%v", errUpstreamPayload, err)
	}
	info := &manifestInfo{
		Version:    version,
		DistSHA256: distDigest,
		DistSize:   doc.Dist.Size,
		Files:      make(map[string]manifestFile, len(doc.Files)),
	}
	for _, f := range doc.Files {
		path := strings.TrimPrefix(f.Path, "/")
		if path == "" {
			continue
		}
		digest, err := normalizeDigest(f.SHA256)
		if err != nil {
			return nil, fmt.Errorf("%w: manifest 文件 %q 的 sha256 不合法：%v", errUpstreamPayload, path, err)
		}
		if _, dup := info.Files[path]; dup {
			return nil, fmt.Errorf("%w: manifest 文件 %q 重复", errUpstreamPayload, path)
		}
		info.Files[path] = manifestFile{Size: f.Size, SHA256: digest}
	}
	return info, nil
}

// manifestDigestOf 计算 manifest 自身摘要（用于缓存自校验）。
func manifestDigestOf(body []byte) string { return sha256Hex(body) }
