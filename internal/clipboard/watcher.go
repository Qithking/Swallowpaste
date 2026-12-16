// Package clipboard 的剪贴板变化监听器接口（文档第 12 项：事件驱动监听）。
// Windows 走原生消息监听、Linux 走 Wayland data-control / X11 XFixes，均事件独占（成功后停轮询）；
// 不支持或初始化失败的平台回退纯轮询。
package clipboard

import (
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// clipboardWatcher 监听系统剪贴板变化，变化时调用 onChange（在引擎 goroutine 执行）。
type clipboardWatcher interface {
	// Start 同步初始化并启动监听；onChange 在检测到剪贴板变化时调用（经 cx.Post 到引擎 goroutine）。
	// 返回 error 表示初始化失败，StartPoller 回退纯轮询。
	Start(cx *core.Scope, onChange func()) error
	// Stop 停止监听并释放资源（幂等）。
	Stop()
}

// fireOnChange 在锁保护下快照并调用回调，Windows/Linux watcher 共用。
func fireOnChange(mu *sync.Mutex, cb *func()) {
	mu.Lock()
	f := *cb
	mu.Unlock()
	if f != nil {
		f()
	}
}

// watcherHook 测试注入点：非 nil 时 newClipboardWatcher 返回其结果。
var watcherHook func() clipboardWatcher

// newClipboardWatcher 创建平台特定的剪贴板监听器；不支持的平台返回 nil。
func newClipboardWatcher() clipboardWatcher {
	if watcherHook != nil {
		return watcherHook()
	}
	return newPlatformWatcher()
}
