package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConvertCommandDoesNotInheritBrokerSecrets(t *testing.T) {
	dir := t.TempDir()
	envDump := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "fake-soffice")
	body := "#!/bin/sh\n" +
		"env > " + shellQuote(envDump) + "\n" +
		"outdir=''\n" +
		"prev=''\n" +
		"for arg in \"$@\"; do\n" +
		"  if [ \"$prev\" = --outdir ]; then outdir=$arg; fi\n" +
		"  prev=$arg\n" +
		"done\n" +
		"printf '%%PDF-1.4\\n1 0 obj<</Type/Page>>endobj\\ntrailer<</Root 1 0 R>>\\n%%%%EOF\\n' > \"$outdir/source.pdf\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "input.docx")
	if err := os.WriteFile(input, []byte("fake ooxml"), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "output.pdf")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := runConvertCommand(logger, input, output, "docx", script, 5*time.Second, 1<<20, 1<<20, 100); err != nil {
		t.Fatalf("runConvertCommand: %v", err)
	}
	if data, err := os.ReadFile(output); err != nil || !strings.HasPrefix(string(data), "%PDF-") {
		t.Fatalf("output PDF missing: err=%v data=%q", err, data)
	}
	dump, err := os.ReadFile(envDump)
	if err != nil {
		t.Fatalf("read env dump: %v", err)
	}
	for _, secret := range []string{"YAJI_DATABASE_URL", "YAJI_S3_ACCESS_KEY", "YAJI_S3_SECRET_KEY", "YAJI_SESSION_SECRET"} {
		if strings.Contains(string(dump), secret) {
			t.Fatalf("converter inherited secret env %s:\n%s", secret, dump)
		}
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
