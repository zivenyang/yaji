package config

import (
	"reflect"
	"testing"
)

func TestParseFrameAncestors(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		public string
		want   []string
	}{
		{"default loopback", "", "http://127.0.0.1:8088", []string{"http://127.0.0.1:8088", "http://localhost:8088"}},
		{"default non-loopback", "", "https://yaji.example.com", []string{"https://yaji.example.com"}},
		{"space and comma", "http://localhost:18080, http://127.0.0.1:18080 http://localhost:18080/", "http://localhost:18080", []string{"http://localhost:18080", "http://127.0.0.1:18080"}},
		{"https", "https://yaji.example.com", "https://yaji.example.com", []string{"https://yaji.example.com"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseFrameAncestors(tc.raw, tc.public)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseFrameAncestorsRejectsInjectionAndPaths(t *testing.T) {
	for _, raw := range []string{
		"http://localhost:8080; script-src *",
		"http://localhost:8080/path",
		"ftp://localhost:8080",
		"http://user:pass@localhost:8080",
		"http://localhost:8080?x=1",
	} {
		if _, err := parseFrameAncestors(raw, "http://127.0.0.1:8088"); err == nil {
			t.Errorf("expected %q to be rejected", raw)
		}
	}
}
