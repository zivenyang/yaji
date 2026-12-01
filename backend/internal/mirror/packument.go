package mirror

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"yaji/internal/semver"
)

// errUpstreamPayload 表示 origin 返回了无法解析/不满足契约的公开数据。
// 镜像不会把无法校验的数据写入缓存，也不会转发给客户端。
var errUpstreamPayload = errors.New("origin 返回的数据不符合 Registry 契约")

type distView struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Format string `json:"format"`
}

type packumentVersion struct {
	ID     string    `json:"id"`
	Semver string    `json:"semver"`
	Status string    `json:"status"`
	Dist   *distView `json:"dist"`
}

// packumentDoc 是镜像关心的 packument 子集：只用 origin 公开的 dist-tags/versions 做
// 版本 allowlist 与 dist 摘要校验，不复制用户、社交、统计等数据。
type packumentDoc struct {
	Package    string             `json:"package"`
	Owner      catalogOwner       `json:"owner"`
	Visibility string             `json:"visibility"`
	Archived   bool               `json:"archived"`
	DistTags   map[string]string  `json:"distTags"`
	Versions   []packumentVersion `json:"versions"`
	UpdatedAt  time.Time          `json:"updatedAt"`
}

func parsePackument(body []byte) (*packumentDoc, error) {
	var p packumentDoc
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("%w: packument JSON 解析失败: %v", errUpstreamPayload, err)
	}
	if strings.TrimSpace(p.Package) == "" {
		return nil, fmt.Errorf("%w: packument 缺少 package", errUpstreamPayload)
	}
	if len(p.Versions) == 0 {
		return nil, fmt.Errorf("%w: packument 没有可分发版本", errUpstreamPayload)
	}
	for i := range p.Versions {
		if strings.TrimSpace(p.Versions[i].Semver) == "" {
			return nil, fmt.Errorf("%w: packument 版本缺少 semver", errUpstreamPayload)
		}
		if p.Versions[i].Dist != nil && p.Versions[i].Dist.SHA256 != "" {
			digest, err := normalizeDigest(p.Versions[i].Dist.SHA256)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", errUpstreamPayload, err)
			}
			p.Versions[i].Dist.SHA256 = digest
		}
	}
	return &p, nil
}

// resolve 把 versionOrTag 解析为精确 SemVer（与 origin 一致：latest/next 或精确版，
// 绝不回退）。返回的 canonical 用于本地缓存键与后续 origin 请求路径。
func (p *packumentDoc) resolve(selector string) (canonical string, dist *distView, ok bool) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return "", nil, false
	}
	tag := strings.ToLower(strings.TrimPrefix(selector, "@"))
	if tag == "latest" || tag == "next" {
		sem, has := p.DistTags[tag]
		if !has || strings.TrimSpace(sem) == "" {
			return "", nil, false
		}
		return p.findVersion(sem)
	}
	return p.findVersion(selector)
}

func (p *packumentDoc) findVersion(selector string) (string, *distView, bool) {
	for i := range p.Versions {
		if p.Versions[i].Semver == selector {
			return p.Versions[i].Semver, p.Versions[i].Dist, true
		}
	}
	want, hasWant := semver.CanonicalExact(selector)
	if !hasWant {
		return "", nil, false
	}
	for i := range p.Versions {
		got, ok := semver.CanonicalExact(p.Versions[i].Semver)
		if ok && got == want {
			return p.Versions[i].Semver, p.Versions[i].Dist, true
		}
	}
	return "", nil, false
}

// versionSet 返回当前可分发版本的精确 SemVer 集合，用于清理已撤回/下架的版本缓存。
func (p *packumentDoc) versionSet() map[string]struct{} {
	out := make(map[string]struct{}, len(p.Versions))
	for _, v := range p.Versions {
		out[v.Semver] = struct{}{}
	}
	return out
}

// versionDist 返回某精确 SemVer 的 dist 摘要；不存在返回 nil。
func (p *packumentDoc) versionDist(version string) *distView {
	for i := range p.Versions {
		if p.Versions[i].Semver == version {
			return p.Versions[i].Dist
		}
	}
	return nil
}
