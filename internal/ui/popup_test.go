package ui

import (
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

// TestFileRowLines 验证文件条目显示文本（第十轮问题2：全路径不省略）：
// 每个文件一条完整 file:/// 全路径，多文件换行分隔。
func TestFileRowLines(t *testing.T) {
	t.Run("单文件完整路径", func(t *testing.T) {
		got := fileRowLines([]string{"/Users/t"})
		if got != "file:///Users/t" {
			t.Fatalf("单文件 = %q, 期望 file:///Users/t", got)
		}
	})

	t.Run("多文件每行一条全路径", func(t *testing.T) {
		got := fileRowLines([]string{"/tmp/a.svg", "/tmp/b.png"})
		want := "file:///tmp/a.svg\nfile:///tmp/b.png"
		if got != want {
			t.Fatalf("多文件 = %q, 期望 %q", got, want)
		}
	})

	t.Run("长路径不省略", func(t *testing.T) {
		long := "/Users/thking/code/codeBuddy/Swallowpaste/dist/swallowpaste-0.1.0-macos_arm64/swallowpaste.app"
		got := fileRowLines([]string{long})
		if got != "file://"+long {
			t.Fatalf("全路径不得省略, got %q", got)
		}
	})

	t.Run("空路径列表返回空", func(t *testing.T) {
		if got := fileRowLines(nil); got != "" {
			t.Fatalf("空列表应返回空, got %q", got)
		}
	})
}
