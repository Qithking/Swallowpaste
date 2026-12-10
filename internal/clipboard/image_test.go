package clipboard

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	ximage "golang.org/x/image/tiff"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// makeImg 生成 w×h 的测试图片，每像素颜色随坐标变化。
func makeImg(w, h int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	return img
}

// encodePNG 把图片编码为 PNG 字节。
func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// encodeTIFF 把图片编码为 TIFF 字节。
func encodeTIFF(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := ximage.Encode(&buf, img, nil); err != nil {
		t.Fatalf("tiff.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestExtractTextItem(t *testing.T) {
	items := []core.ClipboardRepresentation{
		{Type: "public.utf8-plain-text", Data: []byte("你好 clipboard")},
		{Type: "public.png", Data: []byte("junk")}, // 文本+图片共存时文本优先
	}
	it, ok := extractItem(items)
	if !ok {
		t.Fatal("expected ok for text representation")
	}
	if it.Kind != history.KindText {
		t.Errorf("expected KindText, got %v", it.Kind)
	}
	if it.Text != "你好 clipboard" {
		t.Errorf("unexpected Text: %q", it.Text)
	}
	if it.Preview == "" {
		t.Error("expected non-empty Preview")
	}
	if it.Hash == "" {
		t.Error("expected non-empty Hash")
	}
}

func TestExtractPNGItem(t *testing.T) {
	pngData := encodePNG(t, makeImg(64, 32))
	items := []core.ClipboardRepresentation{
		{Type: "public.png", Data: pngData},
	}
	it, ok := extractItem(items)
	if !ok {
		t.Fatal("expected ok for PNG representation")
	}
	if it.Kind != history.KindImage {
		t.Errorf("expected KindImage, got %v", it.Kind)
	}
	if len(it.ImageData) == 0 {
		t.Fatal("expected non-empty ImageData")
	}
	// 64x32 小图不应被降采样
	if it.ImageW != 64 || it.ImageH != 32 {
		t.Errorf("expected 64x32, got %dx%d", it.ImageW, it.ImageH)
	}
	// 入库数据必须是合法 PNG
	cfg, err := png.DecodeConfig(bytes.NewReader(it.ImageData))
	if err != nil {
		t.Fatalf("ImageData is not valid PNG: %v", err)
	}
	if cfg.Width != 64 || cfg.Height != 32 {
		t.Errorf("decoded PNG size %dx%d, want 64x32", cfg.Width, cfg.Height)
	}
}

func TestExtractTIFFItemConvertedToPNG(t *testing.T) {
	tiffData := encodeTIFF(t, makeImg(48, 24))
	items := []core.ClipboardRepresentation{
		{Type: "public.tiff", Data: tiffData},
	}
	it, ok := extractItem(items)
	if !ok {
		t.Fatal("expected ok for TIFF representation")
	}
	if it.Kind != history.KindImage {
		t.Errorf("expected KindImage, got %v", it.Kind)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(it.ImageData))
	if err != nil {
		t.Fatalf("ImageData is not valid PNG: %v", err)
	}
	if cfg.Width != 48 || cfg.Height != 24 {
		t.Errorf("decoded PNG size %dx%d, want 48x24", cfg.Width, cfg.Height)
	}
}

func TestExtractOversizedImageDownsampled(t *testing.T) {
	// 1024x512 超过 512 上限，应降采样到 512x256
	pngData := encodePNG(t, makeImg(1024, 512))
	items := []core.ClipboardRepresentation{
		{Type: "public.png", Data: pngData},
	}
	it, ok := extractItem(items)
	if !ok {
		t.Fatal("expected ok")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(it.ImageData))
	if err != nil {
		t.Fatalf("ImageData is not valid PNG: %v", err)
	}
	if cfg.Width != 512 || cfg.Height != 256 {
		t.Errorf("expected downsampled 512x256, got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestExtractSkipsUnsupported(t *testing.T) {
	// presence-only 空数据、未知格式都不可提取
	// （file:// 现已支持，见 file_test.go）
	items := []core.ClipboardRepresentation{
		{Type: "com.apple.pasteboard.promised-file-url", Data: nil},
		{Type: "dyn.ah62d4rv4ge8043a", Data: nil},
	}
	if _, ok := extractItem(items); ok {
		t.Fatal("expected not ok for unsupported representations")
	}
}

func TestExtractTransparentPNGFlattenedWhite(t *testing.T) {
	// 透明背景 PNG 入库后应合成白底，避免界面上显示黑块
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	// 全透明（alpha=0）
	pngData := encodePNG(t, img)
	it, ok := extractItem([]core.ClipboardRepresentation{
		{Type: "public.png", Data: pngData},
	})
	if !ok {
		t.Fatal("expected ok")
	}
	decoded, err := png.Decode(bytes.NewReader(it.ImageData))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	// 采样任意像素：应为不透明白色
	r, g, b, a := decoded.At(4, 4).RGBA()
	if a != 0xffff {
		t.Errorf("expected opaque alpha, got %d", a)
	}
	if r != 0xffff || g != 0xffff || b != 0xffff {
		t.Errorf("expected white background, got r=%d g=%d b=%d", r, g, b)
	}
}

func TestExtractImagePrefersPNGOverTIFF(t *testing.T) {
	// 同一条目同时有 PNG 与 TIFF 时优先 PNG（无损直存）
	pngData := encodePNG(t, makeImg(10, 10))
	tiffData := encodeTIFF(t, makeImg(20, 20))
	items := []core.ClipboardRepresentation{
		{Type: "public.tiff", Data: tiffData},
		{Type: "public.png", Data: pngData},
	}
	it, ok := extractItem(items)
	if !ok {
		t.Fatal("expected ok")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(it.ImageData))
	if err != nil {
		t.Fatalf("ImageData is not valid PNG: %v", err)
	}
	if cfg.Width != 10 {
		t.Errorf("expected PNG (10px wide) preferred over TIFF, got %dpx", cfg.Width)
	}
}
