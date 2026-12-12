//go:build darwin

package clipboard

import (
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// TestExtractItemsFileURLWithCompanionFileName 验证：剪贴板同时含文件 URL
// 与同名文件名字本（Finder/微信复制文件时的伴随表示）时，只产出一条文件
// 条目（全路径），不额外记一条文件名文本条目——否则列表同一行会出现
// 「id 一行 + 文件名一行」。
func TestExtractItemsFileURLWithCompanionFileName(t *testing.T) {
	path := "/tmp/测试 文档.docx"
	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file://" + path)},
			{Type: "public.utf8-plain-text", Data: []byte(filepath.Base(path))},
		},
	}})
	if len(got) != 1 {
		t.Fatalf("应只产出 1 条文件条目（伴随文件名不单记），got %d: %+v", len(got), got)
	}
	if got[0].Kind != history.KindFile {
		t.Fatalf("Kind = %v, want KindFile", got[0].Kind)
	}
	if len(got[0].Files) != 1 || got[0].Files[0] != path {
		t.Fatalf("Files = %v, want [%q]", got[0].Files, path)
	}
}

// TestExtractItemsFileURLWithUnrelatedText 验证：文件 URL 与无关文本共存时
// 只记文件条目（一次复制只产生一条数据）——文件存在时不再额外记文本条目。
func TestExtractItemsFileURLWithUnrelatedText(t *testing.T) {
	path := "/tmp/a.docx"
	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file://" + path)},
			{Type: "public.utf8-plain-text", Data: []byte("hello world")},
		},
	}})
	if len(got) != 1 {
		t.Fatalf("应只产出 1 条（文件条目），got %d: %+v", len(got), got)
	}
	if got[0].Kind != history.KindFile || len(got[0].Files) != 1 || got[0].Files[0] != path {
		t.Fatalf("应为单文件条目（含全路径），got %+v", got)
	}
}

// TestResolveFileReferencePathUnresolvable 验证：无法解析的引用路径返回空串
//（调用方据此回退占位显示，绝不把 /.file/id= 内部地址暴露给用户）。
func TestResolveFileReferencePathUnresolvable(t *testing.T) {
	if got := ResolveFileReferencePath("/.file/id=999999999.1"); got != "" {
		t.Fatalf("无法解析的引用路径应返回空串，got %q", got)
	}
}
