package storage

import "testing"

func TestBareSHA256(t *testing.T) {
	const hexDigest = "5862e7a3a1f8d8f3c4f9c5f7e2a1b0c9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3"
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{hexDigest, hexDigest, true},
		{"sha256:" + hexDigest, hexDigest, true},
		{"  SHA256:" + hexDigest + "  ", hexDigest, true},
		{"", "", false},
		{"sha256:", "", false},
		{"sha256:xyz", "", false},
		{hexDigest + "00", "", false},
		{hexDigest[:63], "", false},
	}
	for _, tc := range cases {
		got, ok := BareSHA256(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("BareSHA256(%q)=(%q,%v)，期望 (%q,%v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCanonicalSHA256(t *testing.T) {
	bare := "5862e7a3a1f8d8f3c4f9c5f7e2a1b0c9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3"
	if got, ok := CanonicalSHA256(bare); !ok || got != "sha256:"+bare {
		t.Fatalf("CanonicalSHA256 规范化失败: %q %v", got, ok)
	}
	if _, ok := CanonicalSHA256("not-a-digest"); ok {
		t.Fatal("非法摘要应被拒绝")
	}
}

func TestContentAddressedKeys(t *testing.T) {
	bare := "5862e7a3a1f8d8f3c4f9c5f7e2a1b0c9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3"
	wantBlob := "blobs/sha256/58/62/" + bare
	wantManifest := "manifests/sha256/58/62/" + bare + ".json"

	blobKey, ok := BlobKey("sha256:" + bare)
	if !ok || blobKey != wantBlob {
		t.Fatalf("BlobKey=%q,%v，期望 %q", blobKey, ok, wantBlob)
	}
	// 裸 hex 与带前缀必须映射到同一 key（幂等）。
	if key, ok := BlobKey(bare); !ok || key != wantBlob {
		t.Fatalf("BlobKey(裸 hex)=%q,%v，期望 %q", key, ok, wantBlob)
	}
	manifestKey, ok := ManifestKey(bare)
	if !ok || manifestKey != wantManifest {
		t.Fatalf("ManifestKey=%q,%v，期望 %q", manifestKey, ok, wantManifest)
	}
	if _, ok := BlobKey("x"); ok {
		t.Fatal("非法摘要不应生成 blob key")
	}
	if got := TmpUploadKey("up_1", "part-1"); got != "tmp/uploads/up_1/part-1" {
		t.Fatalf("TmpUploadKey=%q", got)
	}
}

func TestSHA256Hex(t *testing.T) {
	// 与 Go 标准库 sha256 空串结果一致，防止未来误改编码。
	if got := SHA256Hex(nil); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("SHA256Hex 结果不正确: %s", got)
	}
}

func TestMaxObjectReadBytesCoversS01(t *testing.T) {
	// S-01：100 MiB 制品必须可完整读取，不能被旧 32 MiB 截断。
	if MaxObjectReadBytes < 100<<20 {
		t.Fatalf("MaxObjectReadBytes=%d 小于 100MiB", MaxObjectReadBytes)
	}
}
