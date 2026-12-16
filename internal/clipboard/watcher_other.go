//go:build !windows && !linux

// 非 Windows/Linux 平台无事件驱动监听（文档第 12 项）：返回 nil 回退纯轮询；
// macOS 的 NSPasteboard changeCount 已是轻量内存读取（业界标准做法，无原生变更通知）。
package clipboard

// newPlatformWatcher 在 macOS 等平台返回 nil（回退轮询）。
func newPlatformWatcher() clipboardWatcher {
	return nil
}
