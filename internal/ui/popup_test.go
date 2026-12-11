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

// TestFileRowLines 验证文件条目显示文本（第十五轮：前段路径+…+完整文件名
// 截断，file:// 前缀保留）：每个文件一条，多文件换行分隔。
func TestFileRowLines(t *testing.T) {
	t.Run("单文件短路径原样", func(t *testing.T) {
		got := fileRowLines([]string{"/Users/t"})
		if got != "file:///Users/t" {
			t.Fatalf("单文件 = %q, 期望 file:///Users/t", got)
		}
	})

	t.Run("多文件每行一条", func(t *testing.T) {
		got := fileRowLines([]string{"/tmp/a.svg", "/tmp/b.png"})
		want := "file:///tmp/a.svg\nfile:///tmp/b.png"
		if got != want {
			t.Fatalf("多文件 = %q, 期望 %q", got, want)
		}
	})

	t.Run("长路径前后保留中间省略", func(t *testing.T) {
		long := "/Users/thking/Library/Containers/com.tencent.xinWeChat/Data/Documents/xwechat_files/l335317965_1e92/msg/file/2026-12/德缘社区计划生育特殊家庭特别扶助政策告知书.docx"
		got := fileRowLines([]string{long})
		want := "file://" + truncatePathMiddle(long, fileRowMaxWidth)
		if got != want {
			t.Fatalf("长路径 = %q, 期望 %q", got, want)
		}
		// 该文件名显示宽 47 > 42：走尾部兜底（…+文件名尾段），扩展名可见
		if !strings.HasPrefix(got, "file://…") {
			t.Fatalf("超长中文路径应尾部兜底（file://…开头）, got %q", got)
		}
		if !strings.HasSuffix(got, ".docx") {
			t.Fatalf("兜底应保留扩展名, got %q", got)
		}
		if w := displayWidth(strings.TrimPrefix(got, "file://")); w > fileRowMaxWidth {
			t.Fatalf("截断结果显示宽 %d 超上限 %d", w, fileRowMaxWidth)
		}
	})

	t.Run("空路径列表返回空", func(t *testing.T) {
		if got := fileRowLines(nil); got != "" {
			t.Fatalf("空列表应返回空, got %q", got)
		}
	})
}

// TestTruncatePathMiddle 验证路径显示截断（第十五轮）：前段路径 + … +
// 完整文件名；显示宽按半角 1 / 中文等全角 2 计；文件名本身超宽时尾部
// 兜底保留扩展名。
func TestTruncatePathMiddle(t *testing.T) {
	t.Run("宽度内原样", func(t *testing.T) {
		p := "/Users/t/file.docx"
		if got := truncatePathMiddle(p, 40); got != p {
			t.Fatalf("短路径应原样, got %q", got)
		}
	})

	t.Run("恰好等于上限原样", func(t *testing.T) {
		p := "/tmp/abcdefghij" // 显示宽 15
		if got := truncatePathMiddle(p, 15); got != p {
			t.Fatalf("恰等于上限应原样, got %q", got)
		}
	})

	t.Run("长路径前段+省略号+完整文件名", func(t *testing.T) {
		p := "/Users/thking/Library/Containers/com.tencent.xinWeChat/Data/file.docx"
		got := truncatePathMiddle(p, 42)
		// 第十七轮 maxW 42：head 预算 = 42 - 9(file.docx) - 2(…) = 31
		want := "/Users/thking/Library/Container" + "…" + "file.docx"
		if got != want {
			t.Fatalf("got %q, 期望 %q", got, want)
		}
	})

	t.Run("中文目录短路径原样", func(t *testing.T) {
		p := "/tmp/德缘社区.docx" // 显示宽 5+8+5 = 18
		if got := truncatePathMiddle(p, 40); got != p {
			t.Fatalf("中文短路径应原样, got %q", got)
		}
	})

	t.Run("中文长路径保留完整文件名", func(t *testing.T) {
		dir := "/Users/thking/Library/Containers/com.tencent.xinWeChat/Data/"
		name := "特别扶助政策告知书.docx" // 显示宽 21，可完整保留
		p := dir + name
		got := truncatePathMiddle(p, 42)
		if !strings.HasSuffix(got, name) {
			t.Fatalf("文件名应完整保留, got %q", got)
		}
		if got := displayWidth(got); got > 42 {
			t.Fatalf("结果宽 %d 超上限 42", got)
		}
		if !strings.HasPrefix(got, "/Users/") || !strings.Contains(got, "…") {
			t.Fatalf("应为前段路径+省略号, got %q", got)
		}
	})

	t.Run("文件名本身超宽尾部兜底", func(t *testing.T) {
		dir := "/Users/thking/Documents/"
		name := "德缘社区计划生育特殊家庭特别扶助政策告知书.docx" // 显示宽 47 > 42
		p := dir + name
		got := truncatePathMiddle(p, 42)
		// 总显示宽不超过上限，且以 … 开头、保留扩展名尾部
		if w := displayWidth(got); w > 42 {
			t.Fatalf("兜底结果宽 %d 超上限 42, got %q", w, got)
		}
		if !strings.HasPrefix(got, "…") {
			t.Fatalf("文件名超宽应尾部兜底（以…开头）, got %q", got)
		}
		if !strings.HasSuffix(got, ".docx") {
			t.Fatalf("兜底应保留扩展名, got %q", got)
		}
	})
}

// TestClampPanelH 验证面板高度钳制（第十七轮）：拖动把手与启动初始化都经
// clampPanelH 把高度限制在 panelMinH..panelMaxH 区间内。
func TestClampPanelH(t *testing.T) {
	cases := []struct {
		name string
		in   float64
		want float64
	}{
		{"低于下限钳到下限", 0, panelMinH},
		{"负值钳到下限", -100, panelMinH},
		{"区间内原样", 500, 500},
		{"恰等于下限", panelMinH, panelMinH},
		{"恰等于上限", panelMaxH, panelMaxH},
		{"超上限钳到上限", 2000, panelMaxH},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := clampPanelH(c.in); got != c.want {
				t.Fatalf("clampPanelH(%v) = %v, 期望 %v", c.in, got, c.want)
			}
		})
	}
}
