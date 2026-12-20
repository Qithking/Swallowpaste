// Package settings 管理用户偏好（Settings 数据模型与 YAML 存取）。配置文件位于 ~/Library/Application Support/swallowpaste/settings.yaml；Load 读失败或字段缺失时保留 Default 兜底，解析错误不中断启动。
package settings

import (
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Settings 为持久化的应用偏好。
type Settings struct {
	// HotkeyStr 全局快捷键，切换弹出面板（默认 ⇧⌘C）。
	HotkeyStr string `yaml:"hotkey"`
	// MaxItems 历史条目上限。
	MaxItems int `yaml:"max_items"`
	// CheckIntervalMS 剪贴板轮询间隔（毫秒，默认 250，下限 200）。r93 由 500 调低：轮询模式下来源应用取「检测到变化的 tick」时刻的前台，间隔越大数据复制后切窗导致来源错记的窗口越大。
	CheckIntervalMS int `yaml:"check_interval_ms"`
	// PopupWidth/PopupHeight 面板尺寸；PopupHeight 为最大高度，底部把手可调，内容不足时自动适配。
	PopupWidth  float64 `yaml:"popup_width"`
	PopupHeight float64 `yaml:"popup_height"`
	// SearchMode 搜索模式：exact/fuzzy/regex/mixed。
	SearchMode string `yaml:"search_mode"`
	// PasteAutomatically 激活条目时自动粘贴（无修饰键）。
	PasteAutomatically bool `yaml:"paste_automatically"`
	// PasteWithoutFormatting 粘贴时去除格式。
	PasteWithoutFormatting bool `yaml:"paste_without_formatting"`
	// CopyAsPlainText 复制条目时只写纯文本（混合条目剥离文件引用，r108 ⑦，默认关）。
	CopyAsPlainText bool `yaml:"copy_as_plain_text"`
	// PasteQueue 启用序列粘贴模式（r108 ⑧，默认关）：Shift+点击条目加入队列，触发键逐条粘贴。
	PasteQueue bool `yaml:"paste_queue"`
	// PasteQueueHotkey 序列粘贴触发键（默认 ⇧⌘V）：队列非空时每次触发粘贴下一条，空时唤起面板收集。
	PasteQueueHotkey string `yaml:"paste_queue_hotkey"`
	// ShowTitle 搜索框前显示应用标题。
	ShowTitle bool `yaml:"show_title"`
	// ShowFooter 显示底部栏。
	ShowFooter bool `yaml:"show_footer"`
	// ShowAppIcons 列表行显示来源应用图标。
	ShowAppIcons bool `yaml:"show_app_icons"`
	// ImageHeight 图片缩略图最大高度。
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
	// UpdateTrack 更新版本轨道：stable 稳定版（跳过 prerelease）/ beta 测试版（取最新 release，含 prerelease）。默认 stable。
	UpdateTrack string `yaml:"update_track"`
	// UpdateChannel 更新下载通道：github 直连 / proxy gh-proxy.com 代理（默认 github）。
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
	// MenuIcon 菜单栏图标：app 应用图标 / clipboard 系统剪切板图标 / scissors 剪刀图标（默认 app）。
	MenuIcon string `yaml:"menu_icon"`
	// PanelOpacity 主界面透明度（面板衬底 alpha，范围 0.30-1.00，默认 0.35）。
	PanelOpacity float64 `yaml:"panel_opacity"`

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
	// IgnoredSourceApps 忽略来源应用名单（r132 ①）：名单内来源应用的复制不入库（§13.5 隐私）。
	IgnoredSourceApps []string `yaml:"ignored_source_apps"`
	// IgnoredPasteboardTypes 忽略剪贴板生成器类型清单（r139）：原始类型名命中的复制在提取前整条不入库。
	IgnoredPasteboardTypes []string `yaml:"ignored_pasteboard_types"`
	// IgnoredPatterns 忽略内容正则清单（r139）：文本条目匹配文本、文件条目匹配全部路径，命中不入库。
	IgnoredPatterns []string `yaml:"ignored_patterns"`

	// ─── 敏感数据防护（能力扩展 15）───
	// SensitiveEnabled 敏感数据防护总开关（默认关，用户主动启用）。
	SensitiveEnabled bool `yaml:"sensitive_enabled"`
	// SensitiveDrop 命中敏感规则时不记录（默认开，与 SensitiveMask 同时开启时丢弃优先）。
	SensitiveDrop bool `yaml:"sensitive_drop"`
	// SensitiveMask 命中敏感规则时打码展示（默认关）：入库但列表/预览以掩码渲染，复制默认仍写原文。
	SensitiveMask bool `yaml:"sensitive_mask"`
	// SensitiveMaskOnCopy 打码模式下复制也写掩码（默认关，仅 SensitiveMask 开启时生效）。
	SensitiveMaskOnCopy bool `yaml:"sensitive_mask_on_copy"`
	// SensitiveSourceApps 敏感来源应用名单：命中即视为敏感，独立于忽略来源名单。
	SensitiveSourceApps []string `yaml:"sensitive_source_apps"`
	// SensitiveRules 内置敏感特征规则启用集合（规则 id → 启用，默认全部启用）。
	SensitiveRules map[string]bool `yaml:"sensitive_rules"`
	// ClearHistoryOnQuit 退出时清除未置顶条目（默认关）。
	ClearHistoryOnQuit bool `yaml:"clear_history_on_quit"`
	// ClearHistoryDays 退出清除历史的天数阈值：清除超过 N 天的未置顶条目；0=全部清除（默认 1）。
	ClearHistoryDays int `yaml:"clear_history_days"`
	// ClearSystemClipboard 清除历史时同时清空系统剪贴板（默认关）。
	ClearSystemClipboard bool `yaml:"clear_system_clipboard"`
}

// Default 返回默认设置。
func Default() Settings {
	return Settings{
		HotkeyStr:                "shift+cmd+c",
		MaxItems:                 100,
		CheckIntervalMS:          250,
		PopupWidth:               350,
		PopupHeight:              500,
		SearchMode:               "exact",
		ShowTitle:                false, // 默认不显示应用名称标题
		ShowFooter:               true,
		ShowAppIcons:             true,
		ImageHeight:              50,
		OpenPreviewAutomatically: true,
		PreviewDelayMS:           1500,

		// §13.1 General 默认值
		CheckForUpdatesAuto: true,
		UpdateTrack:         "stable",
		UpdateChannel:       "github",
		PinHotkey:           "alt+p",
		DeleteHotkey:        "alt+backspace",
		PreviewHotkey:       "ctrl+space",
		PasteQueueHotkey:    "shift+cmd+v",

		// §13.2 Appearance 默认值
		Theme:        "system",
		MenuIcon:     "app",
		PanelOpacity: 0.35,

		// §13.3 Storage 默认值
		SaveFiles:  true,
		SaveImages: true,
		SaveText:   true,
		SortBy:     "last_copy",

		// §13.5 Advanced 默认值
		ClearHistoryDays: 1,
		// 忽略剪贴板生成器类型默认清单（r139，对齐 Maccy）：瞬态类型不入库
		IgnoredPasteboardTypes: []string{"de.petermaurer.TransientPasteboardType", "com.typeit4me.clipping"},

		// 敏感数据防护默认值（能力扩展 15）：总开关默认关，启用后丢弃优先
		SensitiveEnabled:    false,
		SensitiveDrop:       true,
		SensitiveMask:       false,
		SensitiveMaskOnCopy: false,
		// 预置常见密码管理器 bundle id 作为敏感来源默认名单
		SensitiveSourceApps: []string{
			"com.agilebits.onepassword",  // 1Password
			"com.agilebits.onepassword7", // 1Password 7
			"com.bitwarden.desktop",      // Bitwarden
			"com.apple.keychain",         // 钥匙串（占位，按需维护）
			"org.keepassxc.keepassxc",    // KeePassXC
			"com.lastpass.LastPass",      // LastPass
		},
		// 内置特征规则默认全部启用（规则 id 与 clipboard.SensitiveRuleID* 常量一致）
		SensitiveRules: map[string]bool{
			"digits8":   true,
			"hex32":     true,
			"base64_20": true,
			"keyword":   true,
			"otp6":      true,
		},
	}
}

// configPath 返回 YAML 配置文件路径。
func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "swallowpaste", "settings.yaml")
}

// Load 从磁盘读取设置，失败回退默认值。解析失败时备份坏文件，避免下次保存把默认值写回覆盖用户配置。
func Load() Settings {
	s := Default()
	path := configPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return s // 文件不存在：返回默认值
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		// 解析失败：备份坏文件，保留原文件不覆盖（下次保存时用户可恢复）
		if backup := path + ".corrupt"; os.WriteFile(backup, data, 0o600) == nil {
			fmt.Fprintf(os.Stderr, "swallowpaste: 设置文件解析失败，已备份到 %s\n", backup)
		}
		return Default() // 返回默认值，但不覆盖磁盘上的坏文件
	}
	clamp(&s)
	return s
}

// clamp 对 Load 入口的关键字段做取值范围校正，防御手工编辑或旧版本迁移引入的非法值。
func clamp(s *Settings) {
	def := Default()
	if s.MaxItems <= 0 {
		s.MaxItems = def.MaxItems
	}
	if s.CheckIntervalMS < 200 {
		s.CheckIntervalMS = 200
	}
	if s.ClearHistoryDays < 0 {
		s.ClearHistoryDays = 0
	}
	// L11 修复联动：越界值 Load 即校正，防设置页回填后「用户未改动也误报数值无效」
	if s.PanelOpacity < 0.3 || s.PanelOpacity > 1 {
		s.PanelOpacity = def.PanelOpacity
	}
	if s.ImageHeight <= 0 {
		s.ImageHeight = def.ImageHeight
	}
}

// Save 将设置原子写入磁盘：先写临时文件，再 rename 替换，避免进程被杀/断电留下半截文件。
// 覆盖前若盘上文件已损坏且尚无备份，先备份到 .corrupt 防止损坏内容丢失。
func Save(s Settings) error {
	path := configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if cur, err := os.ReadFile(path); err == nil {
		var probe Settings
		if yaml.Unmarshal(cur, &probe) != nil {
			if _, statErr := os.Stat(path + ".corrupt"); os.IsNotExist(statErr) {
				if os.WriteFile(path+".corrupt", cur, 0o600) == nil {
					fmt.Fprintf(os.Stderr, "swallowpaste: 设置文件损坏，覆盖前已备份到 %s\n", path+".corrupt")
				}
			}
		}
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	// 写临时文件后原子 rename
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // 清理临时文件（rename 后已不存在）
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// os.CreateTemp 固定 0600 权限（不经 umask），无需额外 Chmod
	// 临时文件与目标同目录创建，rename 不跨设备；失败由 defer os.Remove 清理（P2-3.6 注释）。
	return os.Rename(tmpName, path)
}

// Hotkey 返回全局快捷键字符串（desktop.RegisterHotKey 用）。
func (s Settings) Hotkey() string {
	return s.HotkeyStr
}
