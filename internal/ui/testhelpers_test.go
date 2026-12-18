package ui

// 测试辅助函数（跨平台兼容）。

import (
	"runtime"
	"testing"
)

// isolateUserConfigDir 把 os.UserConfigDir 的目录来源重定向到临时路径：
// darwin/linux 走 HOME，windows 走 %AppData%（Setenv HOME 对其无效，须同步重定向）。
// 用于需要隔离 settings.Load/Save 的测试，避免读到 CI 机器上的真实配置文件。
func isolateUserConfigDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", dir)
		return
	}
	t.Setenv("HOME", dir)
}
