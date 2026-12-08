package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"yaji/internal/config"
	"yaji/internal/office"
)

// runIsolatedConversion invokes this same binary in convert mode with only
// PATH/HOME/TMPDIR/LANG in its environment. The broker's DB/S3/session secrets
// and the parent process environment are not inherited.
func runIsolatedConversion(ctx context.Context, cfg *config.Config, format string, input []byte) (office.Result, error) {
	if int64(len(input)) > cfg.OfficeConverterMaxInputBytes {
		return office.Result{}, &office.Error{Code: "office_input_too_large", Message: "Office 源文件超过大小上限"}
	}
	tmp, err := os.MkdirTemp("", "yaji-office-broker-*")
	if err != nil {
		return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "创建隔离转换目录失败"}
	}
	defer os.RemoveAll(tmp)
	inputPath := filepath.Join(tmp, "input."+format)
	outputPath := filepath.Join(tmp, "output.pdf")
	if err := os.WriteFile(inputPath, input, 0o600); err != nil {
		return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "写入隔离转换输入失败"}
	}
	executable, err := os.Executable()
	if err != nil {
		return office.Result{}, &office.Error{Code: "office_converter_unavailable", Message: "无法定位转换子进程"}
	}
	runCtx, cancel := context.WithTimeout(ctx, cfg.OfficeConverterTimeout+5*time.Second)
	defer cancel()
	args := []string{
		"-mode=convert",
		"-input=" + inputPath,
		"-output=" + outputPath,
		"-format=" + format,
		"-binary=" + cfg.OfficeConverterBin,
		"-timeout=" + cfg.OfficeConverterTimeout.String(),
		"-max-input=" + fmt.Sprint(cfg.OfficeConverterMaxInputBytes),
		"-max-output=" + fmt.Sprint(cfg.OfficeConverterMaxOutputBytes),
		"-max-pages=" + fmt.Sprint(cfg.OfficeConverterMaxPages),
	}
	cmd := exec.CommandContext(runCtx, executable, args...)
	// Deliberately not os.Environ(): the child must never see DB/S3/session
	// credentials. HOME/TMPDIR point at the disposable job directory.
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + tmp,
		"TMPDIR=" + tmp,
		"LANG=C.UTF-8",
	}
	cmd.Dir = tmp
	var stderr bytes.Buffer
	cmd.Stdout = &stderr
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return office.Result{}, &office.Error{Code: "office_conversion_timeout", Message: "Office 隔离转换超时"}
		}
		return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "Office 隔离转换失败: " + summarizeProcessOutput(stderr.String())}
	}
	file, err := os.Open(outputPath)
	if err != nil {
		return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "隔离转换没有生成 PDF"}
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, cfg.OfficeConverterMaxOutputBytes+1))
	if err != nil {
		return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "读取隔离转换 PDF 失败"}
	}
	if int64(len(data)) > cfg.OfficeConverterMaxOutputBytes {
		return office.Result{}, &office.Error{Code: "office_output_too_large", Message: "转换 PDF 超过大小上限"}
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return office.Result{}, &office.Error{Code: "office_invalid_pdf", Message: "隔离转换输出不是有效 PDF"}
	}
	pages := office.PageCount(data)
	if pages > cfg.OfficeConverterMaxPages {
		return office.Result{}, &office.Error{Code: "office_too_many_pages", Message: "转换 PDF 超过页数上限"}
	}
	return office.Result{Data: data, Pages: pages}, nil
}

func runConvertCommand(logger *slog.Logger, inputPath, outputPath, format, binary string, timeout time.Duration, maxInput, maxOutput int64, maxPages int) error {
	if inputPath == "" || outputPath == "" || format == "" || binary == "" {
		return &office.Error{Code: "office_converter_unavailable", Message: "隔离转换子进程参数不完整"}
	}
	file, err := os.Open(inputPath)
	if err != nil {
		return &office.Error{Code: "office_converter_failed", Message: "打开隔离转换输入失败"}
	}
	defer file.Close()
	input, err := io.ReadAll(io.LimitReader(file, maxInput+1))
	if err != nil {
		return &office.Error{Code: "office_converter_failed", Message: "读取隔离转换输入失败"}
	}
	if int64(len(input)) > maxInput {
		return &office.Error{Code: "office_input_too_large", Message: "Office 源文件超过大小上限"}
	}
	converter := office.ExecConverter{
		Binary: binary, Timeout: timeout,
		MaxInput: maxInput, MaxOutput: maxOutput, MaxPages: maxPages,
		Env: []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"},
	}
	result, err := converter.Convert(context.Background(), format, input)
	if err != nil {
		return err
	}
	if err := os.WriteFile(outputPath, result.Data, 0o600); err != nil {
		return &office.Error{Code: "office_converter_failed", Message: "写入隔离转换 PDF 失败"}
	}
	logger.Info("Office 隔离转换完成", "format", format, "bytes", len(result.Data), "pages", result.Pages)
	return nil
}

func summarizeProcessOutput(output string) string {
	output = strings.TrimSpace(output)
	if output == "" {
		return "转换子进程退出非零"
	}
	if len(output) > 240 {
		output = output[:240]
	}
	return output
}
