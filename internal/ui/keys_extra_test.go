package ui

// 键盘导航与搜索编辑补充单测：光标相对移动边界、首尾跳转、循环下移、光标下标查询、搜索词删尾字符/删尾单词。
// 通过 nsgotest 提供真实 core.Scope，信号读写与生产一致。

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

func newKeysTestPopup(t *testing.T, items []history.Item) (*PopupState, *nsgotest.App) {
	t.Helper()
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{
			cx:       cx,
			selector: base.NewSelection(cx, false),
			items:    core.NewSignalFunc(cx, items, nil),
			search:   core.NewSignal(cx, ""),
			// 关闭自动预览，避免键盘操作触发定时器副作用
			s: settings.Settings{OpenPreviewAutomatically: false},
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	return st, app
}

// TestFirstItemIDAndCursorIndex 首条 ID 与光标下标查询（无列表 / 无高亮 / 命中的分支）。
func TestFirstItemIDAndCursorIndex(t *testing.T) {
	st, app := newKeysTestPopup(t, []history.Item{{ID: 10}, {ID: 20}, {ID: 30}})

	if got := st.firstItemID(); got != int64(10) {
		t.Fatalf("firstItemID = %v, want 10", got)
	}
	if got := st.cursorIndex(); got != -1 {
		t.Fatalf("未设高亮时 cursorIndex = %d, want -1", got)
	}

	app.Post(func() { st.selector.SetCursor(int64(20)) })
	app.Settle()
	if got := st.cursorIndex(); got != 1 {
		t.Fatalf("cursorIndex = %d, want 1", got)
	}

	// 空列表：首条为 nil、下标恒 -1
	app.Post(func() { st.items.Set([]history.Item{}) })
	app.Settle()
	if got := st.firstItemID(); got != nil {
		t.Fatalf("空列表 firstItemID = %v, want nil", got)
	}
	if got := st.cursorIndex(); got != -1 {
		t.Fatalf("空列表 cursorIndex = %d, want -1", got)
	}
}

// TestMoveCursorBounds 相对移动在两端钳制；Start/End 跳转；循环下移到底回卷。
func TestMoveCursorBounds(t *testing.T) {
	st, app := newKeysTestPopup(t, []history.Item{{ID: 10}, {ID: 20}, {ID: 30}})

	app.Post(func() {
		st.selector.SetCursor(int64(10))
		st.moveCursor(1)
	})
	app.Settle()
	if got := st.selector.Cursor(); got != int64(20) {
		t.Fatalf("moveCursor(1) = %v, want 20", got)
	}

	app.Post(func() { st.moveCursor(5) }) // 末端钳制
	app.Settle()
	if got := st.selector.Cursor(); got != int64(30) {
		t.Fatalf("末端钳制 = %v, want 30", got)
	}

	app.Post(func() { st.moveCursor(-99) }) // 首端钳制
	app.Settle()
	if got := st.selector.Cursor(); got != int64(10) {
		t.Fatalf("首端钳制 = %v, want 10", got)
	}

	app.Post(func() { st.moveCursorToEnd() })
	app.Settle()
	if got := st.selector.Cursor(); got != int64(30) {
		t.Fatalf("moveCursorToEnd = %v, want 30", got)
	}

	app.Post(func() { st.moveCursorToStart() })
	app.Settle()
	if got := st.selector.Cursor(); got != int64(10) {
		t.Fatalf("moveCursorToStart = %v, want 10", got)
	}

	// cycleNext：底 → 回卷第一条
	app.Post(func() {
		st.selector.SetCursor(int64(30))
		st.cycleNext()
	})
	app.Settle()
	if got := st.selector.Cursor(); got != int64(10) {
		t.Fatalf("cycleNext 到底应回卷 10，got %v", got)
	}

	// 空列表：移动操作安全 no-op
	app.Post(func() {
		st.items.Set([]history.Item{})
		st.moveCursor(1)
		st.moveCursorToStart()
		st.moveCursorToEnd()
		st.cycleNext()
	})
	app.Settle()
}

// TestSearchEditingHelpers ⌃H 删末字符、⌃W 删末单词（含尾部空格先行剥离）；空词 no-op。
func TestSearchEditingHelpers(t *testing.T) {
	st, app := newKeysTestPopup(t, nil)

	app.Post(func() {
		st.search.Set("hello world")
		st.deleteSearchLastChar()
	})
	app.Settle()
	if got := st.search.Get(); got != "hello worl" {
		t.Fatalf("deleteSearchLastChar = %q, want hello worl", got)
	}

	app.Post(func() {
		st.search.Set("foo bar  ")
		st.deleteSearchLastWord()
	})
	app.Settle()
	if got := st.search.Get(); got != "foo " {
		t.Fatalf("deleteSearchLastWord(尾部空格) = %q, want \"foo \"（保留词前空格）", got)
	}

	app.Post(func() {
		st.search.Set("abc")
		st.deleteSearchLastWord()
	})
	app.Settle()
	if got := st.search.Get(); got != "" {
		t.Fatalf("deleteSearchLastWord(无空格) = %q, want 空", got)
	}

	// 空搜索词：两个删除操作均安全 no-op
	app.Post(func() {
		st.search.Set("")
		st.deleteSearchLastChar()
		st.deleteSearchLastWord()
	})
	app.Settle()
	if got := st.search.Get(); got != "" {
		t.Fatalf("空词删除后应为空，got %q", got)
	}
}
