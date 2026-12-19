//go:build darwin

// Package updater 的 macOS 平台安装器：dmg 挂载→替换当前运行中的 .app bundle→重启。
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
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

// macInstaller macOS 安装器。
type macInstaller struct{}

// NewInstaller 创建当前平台的安装器。
func NewInstaller() Installer {
	return &macInstaller{}
}

// installTimeout 安装操作总超时（挂载+复制+替换），防止子进程挂起导致「正在安装…」永久卡住。
const installTimeout = 5 * time.Minute

// Install 挂载 dmg → ditto 复制到临时路径 → 备份旧应用后原子替换运行中的 .app bundle → 卸载。
// 运行时取 NSBundle mainBundle.bundlePath 替代硬编码 /Applications，支持 ~/Applications 等自定义位置。
// go test 环境 bundlePath 为空（测试二进制非 .app），回退 "/Applications/Swallowpaste.app"。
// 总超时防子进程挂起；不先 quit 自己（r97）：quit 异步可能中途死亡中断安装，macOS 允许替换运行中 bundle，新版本由 Restart 接力启动。
func (macInstaller) Install(dmgPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()

	// 运行时取当前 bundle 路径，兜底到默认位置
	appDst := bundlePath()
	if appDst == "" {
		appDst = "/Applications/Swallowpaste.app"
	}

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
			// 无 tab 分列（或含 /Volumes/ 的字段不以它开头）时回退：
			// 取 /Volumes/ 起始到该 tab 字段末尾，避免把后续字段拼进挂载点路径
			rest := line[i:]
			if j := strings.IndexByte(rest, '\t'); j >= 0 {
				rest = rest[:j]
			}
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// bundlePath 返回当前运行中的 .app bundle 路径（如 "/Applications/Swallowpaste.app"）。
// 走 purego + NSBundle mainBundle，零 cgo 依赖。
// go test 环境下 bundlePath 为测试二进制（非 .app 后缀），此时回退默认值。
func bundlePath() string {
	classBundle := objc.ID(objc.GetClass("NSBundle"))
	if classBundle == 0 {
		return ""
	}
	mainBundle := classBundle.Send(sel("mainBundle"))
	nsPath := mainBundle.Send(sel("bundlePath"))
	if nsPath == 0 {
		return ""
	}
	path := nsString(nsPath)
	if filepath.Ext(path) != ".app" {
		return "" // 非 .app bundle（如 go test 二进制），回退调用方默认值
	}
	return path
}

// sel 构造 Objective-C selector，供 purego 发送消息。
func sel(name string) objc.SEL { return objc.RegisterName(name) }

// nsString 将 NSString（objc.ID）转为 Go 字符串：UTF8String 是 malloc 堆上的 C 串，
// 用 unsafe.Slice 一次性映射读取前 4096 字节找空终止，避免循环内 uintptr→unsafe.Pointer 转换。
func nsString(ns objc.ID) string {
	ptr := ns.Send(sel("UTF8String"))
	if ptr == 0 {
		return ""
	}
	// NSString 路径不会超过 4096 字节；超出则返回空由调用方兜底
	slice := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), 4096)
	for i, b := range slice {
		if b == 0 {
			return string(slice[:i])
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
	bundle := bundlePath()
	if bundle == "" {
		bundle = "/Applications/Swallowpaste.app"
	}
	// pgrep 匹配进程命令行中的 bundle/Contents/MacOS，Mac[O]S 字符类防匹配接力 sh 自身命令行
	pgrepPattern := filepath.Join(bundle, "Contents", "Mac[O]S")
	// 用绝对路径 open 替代 open -a：精确启动刚替换的 bundle，不受 LS 名字查找漂移影响
	return fmt.Sprintf(`i=0; while pgrep -f "%s" >/dev/null 2>&1 && [ $i -lt %d ]; do sleep 0.3; i=$((i+1)); done; open "%s"`,
		pgrepPattern, restartWaitSteps, bundle)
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
