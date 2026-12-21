package mcp

import (
	"net/http"
	"slices"
	"strings"
)

// Profiles narrow discovery, not permissions. All calls still use ToolAccess
// and the application's current per-object policy.
const ProfileHeader = "X-Yaji-Profile"

var core = []string{"whoami", "get_gallery", "get_guide", "get_work", "get_version", "get_version_quality", "get_creation_recipe", "get_capability", "resolve_dependencies", "resolve_package", "search_works", "search_capabilities", "preview_reuse"}
var delivery = []string{"create_work", "create_version", "update_work", "update_version", "import_git_version", "create_upload", "issue_upload_grant", "complete_upload", "get_upload_status", "upload_part", "publish_version", "set_work_visibility", "set_work_cover", "list_my_works", "list_versions", "confirm_version_license", "get_approval", "get_operation", "preview_action", "start_task", "get_task", "advance_task", "list_licenses", "set_work_settings"}
var maintenance = []string{"get_exhibition", "edit_exhibition", "set_curation", "get_creator_impact", "set_representative_work", "fork_version", "get_work_stats", "list_my_issues", "list_issues", "get_issue", "create_issue", "comment_issue", "manage_issue", "record_version_evidence", "withdraw_version", "reissue_version", "get_work_analytics", "get_account_analytics", "list_notifications", "get_notification_preferences", "set_notification_preferences", "mark_notification_read", "list_issue_labels", "update_issue", "manage_issue_labels", "list_work_topics", "get_topic", "create_topic", "reply_to_topic", "manage_topic_issue", "submit_report", "list_my_reports"}

func profile(r *http.Request) string { return r.Header.Get(ProfileHeader) }
func inProfile(mode, name string) bool {
	if mode == "" || mode == "full" {
		return true
	}
	if !strings.HasPrefix(name, "yaji_") {
		return false
	}
	name = strings.TrimPrefix(name, "yaji_")
	switch mode {
	case "use":
		return slices.Contains(core, name)
	case "publish":
		return slices.Contains(core, name) || slices.Contains(delivery, name)
	case "maintain":
		return slices.Contains(core, name) || slices.Contains(delivery, name) || slices.Contains(maintenance, name)
	}
	return false
}

// Only trim fields on summary surfaces. Fixed-version and error replies stay
// complete, so a missing field never masquerades as a missing dependency.
func concise(name string, content map[string]any) map[string]any {
	obj, ok := content["object"].(map[string]any)
	if !ok {
		return content
	}
	pick := func(m map[string]any, keys ...string) map[string]any {
		out := map[string]any{}
		for _, k := range keys {
			if v, ok := m[k]; ok {
				out[k] = v
			}
		}
		return out
	}
	switch name {
	case "yaji_search_works", "yaji_list_my_works":
		items, ok := obj["items"].([]any)
		if !ok {
			return content
		}
		cards := make([]any, 0, len(items))
		for _, raw := range items {
			if c, ok := raw.(map[string]any); ok {
				cards = append(cards, pick(c, "id", "title", "packageName", "kind", "summary", "visibility", "state", "hasCapability", "methodTask", "defaultVersionId", "latestVersion", "draftVersionCount", "issues", "allowDownload"))
			}
		}
		obj = pick(obj, "nextCursor", "credits", "impact", "pick")
		obj["items"] = cards
	case "yaji_create_version", "yaji_publish_version", "yaji_import_git_version":
		v, ok := obj["version"].(map[string]any)
		if !ok {
			return content
		}
		obj = pick(obj, "workId", "versionId", "outcome", "status", "published", "publishError", "blockedReasons", "defaultVersionId", "latestVersionId", "licenseConflict", "approvalId")
		obj["version"] = pick(v, "id", "workId", "semver", "status", "digest", "dist", "prerelease", "licenseConflict", "licenseConfirmationRequired", "formatCheck", "publishedAt")
	default:
		return content
	}
	out := pick(content, "operationId", "objectId", "status", "nextSteps", "links", "outcome", "idempotentReplayed")
	out["object"] = obj
	out["summary"] = true
	return out
}
