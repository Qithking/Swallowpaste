//go:build darwin

// macOS 实现：osascript 系统事件发送 ⌘V，需要用户授予辅助功能权限。
// nsgo 桌面构建强制 CGO_ENABLED=0，原生调用必须走 purego。
package paste

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var ax struct {
	once sync.Once
	ok   bool
	ask  func(options objc.ID) bool // AXIsProcessTrustedWithOptions
}

func loadAX() bool {
	ax.once.Do(func() {
		lib, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		p, err := purego.Dlsym(lib, "AXIsProcessTrustedWithOptions")
		if err != nil {
			return
		}
		purego.RegisterFunc(&ax.ask, p)
		ax.ok = true
	})
	return ax.ok
}

func sel(name string) objc.SEL  { return objc.RegisterName(name) }
func class(n string) objc.ID    { return objc.ID(objc.GetClass(n)) }

// axOptions 构造 {AXTrustedCheckOptionPrompt: false}，prompt=false 零弹窗查询。
func axOptions() objc.ID {
	b := append([]byte("AXTrustedCheckOptionPrompt"), 0)
	key := class("NSString").Send(sel("alloc")).Send(sel("initWithUTF8String:"), &b[0])
	defer key.Send(sel("release"))
	no := class("NSNumber").Send(sel("numberWithBool:"), false)
	return class("NSDictionary").Send(sel("dictionaryWithObject:forKey:"), no, key)
}

// Available 报告当前进程是否已获得辅助功能权限（AXIsProcessTrustedWithOptions 进程内查询，无副作用；
// get name 类命令走的是自动化权限，与辅助功能独立不能作为判据）。
func Available() bool {
	if !loadAX() {
		return false
	}
	return ax.ask(axOptions())
}

// Paste 向当前前台应用发送 ⌘V；调用前需确保目标内容已写入系统剪贴板。
// 3 秒超时防 osascript 因目标应用无响应/自动化授权弹窗阻塞主循环。
func Paste() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "osascript", "-e", `tell application "System Events" to keystroke "v" using command down`).Run()
}

// EnsureAccessibility 检测辅助功能权限，未授权时打开系统设置的辅助功能面板引导授权（零 cgo 无法弹系统授权框，直达面板为标准做法）。
func EnsureAccessibility() error {
	if Available() {
		return nil
	}
	return exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility").Start()
}
