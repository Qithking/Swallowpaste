package ui

// 托盘与暂停状态补充单测：间隔读取、暂停/忽略下一次切换、ConsumeIgnoreNext 的
// 时间戳窗口/过期/信号消费分支、TrayMenu 结构与无托盘时的提示刷新安全路径。

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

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

// TestTrayMenuStructure 菜单仅含「偏好设置…」与「退出 Swallowpaste」，中间分隔线。
func TestTrayMenuStructure(t *testing.T) {
	st, _ := newTrayTestPopup(t)
	pp := &PopupPanel{state: st}
	items := pp.TrayMenu()
	if len(items) != 3 {
		t.Fatalf("菜单项数 = %d, want 3", len(items))
	}
	if items[0].Label != "偏好设置…" || !items[1].Separator || items[2].Label != "退出 Swallowpaste" {
		t.Fatalf("菜单结构不符: %+v", items)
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
