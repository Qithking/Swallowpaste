package ui

// 行渲染纯函数补充单测：敏感打码、置顶菜单文案、文本头部截断、显示宽度前缀/后缀截断、
// file URL 空路径分支、复制时间格式化。

import (
	"strings"
	"testing"
	"time"

	"github.com/thking/swallowpaste/internal/history"
)

func TestMaskSensitive(t *testing.T) {
	if got := maskSensitive("hello", false); got != "hello" {
		t.Fatalf("非敏感应原样，got %q", got)
	}
	got := maskSensitive("password123", true)
	if got == "password123" || strings.Contains(got, "password") {
		t.Fatalf("敏感应打码且不泄露原文，got %q", got)
	}
	// 打码长度随原文长度分档（3~20 个圆点）
	if n := len([]rune(maskSensitive("abc", true))); n < 3 {
		t.Fatalf("短文本至少 3 个掩码圆点，got %d", n)
	}
}

func TestPinLabel(t *testing.T) {
	if got := pinLabel(history.Item{Pinned: false}); got != "置顶" {
		t.Fatalf("未置顶文案 = %q, want 置顶", got)
	}
	if got := pinLabel(history.Item{Pinned: true}); got != "取消置顶" {
		t.Fatalf("已置顶文案 = %q, want 取消置顶", got)
	}
}

func TestTruncateTextHead(t *testing.T) {
	if got := truncateTextHead("短", 5); got != "短" {
		t.Fatalf("未超长应原样，got %q", got)
	}
	if got := truncateTextHead("abcdefgh", 3); got != "abc…" {
		t.Fatalf("截断应加省略号，got %q", got)
	}
	// 按 rune 截断，中文不被切半
	if got := truncateTextHead("中文长文本", 2); got != "中文…" {
		t.Fatalf("中文截断不符，got %q", got)
	}
}

func TestHeadAndTailByWidth(t *testing.T) {
	if got := headByWidth("abcdef", 3); got != "abc" {
		t.Fatalf("headByWidth = %q, want abc", got)
	}
	if got := headByWidth("中文abc", 4); got != "中文" { // 中文各宽 2，预算 4 刚够两个
		t.Fatalf("headByWidth(全角) = %q, want 中文", got)
	}
	if got := tailByWidth("abcdef", 3); got != "def" {
		t.Fatalf("tailByWidth = %q, want def", got)
	}
	if got := tailByWidth("中文abc", 4); got != "abc" { // 从尾取：c+b+a 各宽 1，再取「文」(2) 超预算
		t.Fatalf("tailByWidth(混合) = %q, want abc", got)
	}
}

func TestFileDisplayURLEmpty(t *testing.T) {
	if got := fileDisplayURL(""); got != "" {
		t.Fatalf("空路径应返回空串，got %q", got)
	}
}

func TestFormatCopyTime(t *testing.T) {
	if got := formatCopyTime(0); got != "—" {
		t.Fatalf("零值应为占位符，got %q", got)
	}
	if got := formatCopyTime(-5); got != "—" {
		t.Fatalf("负值应为占位符，got %q", got)
	}
	ms := time.Date(2026, 12, 10, 15, 19, 0, 0, time.Local).UnixMilli()
	if got, want := formatCopyTime(ms), time.UnixMilli(ms).Format("2006年01月02日 15:04"); got != want {
		t.Fatalf("formatCopyTime = %q, want %q", got, want)
	}
	if !strings.Contains(formatCopyTime(ms), "年") {
		t.Fatalf("应含「年」分隔，got %q", formatCopyTime(ms))
	}
}
