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
// 不先 quit 自己（r97）：quit 是异步的，进程可能在 rm/ditto 中途死亡导致安装中断；
// macOS 允许替换运行中应用的 bundle（运行中二进制已映射内存，unlink/重写不影响当前进程），
// 新版本由 Restart 在本进程完全退出后启动。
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

	// 替换（运行中可直接替换，无需先退出自己）
	if err := exec.Command("rm", "-rf", appDst).Run(); err != nil {
		return fmt.Errorf("删除旧应用失败: %w", err)
	}
	if err := exec.Command("ditto", appSrc, appDst).Run(); err != nil {
		return fmt.Errorf("ditto 复制失败: %w", err)
	}
	return nil
}

// parseMountPoint 从 hdiutil attach 的 stdout 解析挂载点。输出为 tab 分列的多行，取含 /Volumes/ 的行中 "/Volumes/" 起始到行尾的部分。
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

// restartCmd 构造重启接力命令串：等待旧进程完全退出后再启动新实例。
// 独立 sh 进程在当前进程退出后仍存活，负责接力启动。
func restartCmd() string {
	// 同 bundle id 进程存活期间 open -a 只会激活现有实例而不启动新的（r97 无法重启根因）：
	// 先等 Swallowpaste.app 的进程消失（0.3s 轮询，最长 9s 兜底防卡死），再 open。
	return `i=0; while pgrep -f "Swallowpaste.app/Contents/MacOS" >/dev/null 2>&1 && [ $i -lt 30 ]; do sleep 0.3; i=$((i+1)); done; open -a "Swallowpaste"`
}

// Restart 通过独立 sh 进程接力启动新版本：sh 立即返回，等待旧进程（即将退出）消失后
// 执行 open，保证 LaunchServices 看到的是「无运行实例」→ 启动全新进程。
func (macRestarter) Restart() error {
	return exec.Command("/bin/sh", "-c", restartCmd()).Start()
}
