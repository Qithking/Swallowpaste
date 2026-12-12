// file.go 文件 URL 提取测试：file:// 文本与 public.file-url 表示都识别为
// KindFile 条目（其余文本仍是 KindText）、路径百分号解码、多行 URL 合并为
// 多文件条目、混合剪贴板（文本+文件）各记一条、伴随 URL 文本并入文件条目
// 不产重复文本条目、非法/远程/相对路径拒绝。真实文件用 t.TempDir 构造。
package clipboard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// extractOne 调 extractItem 并要求恰好产出一条，返回该条目（单条目场景
// 测试辅助；第十一轮起 extractItem 返回切片）。
func extractOne(t *testing.T, reps []core.ClipboardRepresentation) history.Item {
	t.Helper()
	got := extractItem(reps)
	if len(got) != 1 {
		t.Fatalf("expected exactly 1 item, got %d", len(got))
	}
	return got[0]
}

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
	item := extractOne(t, []core.ClipboardRepresentation{
		{Type: "public.utf8-plain-text", Data: []byte("file:///Users/thking/clip board/icon.svg")},
	})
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
	item := extractOne(t, []core.ClipboardRepresentation{
		{Type: "public.file-url", Data: []byte("file:///tmp/report.pdf")},
	})
	if item.Kind != history.KindFile || item.FilePath != "/tmp/report.pdf" || item.Preview != "report.pdf" {
		t.Errorf("item = %+v", item)
	}

	// 二进制 plist 形式的 file-url（bplist 开头）不可解析，且无其他可提取
	// 表示时整体跳过
	if got := extractItem([]core.ClipboardRepresentation{
		{Type: "public.file-url", Data: []byte("bplist00...\x00\x01")},
	}); len(got) > 0 {
		t.Error("binary file-url should not be extracted")
	}
}

func TestFileURLWinsOverIconImage(t *testing.T) {
	// Finder 复制文件可能附带 TIFF 图标表示，文件 URL 优先于图标图片
	item := extractOne(t, []core.ClipboardRepresentation{
		{Type: "public.file-url", Data: []byte("file:///tmp/x.txt")},
		{Type: "public.tiff", Data: []byte("not-a-real-tiff")},
	})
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

// TestExtractItemsMultiFiles 验证（第十轮问题2）：Finder 复制多个文件时
// NSPasteboard 有多个 item（各含 public.file-url），extractItems 应收集
// 全部路径为一个 KindFile 条目（FilePath=首个，Files=全集，去重保序）。
func TestExtractItemsMultiFiles(t *testing.T) {
	items := []core.ClipboardItem{
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("file:///tmp/a.svg\nfile:///tmp/b.png")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/a.svg")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/b.png")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/c.txt")},
		}},
	}
	got := extractItems(items)
	if len(got) != 1 {
		t.Fatalf("expected exactly 1 file item, got %d", len(got))
	}
	item := got[0]
	if item.Kind != history.KindFile {
		t.Errorf("Kind = %v, want KindFile", item.Kind)
	}
	if item.FilePath != "/tmp/a.svg" {
		t.Errorf("FilePath = %q, want first path", item.FilePath)
	}
	if len(item.Files) != 3 {
		t.Fatalf("len(Files) = %d, want 3 (deduped)", len(item.Files))
	}
	want := []string{"/tmp/a.svg", "/tmp/b.png", "/tmp/c.txt"}
	for i, p := range want {
		if item.Files[i] != p {
			t.Errorf("Files[%d] = %q, want %q", i, item.Files[i], p)
		}
	}
	if item.Hash == "" {
		t.Error("Hash is empty")
	}
}

// TestExtractItemsSingleFileText 验证（回归）：单行 file:// 文本仍识别为
// 单文件条目，Files 回填 [FilePath]。
func TestExtractItemsSingleFileText(t *testing.T) {
	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("file:///Users/thking/one.svg")},
		},
	}})
	if len(got) != 1 {
		t.Fatalf("expected exactly 1 file item, got %d", len(got))
	}
	item := got[0]
	if item.Kind != history.KindFile || item.FilePath != "/Users/thking/one.svg" {
		t.Errorf("item = %+v", item)
	}
	if len(item.Files) != 1 || item.Files[0] != "/Users/thking/one.svg" {
		t.Errorf("Files = %v, want [/Users/thking/one.svg]", item.Files)
	}
}

// TestExtractItemsMultiFileCRSeparatedNames 验证（第二十九轮）：访达复制多个
// 文件时，剪贴板文本表示是**用回车 \r 分隔**的文件名列表（不是 \n）——
// 必须被识别为「文件伴随表示」而抑制，否则会误判成「文本 + 文件」混合条目
// （列表出现文件名行、预览出现 4 行）。
func TestExtractItemsMultiFileCRSeparatedNames(t *testing.T) {
	got := extractItems([]core.ClipboardItem{
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///Users/thking/Downloads/a.svg")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///Users/thking/Downloads/b.png")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("a.svg\rb.png")},
		}},
	})
	if len(got) != 1 {
		t.Fatalf("多文件复制应只产出 1 条，got %d: %+v", len(got), got)
	}
	if got[0].Kind != history.KindFile {
		t.Fatalf("Kind = %v, want KindFile", got[0].Kind)
	}
	if got[0].Text != "" {
		t.Fatalf("文件名伴随文本应被抑制，Text = %q", got[0].Text)
	}
	if got[0].IsMixed() {
		t.Fatalf("不应是混合条目，got %+v", got[0])
	}
	if len(got[0].Files) != 2 {
		t.Fatalf("应含 2 个路径，got %+v", got[0].Files)
	}
}

// TestExtractItemsMixedTextAndFiles 验证（第二十八轮）：一次复制只产生一条
// 数据——剪贴板同时含独立文本与多个文件时只记**一条**条目：Kind=KindFile，
// 文本存 Text 字段、文件路径存 Files 字段（后端分开存，复制时再一起取出）。
func TestExtractItemsMixedTextAndFiles(t *testing.T) {
	got := extractItems([]core.ClipboardItem{
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("项目说明文档")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/report-a.pdf")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/report-b.pdf")},
		}},
	})
	if len(got) != 1 {
		t.Fatalf("一次复制应只产出 1 条，got %d: %+v", len(got), got)
	}
	if got[0].Kind != history.KindFile {
		t.Fatalf("Kind = %v, want KindFile", got[0].Kind)
	}
	if len(got[0].Files) != 2 ||
		got[0].Files[0] != "/tmp/report-a.pdf" || got[0].Files[1] != "/tmp/report-b.pdf" {
		t.Fatalf("条目应收集全部文件路径，got %+v", got)
	}
	// 混合条目：文本与文件同存一条（第二十八轮）
	if got[0].Text != "项目说明文档" {
		t.Fatalf("Text = %q, want 独立文本 %q", got[0].Text, "项目说明文档")
	}
	if !got[0].IsMixed() {
		t.Fatal("应为混合条目（IsMixed = true）")
	}
}

// TestExtractItemsMixedSingleFile 验证（第二十八轮）：文本 + 单文件同样记
// 一条混合条目（文本存 Text、路径存 Files），不额外记文本条目。
func TestExtractItemsMixedSingleFile(t *testing.T) {
	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("会议纪要")},
			{Type: "public.file-url", Data: []byte("file:///tmp/note.txt")},
		},
	}})
	if len(got) != 1 {
		t.Fatalf("应只产出 1 条，got %d: %+v", len(got), got)
	}
	if got[0].Text != "会议纪要" || len(got[0].Files) != 1 || got[0].Files[0] != "/tmp/note.txt" {
		t.Fatalf("混合条目应同时含文本与文件路径，got %+v", got[0])
	}
	if !got[0].IsMixed() {
		t.Fatal("应为混合条目（IsMixed = true）")
	}
}

// TestExtractItemsMixedStripsFileReps 验证（第二十八轮）：文本里夹带
// file:// URL 行或与文件路径相同的行时，这些属于「文件表示」应被剔除，
// 剩下的才是用户复制的独立文本（混合条目的文本部分）。
func TestExtractItemsMixedStripsFileReps(t *testing.T) {
	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("file:///tmp/a.txt\n真正的文本")},
			{Type: "public.file-url", Data: []byte("file:///tmp/a.txt")},
		},
	}})
	if len(got) != 1 {
		t.Fatalf("应只产出 1 条，got %d: %+v", len(got), got)
	}
	if got[0].Text != "真正的文本" {
		t.Fatalf("Text = %q, want %q（file:// 行属文件表示应剔除）", got[0].Text, "真正的文本")
	}
}

// TestExtractItemsPureTextUnchanged 验证（回归）：无文件时仍是纯文本条目。
func TestExtractItemsPureTextUnchanged(t *testing.T) {
	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("hello")},
		},
	}})
	if len(got) != 1 || got[0].Kind != history.KindText || got[0].Text != "hello" {
		t.Fatalf("纯文本应记 1 条文本条目，got %+v", got)
	}
}

// TestExtractItemsTextWithFileRep 验证（单文件变体，第二十八轮）：文本与
// 单个 file-url 同剪贴板时只记**一条**条目（混合条目：文本存 Text、路径存
// Files）——一次复制只产生一条数据（需求）。
func TestExtractItemsTextWithFileRep(t *testing.T) {
	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("just plain text")},
			{Type: "public.file-url", Data: []byte("file:///tmp/x.txt")},
		},
	}})
	if len(got) != 1 {
		t.Fatalf("应只产出 1 条，got %d: %+v", len(got), got)
	}
	if got[0].Kind != history.KindFile {
		t.Fatalf("Kind = %v, want KindFile", got[0].Kind)
	}
	if len(got[0].Files) != 1 || got[0].Files[0] != "/tmp/x.txt" {
		t.Fatalf("应为单文件条目（含全路径），got %+v", got)
	}
	if got[0].Text != "just plain text" || !got[0].IsMixed() {
		t.Fatalf("应为混合条目（文本 + 文件），got %+v", got[0])
	}
}

// TestExtractItemsMultiFileNamesConcatText 验证：访达/微信多文件复制时，剪贴板
// 文本表示是文件名无分隔符拼接（"Maccy.app.zippreview_png.png"），每个 item
// 也各带自己那份文件名文本——两种形态都只记一条多文件条目（全路径集合），
// 不额外记文件名文本条目（需求：每次复制只产生一条数据）。
func TestExtractItemsMultiFileNamesConcatText(t *testing.T) {
	// 形态1：文本是所有文件名无分隔符拼接
	got := extractItems([]core.ClipboardItem{
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///Users/thking/Downloads/Maccy.app.zip")},
			{Type: "public.utf8-plain-text", Data: []byte("Maccy.app.zippreview_png.png")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///Users/thking/Downloads/preview_png.png")},
		}},
	})
	if len(got) != 1 {
		t.Fatalf("多文件复制应只产出 1 条，got %d: %+v", len(got), got)
	}
	if got[0].Kind != history.KindFile || len(got[0].Files) != 2 {
		t.Fatalf("应为含 2 个路径的文件条目，got %+v", got)
	}

	// 形态2：每个 item 各带自己那份文件名文本
	got = extractItems([]core.ClipboardItem{
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/a.zip")},
			{Type: "public.utf8-plain-text", Data: []byte("a.zip")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/b.png")},
			{Type: "public.utf8-plain-text", Data: []byte("b.png")},
		}},
	})
	if len(got) != 1 {
		t.Fatalf("多文件复制应只产出 1 条，got %d: %+v", len(got), got)
	}
	if got[0].Kind != history.KindFile || len(got[0].Files) != 2 {
		t.Fatalf("应为含 2 个路径的文件条目，got %+v", got)
	}
}

// TestExtractItemsMultiFileSecondPollNoTextEntry 验证：访达多文件复制可能
// 分两次写入剪贴板（先文件引用、后附带文件名文本）——第二次轮询不得新增
// 文件名文本条目，否则一次复制在列表里会出现两条。
func TestExtractItemsMultiFileSecondPollNoTextEntry(t *testing.T) {
	// 第一次：只有文件引用
	first := extractItems([]core.ClipboardItem{
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/a.zip")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/b.png")},
		}},
	})
	if len(first) != 1 || first[0].Kind != history.KindFile {
		t.Fatalf("第一次应只记 1 条文件条目，got %+v", first)
	}
	// 第二次：附带文件名文本（拼接形式）
	second := extractItems([]core.ClipboardItem{
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/a.zip")},
			{Type: "public.utf8-plain-text", Data: []byte("a.zipb.png")},
		}},
		{Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///tmp/b.png")},
		}},
	})
	if len(second) != 1 || second[0].Kind != history.KindFile {
		t.Fatalf("第二次轮询仍应只记 1 条文件条目（不新增文件名文本条目），got %+v", second)
	}
}

// ─── 第十四轮（TDD 红灯）───

// TestResolveInodeAlias 验证（第十四轮需求）：macOS 内核文件引用路径
// （/.file/id=<inode>，微信等应用写入剪贴板的 file URL 形式）解析为真实
// 文件系统全路径；非引用路径与解析失败（文件已删除等）原样返回。
func TestResolveInodeAlias(t *testing.T) {
	// 非内核引用路径：原样返回（不触碰文件系统）
	if got := resolveInodeAlias("/tmp/a.txt"); got != "/tmp/a.txt" {
		t.Fatalf("普通路径应原样返回，got %q", got)
	}

	// 内核引用路径但文件已不存在：回退原地址（内部地址兜底，用户允许）
	const missing = "/.file/id=999999999.999999999"
	if got := resolveInodeAlias(missing); got != missing {
		t.Fatalf("不可解析的引用路径应回退原地址，got %q", got)
	}

	// 内核调用链验证：realPathViaFGetpath 对真实存在的文件返回其真实路径
	// （覆盖 open + fcntl(F_GETPATH) 主路径；/.file/id= 的真实解析由同一
	// 内核调用完成，真实 inode 别名无法在单测构造，交用户实测微信复制）
	dir := t.TempDir()
	path := filepath.Join(dir, "真实文件.docx")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	real, err := realPathViaFGetpath(path)
	if err != nil {
		t.Fatalf("fcntl F_GETPATH 不应报错: %v", err)
	}
	// F_GETPATH 返回物理路径（/var/folders 是 /private/var/folders 的
	// 软链），与 EvalSymlinks 的结果语义一致
	want, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	if real != want {
		t.Fatalf("F_GETPATH 应返回真实路径 %q，got %q", want, real)
	}

	// open 失败：返回错误
	if _, err := realPathViaFGetpath(filepath.Join(dir, "nope.txt")); err == nil {
		t.Fatal("不存在的文件应返回错误")
	}
}

// TestExtractItemsInodeAliasFileURL 验证（第十四轮需求）：内核引用 file URL
// 无法解析时仍产出文件条目并保留原地址（显示层负责隐藏内部 id）。
func TestExtractItemsInodeAliasFileURL(t *testing.T) {
	got := extractItems([]core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte("file:///.file/id=999999999.999999999")},
		},
	}})
	if len(got) != 1 {
		t.Fatalf("应产出 1 条文件条目，got %d", len(got))
	}
	item := got[0]
	if item.Kind != history.KindFile {
		t.Errorf("Kind = %v, want KindFile", item.Kind)
	}
	const want = "/.file/id=999999999.999999999"
	if item.FilePath != want {
		t.Errorf("FilePath = %q, want %q（解析失败回退原地址）", item.FilePath, want)
	}
}
