// 文件预览缩略图测试：Thumb 依赖 macOS qlmanage（Quick Look），为真实集成测试。
package filepreview

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestThumbMissingFile(t *testing.T) {
	// 不存在的文件直接返回 nil，不调用 qlmanage
	if data := Thumb("/nonexistent/path/x.png"); data != nil {
		t.Errorf("Thumb(missing) = %d bytes, want nil", len(data))
	}
	if data := Thumb(""); data != nil {
		t.Errorf("Thumb(\"\") = %d bytes, want nil", len(data))
	}
}

func TestThumbRealPNG(t *testing.T) {
	// 真实 PNG 文件：生成非空缩略图，且第二次调用命中缓存返回相同字节
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.png")
	img := image.NewRGBA(image.Rect(0, 0, 100, 80))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	data := Thumb(path)
	if len(data) == 0 {
		t.Fatal("Thumb returned empty for real PNG")
	}
	if !bytes.HasPrefix(data, []byte("\x89PNG")) {
		t.Errorf("Thumb returned %d bytes not starting with PNG magic", len(data))
	}

	again := Thumb(path)
	if !bytes.Equal(data, again) {
		t.Error("second Thumb call should hit the cache and return identical bytes")
	}
}
