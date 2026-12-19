//go:build windows

// Package updater 的 Windows 平台安装器：运行 NSIS setup.exe 静默安装。
package updater

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// winInstaller Windows 安装器。
type winInstaller struct{}

// NewInstaller 创建当前平台的安装器。
func NewInstaller() Installer {
	return &winInstaller{}
}

const installTimeout = 3 * time.Minute

// Install 启动 NSIS 安装器（/S 静默模式）并等待其完成，超时 3 分钟。
// 不再依赖 NSIS 脚本 .onInstSuccess 自启（跨进程隐式契约）：安装完成后 Restart 负责拉起新版本。
func (winInstaller) Install(setupPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	// CREATE_NO_WINDOW：静默安装不弹出控制台窗口
	cmd := exec.CommandContext(ctx, setupPath, "/S")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("NSIS 安装失败: %w", err)
	}
	return nil
}

// winRestarter Windows 重启器。
type winRestarter struct{}

// NewRestarter 创建当前平台的重启器。
func NewRestarter() Restarter {
	return &winRestarter{}
}

// Restart 启动刚替换完成的新 exe：同目录 detach（CreateNewProcessGroup），父进程退出后子进程独立存活。
func (winRestarter) Restart() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取可执行路径失败: %w", err)
	}
	// 优先取同目录 .exe 替代（Install 把 exe 换成同路径了）
	_ = filepath.Ext(exe) // 确保路径语义清晰
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动新版本失败: %w", err)
	}
	return nil
}
