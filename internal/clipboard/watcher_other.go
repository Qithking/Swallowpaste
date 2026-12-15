//go:build !windows

// 非 Windows 平台无事件驱动剪贴板监听（文档第 12 项）：
// 返回 nil watcher，StartPoller 回退纯轮询。
// macOS 的 NSPasteboard changeCount 已是轻量内存读取；Linux 的 GDK 信号不通过 nsgo 暴露。
package clipboard

// newPlatformWatcher 在非 Windows 平台返回 nil（回退轮询）。
func newPlatformWatcher() clipboardWatcher {
	return nil
}
