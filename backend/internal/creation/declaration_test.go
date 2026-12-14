package creation

import "testing"

func TestDeclaration(t *testing.T) {
	good := `{"showcase":{"headline":" 设计周刊 ","before":"A","after":"B"},"capability":{"task":"制作周刊","input":"记录","output":"文档","usage":"本地生成"},"relations":[{"kind":"depends_on","versionId":"ver_x","optional":true},{"kind":"created_with","versionId":"ver_x"}]}`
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
