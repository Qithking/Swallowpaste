//go:build !darwin

// Package appicon 的非 macOS 平台占位：apps.go 的 darwin 分支在编译期需要 appsFromDirs/appDirs 符号存在；本平台不会走到该分支。
package appicon

func appDirs() []string { return nil }

func appsFromDirs(dirs []string) []AppEntry { return nil }
