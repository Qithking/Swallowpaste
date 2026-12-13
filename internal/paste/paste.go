// Package paste 把内容粘贴到之前聚焦的应用（osascript 系统事件发送 ⌘V），需要用户授予辅助功能权限（系统设置 → 隐私与安全性 → 辅助功能）。
// Available 探测权限（osascript 无害查询，2 秒超时兜底，失败即未授权，偏好设置页据此提示）；Paste 向前台应用发送 ⌘V，调用前需确保内容已写入系统剪贴板（写回由 ui 侧完成）。
package paste

import (
	"os/exec"
	"time"
)

// Available 报告当前进程是否已获得辅助功能权限（osascript 无害探测，失败即未授权）。
func Available() bool {
	// 用极短超时探测，避免未授权时弹窗卡顿
	cmd := exec.Command("osascript", "-e", `tell application "System Events" to get name of first process`)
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
