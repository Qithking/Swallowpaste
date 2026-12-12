// Image support for the clipboard poller: extracting an image history item
// from the clipboard's native representations and normalizing it for storage.
//
// 本文件职责：图片表示的归一化入库（PNG 或 TIFF → 统一 PNG 存储）。
// 内容清单：
//   - maxStoredDim：入库图片最长边上限 512px——列表缩略图只需数百像素，
//     降采样入库以控制内存与数据库体积
//   - extractItem：单 item 表示切片的薄委托（测试入口）；完整多条目
//     逻辑在 file.go 的 extractItems
//   - normalizeImage：image.Decode 识别格式（空导入注册 TIFF 解码器）→
//     白底合成 → 长边超限等比降采样（CatmullRom）→ PNG 编码，
//     返回 PNG 字节与最终尺寸
//   - flattenWhite：透明像素合成白色不透明底（深色界面上透明会显示为
//     黑块），返回 NRGBA 图
package clipboard

import (
	"bytes"
	"image"
	"image/color"
	stdraw "image/draw"
	"image/png"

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

// extractItem 从单个剪贴板条目的表示中提取历史条目（可多条）。
// file:// URL 识别为文件条目，普通文本为文本条目；最后图片
// （PNG 直存、TIFF 转 PNG）。第十一轮：完整多条目逻辑在 extractItems，
// 此处薄委托单 item 快照。
func extractItem(reps []core.ClipboardRepresentation) []history.Item {
	return extractItems([]core.ClipboardItem{{Representations: reps}})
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
