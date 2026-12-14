//go:build !windows

package clipboard

// extractWindowsFormats 非 Windows 平台的空实现。
// 返回 false 表示未处理，调用方继续走默认逻辑。
func extractWindowsFormats(repType string, data []byte, out *windowsFormatData) bool {
	return false
}

// windowsFormatData 非 Windows 平台的空结构体，保持 extractItems 编译通过。
type windowsFormatData struct {
	Text    string
	Paths   []string
	PNGData []byte
}
