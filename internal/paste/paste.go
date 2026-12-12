// Package paste 把内容粘贴到之前聚焦的应用。
// macOS 上通过 osascript 发送 ⌘V 实现，需要用户授予辅助功能权限
// （系统设置 → 隐私与安全性 → 辅助功能）。
//
// 本文件职责：自动粘贴（settings.PasteAutomatically 开启时，复制动作
// 后调用）与权限探测。两个函数均为 osascript 系统事件调用。
// 内容清单：
//   - Available：辅助功能权限探测——osascript 执行无害系统事件查询，
//     2 秒超时兜底（未授权时避免卡顿），失败即未授权（偏好设置页据此
//     提示用户授权）
//   - Paste：向当前前台应用发送 ⌘V 键击；调用前需确保目标内容已写入
//     系统剪贴板（写回由 ui 侧 WriteClipboardItems 完成）
package paste

import (
	"os/exec"
	"time"
)

// Available 报告当前进程是否已获得辅助功能权限。
// 用 osascript 尝试一个无害的系统事件探测：失败即未授权。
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

// Paste 向当前前台应用发送 ⌘V，把系统剪贴板内容粘贴进去。
// 调用前需确保目标内容已写入系统剪贴板。
func Paste() error {
	return exec.Command("osascript", "-e", `tell application "System Events" to keystroke "v" using command down`).Run()
}
