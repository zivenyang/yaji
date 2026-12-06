package registry

import (
	"encoding/json"

	"yaji/internal/model"
)

// sourceManifestJSON 返回可写入公开 manifest 的来源字段；私有 URL/ref/path 由
// model.PublicSourceMeta 过滤，不会进入清单摘要。
func sourceManifestJSON(v *model.WorkVersion) json.RawMessage {
	if v == nil {
		return nil
	}
	meta := v.PublicSourceMeta()
	if len(meta) == 0 {
		return nil
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return nil
	}
	return body
}
