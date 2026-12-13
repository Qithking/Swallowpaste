// Package settings holds the app's user preferences, loaded from and saved to
// a YAML file in the user's application support directory.
//
// 本文件职责：用户偏好的数据模型（Settings）与 YAML 存取。配置文件位于
// ~/Library/Application Support/swallowpaste/settings.yaml；Load 读失败或
// 字段缺失时保留 Default 兜底（Unmarshal 错误忽略不中断启动）。
// 字段分组对应偏好设置窗口的四个分区（通用/外观/存储/快捷键设置，
// 左右布局见 ui/windows.go），
// 字段注释中的「§x.y」即规范章节号。内容清单：
//   - Settings：全部偏好字段——常规（快捷键/条目上限/轮询间隔/面板宽高/
//     搜索模式/自动粘贴/显示开关/预览自动展开）、§13.1 General（登录自启/
//     更新通道/功能快捷键）、§13.2 Appearance（主题/菜单图标/弹出位置/
//     置顶区位置/高亮样式/搜索框模式等）、§13.3 Storage（按类型保存开关/
//     排序依据）、§13.5 Advanced（暂停记录/仅忽略下一次/退出清史与天数
//     阈值/清史同时清剪贴板）
//   - Default：默认值（⇧⌘C、100 条、500ms、350×500、exact 等）
//   - configPath / Load / Save：路径解析与读写
//   - Hotkey：全局快捷键字符串（desktop.RegisterHotKey 用）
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
	// PopupHeight 语义为「面板最大高度」（第十七轮）：底部拖动把手可调，
	// 内容不足最大高度时自动适配（FitContent）。默认 500。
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
	// SuppressClearAlert 抑制清除确认对话框（不再询问）。
	SuppressClearAlert bool `yaml:"suppress_clear_alert"`
	// OpenPreviewAutomatically 键盘高亮停留后自动展开预览（§7，默认开）。
	OpenPreviewAutomatically bool `yaml:"open_preview_automatically"`
	// PreviewDelayMS 自动展开预览的延迟（毫秒，默认 1500）。
	PreviewDelayMS int `yaml:"preview_delay_ms"`

	// ─── §13.1 General ───
	// LaunchAtLogin 登录时自启（默认关）。
	LaunchAtLogin bool `yaml:"launch_at_login"`
	// CheckForUpdatesAuto 自动检查更新（默认开）。
	CheckForUpdatesAuto bool `yaml:"check_for_updates_auto"`
	// UpdateChannel 自动检查更新的下载通道：github 官网直连 /
	// proxy gh-proxy.com 代理（默认 github）。
	UpdateChannel string `yaml:"update_channel"`
	// PinHotkey 置顶快捷键（默认 ⌥P）。
	PinHotkey string `yaml:"pin_hotkey"`
	// DeleteHotkey 删除快捷键（默认 ⌥⌫）。
	DeleteHotkey string `yaml:"delete_hotkey"`
	// PreviewHotkey 预览开关快捷键（默认 ⌃Space）。
	PreviewHotkey string `yaml:"preview_hotkey"`

	// ─── §13.2 Appearance ───
	// Theme 主题：dark 深色 / light 浅色 / system 跟随系统（默认 system）。
	Theme string `yaml:"theme"`
	// MenuIcon 菜单栏图标：app 应用图标 / clipboard 系统剪切板图标 /
	// scissors 剪刀图标（默认 app）。
	MenuIcon string `yaml:"menu_icon"`
	// PopupPosition 弹出位置：cursor / menu / window / screen / last（默认 cursor）。
	PopupPosition string `yaml:"popup_position"`
	// PinPosition 置顶区位置：top / bottom（默认 top）。
	PinPosition string `yaml:"pin_position"`
	// HighlightMatches 高亮样式：bold / color / italic / underline（默认 bold）。
	HighlightMatches string `yaml:"highlight_matches"`
	// ShowSpecialSymbols 显示不可见字符（默认开）。
	ShowSpecialSymbols bool `yaml:"show_special_symbols"`
	// ShowMenuIcon 显示菜单栏图标（默认开）。
	ShowMenuIcon bool `yaml:"show_menu_icon"`
	// ShowRecentCopy 图标旁显示最近复制（默认关）。
	ShowRecentCopy bool `yaml:"show_recent_copy"`
	// ShowSearchField 显示搜索框（默认开）。
	ShowSearchField bool `yaml:"show_search_field"`
	// SearchFieldMode 搜索框显示模式：always / during_search（默认 always）。
	SearchFieldMode string `yaml:"search_field_mode"`
	// ShowHexColorSwatch 显示 hex 颜色色块（默认开）。
	ShowHexColorSwatch bool `yaml:"show_hex_color_swatch"`

	// ─── §13.3 Storage ───
	// 	SaveFiles 保存文件条目（默认开）。
	SaveFiles bool `yaml:"save_files"`
	// SaveImages 保存图片条目（默认开）。
	SaveImages bool `yaml:"save_images"`
	// SaveText 保存文本条目（默认开）。
	SaveText bool `yaml:"save_text"`
	// SortBy 排序依据：last_copy / first_copy / copy_count（默认 last_copy）。
	SortBy string `yaml:"sort_by"`

	// ─── §13.5 Advanced ───
	// 	IgnoreEvents 暂停记录所有新复制（ignoreEvents，默认关）。
	IgnoreEvents bool `yaml:"ignore_events"`
	// IgnoreOnlyNextEvent 仅忽略下一次复制（默认关）。
	IgnoreOnlyNextEvent bool `yaml:"ignore_only_next_event"`
	// ClearHistoryOnQuit 退出时清除未置顶条目（默认关）。
	ClearHistoryOnQuit bool `yaml:"clear_history_on_quit"`
	// ClearHistoryDays 退出清除历史的天数阈值：清除距今天超过 N 天的
	// 未置顶条目；0 表示全部清除（默认 1）。
	ClearHistoryDays int `yaml:"clear_history_days"`
	// ClearSystemClipboard 清除历史时同时清空系统剪贴板（默认关）。
	ClearSystemClipboard bool `yaml:"clear_system_clipboard"`
}

// Default returns the default settings.
func Default() Settings {
	return Settings{
		HotkeyStr:                "shift+cmd+c",
		MaxItems:                 100,
		CheckIntervalMS:          500,
		PopupWidth:               350,
		PopupHeight:              500,
		SearchMode:               "exact",
		ShowTitle:                false, // 用户要求：默认不显示应用名称标题
		ShowFooter:               true,
		ShowAppIcons:             true,
		ImageHeight:              50,
		OpenPreviewAutomatically: true,
		PreviewDelayMS:           1500,

		// §13.1 General 默认值
		CheckForUpdatesAuto: true,
		UpdateChannel:       "github",
		PinHotkey:           "alt+p",
		DeleteHotkey:        "alt+backspace",
		PreviewHotkey:       "ctrl+space",

		// §13.2 Appearance 默认值
		Theme:              "system",
		MenuIcon:           "app",
		PopupPosition:      "cursor",
		PinPosition:        "top",
		HighlightMatches:   "bold",
		ShowSpecialSymbols: true,
		ShowMenuIcon:       true,
		ShowSearchField:    true,
		SearchFieldMode:    "always",
		ShowHexColorSwatch: true,

		// §13.3 Storage 默认值
		SaveFiles:  true,
		SaveImages: true,
		SaveText:   true,
		SortBy:     "last_copy",

		// §13.5 Advanced 默认值
		// ClearHistoryDays：退出清除历史的天数阈值（0=全部清除，默认 1 天）
		ClearHistoryDays: 1,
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
