// Package clipboard 的图片支持：从剪贴板表示提取图片并归一化入库（PNG 或 TIFF → 统一 PNG 存储）。
// 归一化流程：image.Decode（空导入注册 TIFF 解码器）→ 白底合成 → 长边超 512 等比降采样 → PNG 编码；flattenWhite 处理透明像素。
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

// maxStoredDim 入库图片最长边上限：列表缩略图只需数百像素，降采样以控制内存与数据库体积。
const maxStoredDim = 512

// extractItem 从单个剪贴板条目提取历史条目（薄委托 extractItems，测试入口）。
func extractItem(reps []core.ClipboardRepresentation) []history.Item {
	return extractItems([]core.ClipboardItem{{Representations: reps}})
}

// normalizeImage 把原始图片字节（PNG 或 TIFF）归一为入库 PNG：合成白色底（透明像素在深色界面显示为黑块）并降采样超限长边，返回 PNG 字节与最终尺寸。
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
