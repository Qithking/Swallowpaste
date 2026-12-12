// Package ui 的附属窗口：「关于」与「偏好设置」。
// 窗口归属应用作用域（p.cx）；重复点击菜单项时前置已有窗口而非新开。
// 偏好设置窗口采用 5 标签页结构（规范 §13）：
// General / Appearance / Storage / Ignore / Advanced。
//
// 本文件职责：两个附属窗口的完整实现。编辑控件直接绑定 *core.Signal，
// save 时统一写盘并回调 PopupState.reloadSettings（设置即时生效 + UI
// 响应式刷新）。
// 内容清单：
//   - showFront：前置已有窗口（重复打开不新开）
//   - openAbout：「关于」窗口（版本号取 debug.ReadBuildInfo）
//   - prefsState / newPrefsState：偏好设置编辑状态（各字段的编辑信号，
//     打开窗口时从 settings.Load 装载）
//   - openPreferences：偏好设置窗口壳（标签栏 + content）
//   - 表单构建件：labelRow/textInput/toggle/selectItems/selectControl/
//     saveButton/statusBar
//   - 五标签页：content/contentInner/generalTab/appearanceTab/storageTab/
//     ignoreTab（含 ignoreAppsSub/ignoreTypesSub/ignoreRegexSub 三个忽略
//     子页：应用列表/类型开关/正则）/advancedTab
//   - save：全部字段写回 settings.Settings → settings.Save → reloadSettings
package ui

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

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

// ─── 偏好设置窗口（5 标签页，规范 §13）───

// prefsState 持有偏好设置窗口打开期间的编辑状态。
// 信号在窗口打开时创建（应用作用域），不随内容重渲染而重置。
type prefsState struct {
	// 当前选中的标签页（0=General, 1=Appearance, 2=Storage, 3=Ignore, 4=Advanced）
	activeTab *core.Signal[int]

	// ─── General ───
	hotkey                  *core.Signal[string]
	pinHotkey               *core.Signal[string]
	deleteHotkey            *core.Signal[string]
	previewHotkey           *core.Signal[string]
	searchMode              *core.Signal[string]
	maxItems                *core.Signal[string]
	interval                *core.Signal[string]
	launchAtLogin           *core.Signal[bool]
	checkForUpdatesAuto     *core.Signal[bool]
	pasteAutomatically      *core.Signal[bool]
	pasteWithoutFormatting  *core.Signal[bool]

	// ─── Appearance ───
	imageHeight             *core.Signal[string]
	popupPosition           *core.Signal[string]
	pinPosition             *core.Signal[string]
	highlightMatches        *core.Signal[string]
	previewDelay            *core.Signal[string]
	openPreviewAutomatically *core.Signal[bool]
	showTitle               *core.Signal[bool]
	showFooter              *core.Signal[bool]
	showAppIcons            *core.Signal[bool]
	showSearchField         *core.Signal[bool]
	searchFieldMode         *core.Signal[string]
	showSpecialSymbols      *core.Signal[bool]
	showMenuIcon            *core.Signal[bool]
	showRecentCopy          *core.Signal[bool]
	showHexColorSwatch      *core.Signal[bool]

	// ─── Storage ───
	saveFiles  *core.Signal[bool]
	saveImages *core.Signal[bool]
	saveText   *core.Signal[bool]
	sortBy     *core.Signal[string]

	// ─── Ignore ───
	ignoreSubTab    *core.Signal[int] // 0=Apps, 1=Types, 2=Regex
	ignoreAppsAll   *core.Signal[bool] // 反向模式：仅记录列表内应用
	ignoreTypesText *core.Signal[string]
	ignoreRegexText *core.Signal[string]

	// ─── Advanced ───
	ignoreEvents           *core.Signal[bool]
	clearHistoryOnQuit     *core.Signal[bool]
	clearSystemClipboard   *core.Signal[bool]

	// 保存结果提示
	status *core.Signal[string]
}

// newPrefsState 从当前配置初始化编辑状态。
func newPrefsState(cx *core.Scope, s settings.Settings) *prefsState {
	str := func(v string) *core.Signal[string] { return core.NewSignal(cx, v) }
	flag := func(v bool) *core.Signal[bool] { return core.NewSignal(cx, v) }
	return &prefsState{
		activeTab: core.NewSignal(cx, 0),

		// General
		hotkey:                  str(s.HotkeyStr),
		pinHotkey:               str(s.PinHotkey),
		deleteHotkey:            str(s.DeleteHotkey),
		previewHotkey:           str(s.PreviewHotkey),
		searchMode:              str(s.SearchMode),
		maxItems:                str(strconv.Itoa(s.MaxItems)),
		interval:                str(strconv.Itoa(s.CheckIntervalMS)),
		launchAtLogin:           flag(s.LaunchAtLogin),
		checkForUpdatesAuto:     flag(s.CheckForUpdatesAuto),
		pasteAutomatically:      flag(s.PasteAutomatically),
		pasteWithoutFormatting:  flag(s.PasteWithoutFormatting),

		// Appearance
		imageHeight:              str(strconv.FormatFloat(s.ImageHeight, 'f', -1, 64)),
		popupPosition:            str(s.PopupPosition),
		pinPosition:              str(s.PinPosition),
		highlightMatches:         str(s.HighlightMatches),
		previewDelay:             str(strconv.Itoa(s.PreviewDelayMS)),
		openPreviewAutomatically: flag(s.OpenPreviewAutomatically),
		showTitle:                flag(s.ShowTitle),
		showFooter:               flag(s.ShowFooter),
		showAppIcons:             flag(s.ShowAppIcons),
		showSearchField:          flag(s.ShowSearchField),
		searchFieldMode:          str(s.SearchFieldMode),
		showSpecialSymbols:       flag(s.ShowSpecialSymbols),
		showMenuIcon:             flag(s.ShowMenuIcon),
		showRecentCopy:           flag(s.ShowRecentCopy),
		showHexColorSwatch:       flag(s.ShowHexColorSwatch),

		// Storage
		saveFiles:  flag(s.SaveFiles),
		saveImages: flag(s.SaveImages),
		saveText:   flag(s.SaveText),
		sortBy:     str(s.SortBy),

		// Ignore
		ignoreSubTab:    core.NewSignal(cx, 0),
		ignoreAppsAll:   flag(false),
		ignoreTypesText: str("Pasteboard generator type\ncom.agilebits.onepassword\ncom.typeit4me.clipping\nde.petermaurer.TransientPasteboardType\nnet.antelle.keeweb"),
		ignoreRegexText: str("^[a-zA-Z0-9]{50}$"),

		// Advanced
		ignoreEvents:         flag(s.IgnoreEvents),
		clearHistoryOnQuit:   flag(s.ClearHistoryOnQuit),
		clearSystemClipboard: flag(s.ClearSystemClipboard),

		status: str(""),
	}
}

// openPreferences 打开「偏好设置」窗口。
func (p *PopupState) openPreferences() {
	if showFront(p.prefsWin) {
		return
	}
	prefs := newPrefsState(p.cx, settings.Load())
	p.prefsWin = desktop.OpenWindow(p.cx, desktop.WindowOptions{
		Title: "偏好设置",
	}, func(cx *core.Scope) core.Node {
		return prefs.content(p)
	})
}

// ─── 公共控件辅助 ───

// labelRow 一行设置项：左侧固定宽度标签 + 右侧控件。
func (ps *prefsState) labelRow(label string, child core.Node, p *PopupState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
		Children: []core.Node{
			core.Text{
				Content: label,
				Style: core.Style{
					FontSize: 13, Color: p.textPrimary(), MinWidth: core.Pt(120),
				},
			},
			child,
		},
	}
}

// textInput 文本输入框（信号双向绑定）。
func (ps *prefsState) textInput(sig *core.Signal[string], hint string, p *PopupState) core.Node {
	return core.Input{
		Placeholder: hint,
		Value:       sig.Get,
		OnChange:    sig.Set,
		Style: core.Style{
			FlexGrow: 1, Height: core.Pt(24), FontSize: 13, Color: p.textPrimary(),
		},
	}
}

// toggle 开/关切换按钮。
func (ps *prefsState) toggle(sig *core.Signal[bool], p *PopupState) core.Node {
	return base.Button{
		LabelFunc: func() string {
			if sig.Get() {
				return "开"
			}
			return "关"
		},
		OnPress: func(core.PressEvent) { sig.Set(!sig.Get()) },
		Style:   core.Style{FontSize: 13, Color: p.textPrimary()},
		Children: []core.Node{core.Text{
			ContentFunc: func() string {
				if sig.Get() {
					return "开"
				}
				return "关"
			},
			Style: core.Style{FontSize: 13, Color: p.textPrimary()},
		}},
	}
}

// selectItems 构建单选下拉的选项列表。
func selectItems(options [][2]string, current string) []base.SelectItem {
	items := make([]base.SelectItem, len(options))
	for i, opt := range options {
		items[i] = base.SelectItem{Title: opt[0], Value: opt[1]}
	}
	return items
}

// selectControl 构建单选下拉控件。
func (ps *prefsState) selectControl(sig *core.Signal[string], options [][2]string, p *PopupState) core.Node {
	return base.Select{
		Items: func() []base.SelectItem { return selectItems(options, sig.Get()) },
		Value: func() *string { v := sig.Get(); return &v },
		OnChange: func(val *string) {
			if val != nil {
				sig.Set(*val)
			}
		},
		Style: core.Style{FontSize: 13, Color: p.textPrimary(), MinWidth: core.Pt(160)},
	}
}

// saveButton 构建保存按钮。
func (ps *prefsState) saveButton(p *PopupState) core.Node {
	return base.Button{
		Label:   "保存",
		OnPress: func(core.PressEvent) { ps.save(p) },
		Style: core.Style{
			FontSize:     13,
			AlignSelf:    core.AlignEnd,
			Padding:      core.Symmetric(4, 12),
			CornerRadius: core.Points(6),
			Background:   accentBg,
			Color:        accentText,
		},
		Children: []core.Node{core.Text{
			Content: "保存",
			Style:   core.Style{FontSize: 13, Color: accentText},
		}},
	}
}

// statusBar 构建状态提示文本（ContentFunc 响应 status signal 变化）。
func (ps *prefsState) statusBar(p *PopupState) core.Node {
	return core.Text{
		ContentFunc: ps.status.Get,
		Style:       core.Style{FontSize: 12, Color: p.textSecondary()},
	}
}

// ─── 标签页内容构建 ───

// content 构建偏好设置主窗口：标签栏 + 内容区 + 保存按钮。
// 用 core.Dynamic 包装使 activeTab 等 signal 变化时内容区响应式重建
// （否则 Func.Render 不创建 computation，signal 读取不被跟踪，
// 点击标签页后内容区不切换——与 buildContent 的 Bug4 修复相同）。
func (ps *prefsState) content(p *PopupState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return ps.contentInner(p)
	})
}

// contentInner 是 content 的实际构建逻辑，由 core.Dynamic 驱动。
func (ps *prefsState) contentInner(p *PopupState) core.Node {
	tabIdx := ps.activeTab.Get()
	tabNames := []string{"通用", "外观", "存储", "忽略", "高级"}

	// 构建标签列表
	tabs := make([]core.Node, len(tabNames))
	for i, name := range tabNames {
		idx := i
		tabs[i] = base.Tab{
			Label:    name,
			Selected: func() bool { return ps.activeTab.Get() == idx },
			OnPress:  func(core.PressEvent) { ps.activeTab.Set(idx) },
			Style: core.Style{
				Padding: core.Symmetric(6, 12), FontSize: 13,
				Color: p.textPrimary(),
			},
			Children: []core.Node{core.Text{
				Content:  name,
				Style:    core.Style{FontSize: 13, Color: p.textPrimary()},
			}},
		}
	}

	// 根据当前标签页选择内容
	var tabContent core.Node
	switch tabIdx {
	case 0:
		tabContent = ps.generalTab(p)
	case 1:
		tabContent = ps.appearanceTab(p)
	case 2:
		tabContent = ps.storageTab(p)
	case 3:
		tabContent = ps.ignoreTab(p)
	case 4:
		tabContent = ps.advancedTab(p)
	}

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			Padding:   core.Symmetric(12, 16),
			Gap:       8,
			MinWidth:  core.Pt(480),
		},
		Children: []core.Node{
			// 标签栏
			base.Tabs{
				Style: core.Style{Direction: core.Row, BorderWidth: 1, Borders: core.Edges{Bottom: 1}, BorderColor: p.borderColor()},
				Children: tabs,
			},
			// 内容区
			tabContent,
			// 保存按钮 + 状态提示
			ps.saveButton(p),
			ps.statusBar(p),
		},
	}
}

// generalTab 构建通用标签页（§13.1）。
func (ps *prefsState) generalTab(p *PopupState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 10, Padding: core.Symmetric(8, 0)},
		Children: []core.Node{
			ps.labelRow("打开弹窗快捷键", ps.textInput(ps.hotkey, "如 shift+mod+c", p), p),
			ps.labelRow("置顶快捷键", ps.textInput(ps.pinHotkey, "如 alt+p", p), p),
			ps.labelRow("删除快捷键", ps.textInput(ps.deleteHotkey, "如 alt+backspace", p), p),
			ps.labelRow("预览快捷键", ps.textInput(ps.previewHotkey, "如 ctrl+space", p), p),
			ps.labelRow("搜索模式", ps.selectControl(ps.searchMode, [][2]string{
				{"精确匹配", "exact"}, {"模糊匹配", "fuzzy"}, {"正则匹配", "regex"}, {"混合", "mixed"},
			}, p), p),
			ps.labelRow("登录时自启", ps.toggle(ps.launchAtLogin, p), p),
			ps.labelRow("自动检查更新", ps.toggle(ps.checkForUpdatesAuto, p), p),
			ps.labelRow("自动粘贴", ps.toggle(ps.pasteAutomatically, p), p),
			ps.labelRow("无格式粘贴", ps.toggle(ps.pasteWithoutFormatting, p), p),
		},
	}
}

// appearanceTab 构建外观标签页（§13.2）。
func (ps *prefsState) appearanceTab(p *PopupState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 10, Padding: core.Symmetric(8, 0), MinWidth: core.Pt(480)},
		Children: []core.Node{
			ps.labelRow("弹出位置", ps.selectControl(ps.popupPosition, [][2]string{
				{"光标处", "cursor"}, {"菜单栏图标", "menu"}, {"窗口中央", "window"}, {"屏幕中央", "screen"}, {"上次位置", "last"},
			}, p), p),
			ps.labelRow("置顶区位置", ps.selectControl(ps.pinPosition, [][2]string{
				{"顶部", "top"}, {"底部", "bottom"},
			}, p), p),
			ps.labelRow("图片行高", ps.textInput(ps.imageHeight, "1-200", p), p),
			ps.labelRow("高亮样式", ps.selectControl(ps.highlightMatches, [][2]string{
				{"加粗", "bold"}, {"颜色", "color"}, {"斜体", "italic"}, {"下划线", "underline"},
			}, p), p),
			ps.labelRow("预览延迟(ms)", ps.textInput(ps.previewDelay, "200-100000", p), p),
			ps.labelRow("自动展开预览", ps.toggle(ps.openPreviewAutomatically, p), p),
			ps.labelRow("显示标题", ps.toggle(ps.showTitle, p), p),
			ps.labelRow("显示搜索框", ps.toggle(ps.showSearchField, p), p),
			ps.labelRow("搜索框模式", ps.selectControl(ps.searchFieldMode, [][2]string{
				{"常驻", "always"}, {"搜索时", "during_search"},
			}, p), p),
			ps.labelRow("显示页脚", ps.toggle(ps.showFooter, p), p),
			ps.labelRow("显示来源图标", ps.toggle(ps.showAppIcons, p), p),
			ps.labelRow("显示不可见字符", ps.toggle(ps.showSpecialSymbols, p), p),
			ps.labelRow("显示菜单栏图标", ps.toggle(ps.showMenuIcon, p), p),
			ps.labelRow("图标旁显示最近复制", ps.toggle(ps.showRecentCopy, p), p),
			ps.labelRow("显示 hex 色块", ps.toggle(ps.showHexColorSwatch, p), p),
		},
	}
}

// storageTab 构建存储标签页（§13.3）。
func (ps *prefsState) storageTab(p *PopupState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 10, Padding: core.Symmetric(8, 0)},
		Children: []core.Node{
			ps.labelRow("保存文件", ps.toggle(ps.saveFiles, p), p),
			ps.labelRow("保存图片", ps.toggle(ps.saveImages, p), p),
			ps.labelRow("保存文本", ps.toggle(ps.saveText, p), p),
			ps.labelRow("最大条目数", ps.textInput(ps.maxItems, "1-999", p), p),
			ps.labelRow("排序依据", ps.selectControl(ps.sortBy, [][2]string{
				{"最近复制时间", "last_copy"}, {"首次复制时间", "first_copy"}, {"复制次数", "copy_count"},
			}, p), p),
			ps.labelRow("轮询间隔(ms)", ps.textInput(ps.interval, "", p), p),
		},
	}
}

// ignoreTab 构建忽略标签页（§13.4，含三个子标签）。
func (ps *prefsState) ignoreTab(p *PopupState) core.Node {
	subIdx := ps.ignoreSubTab.Get()
	subNames := []string{"应用", "类型", "正则"}

	// 子标签栏
	subTabs := make([]core.Node, len(subNames))
	for i, name := range subNames {
		idx := i
		subTabs[i] = base.Tab{
			Label:    name,
			Selected: func() bool { return ps.ignoreSubTab.Get() == idx },
			OnPress:  func(core.PressEvent) { ps.ignoreSubTab.Set(idx) },
			Style:    core.Style{Padding: core.Symmetric(4, 8), FontSize: 12},
			Children: []core.Node{core.Text{
				Content: name,
				Style:   core.Style{FontSize: 12, Color: p.textPrimary()},
			}},
		}
	}

	var subContent core.Node
	switch subIdx {
	case 0:
		subContent = ps.ignoreAppsSub(p)
	case 1:
		subContent = ps.ignoreTypesSub(p)
	case 2:
		subContent = ps.ignoreRegexSub(p)
	}

	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 8, Padding: core.Symmetric(8, 0)},
		Children: []core.Node{
			base.Tabs{
				Style:    core.Style{Direction: core.Row, BorderWidth: 1, Borders: core.Edges{Bottom: 1}, BorderColor: p.borderColor()},
				Children: subTabs,
			},
			subContent,
		},
	}
}

// ignoreAppsSub 忽略应用子页（§13.4 子标签 1）。
func (ps *prefsState) ignoreAppsSub(p *PopupState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 8, Padding: core.Symmetric(4, 0)},
		Children: []core.Node{
			ps.labelRow("仅记录列表内应用", ps.toggle(ps.ignoreAppsAll, p), p),
			core.Text{
				Content: "按应用忽略并非万无一失，能用粘贴板类型时优先用类型。",
				Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
			},
			core.Text{
				Content: "点击 + 按钮选择应用程序加入忽略列表。",
				Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
			},
		},
	}
}

// ignoreTypesSub 忽略类型子页（§13.4 子标签 2）。
func (ps *prefsState) ignoreTypesSub(p *PopupState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 8, Padding: core.Symmetric(4, 0)},
		Children: []core.Node{
			core.Text{
				Content: "每行一个粘贴板类型：",
				Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
			},
			core.Input{
				Placeholder: "每行一个粘贴板类型",
				Value:       ps.ignoreTypesText.Get,
				OnChange:    ps.ignoreTypesText.Set,
				Multiline:   true,
				Style: core.Style{
					FlexGrow: 1, FontSize: 12, Color: p.textPrimary(),
					MinHeight: core.Pt(120),
					BorderWidth: 1, BorderColor: p.borderColor(), CornerRadius: core.Points(6),
				},
			},
			core.Text{
				Content: "同时默认遵循 nspasteboard 约定类型（org.nspasteboard.TransientType / ConcealedType / AutoGeneratedType）。",
				Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
			},
		},
	}
}

// ignoreRegexSub 忽略正则子页（§13.4 子标签 3）。
func (ps *prefsState) ignoreRegexSub(p *PopupState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 8, Padding: core.Symmetric(4, 0)},
		Children: []core.Node{
			core.Text{
				Content: "每行一个正则表达式：",
				Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
			},
			core.Input{
				Placeholder: "每行一个正则表达式",
				Value:       ps.ignoreRegexText.Get,
				OnChange:    ps.ignoreRegexText.Set,
				Multiline:   true,
				Style: core.Style{
					FlexGrow: 1, FontSize: 12, Color: p.textPrimary(),
					MinHeight: core.Pt(120),
					BorderWidth: 1, BorderColor: p.borderColor(), CornerRadius: core.Points(6),
				},
			},
			core.Text{
				Content: "如 ^[a-zA-Z0-9]{50}$ 可拦截 50 位随机串（密钥等）。",
				Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
			},
		},
	}
}

// advancedTab 构建高级标签页（§13.5）。
func (ps *prefsState) advancedTab(p *PopupState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 10, Padding: core.Symmetric(8, 0)},
		Children: []core.Node{
			ps.labelRow("暂停记录", ps.toggle(ps.ignoreEvents, p), p),
			core.Text{
				Content: "开启后图标呈禁用态，不再记录任何复制内容。",
				Style:   core.Style{FontSize: 11, Color: p.textSecondary(), Padding: core.Symmetric(0, 120)},
			},
			core.Text{
				Content: "等价 CLI: defaults write org.swallowpaste ignoreEvents true / false",
				Style:   core.Style{FontSize: 11, Color: p.textSecondary(), Padding: core.Symmetric(0, 120)},
			},
			ps.labelRow("退出时清除历史", ps.toggle(ps.clearHistoryOnQuit, p), p),
			ps.labelRow("同时清空系统剪贴板", ps.toggle(ps.clearSystemClipboard, p), p),
		},
	}
}

// save 解析表单并写回配置文件；数值解析失败时保留原值。
// p 用于保存成功后触发弹窗侧 reloadSettings（即时生效）。
func (ps *prefsState) save(p *PopupState) {
	// 窗口外的字段以当前文件为准，避免误改
	s := settings.Load()

	// General
	s.HotkeyStr = ps.hotkey.Get()
	s.PinHotkey = ps.pinHotkey.Get()
	s.DeleteHotkey = ps.deleteHotkey.Get()
	s.PreviewHotkey = ps.previewHotkey.Get()
	s.SearchMode = ps.searchMode.Get()
	s.LaunchAtLogin = ps.launchAtLogin.Get()
	s.CheckForUpdatesAuto = ps.checkForUpdatesAuto.Get()
	s.PasteAutomatically = ps.pasteAutomatically.Get()
	s.PasteWithoutFormatting = ps.pasteWithoutFormatting.Get()

	// Appearance
	s.PopupPosition = ps.popupPosition.Get()
	s.PinPosition = ps.pinPosition.Get()
	s.HighlightMatches = ps.highlightMatches.Get()
	if v, err := strconv.ParseFloat(ps.imageHeight.Get(), 64); err == nil && v > 0 {
		s.ImageHeight = v
	}
	if v, err := strconv.Atoi(ps.previewDelay.Get()); err == nil && v >= 200 {
		s.PreviewDelayMS = v
	}
	s.OpenPreviewAutomatically = ps.openPreviewAutomatically.Get()
	s.ShowTitle = ps.showTitle.Get()
	s.ShowFooter = ps.showFooter.Get()
	s.ShowAppIcons = ps.showAppIcons.Get()
	s.ShowSearchField = ps.showSearchField.Get()
	s.SearchFieldMode = ps.searchFieldMode.Get()
	s.ShowSpecialSymbols = ps.showSpecialSymbols.Get()
	s.ShowMenuIcon = ps.showMenuIcon.Get()
	s.ShowRecentCopy = ps.showRecentCopy.Get()
	s.ShowHexColorSwatch = ps.showHexColorSwatch.Get()

	// Storage
	s.SaveFiles = ps.saveFiles.Get()
	s.SaveImages = ps.saveImages.Get()
	s.SaveText = ps.saveText.Get()
	if v, err := strconv.Atoi(ps.maxItems.Get()); err == nil && v > 0 {
		s.MaxItems = v
	}
	if v, err := strconv.Atoi(ps.interval.Get()); err == nil && v > 0 {
		s.CheckIntervalMS = v
	}
	s.SortBy = ps.sortBy.Get()

	// Advanced
	s.IgnoreEvents = ps.ignoreEvents.Get()
	s.ClearHistoryOnQuit = ps.clearHistoryOnQuit.Get()
	s.ClearSystemClipboard = ps.clearSystemClipboard.Get()

	if err := settings.Save(s); err != nil {
		ps.status.Set("保存失败：" + err.Error())
		return
	}
	// 保存后即时生效：重新加载设置并刷新 UI
	p.reloadSettings()
	ps.status.Set("已保存，即时生效")
}
