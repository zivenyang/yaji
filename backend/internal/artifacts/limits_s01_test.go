package artifacts

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"
)

// S-01：上限与传输/会话一致，允许 12.5MiB/100MiB 合法包，拒绝超限与超大单文件。
func TestDefaultLimitsS01(t *testing.T) {
	if DefaultLimits.MaxPackageBytes != 100<<20 || DefaultLimits.MaxTotalBytes != 100<<20 || DefaultLimits.MaxFileBytes != 10<<20 {
		t.Fatalf("S-01 DefaultLimits 不符：%+v", DefaultLimits)
	}
}

func s01Rand(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return b
}

// s01Zip 生成 ZIP；method 可 Store/Deflate。时间固定保证可复现。
func s01Zip(t *testing.T, files []SourceFile, method uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		hdr := &zip.FileHeader{Name: f.Path, Method: method}
		hdr.Modified = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("zip header: %v", err)
		}
		if _, err := w.Write(f.Data); err != nil {
			t.Fatalf("zip write: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// compressible 返回约 2:1 可压缩的确定性数据（单字节重复），避免 ZIP 炸弹比例告警。
func compressible(n int) []byte {
	src := make([]byte, (n+1)/2)
	for i := range src {
		src[i] = byte(i*31 + i>>8)
	}
	out := make([]byte, 0, n)
	for _, b := range src {
		out = append(out, b, b)
		if len(out) >= n {
			return out[:n]
		}
	}
	return out
}

func TestAnalyze12Point5MiBZip(t *testing.T) {
	extra := append(s01Rand(t, 1<<20), s01Rand(t, 512<<10)...)
	files := []SourceFile{{Path: "data.bin", Data: s01Rand(t, 10<<20)}, {Path: "extra.bin", Data: extra}}
	pkg := s01Zip(t, files, zip.Deflate)
	if len(pkg) > 100<<20 {
		t.Fatalf("测试 ZIP 构造异常: %d", len(pkg))
	}
	a, err := Analyze(KindBundle, "pkg.zip", pkg, "", DefaultLimits)
	if err != nil {
		t.Fatalf("12.5MiB 合法 ZIP 应可分析：%v", err)
	}
	if len(a.Files) != 2 {
		t.Fatalf("files = %d", len(a.Files))
	}
	var total int64
	for _, f := range a.Files {
		total += f.Size
	}
	if total < int64(11<<20) {
		t.Fatalf("解出总大小 = %d", total)
	}
}

func TestAnalyze100MiBBoundary(t *testing.T) {
	files := make([]SourceFile, 0, 10)
	for i := 0; i < 10; i++ {
		// 约 2:1 可压缩数据：解压后每个 10MiB（单文件上限），ZIP 包体约 50MiB（<MaxPackageBytes）。
		files = append(files, SourceFile{Path: "part-" + strings.Repeat("x", i+1) + ".bin", Data: compressible(10 << 20)})
	}
	pkg := s01Zip(t, files, zip.Deflate)
	a, err := Analyze(KindBundle, "pkg.zip", pkg, "", DefaultLimits)
	if err != nil {
		t.Fatalf("100MiB 边界应可分析：%v", err)
	}
	var total int64
	for _, f := range a.Files {
		total += f.Size
	}
	if total != 100<<20 {
		t.Fatalf("总大小 = %d，want 100MiB", total)
	}
}

func TestAnalyzeOver100MiBRejected(t *testing.T) {
	// 10MiB*10 + 1 字节，使用约 2:1 可压缩数据让包体 <100MiB，专门触发解压总大小上限。
	files := make([]SourceFile, 0, 11)
	data := compressible(10 << 20) // 每个文件恰好 10MiB（合法单文件），11 个 → 解压后 110MiB
	for i := 0; i < 11; i++ {
		files = append(files, SourceFile{Path: "part-" + string(rune('a'+i)) + ".bin", Data: data})
	}
	pkg := s01Zip(t, files, zip.Deflate)
	if len(pkg) >= 100<<20 {
		t.Fatalf("测试 ZIP 包体 %d 应 <100MiB", len(pkg))
	}
	if _, err := Analyze(KindBundle, "pkg.zip", pkg, "", DefaultLimits); err == nil {
		t.Fatalf("解压总大小 100MiB+ 应拒绝")
	} else {
		var fe *FormatError
		if !errors.As(err, &fe) || (fe.Code != "archive_too_large" && fe.Code != "package_too_large") {
			t.Fatalf("错误码 = %v", err)
		}
	}
}

func TestAnalyzePackageOver100MiBBytesRejected(t *testing.T) {
	// 直接超出包体上限（ZIP 头 + 100MiB+1），应在解压前拒绝。
	pkg := make([]byte, 100<<20+1)
	copy(pkg, []byte("PK\x03\x04"))
	if _, err := Analyze(KindBundle, "pkg.zip", pkg, "", DefaultLimits); err == nil {
		t.Fatalf("包体 >100MiB 应拒绝")
	} else {
		var fe *FormatError
		if !errors.As(err, &fe) || fe.Code != "package_too_large" {
			t.Fatalf("错误码 = %v", err)
		}
	}
}

func TestAnalyzeSingleFileOver10MiBRejected(t *testing.T) {
	pkg := s01Zip(t, []SourceFile{{Path: "big.bin", Data: compressible(10<<20 + 1)}}, zip.Deflate)
	if _, err := Analyze(KindBundle, "pkg.zip", pkg, "", DefaultLimits); err == nil {
		t.Fatalf("单文件 >10MiB 应拒绝")
	} else {
		var fe *FormatError
		if !errors.As(err, &fe) || fe.Code != "file_too_large" {
			t.Fatalf("错误码 = %v", err)
		}
	}
}

func TestAnalyzeEmptyFileAndLongPath(t *testing.T) {
	long := strings.Repeat("a", 105)
	pkg := s01Zip(t, []SourceFile{
		{Path: "empty.txt", Data: nil},
		{Path: long, Data: []byte("x")},
		{Path: "中文/README.md", Data: []byte("# hi")},
	}, zip.Deflate)
	a, err := Analyze(KindBundle, "pkg.zip", pkg, "", DefaultLimits)
	if err != nil {
		t.Fatalf("空文件/长路径合法包应可分析：%v", err)
	}
	paths := map[string]int64{}
	for _, f := range a.Files {
		paths[f.Path] = f.Size
	}
	if n, ok := paths["empty.txt"]; !ok || n != 0 {
		t.Fatalf("空文件缺失或非 0 字节：%v", paths)
	}
	if n, ok := paths[long]; !ok || n != 1 {
		t.Fatalf("105B 长路径缺失：%v", paths)
	}
	if _, ok := paths["中文/README.md"]; !ok {
		t.Fatalf("中文路径缺失：%v", paths)
	}
}
