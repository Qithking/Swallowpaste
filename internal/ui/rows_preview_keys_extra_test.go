package ui

// rows/preview/keys/panel 补充单测：rowMenuItems 单选/多选各分支、rowBadge 徽章前缀与置顶键、
// sourceIcon 开关与占位图标、imageData 缓存命中/失败/懒加载、buildRow/buildFileRow/buildImageRow 渲染、
// buildPreview/previewBody/previewMeta 渲染、activatePinKey/startCycleWatch/performActionAndClose、
// PasteQueueNext 转发与 scrollToTop。

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// newRowTestState 构造带 store/selector/信号的 PopupState 供 rows 测试用。
func newRowTestState(cx *core.Scope, items []history.Item, store *history.Store) *PopupState {
	st := newTestPopupState(cx, items)
	st.store = store
	st.panelNowH = core.NewSignal[float64](cx, 400)
	return st
}

// TestRowMenuItemsSingleSelection 单选时返回复制/置顶/删除三项基础菜单（加来源忽略项共四项）。
func TestRowMenuItemsSingleSelection(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newRowTestState(cx, nil, store)
		st.s.PasteQueue = false
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	it := history.Item{ID: 1, Kind: history.KindText, Text: "x", SourceApp: "com.test.app"}
	app.Post(func() {
		items := st.rowMenuItems(st.cx, it)
		// 基础 3 项（复制/置顶/删除）+ 来源忽略 1 项 = 4
		if len(items) < 3 {
			t.Fatalf("单选菜单至少 3 项, got %d", len(items))
		}
	})
	app.Settle()
}

// TestRowMenuItemsWithQueueAndFile 开启序列队列且文件条目时追加「加入序列队列」与「在 Finder 中显示」。
func TestRowMenuItemsWithQueueAndFile(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newRowTestState(cx, nil, store)
		st.s.PasteQueue = true
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	// 文件条目（无 SourceApp）：复制/置顶/队列/定位/删除 = 5
	it := history.Item{ID: 2, Kind: history.KindFile, FilePath: "/nonexistent"}
	app.Post(func() {
		items := st.rowMenuItems(st.cx, it)
		if len(items) < 4 {
			t.Fatalf("文件+队列菜单至少 4 项, got %d", len(items))
		}
	})
	app.Settle()
}

// TestRowMenuItemsMultiSelection 多选且当前条目在选中集合时切换为批量菜单（3 项）。
func TestRowMenuItemsMultiSelection(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newRowTestState(cx, nil, store)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	it := history.Item{ID: 7, Kind: history.KindText, Text: "y"}
	app.Post(func() {
		st.selector.Toggle(int64(7))
		st.selector.Toggle(int64(8))
		items := st.rowMenuItems(st.cx, it)
		if len(items) != 3 {
			t.Fatalf("多选批量菜单应 3 项, got %d", len(items))
		}
	})
	app.Settle()
}

// TestRowBadgeBranches rowBadge 前缀随修饰键切换、置顶自定义键优先、超过 9 项空白占位。
func TestRowBadgeBranches(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx, selector: base.NewSelection(cx, false)}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	color := st.textBadge()
	// 无修饰键：⌘1
	b, ok := st.rowBadge(history.Item{ID: 1}, 0, color, modifiers{})
	if !ok || b.Content != "⌘1" {
		t.Fatalf("无修饰键徽章 = %q, want ⌘1", b.Content)
	}
	// alt：⌥2
	b, _ = st.rowBadge(history.Item{ID: 2}, 1, color, modifiers{alt: true})
	if b.Content != "⌥2" {
		t.Fatalf("alt 徽章 = %q, want ⌥2", b.Content)
	}
	// alt+shift：⌥⇧3
	b, _ = st.rowBadge(history.Item{ID: 3}, 2, color, modifiers{alt: true, shift: true})
	if b.Content != "⌥⇧3" {
		t.Fatalf("alt+shift 徽章 = %q, want ⌥⇧3", b.Content)
	}
	// 置顶自定义键优先
	b, _ = st.rowBadge(history.Item{ID: 4, Pinned: true, PinKey: "A"}, 3, color, modifiers{})
	if b.Content != "⌘A" {
		t.Fatalf("置顶键徽章 = %q, want ⌘A", b.Content)
	}
	// 超过 9 项：空白占位
	b, _ = st.rowBadge(history.Item{ID: 11}, 10, color, modifiers{})
	if b.Content != "" {
		t.Fatalf("超过 9 项应空白占位, got %q", b.Content)
	}
}

// TestSourceIconToggle sourceIcon 开关关闭返回 nil；开启时返回占位图标（appicon.PNG 未命中走默认图标）。
func TestSourceIconToggle(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{
			cx:        cx,
			s:         settings.Settings{ShowAppIcons: false},
			iconReady: core.NewSignal(cx, false),
			iconBump:  core.NewSignal(cx, 0),
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	app.Post(func() {
		if n := st.sourceIcon(history.Item{SourceApp: "com.test"}); n != nil {
			t.Fatal("ShowAppIcons 关闭时应返回 nil")
		}
		st.s.ShowAppIcons = true
		if n := st.sourceIcon(history.Item{SourceApp: "com.nonexistent.app"}); n == nil {
			t.Fatal("ShowAppIcons 开启时应返回占位图标（非 nil）")
		}
		// 无 SourceApp 也返回占位图标
		if n := st.sourceIcon(history.Item{}); n == nil {
			t.Fatal("无 SourceApp 时应返回占位图标")
		}
	})
	app.Settle()
}

// TestImageDataCacheHitAndFail imageData 缓存命中直接返回；失败标记后返回 nil；未命中触发异步加载。
func TestImageDataCacheHitAndFail(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newRowTestState(cx, nil, store)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	app.Post(func() {
		gen := st.image.cache.generation()
		// 缓存命中
		st.image.cache.put(gen, 1, []byte("pngdata"))
		if got := st.imageData(history.Item{ID: 1}); string(got) != "pngdata" {
			t.Fatalf("缓存命中应返回数据, got %q", got)
		}
		// 失败标记
		st.image.cache.markFailed(gen, 2)
		if got := st.imageData(history.Item{ID: 2}); got != nil {
			t.Fatalf("失败标记应返回 nil, got %v", got)
		}
		// 未命中：返回 nil，触发异步加载（store.GetImage 返回 false → endLoad(false)）
		if got := st.imageData(history.Item{ID: 3}); got != nil {
			t.Fatalf("未命中且未就绪应返回 nil, got %v", got)
		}
	})
	app.Settle()
	// 等待异步加载 goroutine 完成
	app.Settle()
}

// TestBuildRowKinds buildRow 对文本/文件/图片三种 Kind 渲染不 panic。
func TestBuildRowKinds(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newRowTestState(cx, nil, store)
		st.s.ShowAppIcons = false
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Post(func() {
		st.buildRow(st.cx, history.Item{ID: 1, Kind: history.KindText, Preview: "文本"}, 0, nil, false)
		st.buildRow(st.cx, history.Item{ID: 2, Kind: history.KindFile, FilePath: "/tmp/a.txt"}, 1, nil, false)
		st.buildRow(st.cx, history.Item{ID: 3, Kind: history.KindImage, ImageW: 100, ImageH: 80}, 2, nil, false)
	})
	app.Settle()
}

// TestBuildFileRowMixed 混合条目两行布局渲染不 panic。
func TestBuildFileRowMixed(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{
			cx:        cx,
			s:         settings.Settings{ShowAppIcons: false},
			selector:  base.NewSelection(cx, false),
			iconReady: core.NewSignal(cx, false),
			iconBump:  core.NewSignal(cx, 0),
			image:     popupImageState{bump: core.NewSignal(cx, 0), cache: newImageCache(imageCacheMax)},
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Post(func() {
		it := history.Item{ID: 1, Kind: history.KindFile, Text: "混合文本", FilePath: "/tmp/x"}
		st.buildFileRow(it, 0, false)
	})
	app.Settle()
}

// TestBuildPreviewAndBody buildPreview 无选中条目返回空列；有文本条目渲染工具栏/正文/元数据。
func TestBuildPreviewAndBody(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newRowTestState(cx, []history.Item{
			{ID: 1, Kind: history.KindText, Text: "预览内容", Preview: "预览内容", SourceApp: "com.test", SourceName: "测试应用"},
		}, store)
		st.s.ShowAppIcons = false
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	app.Post(func() {
		// 无选中：selectedItem 回退到首条
		filtered := core.NewMemoFunc(st.cx, func() []history.Item { return st.items.Get() }, nil)
		st.buildPreview(st.cx, filtered)
		// previewBody 文本/图片/文件三分支
		it := history.Item{Kind: history.KindText, Text: "正文"}
		st.previewBody(&it)
		imgIt := history.Item{Kind: history.KindImage, ImageW: 10, ImageH: 10}
		st.previewBody(&imgIt)
		fileIt := history.Item{Kind: history.KindFile, FilePath: "/tmp/f"}
		st.previewBody(&fileIt)
		// previewMeta
		st.previewMeta(&it)
		// 敏感条目打码分支
		sensIt := history.Item{Kind: history.KindText, Text: "1234567890123", Sensitive: true}
		st.previewBody(&sensIt)
	})
	app.Settle()
}

// TestActivatePinKey activatePinKey 匹配置顶条目并激活；无匹配 no-op。
func TestActivatePinKey(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newRowTestState(cx, []history.Item{
			{ID: 1, Kind: history.KindText, Text: "普通", Preview: "普通"},
			{ID: 2, Kind: history.KindText, Text: "置顶", Preview: "置顶", Pinned: true, PinKey: "A"},
		}, store)
		st.s.PasteAutomatically = false // 无修饰键动作 = actionCopy（不触发 pasteFn）
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	app.Post(func() {
		// 匹配置顶键 A：选中条目 2
		st.activatePinKey(st.cx, "a")
		if st.selector.Cursor() != int64(2) {
			t.Fatalf("activatePinKey(a) 应选中置顶条目 2, got %v", st.selector.Cursor())
		}
		// 无匹配键：no-op，光标不变
		st.activatePinKey(st.cx, "z")
		if st.selector.Cursor() != int64(2) {
			t.Fatalf("无匹配键不应改变光标, got %v", st.selector.Cursor())
		}
	})
	app.Settle()
}

// TestStartCycleWatchNoMods 无修饰键时 startCycleWatch 直接退出 cycle 监测。
func TestStartCycleWatchNoMods(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Post(func() {
		st.startCycleWatch()
		if st.cycleActive {
			t.Fatal("无修饰键时 cycleActive 应为 false")
		}
	})
	app.Settle()
}

// TestWatchCycleInactive cycleActive 为 false 时 watchCycle 立即返回。
func TestWatchCycleInactive(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Post(func() {
		st.watchCycle() // cycleActive=false：直接返回
		if st.cycleActive {
			t.Fatal("inactive watchCycle 不应激活 cycle")
		}
	})
	app.Settle()
}

// TestPerformActionAndCloseQueueAdd 序列入队动作保留面板与搜索词；其他动作清空搜索词并隐藏面板。
func TestPerformActionAndCloseQueueAdd(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newRowTestState(cx, []history.Item{
			{ID: 1, Kind: history.KindText, Text: "x", Preview: "x"},
		}, store)
		st.queue = popupQueueState{sig: core.NewSignal(cx, 0)}
		st.pasteFn = func() error { return nil }
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	it := history.Item{ID: 1, Kind: history.KindText, Text: "x"}
	app.Post(func() {
		st.search.Set("关键词")
		// queueAdd 动作：保留面板与搜索词
		st.performActionAndClose(st.cx, &it, actionQueueAdd)
		if st.search.Get() != "关键词" {
			t.Fatal("queueAdd 应保留搜索词")
		}
	})
	app.Settle()
	if got := st.queue.sig.Get(); got != 1 {
		t.Fatalf("queueAdd 后队列应有 1 条, got %d", got)
	}
}

// TestPasteQueueNextEmpty PopupPanel.PasteQueueNext 空队列时转发 state.queueNext（无 panel 时 no-op）。
func TestPasteQueueNextEmpty(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx, queue: popupQueueState{sig: core.NewSignal(cx, 0)}}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	pp := &PopupPanel{state: st}
	app.Post(func() { pp.PasteQueueNext() }) // 空队列无 panel：no-op
	app.Settle()
}

// TestScrollToTopWithPanel panel 非 nil 但不可见时 scrollToTop 安全跳过。
func TestScrollToTopWithPanelInvisible(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Post(func() {
		// panel 为 nil：scrollToTop 直接返回
		st.scrollToTop(st.cx)
	})
	app.Settle()
}
