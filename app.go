// Command swallowpaste is a macOS clipboard history manager built with NSGo.
// It follows the Maccy UI interaction model: tray icon, popup with search,
// history list, preview sidebar, and keyboard-first navigation.
package main

import (
	_ "embed"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/ui"
)

//go:embed assets/tray-icon-light.png
var trayIconLight []byte

//go:embed assets/tray-icon-dark.png
var trayIconDark []byte

func main() {
	// HideDock starts the app out of the Dock (equivalent to LSUIElement=true).
	// This is a tray-only app — no Dock icon, no main window.
	nsgo.Run(func(cx *core.Scope) {
		// Load settings
		s := settings.Load()

		// Open history database
		store := history.OpenStore(s.MaxItems)

		// Keep the app running after all windows close (tray app)
		desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)

		// Build the popup panel (hidden initially)
		panel := ui.NewPopupPanel(cx, store, s)

		// 启动预热应用图标扫描表：优先毫秒级读持久化 JSON，无则后台
		// 全盘扫描（秒级），不阻塞主线程；就绪回调触发 UI 补画图标
		appicon.Warmup()

		// Start clipboard poller — refresh the popup's item list
		// whenever a new item is recorded
		clipboard.StartPoller(cx, s, store, panel.Refresh, panel.Paused, panel.ConsumeIgnoreNext)

		// Choose tray icon by system appearance
		icon := trayIconLight
		if cx.Dark() {
			icon = trayIconDark
		}

		// Create tray icon with custom Swallowpaste PNG icon.
		// 不使用 Panel 托管模式（平台 showAt(trayID) 沿图标居中显示面板，
		// 再经 watchShown→AfterFunc(0) 异步重摆，产生居中→左对齐的跳动）。
		// 改用 OnClick 手动 Toggle：clicked() 先更新 tray.bounds 再调
		// OnClick → Toggle → showAligned → ShowAt(alignedAnchor)，面板
		// 从隐藏直接以正确左/右对齐位置显示，无跳动。
		tray := desktop.NewTray(cx, desktop.TrayOptions{
			Icon:     icon,
			Template: false,
			Tooltip:  "Swallowpaste — clipboard history",
			OnClick:  func() { panel.Toggle() },
			Menu: func() []desktop.MenuItem {
				return panel.TrayMenu()
			},
		})

		// 面板显示时对齐托盘图标下方（用户要求）
		panel.SetTray(tray)

		// 应用菜单栏图标设置（MenuIcon：应用图标/系统剪切板图标/剪刀图标），
		// 并把亮暗适配后的应用图标字节缓存进 ui，切换回「应用图标」时用
		panel.ApplyMenuIcon(tray, icon)

		// 暂停状态变化时更新托盘 Tooltip（规范 §3 禁用态）
		baseTooltip := "Swallowpaste — clipboard history"
		panel.UpdateTrayIcon(tray, baseTooltip)

		// Register global hotkey (default ⇧⌘C)
		// 规范 §11：回调驱动 toggle / cycle 状态机
		desktop.RegisterHotKey(cx, s.Hotkey(), func() {
			panel.OnHotKey()
		})
	}, nsgo.HideDock())
}
