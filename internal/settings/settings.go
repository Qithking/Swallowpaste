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
	MaxItems  int    `yaml:"max_items"`
	// CheckIntervalMS 轮询间隔毫秒（默认 250，下限 200）；r93 调低：间隔越大来源错记窗口越大。
	CheckIntervalMS int `yaml:"check_interval_ms"`
	// PopupWidth/PopupHeight 面板尺寸；PopupHeight 为最大高度（底部把手可调）。
	PopupWidth  float64 `yaml:"popup_width"`
	PopupHeight float64 `yaml:"popup_height"`
	// SearchMode 搜索模式：exact/fuzzy/regex/mixed。
	SearchMode             string `yaml:"search_mode"`
	PasteAutomatically     bool   `yaml:"paste_automatically"`
	PasteWithoutFormatting bool   `yaml:"paste_without_formatting"`
	// CopyAsPlainText 复制条目时只写纯文本（混合条目剥离文件引用，r108 ⑦，默认关）。
	CopyAsPlainText bool `yaml:"copy_as_plain_text"`
	// PasteQueue 启用序列粘贴模式（r108 ⑧，默认关）：⇧Enter / 右键加入队列，触发键逐条粘贴。
	PasteQueue bool `yaml:"paste_queue"`
	// PasteQueueHotkey 序列粘贴触发键（默认 ⇧⌘V）：队列非空时每次触发粘贴下一条，空时唤起面板收集。
	PasteQueueHotkey   string  `yaml:"paste_queue_hotkey"`
	ShowTitle          bool    `yaml:"show_title"`
	ShowFooter         bool    `yaml:"show_footer"`
	ShowAppIcons       bool    `yaml:"show_app_icons"`
	ImageHeight        float64 `yaml:"image_height"`
	SuppressClearAlert bool    `yaml:"suppress_clear_alert"`
	// OpenPreviewAutomatically 键盘高亮停留后自动展开预览（§7，默认开）。
	OpenPreviewAutomatically bool `yaml:"open_preview_automatically"`
	// PreviewDelayMS 自动展开预览的延迟（毫秒，默认 1500）。
	PreviewDelayMS int `yaml:"preview_delay_ms"`

	LaunchAtLogin       bool `yaml:"launch_at_login"`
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
	// Theme 主题：dark 深色 / light 浅色 / system 跟随系统（默认 system，§13.2 Appearance）。
	Theme string `yaml:"theme"`
	// PanelLayout 主面板展示形态：list 列表（默认）/ timeline 时间轴（列表基础上叠加竖直时间轴）。
	PanelLayout string `yaml:"panel_layout"`
	// MenuIcon 菜单栏图标：app 应用图标 / clipboard 系统剪切板图标 / scissors 剪刀图标（默认 app）。
	MenuIcon string `yaml:"menu_icon"`
	// PanelOpacity 主界面透明度（面板衬底 alpha，范围 0.30-1.00，默认 0.35）。
	PanelOpacity float64 `yaml:"panel_opacity"`

	SaveFiles  bool `yaml:"save_files"`
	SaveImages bool `yaml:"save_images"`
	SaveText   bool `yaml:"save_text"`
	// SortBy 排序依据：last_copy / first_copy / copy_count（默认 last_copy）。
	SortBy string `yaml:"sort_by"`

	// IgnoreEvents 暂停记录所有新复制（ignoreEvents，默认关，§13.5 Advanced）。
	IgnoreEvents        bool `yaml:"ignore_events"`
	IgnoreOnlyNextEvent bool `yaml:"ignore_only_next_event"`
	// IgnoredSourceApps 忽略来源应用名单（r132 ①）：名单内来源应用的复制不入库（§13.5 隐私）。
	IgnoredSourceApps []string `yaml:"ignored_source_apps"`
	// IgnoredPasteboardTypes 忽略剪贴板生成器类型清单（r139）：原始类型名命中的复制在提取前整条不入库。
	IgnoredPasteboardTypes []string `yaml:"ignored_pasteboard_types"`
	// IgnoredPatterns 忽略内容正则清单（r139）：文本条目匹配文本、文件条目匹配全部路径，命中不入库。
	IgnoredPatterns []string `yaml:"ignored_patterns"`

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

func Default() Settings {
	return Settings{
		HotkeyStr:                "shift+cmd+c",
		MaxItems:                 100,
		CheckIntervalMS:          250,
		PopupWidth:               350,
		PopupHeight:              500,
		SearchMode:               "exact",
		ShowTitle:                false,
		ShowFooter:               true,
		ShowAppIcons:             true,
		ImageHeight:              50,
		OpenPreviewAutomatically: true,
		PreviewDelayMS:           1500,

		CheckForUpdatesAuto: true,
		UpdateTrack:         "stable",
		UpdateChannel:       "github",
		PinHotkey:           "alt+p",
		DeleteHotkey:        "alt+backspace",
		PreviewHotkey:       "ctrl+space",
		PasteQueueHotkey:    "shift+cmd+v",

		Theme:        "system",
		PanelLayout:  "list",
		MenuIcon:     "app",
		PanelOpacity: 0.35,

		SaveFiles:  true,
		SaveImages: true,
		SaveText:   true,
		SortBy:     "last_copy",

		ClearHistoryDays: 1,
		// 忽略剪贴板生成器类型默认清单（r139，对齐 Maccy）：瞬态类型不入库
		IgnoredPasteboardTypes: []string{"de.petermaurer.TransientPasteboardType", "com.typeit4me.clipping"},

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

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "swallowpaste", "settings.yaml")
}

// Load 读设置失败回退默认；解析失败备份坏文件且不覆盖，防默认值写回。
func Load() Settings {
	s := Default()
	path := configPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		if backup := path + ".corrupt"; os.WriteFile(backup, data, 0o600) == nil {
			fmt.Fprintf(os.Stderr, "swallowpaste: 设置文件解析失败，已备份到 %s\n", backup)
		}
		return Default() // 返回默认值，但不覆盖磁盘上的坏文件
	}
	clamp(&s)
	return s
}

// clamp 校正 Load 入口关键字段范围，防手工编辑/旧版迁移引入非法值。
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
	// PanelLayout 仅接受 list/timeline，其余（含空值）回退默认 list
	if s.PanelLayout != "list" && s.PanelLayout != "timeline" {
		s.PanelLayout = def.PanelLayout
	}
}

// Save 原子写入（临时文件 + rename）；覆盖前备份已损坏文件。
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
	// 临时文件与目标同目录故 rename 不跨设备，失败由 defer Remove 清理（P2-3.6）
	return os.Rename(tmpName, path)
}

func (s Settings) Hotkey() string {
	return s.HotkeyStr
}
