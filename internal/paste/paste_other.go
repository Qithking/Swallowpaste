//go:build !darwin && !windows && !linux

// 其它平台：不支持模拟粘贴按键。
package paste

// Available 恒为不可用。
func Available() bool { return false }

// Paste 恒返回不支持错误。
func Paste() error { return errUnsupportedPaste{} }

type errUnsupportedPaste struct{}

func (errUnsupportedPaste) Error() string { return "当前平台不支持自动粘贴" }

// EnsureAccessibility 平台不支持自动粘贴，空操作。
func EnsureAccessibility() error { return nil }
