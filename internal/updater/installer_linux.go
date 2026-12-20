//go:build linux

// Package updater 的 Linux 平台安装器：解压 zip → 替换二进制文件。
package updater

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// linuxInstaller Linux 安装器。
type linuxInstaller struct{}

// NewInstaller 创建当前平台的安装器。
func NewInstaller() Installer {
	return &linuxInstaller{}
}

// Install 解压 zip → 替换二进制文件。
// 跨文件系统（/tmp → 安装目录）os.Rename 触发 EXDEV 时用 copy 替代；
// symlink 解析真实路径再替换，避免把链接本身变成普通文件。
func (linuxInstaller) Install(zipPath string) error {
	// 解压到临时目录
	tmpDir := filepath.Join(os.TempDir(), "swallowpaste-update")
	if err := os.MkdirAll(tmpDir, 0755); err != nil {
		return fmt.Errorf("创建临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if err := unzipTo(zipPath, tmpDir); err != nil {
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

	// 获取当前可执行文件路径，解析 symlink 后取真实目标
	currentExe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取当前路径失败: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(currentExe); err == nil {
		currentExe = resolved
	}

	// 同目录 copy 到 .new（避免跨 EXDEV）→ 同目录 rename 覆盖
	tmpDst := currentExe + ".new"
	if err := copyFile(matches[0], tmpDst); err != nil {
		_ = os.Remove(tmpDst)
		return fmt.Errorf("复制新文件失败: %w", err)
	}
	if err := os.Chmod(tmpDst, 0755); err != nil {
		// chmod 失败（FUSE/NTFS）仅 warning
		fmt.Fprintf(os.Stderr, "swallowpaste: chmod %s 失败: %v\n", tmpDst, err)
	}
	if err := os.Rename(tmpDst, currentExe); err != nil {
		return fmt.Errorf("替换可执行文件失败: %w", err)
	}
	return nil
}

// unzipTo 解压 zip 到 dstDir：优先外部 unzip（快），缺失时回退 Go archive/zip。
func unzipTo(zipPath, dstDir string) error {
	if _, err := exec.LookPath("unzip"); err == nil {
		return exec.Command("unzip", "-o", zipPath, "-d", dstDir).Run()
	}
	return goUnzip(zipPath, dstDir)
}

// goUnzip 纯 Go zip 解压，规避外部依赖；条目必须 IsLocal 且拒绝绝对路径/.. 跳出目标目录（zip-slip 纵深防御）。
func goUnzip(zipPath, dstDir string) error {
	f, err := os.Open(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return err
	}
	for _, zf := range zr.File {
		name := zf.Name
		if name == "" || name[0] == '/' || filepath.IsAbs(name) {
			continue
		}
		out := filepath.Join(dstDir, name)
		if !filepath.IsLocal(out) {
			continue
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(out, zf.Mode()); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
			return err
		}
		src, err := zf.Open()
		if err != nil {
			return err
		}
		dst, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, zf.Mode())
		if err != nil {
			src.Close()
			return err
		}
		if _, err := io.Copy(dst, src); err != nil {
			src.Close()
			dst.Close()
			return err
		}
		src.Close()
		dst.Close()
	}
	return nil
}

// copyFile 流式复制文件（规避 os.Rename EXDEV）。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// linuxRestarter Linux 重启器。
type linuxRestarter struct{}

// NewRestarter 创建当前平台的重启器。
func NewRestarter() Restarter {
	return &linuxRestarter{}
}

// Restart 启动新版本：解析当前可执行路径 + detach 脱离会话，防止 session manager 连带终止。
func (linuxRestarter) Restart() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取可执行路径失败: %w", err)
	}
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // 脱离会话组
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动新版本失败: %w", err)
	}
	return nil
}
