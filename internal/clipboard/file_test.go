// 文件 URL 条目的提取测试：file:// 文本与 public.file-url 表示都识别为
// KindFile 条目，其余文本仍是 KindText。
package clipboard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

func TestParseFileURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"file:///tmp/a.txt", "/tmp/a.txt", true},
		{"file:///Users/thking/a%20b.svg", "/Users/thking/a b.svg", true},
		{"file:///Users/thking/%E4%B8%AD%E6%96%87.png", "/Users/thking/中文.png", true},
		// 非 file:// 文本、空路径、多行文本都不可解析
		{"https://example.com", "", false},
		{"file://", "", false},
		{"file:///tmp/a.txt\nsecond line", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := parseFileURL(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("parseFileURL(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestExtractFileURLText(t *testing.T) {
	// 复制的 file:// URL 文本 → 文件条目
	item, ok := extractItem([]core.ClipboardRepresentation{
		{Type: "public.utf8-plain-text", Data: []byte("file:///Users/thking/clip board/icon.svg")},
	})
	if !ok {
		t.Fatal("expected ok")
	}
	if item.Kind != history.KindFile {
		t.Errorf("Kind = %v, want KindFile", item.Kind)
	}
	if item.FilePath != "/Users/thking/clip board/icon.svg" {
		t.Errorf("FilePath = %q", item.FilePath)
	}
	if item.Preview != "icon.svg" {
		t.Errorf("Preview = %q, want file name", item.Preview)
	}
	if item.Hash == "" {
		t.Error("Hash is empty")
	}
}

func TestExtractFileURLRepresentation(t *testing.T) {
	// Finder 复制：public.file-url 表示（纯字符串数据）→ 文件条目
	item, ok := extractItem([]core.ClipboardRepresentation{
		{Type: "public.file-url", Data: []byte("file:///tmp/report.pdf")},
	})
	if !ok {
		t.Fatal("expected ok")
	}
	if item.Kind != history.KindFile || item.FilePath != "/tmp/report.pdf" || item.Preview != "report.pdf" {
		t.Errorf("item = %+v", item)
	}

	// 二进制 plist 形式的 file-url（bplist 开头）不可解析，且无其他可提取
	// 表示时整体跳过
	if _, ok := extractItem([]core.ClipboardRepresentation{
		{Type: "public.file-url", Data: []byte("bplist00...\x00\x01")},
	}); ok {
		t.Error("binary file-url should not be extracted")
	}
}

func TestFileURLWinsOverIconImage(t *testing.T) {
	// Finder 复制文件可能附带 TIFF 图标表示，文件 URL 优先于图标图片
	item, ok := extractItem([]core.ClipboardRepresentation{
		{Type: "public.file-url", Data: []byte("file:///tmp/x.txt")},
		{Type: "public.tiff", Data: []byte("not-a-real-tiff")},
	})
	if !ok {
		t.Fatal("expected ok")
	}
	if item.Kind != history.KindFile {
		t.Errorf("Kind = %v, want KindFile", item.Kind)
	}
}

func TestBuildFileItem(t *testing.T) {
	// 真实文件：记录大小
	dir := t.TempDir()
	path := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	item := buildFileItem(path)
	if item.Kind != history.KindFile || item.Preview != "hello.txt" || item.FileSize != 5 {
		t.Errorf("item = %+v", item)
	}

	// 不存在的文件：条目仍有效，大小为 0
	missing := buildFileItem(filepath.Join(dir, "nope.txt"))
	if missing.Kind != history.KindFile || missing.Preview != "nope.txt" || missing.FileSize != 0 {
		t.Errorf("missing item = %+v", missing)
	}
}
