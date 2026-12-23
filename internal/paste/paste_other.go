//go:build !darwin && !windows && !linux

// 其它平台：不支持模拟粘贴按键。
package paste

func Available() bool { return false }

func Paste() error { return errUnsupportedPaste{} }

type errUnsupportedPaste struct{}

func (errUnsupportedPaste) Error() string { return "当前平台不支持自动粘贴" }

func EnsureAccessibility() error { return nil }
