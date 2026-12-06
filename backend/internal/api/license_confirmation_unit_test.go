package api

import (
	"encoding/json"
	"testing"

	"yaji/internal/model"
)

func TestLegalStatusRequiresConfirmationForNewVersion(t *testing.T) {
	det := json.RawMessage(`{"needsConfirmation":true,"license":{"source":"yaji_manifest","confidence":"medium","conflict":true,"candidates":[]},"copyright":{"candidates":[]}}`)
	v := &model.WorkVersion{ID: "ver_1", Status: "ready", LicenseSource: "user",
		LegalDetection: det, LicenseConfirmationRequired: true}
	needs, conflict, details := legalStatusForVersion(v)
	if !needs || !conflict || details["versionId"] != "ver_1" {
		t.Fatalf("新冲突版本应要求确认: needs=%v conflict=%v details=%+v", needs, conflict, details)
	}
	v.LicenseConfirmation = json.RawMessage(`{"status":"confirmed","reason":"上游许可过渡"}`)
	if needs, conflict, _ := legalStatusForVersion(v); needs || conflict {
		t.Fatalf("已确认版本不应再阻断: needs=%v conflict=%v", needs, conflict)
	}
}

func TestOldVersionGrandfathered(t *testing.T) {
	v := &model.WorkVersion{ID: "ver_old", Status: "published", LicenseSource: "user",
		LegalDetection: json.RawMessage(`{"needsConfirmation":true,"license":{"conflict":true}}`)}
	if needs, _, _ := legalStatusForVersion(v); needs {
		t.Fatal("旧版本无 required 标记时不应因 licenseSource=user 被追溯阻断")
	}
}
