//go:build darwin

// macOS 实现：osascript 系统事件发送 ⌘V，需要用户授予辅助功能权限。
package paste

import (
	"os/exec"
	"time"
)

// Available 报告当前进程是否已获得辅助功能权限（空键入探测，真实走辅助功能权限检查且无副作用；get name 类命令走的是自动化权限，与辅助功能独立不能作为判据）。
func Available() bool {
	// 用极短超时探测，避免未授权时弹窗卡顿
	cmd := exec.Command("osascript", "-e", `tell application "System Events" to keystroke ""`)
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()
	select {
	case err := <-done:
		return err == nil
	case <-time.After(2 * time.Second):
		cmd.Process.Kill()
		return false
	}
}

// Paste 向当前前台应用发送 ⌘V；调用前需确保目标内容已写入系统剪贴板。
func Paste() error {
	return exec.Command("osascript", "-e", `tell application "System Events" to keystroke "v" using command down`).Run()
}

// EnsureAccessibility 检测辅助功能权限，未授权时打开系统设置的辅助功能面板引导授权（零 cgo 无法弹系统授权框，直达面板为标准做法）。
func EnsureAccessibility() error {
	if Available() {
		return nil
	}
	return exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility").Start()
}
