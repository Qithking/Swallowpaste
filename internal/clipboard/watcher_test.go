package clipboard

// watcher 接口层行为测试（r126，spec: .work/specs/linux-event-watcher.md）：
// startWatcher 决策（独占停轮询/失败与不支持回退）、Cleanup→Stop 链、事件路径入库与去重。

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// fakeWatcher 可编程监听器 fake：控制 Start 成败，记录 onChange 与 Stop。
type fakeWatcher struct {
	startErr error
	mu       sync.Mutex
	onChange func()
	stopped  bool
}

func (f *fakeWatcher) Start(_ *core.Scope, onChange func()) error {
	f.mu.Lock()
	f.onChange = onChange
	f.mu.Unlock()
	return f.startErr
}

func (f *fakeWatcher) Stop() { f.mu.Lock(); f.stopped = true; f.mu.Unlock() }

func (f *fakeWatcher) isStopped() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.stopped }

func (f *fakeWatcher) fire() {
	f.mu.Lock()
	cb := f.onChange
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func withHook(t *testing.T, w clipboardWatcher) {
	t.Helper()
	watcherHook = func() clipboardWatcher { return w }
	t.Cleanup(func() { watcherHook = nil })
}

// TestStartWatcherExclusiveStopsPolling 事件独占生效：轮询停止、事件回调挂接可用。
func TestStartWatcherExclusiveStopsPolling(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	var fired int32
	var pollActive bool
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pollActive = startWatcher(cx, func() { atomic.AddInt32(&fired, 1) })
		fw.fire()
		return nil
	})
	if pollActive {
		t.Error("事件独占生效后轮询应停止")
	}
	if atomic.LoadInt32(&fired) != 1 {
		t.Error("事件触发应调用 onChange")
	}
}

// TestStartWatcherCleanupStops 作用域销毁触发 Cleanup→Stop 链（spec：Stop 后无残留）。
func TestStartWatcherCleanupStops(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	var cx *core.Scope
	nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		startWatcher(cx, func() {})
		return nil
	})
	cx.Dispose()
	if !fw.isStopped() {
		t.Error("作用域销毁应触发 watcher.Stop")
	}
}

// TestStartWatcherErrorFallsBackPolling 初始化失败：回退轮询。
func TestStartWatcherErrorFallsBackPolling(t *testing.T) {
	withHook(t, &fakeWatcher{startErr: errors.New("no backend")})
	var pollActive bool
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pollActive = startWatcher(cx, func() {})
		return nil
	})
	if !pollActive {
		t.Error("初始化失败应回退轮询")
	}
}

// TestStartWatcherNilFallsBackPolling 平台不支持（nil watcher）：回退轮询。
func TestStartWatcherNilFallsBackPolling(t *testing.T) {
	withHook(t, nil)
	var pollActive bool
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pollActive = startWatcher(cx, func() {})
		return nil
	})
	if !pollActive {
		t.Error("nil watcher 应回退轮询")
	}
}

// TestStartPollerEventIngestDedup 事件路径入库与去重：fire 入库新内容，同内容重复复制被门控跳过。
// nsgotest 的 SetClipboard（graph 命令）与 cx.Post（回调入队）都需 Settle 推进引擎才生效。
func TestStartPollerEventIngestDedup(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPoller(cx, settings.Settings{}, store, func() { atomic.AddInt32(&recorded, 1) }, nil, nil, nil, nil, nil, nil, nil)
		return nil
	})

	app.Post(func() { cx.SetClipboard("事件内容甲") })
	app.Settle() // 剪贴板写入生效（ChangeCount=1）
	fw.fire()    // 事件 → cx.Post(checkAndProcess) 入队
	app.Settle() // drain：序列号门控 → 读取 → 入库 → onRecord
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("事件触发应入库一次，recorded=%d", atomic.LoadInt32(&recorded))
	}
	if items := store.List(10); len(items) != 1 || items[0].Text != "事件内容甲" {
		t.Fatalf("应入库 1 条文本，got %+v", items)
	}

	app.Post(func() { cx.SetClipboard("事件内容甲") }) // 同内容重复复制：计数变化但 hash 相同
	app.Settle()
	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("同内容重复复制不应入库，recorded=%d", atomic.LoadInt32(&recorded))
	}
}

// TestStartPollerPausedSkips 暂停记录时事件不入库（§3 ignoreEvents）。
func TestStartPollerPausedSkips(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPoller(cx, settings.Settings{}, store, func() { atomic.AddInt32(&recorded, 1) }, func() bool { return true }, nil, nil, nil, nil, nil, nil)
		return nil
	})

	app.Post(func() { cx.SetClipboard("暂停内容") })
	app.Settle()
	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 0 {
		t.Fatalf("暂停记录时不应入库，recorded=%d", atomic.LoadInt32(&recorded))
	}
	if items := store.List(10); len(items) != 0 {
		t.Fatalf("暂停记录时 store 应为空，got %+v", items)
	}
}

// TestStartPollerIgnoreSourceSkips 来源应用命中忽略名单时整批不入库（r132 ①），
// 且不污染判重基线：名单移除后同内容可正常入库。
func TestStartPollerIgnoreSourceSkips(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	ignored := atomic.Bool{}
	ignored.Store(true)
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPoller(cx, settings.Settings{}, store, func() { atomic.AddInt32(&recorded, 1) }, nil, nil,
			func(string) bool { return ignored.Load() }, nil, nil, nil, nil)
		return nil
	})

	app.Post(func() { cx.SetClipboard("被忽略的内容") })
	app.Settle()
	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 0 {
		t.Fatalf("命中忽略名单的来源不应入库，recorded=%d", atomic.LoadInt32(&recorded))
	}
	if items := store.List(10); len(items) != 0 {
		t.Fatalf("命中忽略名单时 store 应为空，got %+v", items)
	}

	// 名单移除后同内容可入库（忽略分支未更新 lastHash 判重基线）；重新写剪贴板使序列号变化过门控
	ignored.Store(false)
	app.Post(func() { cx.SetClipboard("被忽略的内容") })
	app.Settle()
	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("名单移除后同内容应可入库，recorded=%d", atomic.LoadInt32(&recorded))
	}
	if items := store.List(10); len(items) != 1 || items[0].Text != "被忽略的内容" {
		t.Fatalf("名单移除后应入库 1 条，got %+v", items)
	}
}

// TestStartPollerSensitiveDrop 敏感命中且 Drop 处置时不入库（能力扩展 15）。
func TestStartPollerSensitiveDrop(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPoller(cx, settings.Settings{}, store, func() { atomic.AddInt32(&recorded, 1) }, nil, nil, nil, nil, nil,
			func(it history.Item) (bool, bool) { return true, true }, nil)
		return nil
	})

	app.Post(func() { cx.SetClipboard("12345678") })
	app.Settle()
	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 0 {
		t.Fatalf("敏感 Drop 不应入库，recorded=%d", recorded)
	}
	if items := store.List(10); len(items) != 0 {
		t.Fatalf("敏感 Drop 时 store 应为空，got %+v", items)
	}
}

// TestStartPollerSensitiveMask 敏感命中且 Mask 处置时入库并带 Sensitive 标记（能力扩展 15）。
func TestStartPollerSensitiveMask(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPoller(cx, settings.Settings{}, store, func() { atomic.AddInt32(&recorded, 1) }, nil, nil, nil, nil, nil,
			func(it history.Item) (bool, bool) { return true, false }, nil)
		return nil
	})

	app.Post(func() { cx.SetClipboard("12345678") })
	app.Settle()
	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("敏感 Mask 应入库一次，recorded=%d", recorded)
	}
	items := store.List(10)
	if len(items) != 1 {
		t.Fatalf("敏感 Mask 应入库 1 条，got %+v", items)
	}
	if !items[0].Sensitive {
		t.Fatal("入库条目应带 Sensitive 标记")
	}
}

// mockReader 可注入假读取器（P7-8.2）：固定返回序列号与条目，验证 StartPollerWithReader 注入路径。
type mockReader struct {
	mu    sync.Mutex
	count int64
	items []core.ClipboardItem
	err   error
}

func (r *mockReader) setCount(c int64) { r.mu.Lock(); r.count = c; r.mu.Unlock() }
func (r *mockReader) setErr(e error)   { r.mu.Lock(); r.err = e; r.mu.Unlock() }

func (r *mockReader) ChangeCount(callback func(count int64)) {
	r.mu.Lock()
	c := r.count
	r.mu.Unlock()
	callback(c)
}

func (r *mockReader) ReadItems(callback func(items []core.ClipboardItem, err error)) {
	r.mu.Lock()
	items, err := r.items, r.err
	r.mu.Unlock()
	callback(items, err)
}

// TestStartPollerWithReaderMock 注入 mock reader：入库内容完全由 mock 提供，err 时静默跳过（P7-8.2 统一测试入口）。
func TestStartPollerWithReaderMock(t *testing.T) {
	fw := &fakeWatcher{}
	withHook(t, fw)
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 50)
	t.Cleanup(func() { store.Close() })
	var recorded int32
	reader := &mockReader{items: []core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{{Type: "public.utf8-plain-text", Data: []byte("mock 注入文本")}},
	}}}
	reader.setCount(1)
	var cx *core.Scope
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		StartPollerWithReader(cx, settings.Settings{}, store, reader,
			func() { atomic.AddInt32(&recorded, 1) }, nil, nil, nil, nil, nil, nil, nil)
		return nil
	})

	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("mock reader 内容应入库一次，recorded=%d", atomic.LoadInt32(&recorded))
	}
	if items := store.List(10); len(items) != 1 || items[0].Text != "mock 注入文本" {
		t.Fatalf("应入库 mock 提供的 1 条文本，got %+v", items)
	}

	// err 路径：序列号变化过门控后读取失败，静默返回不入库（回退由 autoReader 内部处理）
	reader.setCount(2)
	reader.setErr(errors.New("mock read error"))
	fw.fire()
	app.Settle()
	if atomic.LoadInt32(&recorded) != 1 {
		t.Fatalf("读取失败不应入库，recorded=%d", atomic.LoadInt32(&recorded))
	}
	if items := store.List(10); len(items) != 1 {
		t.Fatalf("读取失败时 store 应保持 1 条，got %+v", items)
	}
}
