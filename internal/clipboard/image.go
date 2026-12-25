// Package clipboard 的图片支持：从剪贴板表示提取图片并归一化入库（PNG 或 TIFF → 统一 PNG 存储）。归一化流程：平台解码器按长边 512 缩放解码（不覆盖的格式回退 Go 全尺寸解码后降采样）→ 白底合成 → PNG 编码。
package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	stdraw "image/draw"
	"image/png"

	"github.com/nsgo-dev/nsgo/core"
	xdraw "golang.org/x/image/draw"
	// 空导入注册 TIFF 解码器：nsgo 内置 Go 解码器不含 TIFF，平台侧也不支持时由本包 Go 回退路径接手剪贴板的 public.tiff
	_ "golang.org/x/image/tiff"
)

// maxStoredDim 入库图片最长边上限（px）：512 已覆盖 Retina 列表缩略图与预览列的充分分辨率，降采样以控制内存与库体积（512×512 PNG 约 100-300KB vs 原图数 MB）。
const maxStoredDim = 512

// maxDecodeEdge Go 回退路径的逐边闸门：回退要全尺寸解码，只按像素乘积放行会让 20000×10 这类极端长条分配数百 MB。
const maxDecodeEdge = 8192

// maxDecodePixels 平台解码器像素预算：超限拒绝以防缩放解码前的超大位图分配；取闸门边长的平方使两条路径预算一致。
const maxDecodePixels int64 = maxDecodeEdge * maxDecodeEdge

// normalizeImage 把原始图片字节归一为入库 PNG，返回字节与最终尺寸；流程见包注释。
func normalizeImage(data []byte) ([]byte, int, int, error) {
	decoded, err := core.DecodeImage(context.Background(), data, core.DecodeImageOptions{MaxEdge: maxStoredDim, MaxPixels: maxDecodePixels})
	switch {
	case decodeUnsupported(err):
		src, ferr := decodeImageGo(data)
		if ferr != nil {
			return nil, 0, 0, ferr
		}
		return encodeStored(src)
	case errors.Is(err, core.ErrImageTooLarge):
		return nil, 0, 0, fmt.Errorf("图片超过像素预算 %d，拒绝入库: %w", maxDecodePixels, err)
	case err != nil:
		return nil, 0, 0, err
	}
	return encodeStored(decoded.Image)
}

// decodeUnsupported 判断失败是否因平台解码器不支持该格式，仅此情形回退 Go 解码器；nsgo 的 ErrImageDecodeUnsupported 本身包着 errors.ErrUnsupported，单判据即覆盖包装与裸两形态。
func decodeUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported)
}

// decodeImageGo 用 Go 解码器全尺寸解码并降采样到 maxStoredDim，先按逐边闸门拒绝超大图。
func decodeImageGo(data []byte) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Width > maxDecodeEdge || config.Height > maxDecodeEdge {
		return nil, fmt.Errorf("图片尺寸 %dx%d 超过上限 %d，拒绝入库", config.Width, config.Height, maxDecodeEdge)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxStoredDim && h <= maxStoredDim {
		return src, nil
	}
	// 长边超限先降采样（r100 H3：先缩后合——白底合成的中间对象从全尺寸降为 ≤512²，大图入库瞬时堆峰值降一个量级）
	scale := float64(maxStoredDim) / float64(max(w, h))
	nw, nh := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)
	return dst, nil
}

// encodeStored 白底合成后 PNG 编码入库，返回字节与最终尺寸；预乘 RGBA 合白底后恒不透明，无偏色。
func encodeStored(src image.Image) ([]byte, int, int, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	var buf bytes.Buffer
	if err := png.Encode(&buf, flattenWhite(src)); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), w, h, nil
}

// flattenWhite 把 src 合成到白色不透明底统一为不透明图；全不透明时短路返回原对象以免整图拷贝（r100 H3：截图等多为全不透明，白底合成纯浪费），png.Encode 兼容任意 image.Image 无需强制 NRGBA。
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
