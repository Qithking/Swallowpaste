# Swallowpaste

A macOS clipboard history manager built with [NSGo](https://nsgo.dev), following the [Maccy](https://github.com/p0deje/Maccy) UI interaction model.

## Features

- **Tray icon**: Lives in the menu bar, click to toggle the popup
- **Global hotkey**: ⇧⌘C (customizable) to toggle the popup from anywhere
- **Search**: Real-time filtering of history items (exact / fuzzy / regex)
- **Keyboard-first**: ⌘1–9 to select items, arrow keys to navigate, Enter to copy
- **History storage**: SQLite-backed, persists across launches
- **Native macOS UI**: Transparent panel with blur material, hides on blur

## Architecture

```
app.go                    # Entry point: tray, hotkey, panel setup
internal/
  clipboard/              # Pasteboard poller (pbpaste-based)
  history/                # SQLite store with dedup, pin, clear
  settings/               # YAML preferences
  ui/                     # Popup panel: header, list, footer
docs/
  Maccy_UI交互文档.md      # UI interaction spec (reference)
```

## Development

```bash
# Install nsgo CLI
curl -fsSL https://nsgo.dev/install.sh | sh

# Run in dev mode (hot reload)
nsgo dev

# Build macOS app
nsgo build
```

## License

MIT
