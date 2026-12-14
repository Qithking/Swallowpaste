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

// Install 运行 NSIS 安装器（/S 静默模式）。
func (winInstaller) Install(setupPath string) error {
	cmd := exec.Command(setupPath, "/S")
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

// Restart 启动新版本并退出当前进程。
func (winRestarter) Restart() error {
	// Windows: NSIS 安装器完成后，新版本在安装目录，启动它
	appPath := "swallowpaste.exe"
	_ = exec.Command("cmd", "/c", "start", "", appPath).Start()
	return nil
}
