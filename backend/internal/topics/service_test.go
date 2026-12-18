package topics

import (
	"strings"
	"testing"
)

func TestValidateBody(t *testing.T) {
	if _, err := validateBody(" 你好 "); err != nil {
		t.Fatalf("valid Chinese body rejected: %v", err)
	}
	for _, body := range []string{"  ", string(make([]byte, 0))} {
		if _, err := validateBody(body); err == nil {
			t.Fatalf("empty body accepted: %q", body)
		}
	}
	if _, err := validateBody(strings.Repeat("界", BodyMaxRunes+1)); err == nil {
		t.Fatal("body over rune limit accepted")
	}
}
