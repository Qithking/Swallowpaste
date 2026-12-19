//go:build darwin

// Package updater 的 macOS 平台安装器：dmg 挂载→替换 /Applications→重启。
package updater

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// macInstaller macOS 安装器。
type macInstaller struct{}

// NewInstaller 创建当前平台的安装器。
func NewInstaller() Installer {
	return &macInstaller{}
}

// installTimeout 安装操作总超时（挂载+复制+替换），防止子进程挂起导致「正在安装…」永久卡住。
const installTimeout = 5 * time.Minute

// Install 挂载 dmg → ditto 复制到临时路径 → 备份旧应用后原子替换 /Applications/Swallowpaste.app（失败回滚）→ 卸载。
// 总超时防子进程挂起；不先 quit 自己（r97）：quit 异步可能中途死亡中断安装，macOS 允许替换运行中 bundle，新版本由 Restart 接力启动。
func (macInstaller) Install(dmgPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()

	// 挂载 dmg。不能用 -quiet：吞掉 stdout 导致无法解析挂载点（r81）
	out, err := exec.CommandContext(ctx, "hdiutil", "attach", dmgPath, "-nobrowse").Output()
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

	// 先复制到临时路径，成功后再原子替换（失败时旧应用不受影响）
	tmpDst := appDst + ".updating"
	_ = os.RemoveAll(tmpDst) // 清理上次可能残留的临时目录
	if err := exec.CommandContext(ctx, "ditto", appSrc, tmpDst).Run(); err != nil {
		_ = os.RemoveAll(tmpDst)
		return fmt.Errorf("ditto 复制失败: %w", err)
	}
	// 原子替换：先备份旧应用，再移入新应用，失败时回滚
	backup := appDst + ".backup"
	_ = os.RemoveAll(backup)
	if _, err := os.Stat(appDst); err == nil {
		if err := os.Rename(appDst, backup); err != nil {
			_ = os.RemoveAll(tmpDst)
			return fmt.Errorf("备份旧应用失败: %w", err)
		}
	}
	if err := os.Rename(tmpDst, appDst); err != nil {
		// 回滚：恢复旧应用
		if _, err := os.Stat(backup); err == nil {
			_ = os.Rename(backup, appDst)
		}
		_ = os.RemoveAll(tmpDst)
		return fmt.Errorf("替换应用失败: %w", err)
	}
	// 替换成功，清理备份
	_ = os.RemoveAll(backup)
	return nil
}

// parseMountPoint 从 hdiutil attach 的 stdout 解析挂载点。输出为 tab 分列的多行，取含 /Volumes/ 的行中最后一个 tab 字段（挂载点）。
func parseMountPoint(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "/Volumes/"); i >= 0 {
			// 按 tab 分列，取最后一个字段（挂载点路径）
			fields := strings.Split(line, "\t")
			for j := len(fields) - 1; j >= 0; j-- {
				f := strings.TrimSpace(fields[j])
				if strings.HasPrefix(f, "/Volumes/") {
					return f
				}
			}
			// 无 tab 分列时回退到 /Volumes/ 起始到行尾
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

// restartWaitSteps 重启等待轮询次数：0.3s 间隔 × 该次数为等待旧进程消失的上限（可测试覆盖调整）。
var restartWaitSteps = 30

// restartCmd 构造重启接力命令串：等待旧进程完全退出后再启动新实例。
// 独立 sh 进程在当前进程退出后仍存活，负责接力启动。
func restartCmd() string {
	// 同 bundle id 进程存活期间 open -a 只会激活现有实例而不启动新的（r97 无法重启根因）：
	// 先等 Swallowpaste.app 的进程消失（0.3s 轮询，上限 restartWaitSteps 兜底防卡死），再 open。
	// Mac[O]S 字符类防 pgrep 匹配接力 sh 自身命令行（自匹配使轮询空转满 9 秒）。
	return fmt.Sprintf(`i=0; while pgrep -f "Swallowpaste.app/Contents/Mac[O]S" >/dev/null 2>&1 && [ $i -lt %d ]; do sleep 0.3; i=$((i+1)); done; open -a "Swallowpaste"`, restartWaitSteps)
}

// Restart 通过独立 sh 进程接力启动新版本：sh 立即返回，等待旧进程（即将退出）消失后
// 执行 open，保证 LaunchServices 看到的是「无运行实例」→ 启动全新进程。
func (macRestarter) Restart() error {
	if err := exec.Command("/bin/sh", "-c", restartCmd()).Start(); err != nil {
		log.Printf("重启接力进程启动失败，用户需手动重开应用: %v", err)
		return err
	}
	return nil
}
