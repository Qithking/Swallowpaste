//go:build darwin

package clipboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// TestResolveFileReferenceRoundTrip 验证：由 Foundation 生成的真实文件引用
// URL（file:///.file/id=...）能被解析回原文件全路径——这是 Finder 复制文件
// 时剪贴板上唯一的路径表示。
func TestResolveFileReferenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "德缘社区 文件.docx")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	ref := fileReferenceURL(t, path)
	if !strings.Contains(ref, "/.file/id=") {
		t.Skipf("系统未生成文件引用 URL：%q", ref)
	}
	aliasPath, ok := parseFileURL(ref)
	if !ok {
		t.Fatalf("无法解析引用 URL %q", ref)
	}

	if got := ResolveFileReferencePath(aliasPath); got != want {
		t.Fatalf("ResolveFileReferencePath = %q, want %q", got, want)
	}
	if got := resolveInodeAlias(aliasPath); got != want {
		t.Fatalf("resolveInodeAlias = %q, want %q", got, want)
	}
}

// TestExtractItemsFileReferenceWithCompanionText 验证 Finder 复制文件的完整
// 提取链路：别名 file-url 解析为真实全路径，同 item 的文件名伴随文本不再
// 单独记一条，最终列表只剩一条全路径文件条目。
func TestExtractItemsFileReferenceWithCompanionText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Popamp-1.4.2-macos-universal.dmg")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	ref := fileReferenceURL(t, path)
	if !strings.Contains(ref, "/.file/id=") {
		t.Skipf("系统未生成文件引用 URL：%q", ref)
	}

	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte(ref)},
			{Type: "public.utf8-plain-text", Data: []byte(filepath.Base(path))},
		},
	}})
	if len(got) != 1 {
		t.Fatalf("应只产出 1 条文件条目（伴随文件名不再单记），got %d: %+v", len(got), got)
	}
	item := got[0]
	if item.Kind != history.KindFile {
		t.Fatalf("Kind = %v, want KindFile", item.Kind)
	}
	if len(item.Files) != 1 || item.Files[0] != want {
		t.Fatalf("Files = %v, want [%q]", item.Files, want)
	}
}

// fileReferenceURL 用 Foundation 为 path 生成 file:///.file/id=... 引用 URL。
func fileReferenceURL(t *testing.T, path string) string {
	t.Helper()
	_, _ = purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	nsurl := objc.ID(objc.GetClass("NSURL"))
	nsstring := objc.ID(objc.GetClass("NSString"))
	if nsurl == 0 || nsstring == 0 {
		t.Skip("Foundation NSURL 不可用")
	}
	sel := objc.RegisterName
	str := nsstring.Send(sel("stringWithUTF8String:"), path)
	url := nsurl.Send(sel("fileURLWithPath:"), str)
	if url == 0 {
		t.Skipf("fileURLWithPath: 返回 nil：%q", path)
	}
	ref := url.Send(sel("fileReferenceURL"))
	if ref == 0 {
		t.Skip("fileReferenceURL 返回 nil")
	}
	return objcString(ref.Send(sel("absoluteString")))
}

// objcString 读取 NSString 的 UTF-8 内容。
func objcString(id objc.ID) string {
	if id == 0 {
		return ""
	}
	ptr := objc.Send[*byte](id, objc.RegisterName("UTF8String"))
	if ptr == nil {
		return ""
	}
	n := objc.Send[uint](id, objc.RegisterName("lengthOfBytesUsingEncoding:"), uint(4))
	return string(unsafe.Slice(ptr, n))
}
