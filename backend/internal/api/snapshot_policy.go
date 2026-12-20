package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"yaji/internal/httpx"
)

// A request-level opt-in for clients that want accidental omissions to fail.
// The header never replaces authorization or validation of a supplied snapshot.
const requireSnapshotHeader = "X-Yaji-Require-Snapshot"

func checkSnapshotRequirement(r *http.Request, expected json.RawMessage, autoPublish bool) *httpx.APIError {
	values := r.Header.Values(requireSnapshotHeader)
	if len(values) == 0 || (len(values) == 1 && values[0] == "0") {
		return nil
	}
	if len(values) != 1 || values[0] != "1" {
		return httpx.Err(http.StatusBadRequest, "invalid", "X-Yaji-Require-Snapshot 只接受单个 1 或 0")
	}
	if autoPublish {
		return httpx.ErrDetails(http.StatusConflict, "snapshot_required", "自动发版无法预览固定版，请先以 publish=false 建稿，再单独预览和提交发版", map[string]any{"nextAction": "create_draft"})
	}
	var value string
	if json.Unmarshal(expected, &value) != nil || strings.TrimSpace(value) == "" {
		return httpx.ErrDetails(http.StatusConflict, "snapshot_required", "本次操作要求预览，请核对影响并提供 expectedSnapshot", map[string]any{"nextAction": "preview"})
	}
	return nil
}

// Only external MCP calls enter this guard. A task dispatches the underlying
// command after validating its own snapshot under lock, without a second check.
func checkToolSnapshotRequirement(r *http.Request, name string, args map[string]json.RawMessage) *httpx.APIError {
	if len(r.Header.Values(requireSnapshotHeader)) == 0 {
		return nil
	}
	text := func(key string) string {
		var value string
		_ = json.Unmarshal(args[key], &value)
		return strings.TrimSpace(value)
	}
	switch name {
	case "yaji_create_version", "yaji_reissue_version":
		// Reissue defaults to publishing AND withdrawing its predecessor.
		var publish *bool
		_ = json.Unmarshal(args["publish"], &publish)
		if (publish == nil && name == "yaji_reissue_version") || (publish != nil && *publish) {
			return checkSnapshotRequirement(r, nil, true)
		}
		return nil
	case "yaji_advance_task":
		switch text("action") {
		case "publish", "share", "resolve":
		default:
			return nil
		}
	case "yaji_manage_issue":
		if text("action") != "resolve" {
			return nil
		}
	case "yaji_set_work_visibility":
		if text("visibility") != "public" {
			return nil
		}
	case "yaji_publish_version":
	default:
		return nil
	}
	return checkSnapshotRequirement(r, args["expectedSnapshot"], false)
}
