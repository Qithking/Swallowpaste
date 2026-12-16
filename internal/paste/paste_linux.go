//go:build linux

// Linux 实现：优先 xdotool（X11），回退 ydotool（Wayland）；两者均缺失时不可用。
package paste

import (
	"errors"
	"os/exec"
)

// errNoTool 未找到任何模拟按键工具。
var errNoTool = errors.New("未找到 xdotool 或 ydotool，无法自动粘贴")

// Paste 向当前前台应用发送 Ctrl+V；调用前需确保目标内容已写入系统剪贴板。
func Paste() error {
	if _, err := exec.LookPath("xdotool"); err == nil {
		// --clearmodifiers 清除物理按键干扰，避免宿主修饰键混入
		return exec.Command("xdotool", "key", "--clearmodifiers", "ctrl+v").Run()
	}
	if _, err := exec.LookPath("ydotool"); err == nil {
		// ydotool 原生键码：Ctrl=29、V=47（键位:1 按下 /:0 抬起）
		return exec.Command("ydotool", "key", "29:1", "47:1", "47:0", "29:0").Run()
	}
	return errNoTool
}

// EnsureAccessibility Linux 依赖工具存在而非系统权限，空操作。
func EnsureAccessibility() error { return nil }

// Available Linux 无需辅助功能授权，恒可用（不反映 xdotool/ydotool 是否安装：工具缺失时粘贴返回 errNoTool 且无引导，属已知局限）。
func Available() bool { return true }
