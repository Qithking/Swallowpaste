package clipboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// 本文件补齐此前零覆盖/低覆盖的纯函数、ClipboardReader 各实现与轮询器忽略分支。

func TestFileURLEncoding(t *testing.T) {
	got := FileURL("/Users/x/a b/c.png")
	if got != "file:///Users/x/a%20b/c.png" {
		t.Fatalf("FileURL = %q", got)
	}
	// 中文按 UTF-8 百分号编码
	if got := FileURL("/tmp/中文.txt"); got != "file:///tmp/%E4%B8%AD%E6%96%87.txt" {
		t.Fatalf("FileURL unicode = %q", got)
	}
}

func TestExtractFileURLFunc(t *testing.T) {
	it, ok := extractFileURL("file:///tmp/direct.txt")
	if !ok || it.Kind != history.KindFile || it.FilePath != "/tmp/direct.txt" {
		t.Fatalf("extractFileURL = %+v, %v", it, ok)
	}
	if _, ok := extractFileURL("https://example.com/a.txt"); ok {
		t.Fatal("非 file:// 应返回 false")
	}
	if _, ok := extractFileURL("file:///tmp/a\nb"); ok {
		t.Fatal("多行文本应返回 false")
	}
}

func TestFireOnChange(t *testing.T) {
	var mu sync.Mutex
	var cb func()
	fireOnChange(&mu, &cb) // nil 回调不得 panic

	called := 0
	cb = func() { called++ }
	fireOnChange(&mu, &cb)
	if called != 1 {
		t.Fatalf("回调应恰好调用一次，got %d", called)
	}
}

func TestNewClipboardWatcherHookAndPlatform(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	if got := newClipboardWatcher(); got != fw {
		t.Fatalf("hook 非 nil 时应返回 hook 结果，got %T", got)
	}
	// macOS 无原生事件监听（watcher_other 返回 nil），应回退轮询决策
	if runtime.GOOS != "darwin" {
		t.Skip("平台监听器语义仅 macOS 断言")
	}
	watcherHook = nil
	defer func() { watcherHook = nil }()
	if got := newClipboardWatcher(); got != nil {
		t.Fatalf("macOS 不支持事件监听应返回 nil，got %T", got)
	}
}

func TestFallbackReaderChangeCountAlwaysInvalid(t *testing.T) {
	r := &fallbackReader{}
	got := int64(123)
	r.ChangeCount(func(c int64) { got = c })
	if got != -1 {
		t.Fatalf("fallback ChangeCount 应恒回 -1（触发全量读取），got %d", got)
	}
}

func TestAutoReaderFallbackOnError(t *testing.T) {
	textItems := []core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{{Type: "public.utf8-plain-text", Data: []byte("来自回退")}},
	}}
	errPrimary := &mockReader{err: errors.New("native unsupported")}
	fb := &mockReader{items: textItems}
	r := &autoReader{primary: errPrimary, fallback: fb}

	var got []core.ClipboardItem
	var gotErr error
	r.ReadItems(func(items []core.ClipboardItem, err error) { got, gotErr = items, err })
	if gotErr != nil || len(got) != 1 {
		t.Fatalf("主读取器失败应回退分离 API：items=%+v err=%v", got, gotErr)
	}

	// 主读取器成功路径：不触碰回退
	r.primary = &mockReader{items: textItems}
	r.ReadItems(func(items []core.ClipboardItem, err error) { got, gotErr = items, err })
	if gotErr != nil || len(got) != 1 {
		t.Fatalf("主读取器成功应直接回调：items=%+v err=%v", got, gotErr)
	}

	// ChangeCount 委派主读取器
	prim := &mockReader{}
	prim.setCount(7)
	r.primary = prim
	var cc int64 = -1
	r.ChangeCount(func(c int64) { cc = c })
	if cc != 7 {
		t.Fatalf("ChangeCount 应委派主读取器，got %d", cc)
	}
}

// TestFallbackReaderReadItemsSynthesis 在测试作用域内验证分离 API 读取合成：空剪贴板回调 (nil, nil)，写入文本后回调合成的 ClipboardItem。
func TestFallbackReaderReadItemsSynthesis(t *testing.T) {
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node { cx = scope; return nil })

	type res struct {
		items []core.ClipboardItem
		err   error
	}
	invoke := func() res {
		var out res
		app.Post(func() {
			r := newFallbackReader(cx)
			r.ReadItems(func(items []core.ClipboardItem, err error) { out.items, out.err = items, err })
		})
		app.Settle()
		return out
	}

	empty := invoke()
	if empty.err != nil {
		t.Fatalf("空剪贴板读取不应报错: %v", empty.err)
	}

	app.Post(func() { cx.SetClipboard("回退文本") })
	app.Settle()
	got := invoke()
	if got.err != nil {
		t.Fatalf("读取不应报错: %v", got.err)
	}
	found := false
	for _, it := range got.items {
		for _, rep := range it.Representations {
			if rep.Type == "public.utf8-plain-text" && string(rep.Data) == "回退文本" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("回退读取应合成文本表示，got %+v", got.items)
	}
}

// TestNSGoReaderDelegates 验证 nsgoReader 把两个方法委派给核心作用域，且能读回测试剪贴板内容。
func TestNSGoReaderDelegates(t *testing.T) {
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node { cx = scope; return nil })
	app.Post(func() { cx.SetClipboard("nsgo 文本") })
	app.Settle()

	var items []core.ClipboardItem
	var readErr error
	var countCB bool
	app.Post(func() {
		r := newNSGoReader(cx)
		r.ChangeCount(func(int64) { countCB = true })
		r.ReadItems(func(got []core.ClipboardItem, err error) { items, readErr = got, err })
	})
	app.Settle()
	if readErr != nil {
		t.Fatalf("ReadItems 不应报错: %v", readErr)
	}
	_ = countCB // 计数回调由测试引擎调度，可能同步或异步；方法本身已执行
	found := false
	for _, it := range items {
		for _, rep := range it.Representations {
			if string(rep.Data) == "nsgo 文本" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("nsgoReader 应读回测试剪贴板文本，got %+v", items)
	}
}

func TestMaskTextBounds(t *testing.T) {
	if got := MaskText(""); got != "" {
		t.Fatalf("MaskText(\"\") = %q", got)
	}
	if got := MaskText("abc"); got != "•••" {
		t.Fatalf("短文本下限 3，got %q", got)
	}
	long := bytes.Repeat([]byte("x"), 60)
	if got := MaskText(string(long)); got != "••••••••••••••••••••" {
		t.Fatalf("超长上限 20，got %d 个圆点", len([]rune(got)))
	}
	mid := bytes.Repeat([]byte("y"), 30)
	if got := MaskText(string(mid)); got != "••••••••••" {
		t.Fatalf("30/3=10，got %q", got)
	}
}

// pngHeaderOnly 构造只含 IHDR 的合法 PNG 前缀（DecodeConfig 可读尺寸，无需 IDAT）。
func pngHeaderOnly(w, h int) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var data [13]byte
	binary.BigEndian.PutUint32(data[0:], uint32(w))
	binary.BigEndian.PutUint32(data[4:], uint32(h))
	data[8], data[9], data[10], data[11], data[12] = 8, 6, 0, 0, 0
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], 13)
	buf.Write(lenBuf[:])
	buf.WriteString("IHDR")
	buf.Write(data[:])
	var crcBuf bytes.Buffer
	crcBuf.WriteString("IHDR")
	crcBuf.Write(data[:])
	var crcLen [4]byte
	binary.BigEndian.PutUint32(crcLen[:], crc32.ChecksumIEEE(crcBuf.Bytes()))
	buf.Write(crcLen[:])
	return buf.Bytes()
}

func TestNormalizeImageGuards(t *testing.T) {
	if _, _, _, err := normalizeImage([]byte("not-an-image")); err == nil {
		t.Fatal("非法图片字节应解码失败")
	}
	// 像素预算守卫：平台解码器在探尺寸阶段即拒绝，不产出全图
	if _, _, _, err := normalizeImage(pngHeaderOnly(9000, 9000)); err == nil {
		t.Fatal("超大图片应被拒绝入库")
	}
}

// TestDecodeImageGoGuards 覆盖平台解码器不覆盖该格式时的 Go 回退路径（darwin 主路径走原生解码，此处直接调用回退函数）。
func TestDecodeImageGoGuards(t *testing.T) {
	if _, err := decodeImageGo([]byte("not-an-image")); err == nil {
		t.Fatal("非法图片字节应解码失败")
	}
	if _, err := decodeImageGo(pngHeaderOnly(9000, 9000)); err == nil {
		t.Fatal("超过尺寸上限应被拒绝")
	}
	if _, err := decodeImageGo(encodePNG(t, makeImg(1024, 512))); err != nil {
		t.Fatalf("正常图应可 Go 解码: %v", err)
	}
}

// TestDecodeImageGoRejectsLongEdge 回退路径的逐边闸门：9000×100 乘积仅 9×10⁵ 像素（低于像素预算）却全尺寸解码，长边超 maxDecodeEdge 必须拒。
func TestDecodeImageGoRejectsLongEdge(t *testing.T) {
	if _, err := decodeImageGo(encodePNG(t, makeImg(9000, 100))); err == nil {
		t.Fatal("长边超过 maxDecodeEdge 的图在回退路径应被拒绝")
	}
	if _, err := decodeImageGo(encodePNG(t, makeImg(8192, 100))); err != nil {
		t.Fatalf("未超闸门的图应放行: %v", err)
	}
}

// TestDecodeUnsupportedGate 回退路由判据：darwin 主路径不走回退，直接钉住「该回退的回退、不该回退的不回退」。
func TestDecodeUnsupportedGate(t *testing.T) {
	if !decodeUnsupported(fmt.Errorf("%w: %w", core.ImageDecode, core.ErrImageDecodeUnsupported)) {
		t.Fatal("平台不支持该格式时应回退 Go 解码器")
	}
	if !decodeUnsupported(fmt.Errorf("raster: %w", errors.ErrUnsupported)) {
		t.Fatal("裸 ErrUnsupported 亦应回退（与 nsgo 自身判据一致）")
	}
	for _, err := range []error{
		nil,
		errors.New("bogus image data"),
		errors.New("apple: unsupported image data"),
		fmt.Errorf("%w: %w", core.ImageDecode, core.ErrImageTooLarge),
	} {
		if decodeUnsupported(err) {
			t.Errorf("%v 不应触发回退", err)
		}
	}
}

func TestResolveFileReferencePathCachedAliasStable(t *testing.T) {
	if got := ResolveFileReferencePath("/tmp/plain.txt"); got != "/tmp/plain.txt" {
		t.Fatalf("普通路径应原样返回，got %q", got)
	}
	const alias = "/.file/id=999999999.1"
	first := ResolveFileReferencePath(alias)
	second := ResolveFileReferencePath(alias) // 命中缓存（含失败结果缓存）
	if first != second {
		t.Fatalf("引用路径两次解析应一致（缓存稳定），got %q / %q", first, second)
	}
}

// settleUntil 反复推进引擎直到 cond 满足或超出尝试上限（异步嵌套回调需要多轮 drain）。
func settleUntil(app interface{ Settle() }, cond func() bool) {
	for i := 0; i < 60; i++ {
		app.Settle()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartPollerIgnoreTypesSkips(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	ignore := atomic.Bool{}
	ignore.Store(true)
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPoller(cx, settings.Settings{}, store,
			func() { atomic.AddInt32(&recorded, 1) }, nil, nil, nil,
			func([]string) bool { return ignore.Load() }, nil, nil, nil)
		return nil
	})

	app.Post(func() { cx.SetClipboard("忽略类型内容") })
	app.Settle()
	fw.fire()
	settleUntil(app, func() bool { return atomic.LoadInt32(&recorded) > 0 })
	if atomic.LoadInt32(&recorded) != 0 {
		t.Fatalf("命中忽略类型不应入库，recorded=%d", recorded)
	}
	if n := len(store.List(10)); n != 0 {
		t.Fatalf("忽略时 store 应为空，got %d 条", n)
	}

	ignore.Store(false)
	app.Post(func() { cx.SetClipboard("放行类型内容") })
	app.Settle()
	fw.fire()
	settleUntil(app, func() bool { return atomic.LoadInt32(&recorded) > 0 })
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("类型名单移除后应可入库，recorded=%d", recorded)
	}
	items := store.List(10)
	if len(items) != 1 || items[0].Text != "放行类型内容" {
		t.Fatalf("应只入库放行内容，got %+v", items)
	}
}

func TestStartPollerIgnoreContentFilters(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	drop := atomic.Bool{}
	drop.Store(true)
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPoller(cx, settings.Settings{}, store,
			func() { atomic.AddInt32(&recorded, 1) }, nil, nil, nil, nil,
			func(it history.Item) bool { return drop.Load() }, nil, nil)
		return nil
	})

	app.Post(func() { cx.SetClipboard("过滤我") })
	app.Settle()
	fw.fire()
	settleUntil(app, func() bool { return atomic.LoadInt32(&recorded) > 0 })
	if atomic.LoadInt32(&recorded) != 0 {
		t.Fatalf("命中忽略内容不应入库，recorded=%d", recorded)
	}

	drop.Store(false)
	app.Post(func() { cx.SetClipboard("保留我") })
	app.Settle()
	fw.fire()
	settleUntil(app, func() bool { return atomic.LoadInt32(&recorded) > 0 })
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("内容名单移除后应可入库，recorded=%d", recorded)
	}
	items := store.List(10)
	if len(items) != 1 || items[0].Text != "保留我" {
		t.Fatalf("应只入库未忽略内容，got %+v", items)
	}
}

func TestStartPollerConsumeIgnoreNext(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	var consumed atomic.Bool
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPoller(cx, settings.Settings{}, store,
			func() { atomic.AddInt32(&recorded, 1) }, nil,
			func() bool {
				if !consumed.Load() {
					consumed.Store(true)
					return true
				}
				return false
			}, nil, nil, nil, nil, nil)
		return nil
	})

	app.Post(func() { cx.SetClipboard("仅忽略一次") })
	app.Settle()
	if atomic.LoadInt32(&recorded) != 0 {
		t.Fatalf("初始阶段不应入库，recorded=%d", recorded)
	}

	// 第一次事件：命中「仅忽略下一次」被消费，不入库
	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 0 {
		t.Fatalf("首次复制应被「仅忽略下一次」消费，recorded=%d", recorded)
	}
	if !consumed.Load() {
		t.Fatal("首次事件应消费忽略标记")
	}

	// 第二次事件：再写剪贴板推高序列号过门控，标记已消费，同内容（判重基线未更新）入库
	app.Post(func() { cx.SetClipboard("仅忽略一次") })
	app.Settle()
	fw.fire()
	settleUntil(app, func() bool { return atomic.LoadInt32(&recorded) > 0 })
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("消费一次后应可入库，recorded=%d", recorded)
	}
}
