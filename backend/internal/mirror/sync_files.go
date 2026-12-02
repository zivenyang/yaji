package mirror

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"strings"
)

// 活动内容扩展名：即使缓存来自可信 tarball，也降级为纯文本，避免镜像以可执行
// 内容内联分发（与源站 Registry 的下载语义一致：一律附件 + CSP sandbox）。
var activeContentExt = map[string]bool{
	".html": true, ".htm": true, ".xhtml": true, ".xht": true, ".svg": true, ".svgz": true,
	".xml": true, ".xsl": true, ".xslt": true, ".js": true, ".mjs": true, ".cjs": true,
	".jsx": true, ".css": true, ".wasm": true, ".swf": true, ".pdf": true,
}

// ensureFilesFromDist 从已缓存确定性 tarball 解出文件并逐文件校验 SHA-256，
// 写入 file 缓存，使 sync 镜像离线也能提供 /files/ 预览。
//
// 若 tarball 与 manifest 文件清单/摘要不一致，删除该版本作用域缓存并返回完整性错误，
// 绝不缓存或返回坏字节。
func (s *Server) ensureFilesFromDist(_ context.Context, owner, slug, canonical string, info *manifestInfo, distEntry Entry) (int, error) {
	pkg := packageKey(owner, slug)
	epoch := s.beginFetch(pkg)
	missing := 0
	for name := range info.Files {
		if !s.cache.Has(fileKey(pkg, canonical, name)) {
			missing++
		}
	}
	if missing == 0 {
		return 0, nil
	}
	body, err := s.cache.ReadBody(distEntry)
	if err != nil {
		_, _ = s.cache.Delete(distEntry.Key)
		return 0, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		s.purgeVersionQuiet(pkg, canonical)
		return 0, fmt.Errorf("%w: tarball gzip 头损坏: %v", errUpstreamPayload, err)
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	found := make(map[string]bool, len(info.Files))
	added := 0
	for {
		hdr, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.purgeVersionQuiet(pkg, canonical)
			return added, fmt.Errorf("%w: 解包 tarball 失败: %v", errUpstreamPayload, err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		name := normalizeArchivePath(hdr.Name)
		expected, ok := info.Files[name]
		if !ok {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(reader, expected.Size+1))
		if err != nil {
			return added, fmt.Errorf("%w: 读取 tarball 文件 %q 失败: %v", errUpstreamPayload, name, err)
		}
		if int64(len(data)) != expected.Size || sha256Hex(data) != expected.SHA256 {
			s.purgeVersionQuiet(pkg, canonical)
			return added, errIntegrityError()
		}
		found[name] = true
		key := fileKey(pkg, canonical, name)
		if s.cache.Has(key) {
			continue
		}
		entry := Entry{
			Key:         key,
			Kind:        KindFile,
			Package:     pkg,
			Version:     canonical,
			FilePath:    name,
			ContentType: fileContentType(name),
			Header:      fileSecurityHeaders(name),
		}
		if err := s.withPurgeEpoch(pkg, epoch, func() error { return s.cache.Put(entry, data) }); err != nil {
			return added, err
		}
		added++
	}
	for name := range info.Files {
		if !found[name] {
			s.purgeVersionQuiet(pkg, canonical)
			return added, fmt.Errorf("%w: tarball 缺少 manifest 文件 %q", errUpstreamPayload, name)
		}
	}
	return added, nil
}

// normalizeArchivePath 归一化 tarball 内路径（确定性 tarball 不含绝对路径/..；
// 这里再做一次防御性清理）。
func normalizeArchivePath(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimPrefix(name, "./")
	name = strings.TrimPrefix(name, "/")
	return path.Clean(name)
}

// fileContentType 为离线缓存的版本文件选择保守 Content-Type。
func fileContentType(filePath string) string {
	ext := strings.ToLower(path.Ext(filePath))
	if activeContentExt[ext] {
		return "text/plain; charset=utf-8"
	}
	switch ext {
	case ".md", ".markdown", ".txt", ".rst":
		return "text/plain; charset=utf-8"
	case ".json", ".jsonl":
		return "application/json"
	case ".yaml", ".yml", ".toml":
		return "text/plain; charset=utf-8"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// fileSecurityHeaders 与源站 Registry 的文件语义对齐：一律附件下载、禁止内联执行。
func fileSecurityHeaders(filePath string) map[string]string {
	name := path.Base(filePath)
	disposition := "attachment"
	if disp := mime.FormatMediaType("attachment", map[string]string{"filename": name}); disp != "" {
		disposition = disp
	}
	return map[string]string{
		"Content-Disposition":          disposition,
		"Content-Security-Policy":      "sandbox; default-src 'none'; frame-ancestors 'none'",
		"X-Frame-Options":              "DENY",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
}
