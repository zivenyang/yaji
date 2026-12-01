package versionpipe_test

import (
	"testing"

	"yaji/internal/versionpipe"
)

func TestDecidePublicExposure(t *testing.T) {
	base := versionpipe.PublicExposureFacts{
		Status: "published", LicenseSource: "", LicenseConfidence: "high",
	}
	cases := []struct {
		name    string
		mutate  func(*versionpipe.PublicExposureFacts)
		exposed bool
		reason  string
	}{
		{"已发布未声明协议正例", func(f *versionpipe.PublicExposureFacts) {}, true, "ok"},
		{"已发布作者确认", func(f *versionpipe.PublicExposureFacts) { f.LicenseSource = "user" }, true, "ok"},
		{"法务冲突未确认", func(f *versionpipe.PublicExposureFacts) { f.LegalConflict = true }, false, "legal_conflict"},
		{"法务冲突但作者确认", func(f *versionpipe.PublicExposureFacts) {
			f.LegalConflict = true
			f.LicenseSource = "user"
		}, true, "ok"},
		{"低置信未确认", func(f *versionpipe.PublicExposureFacts) { f.LicenseConfidence = "low" }, false, "legal_unconfirmed"},
		{"待确认未确认", func(f *versionpipe.PublicExposureFacts) { f.LegalNeedsConfirmation = true }, false, "legal_unconfirmed"},
		{"待确认后作者确认", func(f *versionpipe.PublicExposureFacts) {
			f.LegalNeedsConfirmation = true
			f.LicenseConfidence = "low"
			f.LicenseSource = "user"
		}, true, "ok"},
		{"扫描阻断", func(f *versionpipe.PublicExposureFacts) { f.ScanBlocked = true }, false, "scan_blocked"},
		{"扫描阻断已确认也隐藏", func(f *versionpipe.PublicExposureFacts) {
			f.ScanBlocked = true
			f.LicenseSource = "user"
		}, false, "scan_blocked"},
		{"撤回", func(f *versionpipe.PublicExposureFacts) { f.Status = "withdrawn" }, false, "status_withdrawn"},
		{"隔离", func(f *versionpipe.PublicExposureFacts) { f.Status = "quarantined" }, false, "status_quarantined"},
		{"未发布", func(f *versionpipe.PublicExposureFacts) { f.Status = "ready" }, false, "status_ready"},
		{"空状态", func(f *versionpipe.PublicExposureFacts) { f.Status = "" }, false, "status_unknown"},
		{"大小写状态", func(f *versionpipe.PublicExposureFacts) { f.Status = " PUBLISHED " }, true, "ok"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			f := base
			tt.mutate(&f)
			got := versionpipe.DecidePublicExposure(f)
			if got.Exposed != tt.exposed || got.Reason != tt.reason {
				t.Fatalf("DecidePublicExposure = %+v, want exposed=%v reason=%s", got, tt.exposed, tt.reason)
			}
			if versionpipe.PubliclyExposable(f) != tt.exposed {
				t.Fatalf("PubliclyExposable 与 Decide 不一致")
			}
		})
	}
}

func TestExposureFactsFromVersion(t *testing.T) {
	// 法务 JSON 与扫描 findings 的解析必须与 workspace 投影一致。
	f := versionpipe.ExposureFactsFromVersion("published", "", []byte(`{"license":{"confidence":"low","conflict":true},"needsConfirmation":true}`), nil, "")
	if f.LegalConflict != true || f.LegalNeedsConfirmation != true || f.LicenseConfidence != "low" {
		t.Fatalf("legal 解析错误：%+v", f)
	}
	if versionpipe.DecidePublicExposure(f).Reason != "legal_conflict" {
		t.Fatalf("冲突应优先隐藏：%+v", versionpipe.DecidePublicExposure(f))
	}
	f = versionpipe.ExposureFactsFromVersion("published", "user", []byte(`{"license":{"confidence":"low","conflict":true}}`), nil, "")
	if !versionpipe.PubliclyExposable(f) {
		t.Fatalf("作者确认后应放行：%+v", f)
	}
	f = versionpipe.ExposureFactsFromVersion("published", "", nil, []byte(`[{"severity":"warn"},{"severity":"block"}]`), "clean")
	if !f.ScanBlocked || versionpipe.DecidePublicExposure(f).Reason != "scan_blocked" {
		t.Fatalf("findings block 应阻断：%+v", f)
	}
	f = versionpipe.ExposureFactsFromVersion("published", "", []byte(`{bad json`), nil, "")
	if !versionpipe.PubliclyExposable(f) {
		t.Fatalf("非法 legal JSON 应按未声明正例放行（不因解析失败误伤）：%+v", f)
	}
}

func TestExposureFactsFromVersionUndeclaredPositive(t *testing.T) {
	// 设计 §3.3.2：纯未声明协议（source=none、suggested=unspecified、无候选/无冲突/非低置信）
	// 即使 needsConfirmation=true 也必须按未声明正例放行，不能隐藏普通无 LICENSE 版本。
	undeclared := []byte(`{"license":{"source":"none","confidence":"high","conflict":false,
		"suggested":{"kind":"unspecified"},"candidates":[]},
		"copyright":{"candidates":[]},"needsConfirmation":true}`)
	f := versionpipe.ExposureFactsFromVersion("published", "", undeclared, nil, "")
	if !versionpipe.PubliclyExposable(f) {
		t.Fatalf("纯未声明应放行：%+v => %+v", f, versionpipe.DecidePublicExposure(f))
	}

	// 多版权候选需要作者确认 → 仍隐藏。
	ambiguous := []byte(`{"license":{"source":"none","confidence":"high","conflict":false,
		"suggested":{"kind":"unspecified"},"candidates":[]},
		"copyright":{"candidates":[{"holder":"A"},{"holder":"B"}]},"needsConfirmation":true}`)
	f = versionpipe.ExposureFactsFromVersion("published", "", ambiguous, nil, "")
	if versionpipe.PubliclyExposable(f) || versionpipe.DecidePublicExposure(f).Reason != "legal_unconfirmed" {
		t.Fatalf("多版权候选应待确认：%+v", f)
	}

	// 纯未声明检测器会给 confidence=low（source=none/suggested=unspecified）：
	// 仍必须按未声明正例放行。
	undeclaredLow := []byte(`{"license":{"source":"none","confidence":"low","conflict":false,
		"suggested":{"kind":"unspecified"},"candidates":[]},"copyright":{"candidates":[]},
		"needsConfirmation":true}`)
	f = versionpipe.ExposureFactsFromVersion("published", "", undeclaredLow, nil, "")
	if !versionpipe.PubliclyExposable(f) {
		t.Fatalf("纯未声明 low 置信应放行：%+v => %+v", f, versionpipe.DecidePublicExposure(f))
	}

	// 已发现协议文件但低置信、未确认 → 隐藏（真正需要作者确认）。
	low := []byte(`{"license":{"source":"file","confidence":"low","conflict":false,
		"suggested":{"kind":"spdx","id":"MIT"},"candidates":[{"id":"MIT"}]},"copyright":{"candidates":[]},
		"needsConfirmation":true}`)
	f = versionpipe.ExposureFactsFromVersion("published", "", low, nil, "")
	if versionpipe.PubliclyExposable(f) {
		t.Fatalf("已发现协议低置信未确认应隐藏：%+v", f)
	}

	// 已确认（license_source=user）后，多版权候选也不再阻断。
	f = versionpipe.ExposureFactsFromVersion("published", "user", ambiguous, nil, "")
	if !versionpipe.PubliclyExposable(f) {
		t.Fatalf("作者确认后应放行：%+v", f)
	}
}
