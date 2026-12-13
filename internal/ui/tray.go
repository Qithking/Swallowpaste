// Package ui 的托盘菜单与暂停状态管理（规范 §3）。
// 由于 nsgo Tray API 不区分修饰键点击，⌥单击 / ⌥⇧单击语义通过菜单项实现。
//
// 本文件职责：托盘菜单构建、暂停记录状态机、托盘图标状态切换。
// 暂停状态存于 PopupState 的 paused/ignoreNext 两个信号（tray 菜单与
// popup 页脚共用，同时反馈到 settings 的 IgnoreEvents/IgnoreOnlyNextEvent，
// poller 侧经 PopupPanel 的 Paused/ConsumeIgnoreNext 闭包读取）。
// 内容清单：
//   - Paused / IgnoreNextCopy：向 poller 暴露的暂停查询（signal 读取）
//   - ConsumeIgnoreNext：消费「跳过本次记录」标志（skipNextPoll 时间戳
//     窗口 + ignoreNext 一次性开关，poller 每次变化检测调用）
//   - TogglePause / ToggleIgnoreNext：菜单项切换两个状态
//   - TrayMenu：构建托盘菜单项（打开面板/暂停记录/仅忽略下一次/清空/关于/
//     偏好设置/退出）
//   - UpdateTrayIcon：按暂停状态切换托盘图标（禁用态图标）与提示文案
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

// TogglePause 切换暂停记录状态（规范 §3 ⌥单击语义）。
// 开启时图标呈禁用态，不再记录任何复制内容。
func (p *PopupState) TogglePause() {
	p.paused.Set(!p.paused.Get())
	// 持久化到设置文件
	s := settings.Load()
	s.IgnoreEvents = p.paused.Get()
	_ = settings.Save(s)
}

// ToggleIgnoreNext 切换「仅忽略下一次复制」（规范 §3 ⌥⇧单击语义）。
// 开启后复制一条即自动恢复正常记录。
func (p *PopupState) ToggleIgnoreNext() {
	p.ignoreNext.Set(!p.ignoreNext.Get())
	// 持久化到设置文件
	s := settings.Load()
	s.IgnoreOnlyNextEvent = p.ignoreNext.Get()
	_ = settings.Save(s)
}

// ConsumeIgnoreNext 如果 ignoreNext 或 skipNextPoll 有效，消费它并返回 true。
// 在 clipboard poller 记录新条目前调用：返回 true 时跳过本次记录。
//
// skipNextPoll 是内存标志（用户从列表点击复制时设置，atomic.Int64 存
// Unix 毫秒时间戳——写侧在 UI goroutine、本方法在 poller goroutine，原子
// 操作消除竞态），不涉及持久化。按 skipNextPollWindow 窗口判定：写入内容
// 与剪贴板当前完全相同（无变化、轮询器不会检测到）时标记不会立即被消费，
// 窗口过期后自动失效，避免下一次真正的外部复制被误吞。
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

// TrayMenu 返回托盘菜单项（规范 §3 + §9 页脚对应项）。
// 暂停 / 仅忽略下一次通过菜单项实现（nsgo Tray 不支持修饰键点击区分）。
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

// UpdateTrayIcon 根据暂停状态更新托盘图标（规范 §3 禁用态）。
// 暂停时图标保持不变但 Tooltip 附加「已暂停」。
func (pp *PopupPanel) UpdateTrayIcon(tray *desktop.Tray, baseTooltip string) {
	st := pp.state
	tooltip := baseTooltip
	if st.paused.Get() {
		tooltip += "（已暂停）"
	}
	tray.SetTooltip(tooltip)
}
