// Command swallowpaste is a macOS clipboard history manager built with NSGo.
// It follows the Maccy UI interaction model: tray icon, popup with search,
// history list, preview sidebar, and keyboard-first navigation.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/ui"
)

func main() {
	nsgo.Run(func(cx *core.Scope) {
		// Load settings
		s := settings.Load()

		// Open history database
		store := history.OpenStore(s.MaxItems)

		// Start clipboard poller
		clipboard.StartPoller(cx, s, store)

		// Build the popup panel (hidden initially)
		panel := ui.NewPopupPanel(cx, store, s)

		// Create tray icon; the panel shows under the icon on click
		desktop.NewTray(cx, desktop.TrayOptions{
			Panel:   panel,
			Tooltip: "Swallowpaste — clipboard history",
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
	})
}
