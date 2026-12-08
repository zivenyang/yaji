// Command yaji-office-convert drains pending Office → PDF derivative rows.
// It is intentionally a batch worker rather than an HTTP service: the app
// process never invokes LibreOffice and never parses Office source files.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/office"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

type pendingDerivative struct {
	VersionID  string `db:"version_id"`
	SourcePath string `db:"source_path"`
	Format     string `db:"format"`
	Attempts   int    `db:"attempts"`
}

func main() {
	limit := flag.Int("limit", 20, "max derivative rows to process per batch")
	watch := flag.Duration("watch", 0, "poll interval; 0 processes one batch and exits")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		logger.Error("加载配置失败", "error", err)
		os.Exit(1)
	}
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("连接数据库失败", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	blob, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
	if err != nil {
		logger.Error("连接对象存储失败", "error", err)
		os.Exit(1)
	}
	converter := office.ExecConverter{
		Binary: cfg.OfficeConverterBin, Timeout: cfg.OfficeConverterTimeout,
		MaxInput: cfg.OfficeConverterMaxInputBytes, MaxOutput: cfg.OfficeConverterMaxOutputBytes,
		MaxPages: cfg.OfficeConverterMaxPages,
	}
	blobs := registry.NewBlobs(blob, store)
	for {
		processed := 0
		for processed < *limit {
			rows, err := db.All[pendingDerivative](ctx, store, `select version_id,source_path,format,attempts
				from version_preview_derivatives where status='pending'
				order by updated_at limit $1`, *limit-processed)
			if err != nil {
				logger.Error("读取待转换派生件失败", "error", err)
				os.Exit(1)
			}
			if len(rows) == 0 {
				break
			}
			for _, row := range rows {
				processed++
				if err := process(ctx, store, blobs, converter, row); err != nil {
					logger.Warn("Office 转换失败", "versionId", row.VersionID, "path", row.SourcePath, "error", err)
				}
			}
		}
		logger.Info("Office 转换批次完成", "processed", processed)
		if *watch <= 0 {
			return
		}
		time.Sleep(*watch)
	}
}

func process(ctx context.Context, store *db.Store, blobs *registry.Blobs, converter office.ExecConverter, row pendingDerivative) error {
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
		return errors.New("source file is not in version manifest")
	}
	data, err := blobs.Get(ctx, source.SHA256)
	if err != nil || int64(len(data)) != source.Size {
		markFailed(ctx, store, row, "office_source_missing")
		return errors.New("source blob is unavailable or size-mismatched")
	}
	result, err := converter.Convert(ctx, row.Format, data)
	if err != nil {
		code := "office_converter_failed"
		var oe *office.Error
		if errors.As(err, &oe) {
			code = oe.Code
		}
		markFailed(ctx, store, row, code)
		return err
	}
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

func markFailed(ctx context.Context, store *db.Store, row pendingDerivative, code string) {
	_, _ = store.Exec(ctx, `update version_preview_derivatives set status='failed',error_code=$3,
		attempts=attempts+1,updated_at=now() where version_id=$1 and source_path=$2`, row.VersionID, row.SourcePath, code)
}
