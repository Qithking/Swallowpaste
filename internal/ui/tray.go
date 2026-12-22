// Package ui 的托盘菜单与暂停状态管理（§3）。托盘菜单含设置/检查更新/清除历史/退出；暂停状态存于 paused/ignoreNext 信号，poller 侧经闭包读取。
package ui

import (
	"log"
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

// CheckIntervalMS 返回当前剪贴板轮询间隔（毫秒），原子读取供后台调度使用。
func (p *PopupState) CheckIntervalMS() int {
	return int(p.intervalMS.Load())
}

// saveSettings 主循环内唯一设置落盘入口：就地更新 p.s 后原子保存，避免多处 Load→改→Save 互相覆盖。
func (p *PopupState) saveSettings() {
	if err := settings.Save(p.s); err != nil {
		log.Printf("保存设置失败: %v", err)
		p.saveFailed = true
		if p.hint != nil {
			p.hint.Set("保存设置失败，请查看日志") // L9 修复：面板可见时提示条显示
		}
	} else {
		p.saveFailed = false
	}
	p.refreshTrayTooltip() // L9 修复：面板隐藏期也能经 tooltip 感知（hint 会被下次显示清空）
}

// TogglePause 切换暂停记录状态（规范 §3 ⌥单击语义），开启时不再记录任何复制内容。
func (p *PopupState) TogglePause() {
	p.paused.Set(!p.paused.Get())
	p.s.IgnoreEvents = p.paused.Get()
	p.saveSettings()
	p.refreshTrayTooltip()
}

// ToggleIgnoreNext 切换「仅忽略下一次复制」（规范 §3 ⌥⇧单击语义），复制一条后自动恢复。
func (p *PopupState) ToggleIgnoreNext() {
	p.ignoreNext.Set(!p.ignoreNext.Get())
	p.s.IgnoreOnlyNextEvent = p.ignoreNext.Get()
	p.saveSettings()
}

// ConsumeIgnoreNext 如果 ignoreNext 或 skipNextPoll 有效，消费它并返回 true（poller 记录新条目前调用，true 时跳过）；skipNextPoll 为 atomic.Int64 毫秒时间戳，原子操作消除竞态，按窗口判定且过期自动失效。
func (p *PopupState) ConsumeIgnoreNext() bool {
	if ts := p.skipNextPoll.Swap(0); ts != 0 {
		if time.Since(time.UnixMilli(ts)) <= skipNextPollWindow {
			return true
		}
		// 窗口已过：标记过期失效，本次变化（外部复制）正常记录
	}
	if p.ignoreNext.Get() {
		p.ignoreNext.Set(false)
		// 设置保存转回主循环执行，避免跨 goroutine 写盘与主循环 saveSettingsBump 冲突（P1-2.2 修复）
		p.cx.Post(func() {
			p.ignoreMu.Lock()
			p.s.IgnoreOnlyNextEvent = false
			p.ignoreMu.Unlock()
			p.saveSettings()
		})
		return true
	}
	return false
}

// TrayMenu 返回托盘菜单项：设置/检查更新/清除历史/退出；暂停与仅忽略下一次复制入口在面板页脚。
func (pp *PopupPanel) TrayMenu() []desktop.MenuItem {
	st := pp.state
	cx := st.cx

	return []desktop.MenuItem{
		{Label: "偏好设置…", Shortcut: "mod+,", OnSelect: func() {
			st.openPreferences()
		}},
		{Label: "检查更新…", OnSelect: func() {
			// 先开「关于」窗口承载结果，再触发检查：已是最新版本时也有可见反馈
			st.openAbout()
			st.checkUpdate(false)
		}},
		{Separator: true},
		{Label: "清除历史", OnSelect: func() {
			// 与页脚「清除」同一条路径：先弹确认对话框，取消不动数据
			st.clearUnpinned()
		}},
		{Separator: true},
		{Label: "退出 Swallowpaste", Shortcut: "mod+q", OnSelect: func() {
			// 退出前按设置清理历史/系统剪贴板（与 ⌘Q / Footer「退出」一致）
			st.quitCleanup()
			st.CloseStore()
			st.deps.RequestQuit(cx)
		}},
	}
}

// UpdateTrayIcon 记录基础 Tooltip 并刷新托盘提示（含暂停/热键注册失败提示）。
func (pp *PopupPanel) UpdateTrayIcon(tray *desktop.Tray, baseTooltip string) {
	st := pp.state
	if tray != nil {
		st.tray = tray
	}
	st.trayBaseTooltip = baseTooltip
	st.refreshTrayTooltip()
}

// refreshTrayTooltip 按暂停与热键注册状态刷新托盘 Tooltip（主循环调用）。
func (p *PopupState) refreshTrayTooltip() {
	if p.tray == nil {
		return
	}
	tooltip := p.trayBaseTooltip
	if p.paused != nil && p.paused.Get() {
		tooltip += "（已暂停）"
	}
	if w := p.hotkeyWarning(); w != "" {
		tooltip += "（" + w + "）"
	}
	if p.saveFailed {
		tooltip += "（保存设置失败）"
	}
	p.tray.SetTooltip(tooltip)
}
