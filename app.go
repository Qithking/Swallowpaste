// Command swallowpaste is a macOS clipboard history manager built with NSGo.
// It follows the Maccy UI interaction model: tray icon, popup with search,
// history list, preview sidebar, and keyboard-first navigation.
package main

import (
	_ "embed"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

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

		// Start clipboard poller — refresh the popup's item list
		// whenever a new item is recorded
		clipboard.StartPoller(cx, s, store, panel.Refresh)

		// Choose tray icon by system appearance
		icon := trayIconLight
		if cx.Dark() {
			icon = trayIconDark
		}

		// Create tray icon with custom Swallowpaste PNG icon
		desktop.NewTray(cx, desktop.TrayOptions{
			Icon:     icon,
			Template: false,
			Tooltip:  "Swallowpaste — clipboard history",
			Panel:    panel.Window,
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
