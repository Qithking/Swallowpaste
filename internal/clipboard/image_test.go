// image.go 图片归一化测试：PNG 提取（TIFF 转 PNG）、超尺寸降采样、透明像素打白底、预乘解码不偏色、PNG 优先于 TIFF、不支持格式跳过；全部用内存构造的图片字节，不依赖系统剪贴板。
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
	it := extractOne(t, items)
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
	it := extractOne(t, items)
	if it.Kind != history.KindImage {
		t.Errorf("expected KindImage, got %v", it.Kind)
	}
	if len(it.ImageData) == 0 {
		t.Fatal("expected non-empty ImageData")
	}
	if it.ImageW != 64 || it.ImageH != 32 {
		t.Errorf("expected 64x32, got %dx%d", it.ImageW, it.ImageH)
	}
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
	it := extractOne(t, items)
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
	it := extractOne(t, items)
	cfg, err := png.DecodeConfig(bytes.NewReader(it.ImageData))
	if err != nil {
		t.Fatalf("ImageData is not valid PNG: %v", err)
	}
	if cfg.Width != 512 || cfg.Height != 256 {
		t.Errorf("expected downsampled 512x256, got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestExtractSkipsUnsupported(t *testing.T) {
	// presence-only 空数据、未知格式都不可提取（file:// 现已支持，见 file_test.go）
	items := []core.ClipboardRepresentation{
		{Type: "com.apple.pasteboard.promised-file-url", Data: nil},
		{Type: "dyn.ah62d4rv4ge8043a", Data: nil},
	}
	if got := extractItems([]core.ClipboardItem{{Representations: items}}); len(got) > 0 {
		t.Fatal("expected no items for unsupported representations")
	}
}

func TestExtractTransparentPNGFlattenedWhite(t *testing.T) {
	// 透明背景 PNG 入库后应合成白底，避免界面上显示黑块
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	// 全透明（alpha=0）
	pngData := encodePNG(t, img)
	it := extractOne(t, []core.ClipboardRepresentation{
		{Type: "public.png", Data: pngData},
	})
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
	it := extractOne(t, items)
	cfg, err := png.DecodeConfig(bytes.NewReader(it.ImageData))
	if err != nil {
		t.Fatalf("ImageData is not valid PNG: %v", err)
	}
	if cfg.Width != 10 {
		t.Errorf("expected PNG (10px wide) preferred over TIFF, got %dpx", cfg.Width)
	}
}

// TestNormalizeImagePremultipliedSourceKeepsColor 平台解码器给出预乘 RGBA，半透明像素合白底后须按直值上色；把预乘值误当直值会让红通道明显变暗。
func TestNormalizeImagePremultipliedSourceKeepsColor(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			src.Set(x, y, color.NRGBA{R: 255, A: 128})
		}
	}
	stored, w, h, err := normalizeImage(encodePNG(t, src))
	if err != nil {
		t.Fatalf("normalizeImage: %v", err)
	}
	if w != 4 || h != 4 {
		t.Errorf("最终尺寸 %dx%d, want 4x4", w, h)
	}
	r, g, b, a := decodeStoredPNG(t, stored).At(0, 0).RGBA()
	if a != 0xffff {
		t.Errorf("alpha = %x, want 不透明", a)
	}
	// draw.Over 16 位精度：255·(128/255) + 255·(127/255) = ffff；误用预乘值则为 8080
	if r != 0xffff || g != 0x7f7f || b != 0x7f7f {
		t.Fatalf("合白底颜色 = (%x,%x,%x), want (ffff,7f7f,7f7f)", r, g, b)
	}
}

// decodeStoredPNG 解码入库 PNG 返回图像。
func decodeStoredPNG(t *testing.T, stored []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(stored))
	if err != nil {
		t.Fatalf("decode 入库 PNG: %v", err)
	}
	return img
}

// TestFlattenWhiteOpaqueShortCircuit r100 H3：全不透明输入零拷贝短路（返回原对象），含透明像素的输入仍合成白底且结果不透明。
func TestFlattenWhiteOpaqueShortCircuit(t *testing.T) {
	opq := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < 16; i++ {
		opq.Pix[i*4+3] = 0xff
	}
	if got := flattenWhite(opq); got != image.Image(opq) {
		t.Fatal("全不透明输入应短路返回原对象（零拷贝，r100 H3）")
	}

	tr := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	tr.Set(0, 0, color.NRGBA{R: 255, A: 128}) // 半透明红像素
	out := flattenWhite(tr)
	if o, ok := out.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		t.Fatal("透明输入合成后应不透明")
	}
	r, g, b, _ := out.At(0, 0).RGBA()
	// draw.Over 16 位精度舍入：255·(128/255) + 255·(127/255) → 7f7f（非 8080）
	if r != 0xffff || g != 0x7f7f || b != 0x7f7f {
		t.Fatalf("半透明红合白底 = (%x,%x,%x), want (ffff,7f7f,7f7f)", r, g, b)
	}
}
