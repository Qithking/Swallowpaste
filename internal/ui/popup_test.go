package ui

import (
	"strings"
	"testing"
)

// TestImageDisplaySize 验证图片显示尺寸计算：
// 等比缩放适配 maxH×maxW，不放大小图，异常尺寸回退为正方形。
func TestImageDisplaySize(t *testing.T) {
	cases := []struct {
		name         string
		w, h         int
		maxH, maxW   float64
		wantW, wantH float64
	}{
		{"横图按高缩放", 800, 400, 40, 200, 80, 40},
		{"竖图按高缩放", 100, 500, 40, 200, 8, 40},
		{"方图按高缩放", 400, 400, 40, 200, 40, 40},
		{"宽图按宽缩放", 1000, 100, 40, 200, 200, 20},
		{"小图不放大", 20, 10, 40, 200, 20, 10},
		{"异常尺寸回退方形", 0, 0, 40, 200, 40, 40},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, h := imageDisplaySize(c.w, c.h, c.maxH, c.maxW)
			if w != c.wantW || h != c.wantH {
				t.Fatalf("imageDisplaySize(%d,%d) = (%v,%v), 期望 (%v,%v)",
					c.w, c.h, w, h, c.wantW, c.wantH)
			}
		})
	}
}

// TestFileURLPreview 验证文件条目显示文本：
// 短路径完整显示，长路径头尾保留、中段省略。
func TestFileURLPreview(t *testing.T) {
	t.Run("短路径完整显示", func(t *testing.T) {
		got := fileURLPreview("/Users/t")
		if got != "file:///Users/t" {
			t.Fatalf("短路径 = %q, 期望 file:///Users/t", got)
		}
	})

	t.Run("长路径中段省略且保留文件名", func(t *testing.T) {
		got := fileURLPreview("/Users/thking/code/codeBuddy/Swallowpaste/dist/swallowpaste-0.1.0-macos_arm64/swallowpaste.app")
		if !strings.HasPrefix(got, "file:///Users/") {
			t.Fatalf("应保留 file:///Users/ 前缀, got %q", got)
		}
		if !strings.Contains(got, "...") {
			t.Fatalf("应包含省略号, got %q", got)
		}
		if !strings.HasSuffix(got, "/swallowpaste.app") {
			t.Fatalf("应保留文件名结尾, got %q", got)
		}
		if n := len([]rune(got)); n > 48 {
			t.Fatalf("长度应 ≤48 runes, got %d: %q", n, got)
		}
	})

	t.Run("目录尾斜杠保留", func(t *testing.T) {
		got := fileURLPreview("/Users/thking/code/codeBuddy/Swallowpaste/dist/swallowpaste-0.1.0-macos_arm64/swallowpaste.app/")
		if !strings.HasSuffix(got, "swallowpaste.app/") {
			t.Fatalf("目录尾斜杠应保留, got %q", got)
		}
	})

	t.Run("空路径返回空", func(t *testing.T) {
		if got := fileURLPreview(""); got != "" {
			t.Fatalf("空路径应返回空, got %q", got)
		}
	})
}
