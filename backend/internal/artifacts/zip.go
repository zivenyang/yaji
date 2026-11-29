package artifacts

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path"
	"strings"
	"time"
)

func fixedZipTime() time.Time { return time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC) }

// extractZip 安全读取 ZIP。所有拒绝原因都明确到路径或类型。
func extractZip(data []byte, limits Limits) ([]SourceFile, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, formatErr("invalid_zip", "", "ZIP 无法解析："+err.Error())
	}
	if len(zr.File) > limits.MaxFiles*2+50 {
		return nil, formatErr("too_many_files", "", "ZIP 条目数超过上限")
	}
	var (
		total     int64
		fileCount int
		seen      = map[string]string{}
		out       []SourceFile
	)
	for _, f := range zr.File {
		name := f.Name
		if strings.HasSuffix(name, "/") || f.FileInfo().IsDir() {
			continue
		}
		if strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == ".DS_Store" {
			continue
		}
		if err := validateRelPath(name, limits.MaxPathLength); err != nil {
			return nil, err
		}
		if f.Flags&0x1 != 0 {
			return nil, formatErr("encrypted_zip", name, "不支持加密 ZIP")
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return nil, formatErr("symlink", name, "ZIP 不允许符号链接")
		}
		if mode&os.ModeType != 0 && !mode.IsRegular() {
			return nil, formatErr("special_file", name, "ZIP 不允许设备/管道等特殊文件")
		}
		if f.UncompressedSize64 > uint64(limits.MaxFileBytes) {
			return nil, formatErr("file_too_large", name, "单个文件超过大小上限")
		}
		fileCount++
		if fileCount > limits.MaxFiles {
			return nil, formatErr("too_many_files", name, "文件数超过上限")
		}
		lower := strings.ToLower(name)
		if prev, ok := seen[lower]; ok {
			return nil, formatErr("duplicate_path", name, "ZIP 包含重复路径（大小写不敏感）："+prev)
		}
		seen[lower] = name
		rc, err := f.Open()
		if err != nil {
			return nil, formatErr("invalid_zip", name, "无法读取 ZIP 条目")
		}
		limited := io.LimitReader(rc, limits.MaxFileBytes+1)
		content, err := io.ReadAll(limited)
		_ = rc.Close()
		if err != nil {
			return nil, formatErr("invalid_zip", name, "读取 ZIP 条目失败")
		}
		if int64(len(content)) > limits.MaxFileBytes {
			return nil, formatErr("file_too_large", name, "单个文件超过大小上限")
		}
		if uint64(len(content)) != f.UncompressedSize64 {
			return nil, formatErr("invalid_zip", name, "ZIP 条目声明大小与实际不一致")
		}
		total += int64(len(content))
		if total > limits.MaxTotalBytes {
			return nil, formatErr("archive_too_large", name, "解压后总大小超过上限")
		}
		if err := checkUTF8IfText(name, content); err != nil {
			return nil, err
		}
		out = append(out, SourceFile{Path: name, Data: content})
	}
	if len(out) == 0 {
		return nil, formatErr("empty_artifact", "", "ZIP 中没有可分发文件")
	}
	if total > 2<<20 && int64(len(data)) > 0 && total/int64(len(data)) > limits.MaxRatio {
		return nil, formatErr("zip_bomb", "", "ZIP 压缩比异常，疑似压缩炸弹")
	}
	return out, nil
}

// SnapshotFiles 校验并复制一组内存文件（Git 导入使用），复用 ZIP 内的安全规则。
func SnapshotFiles(in []SourceFile, limits Limits) ([]SourceFile, error) {
	if limits.MaxFiles == 0 {
		limits = DefaultLimits
	}
	if len(in) == 0 {
		return nil, formatErr("empty_artifact", "", "快照中没有文件")
	}
	if len(in) > limits.MaxFiles {
		return nil, formatErr("too_many_files", "", "文件数超过上限")
	}
	seen := map[string]string{}
	var total int64
	out := make([]SourceFile, 0, len(in))
	for _, f := range in {
		name := strings.ReplaceAll(f.Path, "\\", "/")
		if err := validateRelPath(name, limits.MaxPathLength); err != nil {
			return nil, err
		}
		lower := strings.ToLower(name)
		if prev, ok := seen[lower]; ok {
			return nil, formatErr("duplicate_path", name, "快照包含重复路径："+prev)
		}
		seen[lower] = name
		if int64(len(f.Data)) > limits.MaxFileBytes {
			return nil, formatErr("file_too_large", name, "单个文件超过大小上限")
		}
		total += int64(len(f.Data))
		if total > limits.MaxTotalBytes {
			return nil, formatErr("archive_too_large", name, "快照总大小超过上限")
		}
		if err := checkUTF8IfText(name, f.Data); err != nil {
			return nil, err
		}
		out = append(out, SourceFile{Path: name, Data: append([]byte(nil), f.Data...)})
	}
	return out, nil
}
