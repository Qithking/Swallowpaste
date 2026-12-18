//go:build darwin

// macOS 实现：osascript 系统事件发送 ⌘V，需要用户授予辅助功能权限。
package paste

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>

// axIsTrusted 进程内查询辅助功能授权（prompt=false 不弹授权框，零子进程；P3-4.5）
static bool axIsTrusted(void) {
	CFStringRef key = kAXTrustedCheckOptionPrompt;
	CFDictionaryRef opts = CFDictionaryCreate(kCFAllocatorDefault,
		(const void **)&key, (const void **)&kCFBooleanFalse, 1,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	bool trusted = AXIsProcessTrustedWithOptions(opts);
	CFRelease(opts);
	return trusted;
}
*/
import "C"

import "os/exec"

// Available 报告当前进程是否已获得辅助功能权限（AXIsProcessTrustedWithOptions 进程内查询，无副作用；
// get name 类命令走的是自动化权限，与辅助功能独立不能作为判据）。
func Available() bool {
	return bool(C.axIsTrusted())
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
