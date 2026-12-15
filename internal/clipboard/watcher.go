// Package clipboard 的剪贴板变化监听器接口（文档第 12 项：事件驱动监听）。
// 支持事件驱动的平台（Windows）用原生消息监听替代轮询；不支持的平台返回 nil，回退纯轮询。
package clipboard

import "github.com/nsgo-dev/nsgo/core"

// clipboardWatcher 监听系统剪贴板变化，变化时调用 onChange（在引擎 goroutine 执行）。
// nil watcher 表示平台不支持事件驱动，StartPoller 回退纯轮询。
type clipboardWatcher interface {
	// Start 启动监听；onChange 在检测到剪贴板变化时调用（已在引擎 goroutine）。
	Start(cx *core.Scope, onChange func())
	// Stop 停止监听并释放资源。
	Stop()
}

// newClipboardWatcher 创建平台特定的剪贴板监听器；不支持的平台返回 nil。
func newClipboardWatcher() clipboardWatcher {
	return newPlatformWatcher()
}
