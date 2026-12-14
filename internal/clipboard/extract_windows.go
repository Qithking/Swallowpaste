//go:build windows

package clipboard

// windowsFormatData 收集 Windows 格式解码结果，供 extractItems 合并。
type windowsFormatData struct {
	Text    string
	Paths   []string
	PNGData []byte
}

// extractWindowsFormats 处理 Windows 原生剪贴板格式（CF_UNICODETEXT / CF_HDROP / CF_DIB）。
// 返回 true 表示格式已识别并解码，false 表示非 Windows 原生格式，调用方走默认逻辑。
func extractWindowsFormats(repType string, data []byte, out *windowsFormatData) bool {
	switch repType {
	case "CF_UNICODETEXT":
		out.Text = decodeCFUnicodeText(data)
		return true
	case "CF_TEXT", "CF_OEMTEXT":
		out.Text = string(data)
		return true
	case "CF_HDROP":
		out.Paths = decodeCFHDrop(data)
		return true
	case "CF_DIB":
		png, ok := decodeCFDib(data)
		if ok {
			out.PNGData = png
		}
		return true
	default:
		return false
	}
}
