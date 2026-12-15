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
	// 挂载 dmg。不能用 -quiet：它会吞掉 stdout，导致无法从输出解析挂载点（r81：
	// 之前 mountPoint 解析为空，Glob 在进程工作目录找 *.app，报「dmg 内未找到 .app」）
	out, err := exec.Command("hdiutil", "attach", dmgPath, "-nobrowse").Output()
	if err != nil {
		return fmt.Errorf("挂载 dmg 失败: %w", err)
	}
	mountPoint := parseMountPoint(string(out))
	if mountPoint == "" {
		return fmt.Errorf("无法确定 dmg 挂载点")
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

// parseMountPoint 从 hdiutil attach 的 stdout 解析挂载点。
// 输出为 tab 分列的多行（/dev/diskXsY<TAB>分区类型<TAB>/Volumes/卷名），分区表行挂载点列为空；
// 取含 /Volumes/ 的行中 "/Volumes/" 起始到行尾的部分（挂载点是最后一列，卷名含空格也兼容）。
func parseMountPoint(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "/Volumes/"); i >= 0 {
			return strings.TrimSpace(line[i:])
		}
	}
	return ""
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
