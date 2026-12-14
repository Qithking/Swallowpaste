//go:build linux

// Package updater 的 Linux 平台安装器：解压 zip 替换二进制。
package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// linuxInstaller Linux 安装器。
type linuxInstaller struct{}

// NewInstaller 创建当前平台的安装器。
func NewInstaller() Installer {
	return &linuxInstaller{}
}

// Install 解压 zip → 替换二进制文件。
func (linuxInstaller) Install(zipPath string) error {
	// 解压到临时目录
	tmpDir := filepath.Join(os.TempDir(), "swallowpaste-update")
	if err := os.MkdirAll(tmpDir, 0755); err != nil {
		return fmt.Errorf("创建临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if err := exec.Command("unzip", "-o", zipPath, "-d", tmpDir).Run(); err != nil {
		return fmt.Errorf("解压失败: %w", err)
	}

	// 查找解压后的可执行文件
	matches, _ := filepath.Glob(filepath.Join(tmpDir, "swallowpaste-*", "swallowpaste"))
	if len(matches) == 0 {
		matches, _ = filepath.Glob(filepath.Join(tmpDir, "**", "swallowpaste"))
	}
	if len(matches) == 0 {
		return fmt.Errorf("解压后未找到 swallowpaste 可执行文件")
	}

	// 获取当前可执行文件路径
	currentExe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取当前路径失败: %w", err)
	}

	// 替换
	if err := os.Rename(matches[0], currentExe+".new"); err != nil {
		return fmt.Errorf("移动新文件失败: %w", err)
	}
	if err := os.Rename(currentExe+".new", currentExe); err != nil {
		return fmt.Errorf("替换可执行文件失败: %w", err)
	}
	_ = os.Chmod(currentExe, 0755)
	return nil
}

// linuxRestarter Linux 重启器。
type linuxRestarter struct{}

// NewRestarter 创建当前平台的重启器。
func NewRestarter() Restarter {
	return &linuxRestarter{}
}

// Restart 启动新版本并退出当前进程。
func (linuxRestarter) Restart() error {
	exe, _ := os.Executable()
	_ = exec.Command(exe).Start()
	return nil
}
