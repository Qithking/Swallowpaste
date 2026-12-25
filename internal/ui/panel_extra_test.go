package ui

// 面板窗口委托与生命周期补充单测：PopupPanel 各注入/查询方法转发到 state、
// CloseStore 幂等（nil 安全 + 只关一次）、无托盘时 showAligned 的对齐方向计算、
// 无面板时 scrollToTop no-op。

import (
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/updater"
)

func newPanelTestPopup(t *testing.T) (*PopupPanel, *PopupState, *nsgotest.App) {
	t.Helper()
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{
			cx:         cx,
			image:      popupImageState{cache: newImageCache(imageCacheMax)},
			alignRight: core.NewSignal(cx, false),
			paused:     core.NewSignal(cx, false),
			ignoreNext: core.NewSignal(cx, false),
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	return &PopupPanel{state: st}, st, app
}

func TestPopupPanelDelegates(t *testing.T) {
	pp, st, _ := newPanelTestPopup(t)
	st.intervalMS.Store(300)

	pp.SetTray(nil)
	if st.tray != nil {
		t.Fatal("SetTray(nil) 应写入 nil")
	}
	pp.SetAboutIcon([]byte{0x89, 'P', 'N', 'G'})
	if len(st.aboutIcon) == 0 {
		t.Fatal("SetAboutIcon 应注入图标字节")
	}
	u := &updater.Updater{}
	pp.SetUpdater(u)
	if st.updater != u {
		t.Fatal("SetUpdater 应注入更新器")
	}

	if pp.Paused() {
		t.Fatal("初始未暂停")
	}
	if got := pp.CheckIntervalMS(); got != 300 {
		t.Fatalf("CheckIntervalMS = %d, want 300", got)
	}
	if pp.ConsumeIgnoreNext() {
		t.Fatal("无标记应返回 false")
	}
	if pp.IgnoredSource("anything") || pp.IgnoredTypes([]string{"public.utf8-plain-text"}) ||
		pp.IgnoredContent(history.Item{Kind: history.KindText, Text: "x"}) {
		t.Fatal("默认空名单不应命中")
	}
	if hit, drop := pp.Sensitive(history.Item{Kind: history.KindText, Text: "1234567890123"}); hit || drop {
		t.Fatal("敏感总开关关闭时不应处置")
	}
}

// TestCloseStoreIdempotent nil store 安全；真实 store 只关一次。
func TestCloseStoreIdempotent(t *testing.T) {
	pp, _, _ := newPanelTestPopup(t)
	pp.CloseStore() // store 为 nil：直接跳过
	if pp.state.storeClosed {
		t.Fatal("nil store 不应置关闭标记")
	}

	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
	t.Cleanup(store.Close)
	pp.state.store = store
	pp.CloseStore()
	if !pp.state.storeClosed {
		t.Fatal("首次 CloseStore 应置标记")
	}
	pp.CloseStore() // 二次调用不得再次关闭
}

// TestShowAlignedWithoutTray 无托盘：对齐方向固定左对齐，且不触碰面板（测试环境无窗口）。
func TestShowAlignedWithoutTray(t *testing.T) {
	_, st, _ := newPanelTestPopup(t)
	st.showAligned()
	if st.alignRight.Get() {
		t.Fatal("无托盘应左对齐（alignRight=false）")
	}
}

// TestShowAlignedTunesImageCacheLimit 锁定 M1 增量：显示路径把平台图片缓存预算收紧到 8MiB（隐藏侧归零为 HEAD 既有，已由 popup_reactive 用例覆盖调用路径）。
func TestShowAlignedTunesImageCacheLimit(t *testing.T) {
	_, st, app := newPanelTestPopup(t)
	app.Post(func() { st.showAligned() })
	app.Settle()
	if app.ImageCacheLimit != platformImageCacheShownBytes {
		t.Fatalf("显示后预算 = %d, want %d", app.ImageCacheLimit, platformImageCacheShownBytes)
	}
}

// TestScrollToTopWithoutPanel 无面板/无列表 Ref 时安全 no-op。
func TestScrollToTopWithoutPanel(t *testing.T) {
	_, st, app := newPanelTestPopup(t)
	app.Post(func() { st.scrollToTop(st.cx) })
	app.Settle()
}
