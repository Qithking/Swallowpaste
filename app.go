// Command swallowpaste is a macOS clipboard history manager built with NSGo.
// It follows the Maccy UI interaction model: tray icon, popup with search,
// history list, preview sidebar, and keyboard-first navigation.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/ui"
)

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

		// Start clipboard poller — refresh the popup's item list
		// whenever a new item is recorded
		clipboard.StartPoller(cx, s, store, panel.Refresh)

		// Create tray icon with a clipboard icon from Lucide
		desktop.NewTray(cx, desktop.TrayOptions{
			View:    trayIconView,
			Width:   22,
			Tooltip: "Swallowpaste — clipboard history",
			Panel:   panel.Window,
			Menu: func() []desktop.MenuItem {
				return []desktop.MenuItem{
					{Label: "About Swallowpaste"},
					{Separator: true},
					{Label: "Preferences…", Shortcut: "mod+,"},
					{Separator: true},
					{Label: "Quit Swallowpaste", Shortcut: "mod+q", OnSelect: func() {
						desktop.RequestQuit(cx)
					}},
				}
			},
		})

		// Register global hotkey (default ⇧⌘C)
		desktop.RegisterHotKey(cx, s.Hotkey(), func() {
			panel.Toggle()
		})
	}, nsgo.HideDock())
}

// trayIconView draws a clipboard icon for the menu bar.
// The icon adapts to light/dark mode using cx.Dark().
func trayIconView(cx *core.Scope) core.Node {
	return core.View{
		Class: "flex-row items-center justify-center h-full",
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Clipboard(),
				StyleFunc: func() core.Style {
					c := core.RGB(0x000000)
					if cx.Dark() {
						c = core.RGB(0xffffff)
					}
					return core.Style{Width: core.Pt(16), Height: core.Pt(16), Color: c}
				},
			},
		},
	}
}
