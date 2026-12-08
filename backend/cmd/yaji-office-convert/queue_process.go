package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/office"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

// runQueueBroker is the credential-owning side of the split deployment. It
// never runs LibreOffice; it writes a source job to the shared volume and waits
// for a no-network converter container to produce the PDF.
func runQueueBroker(ctx context.Context, logger *slog.Logger, cfg *config.Config, store *db.Store, blobs *registry.Blobs, jobsDir string, limit int, watch time.Duration) error {
	if err := os.MkdirAll(jobsDir, 0o777); err != nil {
		return fmt.Errorf("create office job directory: %w", err)
	}
	cleanupStaleJobs(jobsDir, cfg.OfficeConverterTimeout*2+15*time.Second)
	for {
		processed := 0
		for processed < limit {
			rows, err := db.All[pendingDerivative](ctx, store, `select version_id,source_path,format,attempts
				from version_preview_derivatives where status='pending'
				order by updated_at limit $1`, limit-processed)
			if err != nil {
				return fmt.Errorf("read pending derivatives: %w", err)
			}
			if len(rows) == 0 {
				break
			}
			for _, row := range rows {
				processed++
				if err := processQueued(ctx, store, blobs, cfg, jobsDir, row); err != nil {
					logger.Warn("Office 队列转换失败", "versionId", row.VersionID, "path", row.SourcePath, "error", err)
				}
			}
		}
		logger.Info("Office 队列批次完成", "processed", processed)
		if watch <= 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(watch):
		}
	}
}

func processQueued(ctx context.Context, store *db.Store, blobs *registry.Blobs, cfg *config.Config, jobsDir string, row pendingDerivative) error {
	version, err := db.One[model.WorkVersion](ctx, store, `select * from work_versions where id=$1`, row.VersionID)
	if err != nil {
		markFailed(ctx, store, row, "office_source_missing")
		return err
	}
	version.Decode()
	var source *model.FileMeta
	for i := range version.Files {
		if version.Files[i].Path == row.SourcePath {
			source = &version.Files[i]
			break
		}
	}
	if source == nil {
		markFailed(ctx, store, row, "office_source_missing")
		return fmt.Errorf("source file is not in version manifest")
	}
	data, err := blobs.Get(ctx, source.SHA256)
	if err != nil || int64(len(data)) != source.Size {
		markFailed(ctx, store, row, "office_source_missing")
		return fmt.Errorf("source blob is unavailable or size-mismatched")
	}
	result, err := waitForQueuedJob(ctx, cfg, jobsDir, row.VersionID+"\x00"+row.SourcePath, row.Format, data)
	if err != nil {
		// Do not permanently fail a transient queue timeout; leave the row
		// pending so the next broker iteration can retry it.
		var qe *office.Error
		if !errorsAs(err, &qe) || qe.Code != "office_queue_timeout" {
			code := "office_converter_failed"
			if errorsAs(err, &qe) {
				code = qe.Code
			}
			markFailed(ctx, store, row, code)
		}
		return err
	}
	return persistDerivative(ctx, store, blobs, row, result)
}

func waitForQueuedJob(ctx context.Context, cfg *config.Config, jobsDir, key, format string, input []byte) (office.Result, error) {
	// Deterministic job directory makes a broker retry after a crash reuse the
	// same source/result instead of creating competing conversions.
	sum := sha256.Sum256([]byte(key))
	dir := filepath.Join(jobsDir, "job-"+hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "创建共享转换任务失败"}
	}
	resultPath := filepath.Join(dir, "result.pdf")
	failedPath := filepath.Join(dir, "failed")
	if result, ok := readJobResult(resultPath, cfg); ok {
		_ = os.RemoveAll(dir)
		return result, nil
	}
	// A previous failed attempt is retryable; clear its marker/claim before
	// publishing the same input again.
	_ = os.Remove(failedPath)
	_ = os.Remove(filepath.Join(dir, ".claim"))
	inputPath := filepath.Join(dir, "input."+format)
	if _, err := os.Stat(inputPath); err != nil {
		tmpInput := filepath.Join(dir, ".input.tmp")
		if err := os.WriteFile(tmpInput, input, 0o644); err != nil {
			return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "写入共享转换输入失败"}
		}
		if err := os.Rename(tmpInput, inputPath); err != nil {
			return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "发布共享转换输入失败"}
		}
	}
	deadline := time.NewTimer(cfg.OfficeConverterTimeout + 10*time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return office.Result{}, ctx.Err()
		case <-deadline.C:
			// Leave the directory for the converter/next retry; stale cleanup
			// removes it only after a generous age.
			return office.Result{}, &office.Error{Code: "office_queue_timeout", Message: "等待 Office 转换容器超时"}
		case <-ticker.C:
			if result, ok := readJobResult(resultPath, cfg); ok {
				_ = os.RemoveAll(dir)
				return result, nil
			}
			if msg, err := os.ReadFile(failedPath); err == nil {
				_ = os.RemoveAll(dir)
				return office.Result{}, &office.Error{Code: "office_converter_failed", Message: "Office 转换容器失败: " + string(msg)}
			}
		}
	}
}

func readJobResult(path string, cfg *config.Config) (office.Result, bool) {
	file, err := os.Open(path)
	if err != nil {
		return office.Result{}, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, cfg.OfficeConverterMaxOutputBytes+1))
	if err != nil || int64(len(data)) > cfg.OfficeConverterMaxOutputBytes || !strings.HasPrefix(string(data), "%PDF-") {
		return office.Result{}, false
	}
	pages := office.PageCount(data)
	if pages > cfg.OfficeConverterMaxPages {
		return office.Result{}, false
	}
	return office.Result{Data: data, Pages: pages}, true
}

func cleanupStaleJobs(jobsDir string, olderThan time.Duration) {
	entries, err := os.ReadDir(jobsDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-olderThan)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(jobsDir, entry.Name()))
		}
	}
}

func persistDerivative(ctx context.Context, store *db.Store, blobs *registry.Blobs, row pendingDerivative, result office.Result) error {
	pdfSHA := "sha256:" + storage.SHA256Hex(result.Data)
	return store.WithTx(ctx, func(tx pgx.Tx) error {
		var oldSHA string
		_ = tx.QueryRow(ctx, `select coalesce(pdf_sha256,'') from version_preview_derivatives
			where version_id=$1 and source_path=$2 for update`, row.VersionID, row.SourcePath).Scan(&oldSHA)
		if _, err := blobs.Put(ctx, tx, result.Data, "application/pdf"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update version_preview_derivatives set status='ready',pdf_sha256=$3,pdf_size=$4,pages=$5,
			error_code=null,attempts=attempts+1,updated_at=now() where version_id=$1 and source_path=$2`,
			row.VersionID, row.SourcePath, pdfSHA, len(result.Data), result.Pages); err != nil {
			return err
		}
		if oldSHA != "" && oldSHA != pdfSHA {
			if _, err := blobs.Release(ctx, tx, oldSHA); err != nil {
				return err
			}
		}
		return nil
	})
}

// runJobConverter is the no-credential side. It only observes the shared job
// volume and invokes soffice with a minimal environment.
func runJobConverter(ctx context.Context, logger *slog.Logger, jobsDir, binary string, timeout time.Duration, maxInput, maxOutput int64, maxPages int) error {
	if err := os.MkdirAll(jobsDir, 0o777); err != nil {
		return fmt.Errorf("create office job directory: %w", err)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		entries, err := os.ReadDir(jobsDir)
		if err != nil {
			return err
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() {
				names = append(names, entry.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			processJobDir(ctx, logger, filepath.Join(jobsDir, name), binary, timeout, maxInput, maxOutput, maxPages)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func processJobDir(ctx context.Context, logger *slog.Logger, dir, binary string, timeout time.Duration, maxInput, maxOutput int64, maxPages int) {
	resultPath := filepath.Join(dir, "result.pdf")
	failedPath := filepath.Join(dir, "failed")
	if _, err := os.Stat(resultPath); err == nil {
		return
	}
	if _, err := os.Stat(failedPath); err == nil {
		return
	}
	claimPath := filepath.Join(dir, ".claim")
	if info, err := os.Stat(claimPath); err == nil && time.Since(info.ModTime()) > 2*time.Minute {
		_ = os.Remove(claimPath)
	}
	claim, err := os.OpenFile(claimPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_ = claim.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var inputPath string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "input.") {
			inputPath = filepath.Join(dir, entry.Name())
			break
		}
	}
	if inputPath == "" {
		return
	}
	format := strings.TrimPrefix(filepath.Ext(inputPath), ".")
	file, err := os.Open(inputPath)
	if err != nil {
		writeJobFailure(dir, "open input: "+err.Error())
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, maxInput+1))
	_ = file.Close()
	if err != nil || int64(len(data)) > maxInput {
		writeJobFailure(dir, "read input failed or too large")
		return
	}
	converter := office.ExecConverter{
		Binary: binary, Timeout: timeout,
		MaxInput: maxInput, MaxOutput: maxOutput, MaxPages: maxPages,
		Env: []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"},
	}
	result, err := converter.Convert(ctx, format, data)
	if err != nil {
		writeJobFailure(dir, err.Error())
		return
	}
	tmp := resultPath + ".tmp"
	if err := os.WriteFile(tmp, result.Data, 0o644); err != nil {
		writeJobFailure(dir, "write result: "+err.Error())
		return
	}
	if err := os.Rename(tmp, resultPath); err != nil {
		writeJobFailure(dir, "publish result: "+err.Error())
		return
	}
	logger.Info("Office 队列转换完成", "format", format, "bytes", len(result.Data), "pages", result.Pages)
}

func writeJobFailure(dir, message string) {
	if len(message) > 500 {
		message = message[:500]
	}
	_ = os.WriteFile(filepath.Join(dir, "failed"), []byte(message), 0o644)
}

// errorsAs is a tiny local alias so queue_process.go stays independent from the
// inline broker path's error helpers.
func errorsAs(err error, target **office.Error) bool {
	for err != nil {
		if e, ok := err.(*office.Error); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
