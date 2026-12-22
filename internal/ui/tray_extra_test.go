package ui

// 托盘与暂停状态补充单测：间隔读取、暂停/忽略下一次切换、ConsumeIgnoreNext 的
// 时间戳窗口/过期/信号消费分支、TrayMenu 结构与无托盘时的提示刷新安全路径。

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

func newTrayTestPopup(t *testing.T) (*PopupState, *nsgotest.App) {
	t.Helper()
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{
			cx:         cx,
			s:          settings.Default(),
			paused:     core.NewSignal(cx, false),
			ignoreNext: core.NewSignal(cx, false),
			deps:       &mockPlatformDeps{},
		}
		st.intervalMS.Store(250)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	return st, app
}

func TestPausedAndIgnoreNextAccessors(t *testing.T) {
	st, app := newTrayTestPopup(t)

	if st.Paused() || st.IgnoreNextCopy() {
		t.Fatal("初始应为未暂停、未忽略")
	}
	if got := st.CheckIntervalMS(); got != 250 {
		t.Fatalf("CheckIntervalMS = %d, want 250", got)
	}

	app.Post(func() { st.TogglePause() })
	app.Settle()
	if !st.Paused() || !st.s.IgnoreEvents {
		t.Fatal("TogglePause 应同步设置并落盘")
	}

	app.Post(func() { st.ToggleIgnoreNext() })
	app.Settle()
	if !st.IgnoreNextCopy() || !st.s.IgnoreOnlyNextEvent {
		t.Fatal("ToggleIgnoreNext 应同步设置并落盘")
	}
}

// TestConsumeIgnoreNextBranches skipNextPoll 窗口内直接跳过；过期自动失效（本次正常记录）；
// ignoreNext 消费后自动复位；无标记返回 false。
func TestConsumeIgnoreNextBranches(t *testing.T) {
	st, app := newTrayTestPopup(t)

	// 窗口内
	st.skipNextPoll.Store(time.Now().Add(time.Second).UnixMilli())
	if !st.ConsumeIgnoreNext() {
		t.Fatal("窗口内 skipNextPoll 应消费并返回 true")
	}
	if st.skipNextPoll.Load() != 0 {
		t.Fatal("消费后应清零")
	}

	// 过期：Swap 清零后窗口已过，且 ignoreNext 关闭 → false
	st.skipNextPoll.Store(time.Now().Add(-time.Hour).UnixMilli())
	if st.ConsumeIgnoreNext() {
		t.Fatal("过期标记不应吞掉变化")
	}

	// ignoreNext 消费
	app.Post(func() { st.ignoreNext.Set(true) })
	app.Settle()
	if !st.ConsumeIgnoreNext() {
		t.Fatal("ignoreNext 置位应返回 true")
	}
	app.Settle() // 处理转回主循环的设置保存
	if st.ignoreNext.Get() {
		t.Fatal("消费后 ignoreNext 应复位")
	}

	// 无标记
	if st.ConsumeIgnoreNext() {
		t.Fatal("无标记应返回 false")
	}
}

// TestTrayMenuStructure 菜单顺序：偏好设置… / 检查更新… / ─ / 清除历史 / ─ / 退出 Swallowpaste。
func TestTrayMenuStructure(t *testing.T) {
	st, _ := newTrayTestPopup(t)
	pp := &PopupPanel{state: st}
	items := pp.TrayMenu()

	want := []string{"偏好设置…", "检查更新…", "", "清除历史", "", "退出 Swallowpaste"}
	if len(items) != len(want) {
		t.Fatalf("菜单项数 = %d, want %d", len(items), len(want))
	}
	for i, w := range want {
		if w == "" {
			if !items[i].Separator {
				t.Fatalf("第 %d 项应为分隔线，got %+v", i, items[i])
			}
			continue
		}
		if items[i].Label != w || items[i].Separator {
			t.Fatalf("第 %d 项应为 %q，got %+v", i, w, items[i])
		}
		if items[i].OnSelect == nil {
			t.Fatalf("菜单项 %q 缺少 OnSelect", w)
		}
	}
}

// TestTrayMenuClearAsksConfirm 托盘「清除历史」走确认对话框：确认才清空，取消不动数据。
func TestTrayMenuClearAsksConfirm(t *testing.T) {
	app, st := clearTestApp(t, false, 2)
	var onClear func()
	for _, it := range (&PopupPanel{state: st}).TrayMenu() {
		if it.Label == "清除历史" {
			onClear = it.OnSelect
		}
	}
	if onClear == nil {
		t.Fatal("托盘菜单应含「清除历史」")
	}

	app.Post(onClear)
	app.Settle()
	if len(app.Alerts()) != 1 {
		t.Fatalf("托盘清除应弹 1 个确认对话框，got %d", len(app.Alerts()))
	}
	app.Answer(0) // 取消
	app.Settle()
	if left := len(st.store.ListMeta(10)); left != 2 {
		t.Fatalf("取消后应保留 2 条，got %d", left)
	}

	app.Post(onClear)
	app.Settle()
	app.Answer(1) // 清除
	app.Settle()
	if left := len(st.store.ListMeta(10)); left != 0 {
		t.Fatalf("确认清除后应为 0 条，got %d", left)
	}
}

// TestTrayMenuCheckUpdate 托盘「检查更新」打开「关于」窗口并触发一次检查（结果写入状态供窗口展示）。
func TestTrayMenuCheckUpdate(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		st.s.ShowFooter = true
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() })
		st.hotkeyWarn = core.NewSignal(cx, "") // 关于窗口运行状态行读取
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	var onCheck func()
	for _, it := range (&PopupPanel{state: st}).TrayMenu() {
		if it.Label == "检查更新…" {
			onCheck = it.OnSelect
		}
	}
	if onCheck == nil {
		t.Fatal("托盘菜单应含「检查更新…」")
	}
	if got := st.updResult.Get().Text; got != "" {
		t.Fatalf("前置：初始应无检查结果，got %q", got)
	}

	app.Post(onCheck)
	app.Settle()
	if st.about.win == nil || st.about.win.Closed() {
		t.Fatalf("检查更新应打开「关于」窗口承载结果: win=%v", st.about.win)
	}
	if got := st.updResult.Get().Text; got == "" || got == "开发版无法检查更新" {
		t.Fatalf("检查更新应产生检查结果，got %q", got)
	}
}

// TestUpdateTrayIconWithoutTray 无托盘时更新仅记录基础 Tooltip，不 panic。
func TestUpdateTrayIconWithoutTray(t *testing.T) {
	st, _ := newTrayTestPopup(t)
	pp := &PopupPanel{state: st}
	pp.UpdateTrayIcon(nil, "Swallowpaste")
	if st.trayBaseTooltip != "Swallowpaste" {
		t.Fatalf("基础 Tooltip 未记录: %q", st.trayBaseTooltip)
	}
	// refreshTrayTooltip 在无托盘时应为安全 no-op
	st.refreshTrayTooltip()
}
