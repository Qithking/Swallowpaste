//go:build !darwin

// Package appicon 的非 macOS 平台占位：apps.go 的 darwin 分支在编译期需要 appsFromDirs/appDirs 符号存在；本平台不会走到该分支。
package appicon

// appDirs 非 macOS 平台空实现（已安装应用目录扫描仅 macOS 支持）。
func appDirs() []string { return nil }

// appsFromDirs 非 macOS 平台空实现（忽略应用选择对话框在本平台显示空列表）。
func appsFromDirs(dirs []string) []AppEntry { return nil }
