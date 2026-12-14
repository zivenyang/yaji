package creation

import "testing"

func TestDeclaration(t *testing.T) {
	good := `{"showcase":{"headline":" 设计周刊 ","examples":[{"before":"A","after":"B"}]},"capability":{"task":"制作周刊","input":"记录","output":"文档","usage":"本地生成"},"relations":[{"kind":"depends_on","versionId":"ver_x","optional":true},{"kind":"created_with","versionId":"ver_x"}]}`
	d, err := Parse([]byte(good))
	if err != nil || d.Showcase.Headline != "设计周刊" || d.Capability.Task != "制作周刊" || len(d.Relations) != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	for _, bad := range []string{`null`, `{} {}`, `{"showcase":{"headline":"H","after":"A"}}`, `{"capability":{"task":"empty"}}`, `{"relations":[{"kind":"demo","versionId":"ver_a"}]}`, `{"relations":[{"kind":"depends_on","versionId":"latest"}]}`, `{"relations":[{"kind":"created_with","versionId":"ver_x","optional":true}]}`, `{"relations":[{"kind":"derived_from","versionId":"ver_x"},{"kind":"derived_from","versionId":"ver_x"}]}`, `{"share":true}`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestShowcaseExamples(t *testing.T) {
	d, err := Parse([]byte(`{"showcase":{"headline":"题目","examples":[{"label":" 早晨 ","before":" A ","after":"B"},{"before":"C","after":"D"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	card := d.Showcase.Card()
	if card.ExampleCount != 2 || len(card.Examples) != 1 || card.Examples[0].Label != "早晨" || card.Examples[0].Before != "A" || len(d.Showcase.Examples) != 2 {
		t.Fatal(card)
	}
	for _, invalid := range []string{
		`{"before":"a"}`, `{"before":"a","after":"  "}`, `{"before":"a","after":"b","label":"1234567890123456789012345"}`,
		`{"before":"a","after":"b"},{"before":" a","after":"b"}`,
		`{"before":"a","after":"b"},{"before":"b","after":"c"},{"before":"c","after":"d"},{"before":"d","after":"e"},{"before":"e","after":"f"}`,
	} {
		if _, err := Parse([]byte(`{"showcase":{"headline":"题目","examples":[` + invalid + `]}}`)); err == nil {
			t.Fatal(invalid)
		}
	}
}
