// Package ui 的托盘菜单与暂停状态管理（规范 §3）。
// nsgo Tray 不区分修饰键点击，⌥单击 / ⌥⇧单击语义经菜单项实现；暂停状态存于 paused/ignoreNext 信号（tray 菜单与 popup 页脚共用），poller 侧经 Paused/ConsumeIgnoreNext 闭包读取。
package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/settings"
)

// Paused 返回是否暂停记录（ignoreEvents）。
func (p *PopupState) Paused() bool {
	return p.paused.Get()
}

// IgnoreNextCopy 返回是否仅忽略下一次复制（ignoreOnlyNextEvent）。
func (p *PopupState) IgnoreNextCopy() bool {
	return p.ignoreNext.Get()
}

// TogglePause 切换暂停记录状态（规范 §3 ⌥单击语义），开启时不再记录任何复制内容。
func (p *PopupState) TogglePause() {
	p.paused.Set(!p.paused.Get())
	// 持久化到设置文件
	s := settings.Load()
	s.IgnoreEvents = p.paused.Get()
	_ = settings.Save(s)
}

// ToggleIgnoreNext 切换「仅忽略下一次复制」（规范 §3 ⌥⇧单击语义），复制一条后自动恢复。
func (p *PopupState) ToggleIgnoreNext() {
	p.ignoreNext.Set(!p.ignoreNext.Get())
	// 持久化到设置文件
	s := settings.Load()
	s.IgnoreOnlyNextEvent = p.ignoreNext.Get()
	_ = settings.Save(s)
}

// ConsumeIgnoreNext 如果 ignoreNext 或 skipNextPoll 有效，消费它并返回 true（poller 记录新条目前调用，true 时跳过本次记录）；skipNextPoll 为 atomic.Int64 毫秒时间戳（写侧 UI goroutine / 读侧 poller goroutine，原子操作消除竞态），按 skipNextPollWindow 窗口判定且过期自动失效。
func (p *PopupState) ConsumeIgnoreNext() bool {
	if ts := p.skipNextPoll.Swap(0); ts != 0 {
		if time.Since(time.UnixMilli(ts)) <= skipNextPollWindow {
			return true
		}
		// 窗口已过：标记过期失效，本次变化（外部复制）正常记录
	}
	if p.ignoreNext.Get() {
		p.ignoreNext.Set(false)
		// 持久化
		s := settings.Load()
		s.IgnoreOnlyNextEvent = false
		_ = settings.Save(s)
		return true
	}
	return false
}

// TrayMenu 返回托盘菜单项（规范 §3 + §9 页脚对应项）；暂停/仅忽略下一次经菜单项实现。
func (pp *PopupPanel) TrayMenu() []desktop.MenuItem {
	st := pp.state
	cx := st.cx

	// 暂停状态决定菜单文案
	pauseLabel := "暂停记录"
	if st.paused.Get() {
		pauseLabel = "恢复记录"
	}
	ignoreNextLabel := "仅忽略下一次复制"
	if st.ignoreNext.Get() {
		ignoreNextLabel = "✓ 仅忽略下一次复制"
	}

	return []desktop.MenuItem{
		{Label: "About Swallowpaste"},
		{Separator: true},
		// §3：暂停记录 / 恢复记录（等价 ⌥单击）
		{Label: pauseLabel, OnSelect: func() {
			st.TogglePause()
		}},
		// §3：仅忽略下一次复制（等价 ⌥⇧单击）
		{Label: ignoreNextLabel, OnSelect: func() {
			st.ToggleIgnoreNext()
		}},
		{Separator: true},
		{Label: "Preferences…", Shortcut: "mod+,", OnSelect: func() {
			st.openPreferences()
		}},
		{Separator: true},
		{Label: "Quit Swallowpaste", Shortcut: "mod+q", OnSelect: func() {
			// 退出前按设置清理历史/系统剪贴板（与 ⌘Q / Footer「退出」一致）
			st.quitCleanup()
			desktop.RequestQuit(cx)
		}},
	}
}

// UpdateTrayIcon 根据暂停状态更新托盘图标（规范 §3 禁用态）：暂停时 Tooltip 附加「已暂停」。
func (pp *PopupPanel) UpdateTrayIcon(tray *desktop.Tray, baseTooltip string) {
	st := pp.state
	tooltip := baseTooltip
	if st.paused.Get() {
		tooltip += "（已暂停）"
	}
	tray.SetTooltip(tooltip)
}
