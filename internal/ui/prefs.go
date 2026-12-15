// Package ui 的附属窗口：「偏好设置」（nsgo ui.Settings 标准设置界面，单页分组卡片布局，可滚动）。
// 控件直接绑定 *core.Signal，变更即时写盘并回调 reloadSettings（设置即时生效）；重复打开时前置已有窗口。
package ui

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/settings"
)

// ─── 偏好设置窗口（nsgo ui.Settings 标准设置界面）───

// prefsState 持有偏好设置窗口打开期间的编辑状态（信号在应用作用域创建，不随内容重渲染而重置）。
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
	panelOpacity             *core.Signal[string]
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

	// 快捷键录制控件（替代手动文本输入）：行控件以 &ps.xxxCtl 挂入设置分区；newPrefsState 尾部构造（需引用 st 自身）
	hotkeyCtl  hotkeyRecorder
	pinCtl     hotkeyRecorder
	deleteCtl  hotkeyRecorder
	previewCtl hotkeyRecorder

	// 保存结果提示
	status *core.Signal[string]

	// 立即生效回调：控件变更时触发（写盘 + 主面板刷新）；content(p) 装配为 save(p)，测试注入空操作避免写真实配置文件。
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
		panelOpacity:             str(strconv.FormatFloat(s.PanelOpacity, 'f', -1, 64)),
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

// switchControl macOS 原生样式开关（System 变体，无系统开关环境自动回退内置样式）；SizeSmall 行内更小巧。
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

// inputControl 带样式的文本输入框：编辑中只更新信号，失焦/回车才触发保存（避免每个按键写盘+刷新），dirty 门控防未编辑误存；统一 120pt 宽。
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

// content 构建偏好设置界面（单页分组卡片布局）；亮色为灰底白卡（macOS 系统设置风格），暗色沿用窗口默认层级。
// 控件为 macOS 原生样式、变更立即保存生效（无保存按钮）。
// nsgo ui.Settings 不暴露卡片样式，故按其单页渲染（HideSidebar+HideHeading+Narrow）
// 用 FormSection/FormRow 自组装，行 TestID 与原 ui.Settings 口径一致（settings-<分类>-<项>）。
func (ps *prefsState) content(p *PopupState) core.Node {
	ps.onApply = func() { ps.save(p) }
	return core.View{
		Style: ui.FillRest.Merge(core.Style{Direction: core.Column}),
		Children: []core.Node{
			core.Scroll{
				Style: ui.FillRest,
				Children: []core.Node{core.View{
					Children: ps.pageNodes(p),
					StyleFunc: func() core.Style {
						st := core.Style{Direction: core.Column, Padding: core.All(20), Gap: core.Points(20)}
						if !ps.prefDark(p) {
							// 亮色：页面灰底（卡片白色由 FormSection.CardStyleFunc 设置）
							st.Background = core.RGBA(0xECECEC, 1)
						}
						return st
					},
				}},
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

// prefDark 偏好页暗色判定：应用主题设置（快照）叠加系统外观（cx.Dark 信号跟踪，系统切换时页面样式实时重建）。
func (ps *prefsState) prefDark(p *PopupState) bool {
	return themeDark(p.s.Theme, ps.cx.Dark())
}

// pageNodes 单页全量节点：分类标题 + 分组卡片，与 ui.Settings 单页渲染等价。
func (ps *prefsState) pageNodes(p *PopupState) []core.Node {
	colors := ui.ColorsOf(ps.cx)
	var nodes []core.Node
	for _, cat := range ps.categories(p) {
		title := ui.Text(cat.Title, 13, ui.Bold, colors.Text)
		title.Role = core.RoleHeader
		nodes = append(nodes, title)
		for _, group := range cat.Groups {
			rows := make([]core.Node, 0, len(group.Items))
			for _, item := range group.Items {
				rows = append(rows, ui.FormRow{
					Title:   item.Title,
					Detail:  item.Description,
					Control: item.Control,
					TestID:  "settings-" + cat.ID + "-" + item.ID,
				})
			}
			nodes = append(nodes, ui.FormSection{
				Title:    group.Title,
				Children: rows,
				CardStyleFunc: func() core.Style {
					if ps.prefDark(p) {
						return core.Style{} // 暗色：沿用 FormSection 默认（文字色 4.5% 叠加的原层级）
					}
					// 亮色：白卡 + 淡描边（灰底上的层级）
					return core.Style{Background: core.RGBA(0xFFFFFF, 1), BorderWidth: 1, BorderColor: p.borderColor()}
				},
			})
		}
	}
	return nodes
}

// categories 偏好设置分类（对照需求 4 分区：通用/外观/存储/快捷键设置；spec 外设置项已按需求删除）。
func (ps *prefsState) categories(p *PopupState) []ui.SettingsCategory {
	verCtrl, updCtrl := p.aboutControls()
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
							ID:          "panel-opacity",
							Title:       "主界面透明度",
							Description: "默认 0.92，范围 0.30-1.00",
							Control:     ps.inputControl(ps.panelOpacity, "prefs-panel-opacity", "0.30-1.00", "主界面透明度"),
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
		{
			ID:    "about",
			Title: "关于",
			Icon:  lucide.Info,
			Groups: []ui.SettingsGroup{
				{
					Items: []ui.SettingsItem{
						{
							ID:          "version",
							Title:       "Swallowpaste",
							Description: "macOS 剪贴板历史工具 · Copyright © 2026 thking",
							Control:     verCtrl,
						},
						{
							ID:          "check-update",
							Title:       "检查更新",
							Description: "以 GitHub 最新发布为版本基准",
							Control:     updCtrl,
						},
					},
				},
			},
		},
	}
}

// save 解析表单并写回配置文件（数值解析失败时保留原值）；p 用于保存成功后触发弹窗侧 reloadSettings。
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
	// 主界面透明度：0.30-1.00 之外保留原值
	if v, err := strconv.ParseFloat(ps.panelOpacity.Get(), 64); err == nil && v >= 0.3 && v <= 1 {
		s.PanelOpacity = v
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
