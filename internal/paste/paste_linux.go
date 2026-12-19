//go:build linux

// Linux 实现：优先 xdotool（X11），回退 ydotool（Wayland）；两者均缺失时不可用。
package paste

import (
	"context"
	"errors"
	"os/exec"
	"time"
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
// 3 秒超时防 xdotool/ydotool 阻塞主循环。
func Paste() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := exec.LookPath("xdotool"); err == nil {
		return exec.CommandContext(ctx, "xdotool", "key", "--clearmodifiers", "ctrl+v").Run()
	}
	if _, err := exec.LookPath("ydotool"); err == nil {
		return exec.CommandContext(ctx, "ydotool", "key", "29:1", "47:1", "47:0", "29:0").Run()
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
