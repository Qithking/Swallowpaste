//go:build !windows

package clipboard

import "testing"

// 非 Windows 平台 extractWindowsFormats 为空实现：恒 false，且不修改 out。
func TestExtractWindowsFormatsStub(t *testing.T) {
	var out windowsFormatData
	if extractWindowsFormats("CF_UNICODETEXT", []byte("x"), &out) {
		t.Fatal("非 Windows 平台应返回 false（未处理）")
	}
	if out.Text != "" || out.Paths != nil || out.PNGData != nil {
		t.Fatalf("out 不应被修改: %+v", out)
	}
}
