//go:build windows

// Package updater 的 Windows 平台安装器：运行 NSIS setup.exe 静默安装。
package updater

import (
	"fmt"
	"os/exec"
)

// winInstaller Windows 安装器。
type winInstaller struct{}

// NewInstaller 创建当前平台的安装器。
func NewInstaller() Installer {
	return &winInstaller{}
}

// Install 启动 NSIS 安装器（/S 静默模式）。
func (winInstaller) Install(setupPath string) error {
	// 不等待安装器完成：启动即返回，Go 侧随后清理临时文件并正常退出（quitCleanup）；
	// NSIS 装完自启新版本（脚本 IfSilent Exec）。此时清理临时安装包因文件被运行中的
	// 安装器锁定会失败，残留于 %TEMP%（CleanupTemp 吞错，不影响流程）。
	// 若旧进程退出输给竞态，脚本 .onInit 的 taskkill /F 强杀兜底，安装文件不会被占用。
	cmd := exec.Command(setupPath, "/S")
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 NSIS 安装器失败: %w", err)
	}
	return nil
}

// winRestarter Windows 重启器。
type winRestarter struct{}

// NewRestarter 创建当前平台的重启器。
func NewRestarter() Restarter {
	return &winRestarter{}
}

// Restart 新版本的启动由 NSIS 静默安装完成后的自启负责（此处 no-op）：
// 本方法执行时安装器尚未替换完 exe，Go 侧启动只会拉起旧版本或启动失败。
func (winRestarter) Restart() error {
	return nil
}
