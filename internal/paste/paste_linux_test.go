//go:build linux

package paste

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fakeBinDir 生成只含指定可执行 fake 脚本的临时 PATH 目录。
func fakeBinDir(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("写入 fake 工具失败: %v", err)
	}
	return dir
}

func TestHasPasteTool(t *testing.T) {
	t.Setenv("PATH", "")
	if hasPasteTool() {
		t.Fatal("空 PATH 不应找到工具")
	}
	t.Setenv("PATH", fakeBinDir(t, "xdotool"))
	if !hasPasteTool() {
		t.Fatal("xdotool 存在时应返回 true")
	}
	t.Setenv("PATH", fakeBinDir(t, "ydotool"))
	if !hasPasteTool() {
		t.Fatal("ydotool 存在时应返回 true")
	}
}

func TestAvailable(t *testing.T) {
	t.Setenv("PATH", "")
	if Available() {
		t.Fatal("无工具时 Available 应为 false")
	}
	t.Setenv("PATH", fakeBinDir(t, "xdotool"))
	if !Available() {
		t.Fatal("有工具时 Available 应为 true")
	}
}

func TestEnsureAccessibility(t *testing.T) {
	t.Setenv("PATH", "")
	if err := EnsureAccessibility(); !errors.Is(err, errNoTool) {
		t.Fatalf("无工具应返回 errNoTool, got %v", err)
	}
	t.Setenv("PATH", fakeBinDir(t, "xdotool"))
	if err := EnsureAccessibility(); err != nil {
		t.Fatalf("有工具应返回 nil, got %v", err)
	}
}

func TestPasteDispatchesToAvailableTool(t *testing.T) {
	// xdotool 分支：fake 脚本 exit 0，验证命令拼装路径真实可执行
	t.Setenv("PATH", fakeBinDir(t, "xdotool"))
	if err := Paste(); err != nil {
		t.Fatalf("xdotool 分支应成功, got %v", err)
	}
	// ydotool 回退分支
	t.Setenv("PATH", fakeBinDir(t, "ydotool"))
	if err := Paste(); err != nil {
		t.Fatalf("ydotool 分支应成功, got %v", err)
	}
	// 两者皆无
	t.Setenv("PATH", "")
	if err := Paste(); !errors.Is(err, errNoTool) {
		t.Fatalf("无工具应返回 errNoTool, got %v", err)
	}
}
