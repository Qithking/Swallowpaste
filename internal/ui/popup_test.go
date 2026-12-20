// popup.go 纯函数单元测试（响应式回归在 popup_reactive_test.go）：图片显示尺寸 imageDisplaySize、文件条目显示文本 fileRowLines、路径中段截断 truncatePathMiddle、面板高度钳制 clampPanelH。表驱动用例（中文用例名）。
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// TestImageDisplaySize 验证图片显示尺寸计算：等比缩放适配 maxH×maxW，不放大小图，异常尺寸回退为正方形。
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

// TestFileRowLines 验证文件条目显示文本：所有 file:/// 路径合并成一行，超长按「前段 + ... + 后段」中间省略；内核文件引用 id 永不显示。
func TestFileRowLines(t *testing.T) {
	t.Run("单文件短路径原样", func(t *testing.T) {
		got := fileRowLines([]string{"/Users/t"})
		if got != "file:///Users/t" {
			t.Fatalf("单文件 = %q, 期望 file:///Users/t", got)
		}
	})

	t.Run("多文件合并成一行", func(t *testing.T) {
		got := fileRowLines([]string{"/tmp/a.svg", "/tmp/b.png"})
		want := "file:///tmp/a.svg，file:///tmp/b.png"
		if got != want {
			t.Fatalf("多文件 = %q, 期望 %q", got, want)
		}
		if strings.Contains(got, "\n") {
			t.Fatalf("多文件应显示为一行，got %q", got)
		}
	})

	t.Run("多文件超长时整串中间省略", func(t *testing.T) {
		got := fileRowLines([]string{
			"/Users/thking/Downloads/clipboard-swallow-icon-small.svg",
			"/Users/thking/Downloads/clipboard-swallow-icon-dark.svg",
		})
		if strings.Contains(got, "\n") {
			t.Fatalf("多文件应显示为一行，got %q", got)
		}
		if !strings.Contains(got, "...") {
			t.Fatalf("超长应在中间省略，got %q", got)
		}
		if w := displayWidth(got); w > fileRowMaxWidth {
			t.Fatalf("结果宽 %d 超上限 %d，got %q", w, fileRowMaxWidth, got)
		}
		if !strings.HasSuffix(got, "dark.svg") {
			t.Fatalf("后段应保留末个文件名尾部，got %q", got)
		}
	})

	t.Run("长路径中间省略保留前后", func(t *testing.T) {
		long := "/Users/thking/Library/Containers/com.tencent.xinWeChat/Data/Documents/xwechat_files/l335317965_1e92/msg/file/2026-12/德缘社区计划生育特殊家庭特别扶助政策告知书.docx"
		got := fileRowLines([]string{long})
		if !strings.HasPrefix(got, "file:///") {
			t.Fatalf("应保留 file:/// 前缀，got %q", got)
		}
		if !strings.Contains(got, "...") {
			t.Fatalf("超长路径应在中间省略，got %q", got)
		}
		if w := displayWidth(got); w > fileRowMaxWidth {
			t.Fatalf("结果宽 %d 超上限 %d，got %q", w, fileRowMaxWidth, got)
		}
		if !strings.HasSuffix(got, ".docx") {
			t.Fatalf("后段应保留扩展名，got %q", got)
		}
	})

	t.Run("内核文件引用 id 不显示", func(t *testing.T) {
		got := fileRowLines([]string{"/.file/id=999999999.999999999"})
		if strings.Contains(got, "id=") || strings.Contains(got, "/.file") {
			t.Fatalf("不应显示内核 id 地址，got %q", got)
		}
		if got != "file:///..." {
			t.Fatalf("解析失败应显示占位，got %q", got)
		}
	})

	t.Run("空路径列表返回空", func(t *testing.T) {
		if got := fileRowLines(nil); got != "" {
			t.Fatalf("空列表应返回空, got %q", got)
		}
	})
}

// TestTruncatePathMiddle 验证地址显示截断：前后保留、中间省略；显示宽按半角 1 / 中文等全角 2 计，后段保留扩展名。
func TestTruncatePathMiddle(t *testing.T) {
	t.Run("宽度内原样", func(t *testing.T) {
		p := "file:///Users/t/file.docx"
		if got := truncatePathMiddle(p, 40); got != p {
			t.Fatalf("短路径应原样, got %q", got)
		}
	})

	t.Run("恰好等于上限原样", func(t *testing.T) {
		p := "file:///tmp/abc" // 显示宽 15
		if got := truncatePathMiddle(p, 15); got != p {
			t.Fatalf("恰等于上限应原样, got %q", got)
		}
	})

	t.Run("超长路径前段+省略号+后段", func(t *testing.T) {
		p := "file:///Users/thking/Library/Containers/com.tencent.xinWeChat/Data/file.docx"
		got := truncatePathMiddle(p, 43)
		if !strings.HasPrefix(got, "file:///Users/") {
			t.Fatalf("应保留前段路径, got %q", got)
		}
		if !strings.Contains(got, "...") {
			t.Fatalf("应中间省略, got %q", got)
		}
		if !strings.HasSuffix(got, "file.docx") {
			t.Fatalf("后段应保留文件名尾部/扩展名, got %q", got)
		}
		if w := displayWidth(got); w > 43 {
			t.Fatalf("结果宽 %d 超上限 43，got %q", w, got)
		}
	})

	t.Run("中文长路径保留前后段", func(t *testing.T) {
		p := "file:///Users/thking/Library/Containers/com.tencent.xinWeChat/Data/特别扶助政策告知书.docx"
		got := truncatePathMiddle(p, 43)
		if got := displayWidth(got); got > 43 {
			t.Fatalf("结果宽 %d 超上限 43", got)
		}
		if !strings.HasPrefix(got, "file:///") || !strings.Contains(got, "...") {
			t.Fatalf("应为前段+省略号+后段, got %q", got)
		}
		if !strings.HasSuffix(got, ".docx") {
			t.Fatalf("应保留扩展名, got %q", got)
		}
	})

	t.Run("极小上限只留省略号", func(t *testing.T) {
		if got := truncatePathMiddle("file:///Users/t/a.txt", 2); got != "..." {
			t.Fatalf("预算不足应只返回省略号, got %q", got)
		}
	})

	// 需求示例写法：file:///Users/t...1.4.2-macos-universal.dmg（前段约占 1/3、后段约占 2/3 且保留扩展名）
	t.Run("与需求示例一致", func(t *testing.T) {
		p := "file:///Users/thking/Downloads/Popamp-1.4.2-macos-universal.dmg"
		got := truncatePathMiddle(p, fileRowMaxWidth)
		want := "file:///Users/t...1.4.2-macos-universal.dmg"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

// TestShadowAnchorAdjust 验证阴影锚点补偿：PlaceBottom 上移锚点、PlaceTop 下移顶边、右对齐扩右缘、左对齐左推。
func TestShadowAnchorAdjust(t *testing.T) {
	base := core.Bounds{Origin: core.Point{X: 100, Y: 50}, Size: core.Size{Width: 240, Height: 30}}
	pad := float64(core.Points(panelShadowPad))
	cases := []struct {
		name       string
		place      core.Placement
		alignRight bool
		wantX      float64
		wantY      float64
		wantW      float64
	}{
		{"下展开左对齐", core.PlaceBottom, false, 100 - pad, 50 - pad, 240},
		{"下展开右对齐", core.PlaceBottom, true, 100, 50 - pad, 240 + pad},
		{"上展开左对齐", core.PlaceTop, false, 100 - pad, 50 + pad, 240},
		{"上展开右对齐", core.PlaceTop, true, 100, 50 + pad, 240 + pad},
	}
	for _, c := range cases {
		got := shadowAnchorAdjust(base, c.place, c.alignRight)
		if float64(got.Origin.X) != c.wantX || float64(got.Origin.Y) != c.wantY || float64(got.Size.Width) != c.wantW {
			t.Errorf("%s: got %+v want X=%.0f Y=%.0f W=%.0f", c.name, got, c.wantX, c.wantY, c.wantW)
		}
	}
}

// TestClampPanelH 验证面板高度钳制：拖动把手与启动初始化都经 clampPanelH 把高度限制在 panelMinH..panelMaxH 区间内。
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

// TestFileDisplayURLNoInternalAlias 验证列表显示规则：文件条目显示 file:/// 全路径（超宽中间省略），内核内部地址 /.file/id=... 绝不出现——能解析时显示真实全路径，不能解析时显示占位 file:///...。
func TestFileDisplayURLNoInternalAlias(t *testing.T) {
	t.Run("普通路径转 file 协议", func(t *testing.T) {
		got := fileDisplayURL("/Users/thking/Downloads/Popamp.dmg")
		if got != "file:///Users/thking/Downloads/Popamp.dmg" {
			t.Fatalf("fileDisplayURL = %q", got)
		}
	})

	t.Run("内核引用地址不外泄", func(t *testing.T) {
		got := fileDisplayURL("/.file/id=999999999.1")
		if strings.Contains(got, "/.file/id=") {
			t.Fatalf("显示不应包含内核 id 地址，got %q", got)
		}
		if !strings.HasPrefix(got, "file:///") {
			t.Fatalf("显示应为 file:/// 形式，got %q", got)
		}
	})
}

// TestImageFileClipboardItems 验证图片文件条目的剪贴板内容：按文件头魔数识别格式写对应图片表示（数据为文件原始字节）；非图片（含混合）返回 false，由调用方改写文件引用。表示类型必须不含 '/'——nsgo 把含 '/' 的类型名当 MIME 查 UTType，查不到写入整体失败，剪贴板原封不动。
func TestImageFileClipboardItems(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	png := write("a.png", []byte("\x89PNG\r\n\x1a\n0123456789abcdef"))
	jpg := write("b.jpg", []byte("\xff\xd8\xff\xe0123456789"))
	txt := write("c.txt", []byte("not an image"))

	t.Run("PNG 写 public.png", func(t *testing.T) {
		items, ok := imageFileClipboardItems([]string{png})
		if !ok || len(items) != 1 || len(items[0].Representations) != 1 {
			t.Fatalf("PNG 应产出 1 个 item 含 1 个表示，got %+v ok=%v", items, ok)
		}
		rep := items[0].Representations[0]
		if rep.Type != "public.png" {
			t.Fatalf("表示类型 = %q, want public.png", rep.Type)
		}
		if strings.Contains(rep.Type, "/") {
			t.Fatalf("表示类型 %q 含 '/', nsgo 会当 MIME 查 UTType 导致写入整体失败", rep.Type)
		}
	})

	t.Run("JPEG 写 public.jpeg", func(t *testing.T) {
		items, ok := imageFileClipboardItems([]string{jpg})
		if !ok || items[0].Representations[0].Type != "public.jpeg" {
			t.Fatalf("JPEG 应写 public.jpeg，got %+v", items)
		}
	})

	t.Run("非图片返回 false", func(t *testing.T) {
		if _, ok := imageFileClipboardItems([]string{txt}); ok {
			t.Fatal("非图片文件不应产出图片 items")
		}
	})

	t.Run("图片与非图片混合返回 false", func(t *testing.T) {
		if _, ok := imageFileClipboardItems([]string{png, txt}); ok {
			t.Fatal("混合场景应交由文件引用处理")
		}
	})
}

// TestMixedClipboardItems 验证混合条目（文本+文件）复制到剪贴板的内容结构：第一个 item 同时携带文本表示与文件表示，其余文件各一个 item（仅文件表示）。表示类型必须不含 '/'（nsgo 把含 '/' 的类型名当 MIME 查 UTType，查不到写入整体失败）。
func TestMixedClipboardItems(t *testing.T) {
	items := mixedClipboardItems("项目说明文档", []string{"/tmp/a.pdf", "/tmp/b.pdf"})
	if len(items) != 2 {
		t.Fatalf("每个文件一个 item，got %d", len(items))
	}
	// 第一个 item：文本表示 + 文件表示
	if len(items[0].Representations) != 2 {
		t.Fatalf("首个 item 应含 2 个表示（文本 + 文件），got %+v", items[0].Representations)
	}
	if items[0].Representations[0].Type != "public.utf8-plain-text" ||
		string(items[0].Representations[0].Data) != "项目说明文档" {
		t.Fatalf("首个表示应为文本，got %+v", items[0].Representations[0])
	}
	if items[0].Representations[1].Type != "public.file-url" ||
		string(items[0].Representations[1].Data) != "file:///tmp/a.pdf" {
		t.Fatalf("第二个表示应为文件 URL，got %+v", items[0].Representations[1])
	}
	// 第二个 item：仅文件表示（多文件时文本只挂首个 item）
	if len(items[1].Representations) != 1 || items[1].Representations[0].Type != "public.file-url" {
		t.Fatalf("其余 item 应仅含文件表示，got %+v", items[1])
	}
	for _, it := range items {
		for _, rep := range it.Representations {
			if strings.Contains(rep.Type, "/") {
				t.Fatalf("表示类型 %q 含 '/', nsgo 会当 MIME 查 UTType 导致写入整体失败", rep.Type)
			}
		}
	}
}
