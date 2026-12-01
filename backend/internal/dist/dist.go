// Package dist 生成雅集确定性版本分发包（deterministic tarball）与版本清单。
//
// 设计依据：docs/registry-storage-mirror.md §3。确定性要求：
//   - 文件按路径排序；文件权限 0644、目录权限 0755；mtime 固定为 epoch；
//   - uid/gid 为 0，不写用户名/组名；不使用 pax 扩展头（中文/超长路径
//     使用 GNU 长名扩展，格式选择只由路径字节决定，仍然确定）；
//   - gzip 头固定（mtime 0、OS 255、固定压缩级别）；
//   - 拒绝绝对路径、`..`、反斜杠、重复路径与互为父子关系的文件冲突。
//
// 同一组文件必然得到字节完全相同的 tarball 与 SHA-256；工具版本变化时需提升
// Format（当前 tgz-v1）并写入 manifest，避免静默改变对外摘要。
package dist

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Format 是当前确定性 tarball 的格式版本；工具行为变化时必须提升。
const Format = "tgz-v1"

// ContentType 是分发 tarball 的内容类型。
const ContentType = "application/gzip"

// ToolVersion 记录生成工具版本，写入版本清单便于核对。
const ToolVersion = "yaji-dist/1"

// epoch 固定所有条目与 gzip 头的时间，避免不同机器/时间产生不同字节。
var epoch = time.Unix(0, 0).UTC()

// File 是待打包的单个文件；Path 使用 `/` 分隔的相对路径。
type File struct {
	Path string
	Data []byte
}

// Result 是一次分发生成的结果。Tarball 即对外唯一下载的确定性 .tgz 字节。
type Result struct {
	Tarball []byte
	SHA256  string // 十六进制，不带 sha256: 前缀
	Size    int64
	Format  string
}

// FileRef 是清单中的文件摘要。
type FileRef struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"` // 十六进制
}

// ErrNoFiles 表示没有可打包的文件，调用方应返回具体校验错误。
var ErrNoFiles = errors.New("dist: 没有可打包的文件")

// Build 生成确定性 tarball。输入顺序不影响结果；会复制并排序。
func Build(files []File) (*Result, error) {
	if len(files) == 0 {
		return nil, ErrNoFiles
	}
	normalized, err := normalizeFiles(files)
	if err != nil {
		return nil, err
	}

	var raw bytes.Buffer
	gz, err := gzip.NewWriterLevel(&raw, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("dist: 初始化 gzip 失败: %w", err)
	}
	// gzip 头固定：mtime 0、OS 255；显式设置避免依赖标准库默认值变化。
	gz.Header.ModTime = epoch
	gz.Header.OS = 255
	tw := tar.NewWriter(gz)

	for _, entry := range archiveEntries(normalized) {
		if entry.dir {
			hdr := &tar.Header{
				Typeflag: tar.TypeDir,
				Name:     entry.path + "/",
				Mode:     0o755,
				ModTime:  epoch,
				Format:   formatFor(entry.path + "/"),
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return nil, fmt.Errorf("dist: 写入目录 %s 失败: %w", entry.path, err)
			}
			continue
		}
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     entry.path,
			Mode:     0o644,
			Size:     int64(len(entry.data)),
			ModTime:  epoch,
			Format:   formatFor(entry.path),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("dist: 写入文件 %s 失败: %w", entry.path, err)
		}
		if _, err := tw.Write(entry.data); err != nil {
			return nil, fmt.Errorf("dist: 写入文件内容 %s 失败: %w", entry.path, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("dist: 关闭 tar 失败: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("dist: 关闭 gzip 失败: %w", err)
	}

	sum := sha256.Sum256(raw.Bytes())
	return &Result{
		Tarball: raw.Bytes(),
		SHA256:  hex.EncodeToString(sum[:]),
		Size:    int64(raw.Len()),
		Format:  Format,
	}, nil
}

// Ref 生成清单中的单个文件摘要。
func Ref(f File) FileRef {
	sum := sha256.Sum256(f.Data)
	return FileRef{Path: f.Path, Size: int64(len(f.Data)), SHA256: hex.EncodeToString(sum[:])}
}

type archiveEntry struct {
	path string
	dir  bool
	data []byte
}

// normalizeFiles 校验并排序文件，同时保证没有重复路径与父子文件冲突。
func normalizeFiles(files []File) ([]File, error) {
	seen := make(map[string]File, len(files))
	paths := make([]string, 0, len(files))
	for _, f := range files {
		p, err := cleanPath(f.Path)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[p]; dup {
			return nil, fmt.Errorf("dist: 文件路径重复: %s", p)
		}
		seen[p] = File{Path: p, Data: f.Data}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]File, 0, len(paths))
	for _, p := range paths {
		out = append(out, seen[p])
	}
	// 文件不能同时作为另一个文件的目录：a 与 a/b 冲突。
	fileSet := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		fileSet[p] = struct{}{}
	}
	for _, p := range paths {
		for _, dir := range parentDirs(p) {
			if _, clash := fileSet[dir]; clash {
				return nil, fmt.Errorf("dist: 路径冲突：%s 既是文件又是目录", dir)
			}
		}
	}
	return out, nil
}

// archiveEntries 生成排序后的目录与文件条目：目录先于其子项，整体按路径升序。
func archiveEntries(files []File) []archiveEntry {
	dirs := make(map[string]struct{})
	for _, f := range files {
		for _, dir := range parentDirs(f.Path) {
			dirs[dir] = struct{}{}
		}
	}
	entries := make([]archiveEntry, 0, len(files)+len(dirs))
	for d := range dirs {
		entries = append(entries, archiveEntry{path: d, dir: true})
	}
	for _, f := range files {
		entries = append(entries, archiveEntry{path: f.Path, data: f.Data})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].path != entries[j].path {
			return entries[i].path < entries[j].path
		}
		// 同路径理论上仅当目录与文件冲突时出现，normalizeFiles 已拒绝。
		return entries[i].dir
	})
	return entries
}

// formatFor 为条目选择确定的 tar 头格式：
//   - ASCII 且 USTAR 可编码时用 USTAR（最通用、无扩展）；
//   - 含非 ASCII 字符或超长路径时用 GNU 长名扩展（可确定性编码中文文件名），
//     仍不使用 pax 扩展头。
//
// formatFor 按 USTAR 的实际字段边界选择 tar 格式（P1-16）：
//   - USTAR 的 name 字段 100 字节、prefix 字段 155 字节，总路径最多 255 字节；
//   - 任一非 ASCII 字节、最后一段超过 100 字节、目录前缀超过 155 字节或
//     总长超过 255 字节时使用 GNU 长名扩展；
//   - 合法但较长的 ASCII 单段（如 105 字节）必须可打包，不能返回 500。
func formatFor(name string) tar.Format {
	for i := 0; i < len(name); i++ {
		if name[i] >= 0x80 {
			return tar.FormatGNU
		}
	}
	p := strings.TrimSuffix(name, "/")
	if len(p) > 255 {
		return tar.FormatGNU
	}
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		prefixLen := i
		baseLen := len(p) - i - 1
		if prefixLen > 155 || baseLen > 100 {
			return tar.FormatGNU
		}
		return tar.FormatUSTAR
	}
	if len(p) > 100 {
		return tar.FormatGNU
	}
	return tar.FormatUSTAR
}

// parentDirs 返回路径的所有上级目录（不含自身），例如 a/b/c 返回 [a a/b]。
func parentDirs(p string) []string {
	var dirs []string
	for i := 0; ; {
		j := strings.IndexByte(p[i:], '/')
		if j < 0 {
			break
		}
		i += j
		if i > 0 {
			dirs = append(dirs, p[:i])
		}
		i++
	}
	return dirs
}

// cleanPath 校验并规范化相对路径。返回错误时调用方应作为无效包拒绝。
func cleanPath(p string) (string, error) {
	if p == "" {
		return "", errors.New("dist: 文件路径为空")
	}
	if strings.ContainsRune(p, '\\') {
		return "", fmt.Errorf("dist: 路径不允许反斜杠: %s", p)
	}
	if strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("dist: 路径不允许绝对路径: %s", p)
	}
	segments := strings.Split(p, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("dist: 路径包含非法片段: %s", p)
		}
	}
	if len(p) > 512 {
		return "", fmt.Errorf("dist: 路径过长（>512 字节）: %s", p)
	}
	return p, nil
}
