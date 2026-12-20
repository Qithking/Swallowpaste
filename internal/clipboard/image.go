// Package clipboard 的图片支持：从剪贴板表示提取图片并归一化入库（PNG 或 TIFF → 统一 PNG 存储）。归一化流程：image.Decode → 白底合成 → 长边超 512 等比降采样 → PNG 编码。
package clipboard

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	stdraw "image/draw"
	"image/png"

	xdraw "golang.org/x/image/draw"
	// 空导入注册 TIFF 解码器，使 image.Decode 可识别剪贴板的 public.tiff
	_ "golang.org/x/image/tiff"
)

// maxStoredDim 入库图片最长边上限（px）：512 覆盖 Retina 列表缩略图与预览列的充分分辨率，
// 降采样控制内存与库体积（512×512 PNG 约 100-300KB vs 原图数 MB）。
const maxStoredDim = 512

// maxDecodeDim 解码前尺寸检查的上限：超过此尺寸的图片直接拒绝入库，
// 避免 image.Decode 分配超大 NRGBA 内存（如 10000×10000 ≈ 400MB）（P2-3.3 修复）。
const maxDecodeDim = 8192

// normalizeImage 把原始图片字节（PNG 或 TIFF）归一为入库 PNG：合成白色底并降采样超限长边，返回 PNG 字节与最终尺寸。
// 超过 maxDecodeDim 的超大图片拒绝入库，避免全尺寸解码导致内存峰值（P2-3.3 修复）。
func normalizeImage(data []byte) ([]byte, int, int, error) {
	// 先用 DecodeConfig 获取尺寸，超大图直接拒绝（避免全尺寸解码分配数百 MB 内存）
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, err
	}
	if config.Width > maxDecodeDim || config.Height > maxDecodeDim {
		return nil, 0, 0, fmt.Errorf("图片尺寸 %dx%d 超过上限 %d，拒绝入库", config.Width, config.Height, maxDecodeDim)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()

	// 长边超限先降采样（r100 H3：先缩后合——白底合成的中间对象从全尺寸降为 ≤512²，大图入库瞬时堆峰值降一个量级）
	if w > maxStoredDim || h > maxStoredDim {
		scale := float64(maxStoredDim) / float64(max(w, h))
		nw, nh := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
		dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)
		src, w, h = dst, nw, nh
	}

	// 白底合成统一为不透明图（全不透明时内部零拷贝短路）
	src = flattenWhite(src)

	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), w, h, nil
}

// flattenWhite 把 src 统一为不透明图（合成到白色不透明底上）；全不透明时短路返回原对象
// 避免整图拷贝（r100 H3：截图等多为全不透明，白底合成是纯浪费）。png.Encode 兼容任意 image.Image，无需强制 NRGBA。
func flattenWhite(src image.Image) image.Image {
	if o, ok := src.(interface{ Opaque() bool }); ok && o.Opaque() {
		return src
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	stdraw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, stdraw.Src)
	stdraw.Draw(dst, dst.Bounds(), src, b.Min, stdraw.Over)
	return dst
}
