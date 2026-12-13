//go:build darwin

package clipboard

import (
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// TestExtractItemsFileURLWithCompanionFileName 验证文件 URL 与同名文件名文本共存只产出一条文件条目（全路径），不单记文件名。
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

// TestExtractItemsFileURLWithUnrelatedText 验证文件 URL 与无关文本共存只记文件条目。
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

// TestResolveFileReferencePathUnresolvable 验证无法解析的引用路径返回空串（绝不暴露 /.file/id= 内部地址）。
func TestResolveFileReferencePathUnresolvable(t *testing.T) {
	if got := ResolveFileReferencePath("/.file/id=999999999.1"); got != "" {
		t.Fatalf("无法解析的引用路径应返回空串，got %q", got)
	}
}
