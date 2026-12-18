//go:build windows

// Package clipboard 的 Windows 平台适配：把 CF_UNICODETEXT / CF_HDROP / CF_DIB 等 Win32 原生剪贴板格式解码为 extractItems 可消费的 Go 原生数据。
package clipboard

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"unicode/utf16"

	// 空导入注册 BMP 解码器，使 image.Decode 可识别 CF_DIB 构造的 BMP 数据
	_ "golang.org/x/image/bmp"
)

// decodeCFUnicodeText 把 CF_UNICODETEXT 数据（UTF-16LE，双 NUL 结尾）解码为 Go string。
func decodeCFUnicodeText(data []byte) string {
	if len(data) < 2 {
		return ""
	}
	// 截掉尾部双 NUL（Go 的 utf16.Decode 不需要）
	n := len(data) / 2
	units := make([]uint16, n)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[i*2:])
	}
	// 去掉结尾的 0
	for len(units) > 0 && units[len(units)-1] == 0 {
		units = units[:len(units)-1]
	}
	return string(utf16.Decode(units))
}

// decodeCFHDrop 解析 CF_HDROP 数据（DROPFILES 头 + UTF-16 双 NUL 结尾路径列表），返回文件路径切片。
func decodeCFHDrop(data []byte) []string {
	if len(data) < 20 {
		return nil
	}
	// DROPFILES: offset(4) + pt.x(4) + pt.y(4) + fNC(4) + fWide(4) = 20 bytes
	offset := binary.LittleEndian.Uint32(data[0:4])
	fWide := binary.LittleEndian.Uint32(data[16:20])
	if offset >= uint32(len(data)) {
		return nil
	}
	body := data[offset:]
	var paths []string
	if fWide != 0 {
		// UTF-16 路径，每个路径以 NUL 结尾，整体以双 NUL 结尾
		for len(body) >= 2 {
			end := 0
			for end+1 < len(body) {
				if body[end] == 0 && body[end+1] == 0 {
					break
				}
				end += 2
			}
			if end+1 >= len(body) {
				break
			}
			path := decodeUTF16LE(body[:end+2])
			if path != "" {
				paths = append(paths, path)
			}
			body = body[end+2:]
			// 双 NUL = 结束
			if len(body) >= 2 && body[0] == 0 && body[1] == 0 {
				break
			}
		}
	} else {
		// ANSI 路径（罕见，但兜底）
		parts := bytes.Split(body, []byte{0})
		for _, p := range parts {
			if len(p) > 0 {
				paths = append(paths, string(p))
			}
		}
	}
	return paths
}

func decodeUTF16LE(data []byte) string {
	n := len(data) / 2
	units := make([]uint16, n)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[i*2:])
	}
	for len(units) > 0 && units[len(units)-1] == 0 {
		units = units[:len(units)-1]
	}
	return string(utf16.Decode(units))
}

// decodeCFDib 把 CF_DIB（BITMAPINFO 结构）转换为 PNG 字节。CF_DIB 格式 = BITMAPINFOHEADER + 可选调色板 + 像素数据，不含 BITMAPFILEHEADER。
//
// 已知限制（P2-3.4 注释）：x/image/bmp 不支持 RLE4/RLE8 与 BI_BITFIELDS，此类 CF_DIB 解码失败不入库；多数截图工具为未压缩 BI_RGB，可接受。
func decodeCFDib(data []byte) ([]byte, bool) {
	if len(data) < 40 {
		return nil, false
	}
	// BITMAPINFOHEADER 前 40 字节
	headerSize := binary.LittleEndian.Uint32(data[0:4])
	if headerSize < 40 || int(headerSize) > len(data) {
		return nil, false
	}
	width := int(int32(binary.LittleEndian.Uint32(data[4:8])))
	height := int(int32(binary.LittleEndian.Uint32(data[8:12])))
	bpp := binary.LittleEndian.Uint16(data[14:16])
	_ = bpp
	// height 含两个方向：正 = bottom-up，负 = top-down
	flipped := height > 0
	if height < 0 {
		height = -height
	}
	if width <= 0 || height <= 0 || width > 32768 || height > 32768 {
		return nil, false
	}

	// 构造完整 BMP（加 BITMAPFILEHEADER 头），用 image.Decode 解码
	var buf bytes.Buffer
	// BITMAPFILEHEADER: signature(2) + fileSize(4) + reserved(4) + offset(4) = 14
	fileSize := uint32(14 + len(data))
	buf.WriteByte('B')
	buf.WriteByte('M')
	binary.Write(&buf, binary.LittleEndian, fileSize)
	binary.Write(&buf, binary.LittleEndian, uint32(0))             // reserved
	binary.Write(&buf, binary.LittleEndian, uint32(14+headerSize)) // offset to pixel data
	buf.Write(data)

	img, _, err := image.Decode(&buf)
	if err != nil {
		return nil, false
	}
	_ = flipped // image.Decode 已处理翻转

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}
