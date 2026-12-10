// Image support for the clipboard poller: extracting an image history item
// from the clipboard's native representations and normalizing it for storage.
package clipboard

import (
	"bytes"
	"image"
	"image/color"
	stdraw "image/draw"
	"image/png"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	xdraw "golang.org/x/image/draw"
	// 空导入注册 TIFF 解码器，使 image.Decode 可识别剪贴板的 public.tiff
	_ "golang.org/x/image/tiff"

	"github.com/thking/swallowpaste/internal/history"
)

// maxStoredDim 是入库图片的最长边上限（像素）。
// 列表缩略图只需数百像素，大图降采样后入库以控制内存与数据库体积
// （避免整幅原图常驻内存，参考旧 Rust 版的内存教训）。
const maxStoredDim = 512

// extractItem 从剪贴板条目的表示中提取一个历史条目。
// 文本优先（Maccy 行为）：file:// URL 识别为文件条目，其余为纯文本；
// 其次 Finder 的 public.file-url 表示；最后图片（PNG 直存、TIFF 转 PNG）。
func extractItem(reps []core.ClipboardRepresentation) (history.Item, bool) {
	var text, fileURL string
	var pngData, tiffData []byte
	for _, rep := range reps {
		if len(rep.Data) == 0 {
			continue // 跳过 presence-only 格式标记
		}
		switch rep.Type {
		case "public.utf8-plain-text", "text/plain", "text/plain;charset=utf-8":
			if text == "" {
				text = string(rep.Data)
			}
		case "public.file-url":
			// Finder 复制文件时的 URL 表示；可能是纯字符串，也可能是
			// 二进制 plist（bplist 开头则 parseFileURL 自然拒绝）
			if fileURL == "" {
				fileURL = string(rep.Data)
			}
		case "public.png", "image/png", "PNG":
			if pngData == nil {
				pngData = rep.Data
			}
		case "public.tiff":
			if tiffData == nil {
				tiffData = rep.Data
			}
		}
	}

	if text != "" {
		if item, ok := extractFileURL(text); ok {
			return item, true
		}
		return buildItem(text), true
	}
	if fileURL != "" {
		if item, ok := extractFileURL(strings.TrimSpace(fileURL)); ok {
			return item, true
		}
	}

	data := pngData
	if data == nil {
		data = tiffData
	}
	if data == nil {
		return history.Item{}, false
	}

	stored, w, h, err := normalizeImage(data)
	if err != nil {
		return history.Item{}, false
	}
	return history.Item{
		Kind:      history.KindImage,
		ImageData: stored,
		ImageW:    w,
		ImageH:    h,
		Hash:      contentHash(stored),
	}, true
}

// normalizeImage 把剪贴板原始图片字节（PNG 或 TIFF）归一为入库 PNG：
// 先合成白色底（透明像素在深色界面上会显示为黑块），再降采样超限的长边。
// 返回 PNG 字节与最终尺寸。
func normalizeImage(data []byte) ([]byte, int, int, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, err
	}
	src = flattenWhite(src)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()

	// 长边超限则等比降采样
	if w > maxStoredDim || h > maxStoredDim {
		scale := float64(maxStoredDim) / float64(max(w, h))
		nw, nh := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
		dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)
		src, w, h = dst, nw, nh
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), w, h, nil
}

// flattenWhite 把 src 合成到白色不透明底上，返回不透明 NRGBA 图。
func flattenWhite(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	stdraw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, stdraw.Src)
	stdraw.Draw(dst, dst.Bounds(), src, b.Min, stdraw.Over)
	return dst
}
