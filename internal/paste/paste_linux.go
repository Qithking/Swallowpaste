//go:build linux

// Linux 实现：优先 xdotool（X11），回退 ydotool（Wayland）；两者均缺失时不可用。
package paste

import (
	"errors"
	"os/exec"
)

// errNoTool 未找到任何模拟按键工具。
var errNoTool = errors.New("未找到 xdotool 或 ydotool，无法自动粘贴")

// hasPasteTool 检查 xdotool 或 ydotool 是否已安装。
func hasPasteTool() bool {
	if _, err := exec.LookPath("xdotool"); err == nil {
		return true
	}
	if _, err := exec.LookPath("ydotool"); err == nil {
		return true
	}
	return false
}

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

// EnsureAccessibility Linux 依赖工具存在而非系统权限；工具缺失时返回安装引导错误。
func EnsureAccessibility() error {
	if !hasPasteTool() {
		return errNoTool
	}
	return nil
}

// Available 检查 xdotool 或 ydotool 是否已安装，反映自动粘贴是否实际可用。
func Available() bool { return hasPasteTool() }
