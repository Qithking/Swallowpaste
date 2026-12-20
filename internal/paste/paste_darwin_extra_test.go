//go:build darwin

package paste

// 补充测试：以 PATH 注入假 osascript/open，覆盖 Paste 成功与失败路径、
// EnsureAccessibility 的已授权短路（及未授权时打开系统设置面板）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func installFakeDarwinTool(t *testing.T, name, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// TestPasteInvokesOsascript ⌘V 命令经 osascript System Events 发送；fake 脚本记录参数。
func TestPasteInvokesOsascript(t *testing.T) {
	dir := installFakeDarwinTool(t, "osascript", `#!/bin/sh
printf '%s ' "$@" > "$FAKE_OUT"
exit 0
`)
	out := filepath.Join(dir, "out.txt")
	t.Setenv("FAKE_OUT", out)

	if err := Paste(); err != nil {
		t.Fatalf("Paste: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("fake osascript 未记录参数: %v", err)
	}
	if !strings.Contains(string(data), "System Events") || !strings.Contains(string(data), "command down") {
		t.Fatalf("⌘V 命令拼装不符: %q", data)
	}
}

// TestPasteFailure osascript 非零退出应返回错误（3 秒超时防挂起语义由调用方保证）。
func TestPasteFailure(t *testing.T) {
	installFakeDarwinTool(t, "osascript", `#!/bin/sh
exit 1
`)
	if err := Paste(); err == nil {
		t.Fatal("osascript 失败应返回错误")
	}
}

// TestEnsureAccessibilityBranches 已授权时直接返回 nil；未授权时打开系统设置辅助功能面板。
// fake open 记录调用，避免真实跳转。
func TestEnsureAccessibilityBranches(t *testing.T) {
	dir := installFakeDarwinTool(t, "open", `#!/bin/sh
d=$(dirname "$0")
echo "$@" > "$d/open.txt"
exit 0
`)
	marker := filepath.Join(dir, "open.txt")

	err := EnsureAccessibility()
	if err != nil {
		t.Fatalf("EnsureAccessibility: %v", err)
	}

	// Start() 为异步派生：轮询等待 fake open 落盘标记
	var data []byte
	var readErr error
	deadline := time.Now().Add(2 * time.Second)
	for {
		data, readErr = os.ReadFile(marker)
		if readErr == nil && len(data) > 0 {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if Available() {
		if readErr == nil {
			t.Fatal("已授权时不应打开系统设置面板")
		}
		return
	}
	if !strings.Contains(string(data), "Privacy_Accessibility") {
		t.Fatalf("未授权应打开辅助功能面板，got %q (readErr=%v)", data, readErr)
	}
}
