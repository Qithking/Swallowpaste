//go:build !windows

package appicon

import "testing"

// TestPngFromExePlaceholder 非 Windows 平台占位实现恒返回 nil（exe 提取仅 Windows 支持）。
func TestPngFromExePlaceholder(t *testing.T) {
	if got := pngFromExe(`C:\some\app.exe`); got != nil {
		t.Fatalf("非 Windows 占位实现应返回 nil，got %d bytes", len(got))
	}
}
