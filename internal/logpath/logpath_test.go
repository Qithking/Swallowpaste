package logpath

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLogDirNonEmpty(t *testing.T) {
	dir := LogDir()
	if dir == "" {
		t.Fatal("LogDir 不应返回空串")
	}
	// LogDir 应返回绝对路径
	if !filepath.IsAbs(dir) {
		t.Fatalf("LogDir 应返回绝对路径，got %q", dir)
	}
}

func TestLogDirPlatformSpecific(t *testing.T) {
	dir := LogDir()
	switch runtime.GOOS {
	case "darwin":
		if filepath.Base(dir) != "swallowpaste" {
			t.Fatalf("macOS 日志目录应以 swallowpaste 结尾，got %q", dir)
		}
		// 应包含 Library/Logs
		if !containsPart(dir, "Library") || !containsPart(dir, "Logs") {
			t.Fatalf("macOS 日志目录应包含 Library/Logs，got %q", dir)
		}
	case "windows":
		if filepath.Base(dir) != "logs" {
			t.Fatalf("Windows 日志目录应以 logs 结尾，got %q", dir)
		}
	default:
		// Linux: 以 swallowpaste 结尾
		if filepath.Base(dir) != "swallowpaste" {
			t.Fatalf("Linux 日志目录应以 swallowpaste 结尾，got %q", dir)
		}
	}
}

func TestLogDirXDGStateHome(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("XDG_STATE_HOME 仅适用于 Linux")
	}
	orig := os.Getenv("XDG_STATE_HOME")
	defer os.Setenv("XDG_STATE_HOME", orig)

	os.Setenv("XDG_STATE_HOME", "/tmp/custom-xdg")
	dir := LogDir()
	if dir != "/tmp/custom-xdg/swallowpaste" {
		t.Fatalf("XDG_STATE_HOME 优先时应使用该路径，got %q", dir)
	}
}

func TestLogDirDarwinHomeFallback(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅 macOS")
	}
	dir := LogDir()
	home, _ := os.UserHomeDir()
	expected := filepath.Join(home, "Library", "Logs", "swallowpaste")
	if dir != expected {
		t.Fatalf("macOS 日志目录 = %q, want %q", dir, expected)
	}
}

// containsPart 检查路径中是否包含指定的路径分量。
func containsPart(path, part string) bool {
	for _, s := range splitPath(path) {
		if s == part {
			return true
		}
	}
	return false
}

func splitPath(path string) []string {
	var parts []string
	for path != "" && path != string(filepath.Separator) {
		base := filepath.Base(path)
		parts = append([]string{base}, parts...)
		dir := filepath.Dir(path)
		if dir == path {
			break
		}
		path = dir
	}
	return parts
}
