// Package ui 的附属窗口：「关于」与「偏好设置」。
// 窗口归属应用作用域（p.cx）；重复点击菜单项时前置已有窗口而非新开。
// 偏好设置窗口为单页分组卡片布局（用户参考图：无侧栏，小节标题 +
// 卡片行）：通用/外观/存储/快捷键设置 4 分区纵向排列，可滚动。
//
// 本文件职责：两个附属窗口的完整实现。编辑控件直接绑定 *core.Signal，
// save 时统一写盘并回调 PopupState.reloadSettings（设置即时生效 + UI
// 响应式刷新）。
// 内容清单：
//   - showFront：前置已有窗口（重复打开不新开）
//   - openAbout：「关于」窗口（版本号取 debug.ReadBuildInfo）
//   - prefsState / newPrefsState：偏好设置编辑状态（各字段的编辑信号，
//     打开窗口时从 settings.Load 装载）
//   - openPreferences：偏好设置窗口壳（ui.Settings 标准设置界面）
//   - 样式化控件辅助：switchControl/selectControl/inputControl
//   - hotkeyRecorder（hotkey.go）：快捷键录制控件（点击录制组合键）
//   - content/categories：单页分组卡片（通用/外观/存储/快捷键设置，
//     原 spec 外设置项已按需求删除）
//   - save：全部字段写回 settings.Settings → settings.Save → reloadSettings
package ui

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/settings"
)

// showFront 已有未关闭窗口时显示并前置聚焦，返回 true 表示已复用。
func showFront(w *core.Window) bool {
	if w == nil || w.Closed() {
		return false
	}
	if !w.Visible() {
		w.Show()
	}
	w.Focus()
	return true
}

// ─── 关于窗口 ───

// openAbout 打开「关于」窗口。
func (p *PopupState) openAbout() {
	if showFront(p.aboutWin) {
		return
	}
	p.aboutWin = desktop.OpenWindow(p.cx, desktop.WindowOptions{
		Title: "关于 Swallowpaste",
	}, func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{
				Direction: core.Column,
				Padding:   core.Symmetric(16, 20),
				Gap:       6,
				MinWidth:  core.Pt(300),
			},
			Children: []core.Node{
				core.Text{
					Content: "Swallowpaste",
					Style: core.Style{
						FontSize:   17,
						FontWeight: core.FontWeightSemibold,
						Color:      p.textPrimary(),
					},
				},
				core.Text{
					Content: "macOS 剪贴板历史工具",
					Style:   core.Style{FontSize: 13, Color: p.textSecondary()},
				},
				core.Text{
					Content: "全局快捷键打开历史面板，支持文本、图片与文件的复制、搜索与清除。",
					Style:   core.Style{FontSize: 13, Color: p.textSecondary()},
				},
			},
		}
	})
}

// ─── 偏好设置窗口（nsgo ui.Settings 标准设置界面）───

// prefsState 持有偏好设置窗口打开期间的编辑状态。
// 信号在窗口打开时创建（应用作用域），不随内容重渲染而重置。
type prefsState struct {
	// 窗口作用域：快捷键录制控件信号挂载用（newPrefsState 赋值）
	cx *core.Scope

	// ─── 通用 ───
	launchAtLogin        *core.Signal[bool]
	checkForUpdatesAuto  *core.Signal[bool]
	updateChannel        *core.Signal[string]
	clearHistoryOnQuit   *core.Signal[bool]
	clearHistoryDays     *core.Signal[string]
	clearSystemClipboard *core.Signal[bool]

	// ─── 外观 ───
	theme                    *core.Signal[string]
	menuIcon                 *core.Signal[string]
	imageHeight              *core.Signal[string]
	openPreviewAutomatically *core.Signal[bool]
	showSpecialSymbols       *core.Signal[bool]

	// ─── 存储 ───
	saveFiles  *core.Signal[bool]
	saveImages *core.Signal[bool]
	saveText   *core.Signal[bool]
	sortBy     *core.Signal[string]
	maxItems   *core.Signal[string]

	// ─── 快捷键设置 ───
	hotkey        *core.Signal[string]
	pinHotkey     *core.Signal[string]
	deleteHotkey  *core.Signal[string]
	previewHotkey *core.Signal[string]

	// 快捷键录制控件（r40，替代手动文本输入）：行控件以 &ps.xxxCtl
	// 挂入设置分区；newPrefsState 尾部构造（需引用 st 自身）
	hotkeyCtl  hotkeyRecorder
	pinCtl     hotkeyRecorder
	deleteCtl  hotkeyRecorder
	previewCtl hotkeyRecorder

	// 保存结果提示
	status *core.Signal[string]

	// 立即生效回调：控件变更时触发（写盘 + 主面板刷新）。
	// content(p) 装配为 save(p)；测试注入空操作避免写真实配置文件。
	onApply func()
}

// newPrefsState 从当前配置初始化编辑状态。
func newPrefsState(cx *core.Scope, s settings.Settings) *prefsState {
	str := func(v string) *core.Signal[string] { return core.NewSignal(cx, v) }
	flag := func(v bool) *core.Signal[bool] { return core.NewSignal(cx, v) }
	st := &prefsState{
		// 通用
		launchAtLogin:        flag(s.LaunchAtLogin),
		checkForUpdatesAuto:  flag(s.CheckForUpdatesAuto),
		updateChannel:        str(s.UpdateChannel),
		clearHistoryOnQuit:   flag(s.ClearHistoryOnQuit),
		clearHistoryDays:     str(strconv.Itoa(s.ClearHistoryDays)),
		clearSystemClipboard: flag(s.ClearSystemClipboard),

		// 外观
		theme:                    str(s.Theme),
		menuIcon:                 str(s.MenuIcon),
		imageHeight:              str(strconv.FormatFloat(s.ImageHeight, 'f', -1, 64)),
		openPreviewAutomatically: flag(s.OpenPreviewAutomatically),
		showSpecialSymbols:       flag(s.ShowSpecialSymbols),

		// 存储
		saveFiles:  flag(s.SaveFiles),
		saveImages: flag(s.SaveImages),
		saveText:   flag(s.SaveText),
		sortBy:     str(s.SortBy),
		maxItems:   str(strconv.Itoa(s.MaxItems)),

		// 快捷键设置
		hotkey:        str(s.HotkeyStr),
		pinHotkey:     str(s.PinHotkey),
		deleteHotkey:  str(s.DeleteHotkey),
		previewHotkey: str(s.PreviewHotkey),

		status:  str(""),
		onApply: func() {},
	}
	st.cx = cx
	// 录制控件在字面量外构造：需要引用 st 自身（onApply 运行时间接调用）
	st.hotkeyCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.hotkey, "prefs-hotkey")
	st.pinCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.pinHotkey, "prefs-pin-hotkey")
	st.deleteCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.deleteHotkey, "prefs-delete-hotkey")
	st.previewCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.previewHotkey, "prefs-preview-hotkey")
	return st
}

// openPreferences 打开「偏好设置」窗口。
func (p *PopupState) openPreferences() {
	if showFront(p.prefsWin) {
		return
	}
	prefs := newPrefsState(p.cx, settings.Load())
	p.prefsWin = desktop.OpenWindow(p.cx, desktop.WindowOptions{
		Title:  "偏好设置",
		Width:  640,
		Height: 600,
	}, func(cx *core.Scope) core.Node {
		return prefs.content(p)
	})
}

// ─── 样式化控件辅助（nsgo ui 包）───

// switchControl macOS 原生样式开关（System 变体；无系统开关的环境
// 自动回退到 ui 内置样式的开关）。SizeSmall 让开关在行内更小巧协调
// （用户反馈开关偏大）。
func (ps *prefsState) switchControl(sig *core.Signal[bool], testID, label string) ui.Switch {
	return ui.Switch{
		Checked:  sig.Get,
		OnChange: func(v bool) { sig.Set(v); ps.onApply() },
		Label:    label,
		Variant:  ui.SwitchSystem,
		Size:     ui.SizeSmall,
		TestID:   testID,
	}
}

// selectControl 带样式的下拉选择。
func (ps *prefsState) selectControl(sig *core.Signal[string], options []ui.Option[string], label string) ui.Select[string] {
	return ui.Select[string]{
		Options:     options,
		Value:       sig.Get,
		OnChange:    func(v string) { sig.Set(v); ps.onApply() },
		Label:       label,
		Placeholder: "未设置",
	}
}

// inputControl 带样式的文本输入框：编辑中只更新信号，失焦或回车才
// 触发保存（避免每个按键写盘 + 刷新主面板）；dirty 门控避免未编辑
// 的失焦误存。统一 120pt 宽度，行内更协调。
func (ps *prefsState) inputControl(sig *core.Signal[string], testID, hint, label string) ui.Input {
	dirty := false
	apply := func() {
		if dirty {
			dirty = false
			ps.onApply()
		}
	}
	return ui.Input{
		Value:       sig.Get,
		OnChange:    func(v string) { sig.Set(v); dirty = true },
		OnSubmit:    func(string) { apply() },
		OnBlur:      apply,
		Placeholder: hint,
		Label:       label,
		Style:       core.Style{Width: core.Pt(120)},
		TestID:      testID,
	}
}

// content 用 nsgo 标准 ui.Settings 构建偏好设置界面。单页分组卡片
// 布局（用户参考图）：无侧栏、无页面大标题（HideHeading，窗口标题
// 栏已示「偏好设置」）、无分区描述文字（用户反馈「没啥用」），小节
// 标题 + 白色圆角卡片纵向排列。控件为带样式的 Switch/Select/Input
// （macOS 原生 NSSwitch 小号），变更立即保存生效（无保存按钮）；
// 保存状态提示固定窗口底部（无提示时不占位）。
func (ps *prefsState) content(p *PopupState) core.Node {
	ps.onApply = func() { ps.save(p) }
	return core.View{
		Style: ui.FillRest.Merge(core.Style{Direction: core.Column}),
		Children: []core.Node{
			ui.Settings{
				Categories:  ps.categories(),
				Title:       "偏好设置",
				HideSearch:  true,
				HideSidebar: true,
				HideHeading: true,
				Narrow:      func() bool { return true },
			},
			// 底部状态条：保存成功/失败提示（右下小字，空提示时整条隐藏）
			core.Show{
				When: func() bool { return ps.status.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyEnd,
								FlexShrink:     core.NoShrink,
								Padding:        core.Symmetric(6, 16),
								Borders:        core.Edges{Top: 1},
								BorderColors:   core.EdgeColors{Top: p.borderColor()},
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: ps.status.Get,
								Style:       core.Style{FontSize: 12, Color: p.textSecondary()},
							},
						},
					}
				},
			},
		},
	}
}

// categories 偏好设置分类（对照需求原文 4 分区：通用/外观/存储/
// 快捷键设置；spec 外设置项已按需求删除）。
func (ps *prefsState) categories() []ui.SettingsCategory {
	return []ui.SettingsCategory{
		{
			ID:    "general",
			Title: "通用",
			Icon:  lucide.Settings,
			Groups: []ui.SettingsGroup{
				{
					Title: "常规",
					Items: []ui.SettingsItem{
						{
							ID:          "launch-at-login",
							Title:       "登录时启动",
							Description: "开机登录后自动运行 Swallowpaste",
							Control:     ps.switchControl(ps.launchAtLogin, "prefs-launch-at-login", "登录时启动"),
						},
						{
							ID:          "clear-history-on-quit",
							Title:       "退出时清除历史记录",
							Description: "清除距今天超过设定天数的旧条目（置顶条目不受影响）",
							Control:     ps.switchControl(ps.clearHistoryOnQuit, "prefs-clear-history-on-quit", "退出时清除历史记录"),
						},
						{
							ID:          "clear-history-days",
							Title:       "保留天数",
							Description: "仅保留最近 N 天内复制的历史，超出部分在退出时清除（0=全部清除，默认 1 天）",
							Control:     ps.inputControl(ps.clearHistoryDays, "prefs-clear-history-days", "0=全部清除，默认 1 天", "保留天数"),
						},
						{
							ID:      "clear-system-clipboard",
							Title:   "退出时清除系统剪切板",
							Control: ps.switchControl(ps.clearSystemClipboard, "prefs-clear-system-clipboard", "退出时清除系统剪切板"),
						},
					},
				},
				{
					Title: "更新",
					Items: []ui.SettingsItem{
						{
							ID:      "check-for-updates",
							Title:   "自动检查更新",
							Control: ps.switchControl(ps.checkForUpdatesAuto, "prefs-check-for-updates", "自动检查更新"),
						},
						{
							ID:    "update-channel",
							Title: "更新通道",
							Control: ps.selectControl(ps.updateChannel, []ui.Option[string]{
								{Value: "github", Label: "GitHub 官网"},
								{Value: "proxy", Label: "gh-proxy.com 代理"},
							}, "更新通道"),
						},
					},
				},
			},
		},
		{
			ID:    "appearance",
			Title: "外观",
			Icon:  lucide.Palette,
			Groups: []ui.SettingsGroup{
				{
					Items: []ui.SettingsItem{
						{
							ID:    "theme",
							Title: "主题",
							Control: ps.selectControl(ps.theme, []ui.Option[string]{
								{Value: "dark", Label: "深色"},
								{Value: "light", Label: "浅色"},
								{Value: "system", Label: "跟随系统"},
							}, "主题"),
						},
						{
							ID:          "menu-icon",
							Title:       "显示菜单图标",
							Description: "默认应用图标，支持系统剪切板与剪刀",
							Control: ps.selectControl(ps.menuIcon, []ui.Option[string]{
								{Value: "app", Label: "应用图标"},
								{Value: "clipboard", Label: "系统剪切板图标"},
								{Value: "scissors", Label: "剪刀图标"},
							}, "显示菜单图标"),
						},
						{
							ID:      "show-special-symbols",
							Title:   "显示特殊符号",
							Control: ps.switchControl(ps.showSpecialSymbols, "prefs-show-special-symbols", "显示特殊符号"),
						},
						{
							ID:          "image-height",
							Title:       "图片行高",
							Description: "默认50",
							Control:     ps.inputControl(ps.imageHeight, "prefs-image-height", "1-200", "图片行高"),
						},
						{
							ID:          "auto-preview",
							Title:       "开启自动预览",
							Description: "开启后支持鼠标移动展开/关闭预览面板",
							Control:     ps.switchControl(ps.openPreviewAutomatically, "prefs-auto-preview", "开启自动预览"),
						},
					},
				},
			},
		},
		{
			ID:    "storage",
			Title: "存储",
			Icon:  lucide.HardDrive,
			Groups: []ui.SettingsGroup{
				{
					Items: []ui.SettingsItem{
						{
							ID:      "save-files",
							Title:   "保存文件",
							Control: ps.switchControl(ps.saveFiles, "prefs-save-files", "保存文件"),
						},
						{
							ID:      "save-images",
							Title:   "保存图片",
							Control: ps.switchControl(ps.saveImages, "prefs-save-images", "保存图片"),
						},
						{
							ID:      "save-text",
							Title:   "保存文本",
							Control: ps.switchControl(ps.saveText, "prefs-save-text", "保存文本"),
						},
						{
							ID:          "max-items",
							Title:       "数量",
							Description: "默认100",
							Control:     ps.inputControl(ps.maxItems, "prefs-max-items", "默认100", "数量"),
						},
						{
							ID:    "sort-by",
							Title: "排序方式",
							Control: ps.selectControl(ps.sortBy, []ui.Option[string]{
								{Value: "last_copy", Label: "上次复制时间"},
								{Value: "first_copy", Label: "首次复制时间"},
								{Value: "copy_count", Label: "复制次数"},
							}, "排序方式"),
						},
					},
				},
			},
		},
		{
			ID:    "shortcuts",
			Title: "快捷键设置",
			Icon:  lucide.Keyboard,
			Groups: []ui.SettingsGroup{
				{
					Items: []ui.SettingsItem{
						{
							ID:          "hotkey",
							Title:       "打开窗口",
							Description: "点击录制，修改后需重启应用生效",
							Control:     &ps.hotkeyCtl,
						},
						{
							ID:      "pin-hotkey",
							Title:   "置顶",
							Control: &ps.pinCtl,
						},
						{
							ID:      "delete-hotkey",
							Title:   "删除",
							Control: &ps.deleteCtl,
						},
						{
							ID:          "preview-hotkey",
							Title:       "自动预览",
							Description: "与外观下的开启自动预览同一功能",
							Control:     &ps.previewCtl,
						},
					},
				},
			},
		},
	}
}

// save 解析表单并写回配置文件；数值解析失败时保留原值。
// p 用于保存成功后触发弹窗侧 reloadSettings（即时生效）。
func (ps *prefsState) save(p *PopupState) {
	// 窗口外的字段以当前文件为准，避免误改
	s := settings.Load()

	// 通用
	s.LaunchAtLogin = ps.launchAtLogin.Get()
	s.CheckForUpdatesAuto = ps.checkForUpdatesAuto.Get()
	s.UpdateChannel = ps.updateChannel.Get()
	s.ClearHistoryOnQuit = ps.clearHistoryOnQuit.Get()
	// 清除天数：非法或负数保留原值（0=全部清除）
	if v, err := strconv.Atoi(ps.clearHistoryDays.Get()); err == nil && v >= 0 {
		s.ClearHistoryDays = v
	}
	s.ClearSystemClipboard = ps.clearSystemClipboard.Get()

	// 外观
	s.Theme = ps.theme.Get()
	s.MenuIcon = ps.menuIcon.Get()
	if v, err := strconv.ParseFloat(ps.imageHeight.Get(), 64); err == nil && v > 0 {
		s.ImageHeight = v
	}
	s.OpenPreviewAutomatically = ps.openPreviewAutomatically.Get()
	s.ShowSpecialSymbols = ps.showSpecialSymbols.Get()

	// 存储
	s.SaveFiles = ps.saveFiles.Get()
	s.SaveImages = ps.saveImages.Get()
	s.SaveText = ps.saveText.Get()
	if v, err := strconv.Atoi(ps.maxItems.Get()); err == nil && v > 0 {
		s.MaxItems = v
	}
	s.SortBy = ps.sortBy.Get()

	// 快捷键设置（保存后重启生效：bindKeys 启动时注册一次）
	s.HotkeyStr = ps.hotkey.Get()
	s.PinHotkey = ps.pinHotkey.Get()
	s.DeleteHotkey = ps.deleteHotkey.Get()
	s.PreviewHotkey = ps.previewHotkey.Get()

	if err := settings.Save(s); err != nil {
		ps.status.Set("保存失败：" + err.Error())
		return
	}
	// 保存后即时生效：重新加载设置并刷新 UI
	p.reloadSettings()
	ps.status.Set("已保存")
}
