//go:build darwin

// Package updater 的 macOS 平台安装器：dmg 挂载→替换 /Applications→重启。
package updater

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// macInstaller macOS 安装器。
type macInstaller struct{}

// NewInstaller 创建当前平台的安装器。
func NewInstaller() Installer {
	return &macInstaller{}
}

// Install 挂载 dmg → ditto 替换 /Applications/Swallowpaste.app → 卸载 dmg。
func (macInstaller) Install(dmgPath string) error {
	// 挂载 dmg（只读）
	out, err := exec.Command("hdiutil", "attach", dmgPath, "-nobrowse", "-quiet").Output()
	if err != nil {
		return fmt.Errorf("挂载 dmg 失败: %w", err)
	}
	mountPoint := strings.TrimSpace(string(out))
	// 最后一行是挂载点路径
	lines := strings.Split(mountPoint, "\n")
	if len(lines) > 0 {
		mountPoint = strings.TrimSpace(lines[len(lines)-1])
	}
	defer func() {
		_ = exec.Command("hdiutil", "detach", mountPoint, "-force", "-quiet").Run()
	}()

	// 在挂载点查找 .app
	entries, err := filepath.Glob(filepath.Join(mountPoint, "*.app"))
	if len(entries) == 0 || err != nil {
		return fmt.Errorf("dmg 内未找到 .app")
	}
	appSrc := entries[0]
	appDst := "/Applications/Swallowpaste.app"

	// 先关闭正在运行的实例
	_ = exec.Command("osascript", "-e", `tell application "Swallowpaste" to quit`).Run()
	// 替换
	if err := exec.Command("rm", "-rf", appDst).Run(); err != nil {
		return fmt.Errorf("删除旧应用失败: %w", err)
	}
	if err := exec.Command("ditto", appSrc, appDst).Run(); err != nil {
		return fmt.Errorf("ditto 复制失败: %w", err)
	}
	return nil
}

// macRestarter macOS 重启器。
type macRestarter struct{}

// NewRestarter 创建当前平台的重启器。
func NewRestarter() Restarter {
	return &macRestarter{}
}

// Restart 启动新版本并退出当前进程。
func (macRestarter) Restart() error {
	_ = exec.Command("open", "-a", "Swallowpaste").Start()
	return nil
}
