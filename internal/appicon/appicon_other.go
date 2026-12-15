//go:build !windows

// Package appicon 的非 Windows 平台占位：PNG() 的 Windows 分支在编译期需要
// pngFromExe 符号存在；本平台不会走到该分支（runtime.GOOS 运行时分发）。
package appicon

// pngFromExe 非 Windows 平台空实现（exe 图标提取仅 Windows 支持）。
func pngFromExe(src string) []byte {
	return nil
}
