//go:build !darwin

package clipboard

// resolveFileReferencePath 仅在 macOS 上支持：其他平台无内核文件引用路径，按解析失败处理。
func resolveFileReferencePath(string) string { return "" }
