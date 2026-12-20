package logpath

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// 通过可注入的 logDir(goos) 覆盖三个平台的全部分支，
// 使 Windows/Linux 分支在 macOS 宿主机上同样可测。

func TestLogDirDelegatesCurrentPlatform(t *testing.T) {
	if got, want := LogDir(), logDir(runtime.GOOS); got != want {
		t.Fatalf("LogDir() = %q, 应等于 logDir(%q) = %q", got, runtime.GOOS, want)
	}
}

func TestLogDirDarwinHomeUndefined(t *testing.T) {
	// 测试 darwin 分支在 HOME 未定义时返回空串。
	// 注意：os.UserHomeDir() 在 Windows 上不读取 HOME 环境变量，
	// 因此本测试仅在 Unix 类平台（macOS/Linux）上有意义；在 Windows 上跳过。
	if runtime.GOOS == "windows" {
		t.Skip("os.UserHomeDir() 在 Windows 上不读取 HOME，跳过")
	}
	t.Setenv("HOME", "")
	if got := logDir("darwin"); got != "" {
		t.Fatalf("HOME 未定义时 darwin 分支应返回空串，got %q", got)
	}
}

func TestLogDirWindowsLocalAppData(t *testing.T) {
	t.Setenv("LOCALAPPDATA", `C:\Users\tester\AppData\Local`)
	got := logDir("windows")
	want := filepath.Join(`C:\Users\tester\AppData\Local`, "swallowpaste", "logs")
	if got != want {
		t.Fatalf("windows LOCALAPPDATA 分支 = %q, want %q", got, want)
	}
}

func TestLogDirWindowsFallbackUserConfigDir(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Skipf("当前平台无可用 UserConfigDir：%v", err)
	}
	got := logDir("windows")
	want := filepath.Join(configDir, "swallowpaste", "logs")
	if got != want {
		t.Fatalf("windows 回退 UserConfigDir 分支 = %q, want %q", got, want)
	}
}

func TestLogDirWindowsNoBaseAvailable(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("HOME", "") // Unix/macOS 下 UserConfigDir 依赖 HOME，置空以触发错误分支
	base, err := os.UserConfigDir()
	if err == nil {
		t.Skipf("当前平台 UserConfigDir 始终可用（%q），无法构造全失败分支", base)
	}
	if got := logDir("windows"); got != "" {
		t.Fatalf("无任何可用基目录时 windows 分支应返回空串，got %q", got)
	}
}

func TestLogDirLinuxXDGStateHome(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg-state")
	got := logDir("linux")
	want := filepath.Join("/tmp/xdg-state", "swallowpaste")
	if got != want {
		t.Fatalf("linux XDG_STATE_HOME 分支 = %q, want %q", got, want)
	}
}

func TestLogDirLinuxHomeFallback(t *testing.T) {
	// 测试 linux 分支回退 ~/.local/state 的路径构造。
	// 注意：在 Windows CI 上，os.UserHomeDir() 不读 HOME 环境变量，
	// 导致实际路径与 t.TempDir() 不一致，本测试在 Windows 上跳过。
	if runtime.GOOS == "windows" {
		t.Skip("os.UserHomeDir() 在 Windows 上不读取 HOME，跳过")
	}
	t.Setenv("XDG_STATE_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	got := logDir("linux")
	want := filepath.Join(home, ".local", "state", "swallowpaste")
	if got != want {
		t.Fatalf("linux 回退 ~/.local/state 分支 = %q, want %q", got, want)
	}
}

func TestLogDirLinuxAllFail(t *testing.T) {
	// 测试 linux 分支在所有基目录均不可用时返回空串。
	// 注意：os.UserHomeDir() 在 Windows 上始终返回真实路径，
	// t.Setenv("HOME", "") 无法触发"未定义"分支，在 Windows 上跳过。
	if runtime.GOOS == "windows" {
		t.Skip("os.UserHomeDir() 在 Windows 上不读取 HOME，跳过")
	}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	if got := logDir("linux"); got != "" {
		t.Fatalf("无任何可用基目录时 linux 分支应返回空串，got %q", got)
	}
}

// TestLogDirUnknownGOOSFallsToUnix 验证未知 goos 走 default 的 Unix-like 分支，与 Linux 语义一致。
func TestLogDirUnknownGOOSFallsToUnix(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg-other")
	if got, want := logDir("freebsd"), filepath.Join("/tmp/xdg-other", "swallowpaste"); got != want {
		t.Fatalf("未知 goos 应走 Unix 分支，got %q, want %q", got, want)
	}
}
