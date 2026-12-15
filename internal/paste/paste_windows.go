//go:build windows

// Windows 实现：user32 keybd_event 模拟 Ctrl+V（零 cgo，无需特殊权限）；调用前需确保内容已写入系统剪贴板。
package paste

import "syscall"

var user32 = syscall.NewLazyDLL("user32.dll")

var procKeybdEvent = user32.NewProc("keybd_event")

// keybd_event 参数：VK_LCONTROL=0xA2、VK_V=0x56、KEYEVENTF_KEYUP=0x0002。
const (
	vkLControl     = 0xA2
	vkV            = 0x56
	keyeventfKeyUp = 0x0002
)

// Available 报告自动粘贴是否可用（keybd_event 无需权限，恒可用）。
func Available() bool { return true }

// Paste 向当前前台应用发送 Ctrl+V；调用前需确保目标内容已写入系统剪贴板。
func Paste() error {
	// Ctrl 按下 → V 按下 → V 抬起 → Ctrl 抬起（错误码忽略：无前台窗口时粘贴自然落空）
	_, _, _ = procKeybdEvent.Call(vkLControl, 0, 0, 0)
	_, _, _ = procKeybdEvent.Call(vkV, 0, 0, 0)
	_, _, _ = procKeybdEvent.Call(vkV, 0, keyeventfKeyUp, 0)
	_, _, _ = procKeybdEvent.Call(vkLControl, 0, keyeventfKeyUp, 0)
	return nil
}

// EnsureAccessibility Windows 无需辅助权限，空操作。
func EnsureAccessibility() error { return nil }
