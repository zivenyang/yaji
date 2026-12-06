package legaldoc_test

import (
	"encoding/json"
	"testing"

	"yaji/internal/legaldoc"
)

func TestApacheBoilerplateIsNotCopyright(t *testing.T) {
	apache, ok := legaldoc.LicenseText("Apache-2.0")
	if !ok {
		t.Fatal("缺少 Apache 全文")
	}
	got := legaldoc.ParseCopyrightLines(apache)
	if len(got) != 0 {
		t.Fatalf("Apache 正文不应产生版权候选，got %+v", got)
	}
}

func TestRealCopyrightLineSurvives(t *testing.T) {
	got := legaldoc.ParseCopyrightLines("Copyright (c) 2024 Anthropic, PBC.\nAll rights reserved.\n")
	if len(got) != 1 {
		t.Fatalf("真实版权行应保留，got %+v", got)
	}
	if got[0].Holder != "Anthropic, PBC." || got[0].Years != "2024" {
		t.Fatalf("版权解析错误：%+v", got[0])
	}
}

func TestSanitizeCopyrightJSON(t *testing.T) {
	raw := json.RawMessage(`{"holder":"notice that is included in or attached to the work","years":"","notice":"© notice that is included in or attached to the work","files":["LICENSE"]}`)
	if got := legaldoc.SanitizeCopyrightJSON(raw); got != nil {
		t.Fatalf("样板版权应清洗为空，got %s", got)
	}
	raw = json.RawMessage(`{"holder":"Anthropic, PBC.","years":"2024","notice":"© 2024 Anthropic, PBC.","files":["LICENSE"]}`)
	if got := legaldoc.SanitizeCopyrightJSON(raw); string(got) == "" {
		t.Fatal("真实版权不应被清空")
	}
}
