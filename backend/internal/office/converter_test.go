package office

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testPDF = "%PDF-1.4\n1 0 obj\n<< /Type /Page /Parent 2 0 R >>\nendobj\n%%EOF\n"

func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-soffice.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExecConverterReturnsValidatedPDF(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "fixture.pdf")
	if err := os.WriteFile(fixture, []byte(testPDF), 0o600); err != nil {
		t.Fatal(err)
	}
	script := writeScript(t, `outdir=""; prev=""; for arg in "$@"; do if [ "$prev" = "--outdir" ]; then outdir="$arg"; fi; prev="$arg"; done; cp "`+fixture+`" "$outdir/source.pdf"`)
	converter := ExecConverter{Binary: script, Timeout: 30 * time.Second}
	result, err := converter.Convert(context.Background(), "docx", []byte("fake office"))
	if err != nil {
		t.Fatalf("conversion failed: %v", err)
	}
	if !strings.HasPrefix(string(result.Data), "%PDF-") || result.Pages != 1 {
		t.Fatalf("unexpected result: pages=%d data=%q", result.Pages, string(result.Data))
	}
}

func TestExecConverterRejectsInvalidOutputAndTimeout(t *testing.T) {
	bad := writeScript(t, `outdir=""; prev=""; for arg in "$@"; do if [ "$prev" = "--outdir" ]; then outdir="$arg"; fi; prev="$arg"; done; printf 'not a pdf' > "$outdir/source.pdf"`)
	if _, err := (ExecConverter{Binary: bad, Timeout: 30 * time.Second}).Convert(context.Background(), "xlsx", []byte("x")); err == nil {
		t.Fatal("invalid PDF should fail")
	} else {
		var oe *Error
		if !errors.As(err, &oe) || oe.Code != "office_invalid_pdf" {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	slow := writeScript(t, `sleep 2`)
	if _, err := (ExecConverter{Binary: slow, Timeout: 20 * time.Millisecond}).Convert(context.Background(), "pptx", []byte("x")); err == nil {
		t.Fatal("timeout should fail")
	} else {
		var oe *Error
		if !errors.As(err, &oe) || oe.Code != "office_conversion_timeout" {
			t.Fatalf("unexpected timeout error: %v", err)
		}
	}
}

func TestExecConverterGuardsInputs(t *testing.T) {
	if _, err := (ExecConverter{Binary: "/bin/true"}).Convert(context.Background(), "pdf", []byte("x")); err == nil {
		t.Fatal("unsupported format should fail")
	}
	if _, err := (ExecConverter{Binary: "/bin/true", MaxInput: 1}).Convert(context.Background(), "docx", []byte("too big")); err == nil {
		t.Fatal("oversized input should fail")
	}
	if _, err := (ExecConverter{}).Convert(context.Background(), "docx", []byte("x")); err == nil {
		t.Fatal("missing binary should fail")
	}
	if PageCount([]byte(testPDF)) != 1 {
		t.Fatalf("page count should be 1")
	}
}
