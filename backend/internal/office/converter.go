// Package office converts Office source files to PDF through an isolated
// LibreOffice process. It never parses docx/xlsx/pptx in the Go service and
// never exposes the source bytes to the preview origin.
package office

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	FormatDOCX = "docx"
	FormatXLSX = "xlsx"
	FormatPPTX = "pptx"

	DefaultTimeout     = 60 * time.Second
	DefaultMaxInput    = 25 << 20
	DefaultMaxOutput   = 100 << 20
	DefaultMaxPDFPages = 200
)

var supportedFormats = map[string]bool{FormatDOCX: true, FormatXLSX: true, FormatPPTX: true}
var pageTypeRe = regexp.MustCompile(`/Type\s*/Page\b`)

// Result is a validated PDF derivative. Data is the complete PDF bytes.
type Result struct {
	Data  []byte
	Pages int
}

// Error carries a stable conversion failure code for the derivative row.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// ExecConverter invokes a LibreOffice-compatible binary. The worker supplies
// the binary path; tests substitute a small shell script.
type ExecConverter struct {
	Binary    string
	Timeout   time.Duration
	MaxInput  int64
	MaxOutput int64
	MaxPages  int
	// Env, when non-nil, replaces the inherited environment for the converter
	// subprocess. The worker uses this to keep DB/S3/session secrets out of the
	// untrusted Office parser.
	Env []string
}

func (c ExecConverter) Convert(ctx context.Context, format string, input []byte) (Result, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if !supportedFormats[format] {
		return Result{}, &Error{Code: "office_unsupported_format", Message: "Office 转换仅支持 docx/xlsx/pptx"}
	}
	maxInput := c.MaxInput
	if maxInput <= 0 {
		maxInput = DefaultMaxInput
	}
	if int64(len(input)) > maxInput {
		return Result{}, &Error{Code: "office_input_too_large", Message: "Office 源文件超过大小上限"}
	}
	if strings.TrimSpace(c.Binary) == "" {
		return Result{}, &Error{Code: "office_converter_unavailable", Message: "未配置 LibreOffice 转换器"}
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tmp, err := os.MkdirTemp("", "yaji-office-*")
	if err != nil {
		return Result{}, &Error{Code: "office_converter_failed", Message: "创建转换临时目录失败"}
	}
	defer os.RemoveAll(tmp)
	inputPath := filepath.Join(tmp, "source."+format)
	if err := os.WriteFile(inputPath, input, 0o600); err != nil {
		return Result{}, &Error{Code: "office_converter_failed", Message: "写入转换输入失败"}
	}
	profile := "file://" + filepath.ToSlash(filepath.Join(tmp, "profile"))
	cmd := exec.CommandContext(runCtx, c.Binary,
		"-env:UserInstallation="+profile,
		"--headless", "--norestore", "--nolockcheck",
		"--convert-to", "pdf", "--outdir", tmp, inputPath,
	)
	if c.Env == nil {
		cmd.Env = append(os.Environ(), "HOME="+tmp)
	} else {
		cmd.Env = append(append([]string{}, c.Env...), "HOME="+tmp)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return Result{}, &Error{Code: "office_conversion_timeout", Message: "Office 转换超时"}
		}
		return Result{}, &Error{Code: "office_converter_failed", Message: "Office 转换失败: " + summarize(stderr.String())}
	}
	pdfPath := filepath.Join(tmp, "source.pdf")
	if _, err := os.Stat(pdfPath); err != nil {
		pdfPath = firstPDF(tmp)
	}
	if pdfPath == "" {
		return Result{}, &Error{Code: "office_converter_failed", Message: "转换器没有生成 PDF"}
	}
	maxOutput := c.MaxOutput
	if maxOutput <= 0 {
		maxOutput = DefaultMaxOutput
	}
	pdfFile, err := os.Open(pdfPath)
	if err != nil {
		return Result{}, &Error{Code: "office_converter_failed", Message: "读取转换 PDF 失败"}
	}
	defer pdfFile.Close()
	// Bound the read at maxOutput+1; checking os.ReadFile after the fact lets a
	// pathological converter output consume memory before the limit is applied.
	data, err := io.ReadAll(io.LimitReader(pdfFile, maxOutput+1))
	if err != nil {
		return Result{}, &Error{Code: "office_converter_failed", Message: "读取转换 PDF 失败"}
	}
	if int64(len(data)) > maxOutput {
		return Result{}, &Error{Code: "office_output_too_large", Message: "转换 PDF 超过大小上限"}
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return Result{}, &Error{Code: "office_invalid_pdf", Message: "转换器输出不是有效 PDF"}
	}
	pages := PageCount(data)
	maxPages := c.MaxPages
	if maxPages <= 0 {
		maxPages = DefaultMaxPDFPages
	}
	if pages > maxPages {
		return Result{}, &Error{Code: "office_too_many_pages", Message: fmt.Sprintf("转换 PDF 超过 %d 页上限", maxPages)}
	}
	return Result{Data: data, Pages: pages}, nil
}

// PageCount counts page objects; it is a defensive limit, not a PDF parser.
// Compressed object streams may return zero, which is allowed (viewer decides).
func PageCount(data []byte) int {
	return len(pageTypeRe.FindAll(data, -1))
}

func firstPDF(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".pdf") {
			return filepath.Join(dir, entry.Name())
		}
	}
	return ""
}

func summarize(output string) string {
	output = strings.TrimSpace(output)
	if output == "" {
		return "转换器退出非零"
	}
	if len(output) > 240 {
		output = output[:240]
	}
	return output
}
