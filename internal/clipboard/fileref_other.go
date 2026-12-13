//go:build !darwin

package clipboard

import "errors"

// resolveFileReferencePath 仅在 macOS 上支持：其他平台无内核文件引用路径，按解析失败处理。
func resolveFileReferencePath(string) string { return "" }

// realPathViaFGetpath 仅 macOS 支持（fcntl F_GETPATH）：其他平台直接报错，resolveInodeAlias 回退原路径。
func realPathViaFGetpath(string) (string, error) { return "", errors.New("unsupported platform") }
