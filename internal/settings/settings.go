// Package settings holds the app's user preferences, loaded from and saved to
// a YAML file in the user's application support directory.
package settings

import (
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Settings is the app's persisted preferences.
type Settings struct {
	// Hotkey is the global shortcut to toggle the popup (default ⇧⌘C).
	HotkeyStr string `yaml:"hotkey"`
	// MaxItems is the maximum number of history items to keep (default 200).
	MaxItems int `yaml:"max_items"`
	// CheckIntervalMS is the clipboard poll interval in milliseconds (default 500).
	CheckIntervalMS int `yaml:"check_interval_ms"`
	// PopupWidth and PopupHeight are the popup's size in points.
	PopupWidth  float64 `yaml:"popup_width"`
	PopupHeight float64 `yaml:"popup_height"`
	// SearchMode is "exact", "fuzzy", "regex", or "mixed".
	SearchMode string `yaml:"search_mode"`
	// PasteAutomatically selects and pastes on activation without modifier.
	PasteAutomatically bool `yaml:"paste_automatically"`
	// PasteWithoutFormatting strips formatting on paste.
	PasteWithoutFormatting bool `yaml:"paste_without_formatting"`
	// ShowTitle shows "Swallowpaste" before the search field.
	ShowTitle bool `yaml:"show_title"`
	// ShowFooter shows the footer bar.
	ShowFooter bool `yaml:"show_footer"`
	// ShowAppIcons shows source app icons in rows.
	ShowAppIcons bool `yaml:"show_app_icons"`
	// ImageHeight is the max thumbnail height in points.
	ImageHeight float64 `yaml:"image_height"`
}

// Default returns the default settings.
func Default() Settings {
	return Settings{
		HotkeyStr:       "shift+cmd+c",
		MaxItems:        200,
		CheckIntervalMS: 500,
		PopupWidth:      450,
		PopupHeight:     800,
		SearchMode:      "exact",
		ShowTitle:       true,
		ShowFooter:      true,
		ShowAppIcons:    false,
		ImageHeight:     40,
	}
}

// configPath returns the YAML settings file path.
func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "swallowpaste", "settings.yaml")
}

// Load reads settings from disk, falling back to defaults.
func Load() Settings {
	s := Default()
	path := configPath()
	data, err := os.ReadFile(path)
	if err == nil {
		_ = yaml.Unmarshal(data, &s) // ignore parse errors, use defaults
	}
	return s
}

// Save writes settings to disk.
func Save(s Settings) error {
	path := configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Hotkey returns the global hotkey string for desktop.RegisterHotKey.
func (s Settings) Hotkey() string {
	return s.HotkeyStr
}


