// Package ui 的附属窗口：「关于」与「偏好设置」。
// 窗口归属应用作用域（p.cx）；重复点击菜单项时前置已有窗口而非新开。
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

// ─── 偏好设置窗口 ───

// prefsState 持有偏好设置窗口打开期间的编辑状态。
// 信号在窗口打开时创建（应用作用域），不随内容重渲染而重置。
type prefsState struct {
	hotkey      *core.Signal[string]
	maxItems    *core.Signal[string]
	interval    *core.Signal[string]
	searchMode  *core.Signal[string]
	imageHeight *core.Signal[string]

	showTitle    *core.Signal[bool]
	showFooter   *core.Signal[bool]
	showAppIcons *core.Signal[bool]

	status *core.Signal[string] // 保存结果提示
}

// newPrefsState 从当前配置初始化编辑状态。
func newPrefsState(cx *core.Scope, s settings.Settings) *prefsState {
	str := func(v string) *core.Signal[string] { return core.NewSignal(cx, v) }
	flag := func(v bool) *core.Signal[bool] { return core.NewSignal(cx, v) }
	return &prefsState{
		hotkey:       str(s.HotkeyStr),
		maxItems:     str(strconv.Itoa(s.MaxItems)),
		interval:     str(strconv.Itoa(s.CheckIntervalMS)),
		searchMode:   str(s.SearchMode),
		imageHeight:  str(strconv.FormatFloat(s.ImageHeight, 'f', -1, 64)),
		showTitle:    flag(s.ShowTitle),
		showFooter:   flag(s.ShowFooter),
		showAppIcons: flag(s.ShowAppIcons),
		status:       str(""),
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

// content 构建偏好设置表单。
func (ps *prefsState) content(p *PopupState) core.Node {
	// labelRow 一行设置项：左侧固定宽度标签 + 右侧控件
	labelRow := func(label string, child core.Node) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style: core.Style{
						FontSize: 13, Color: p.textPrimary(), MinWidth: core.Pt(110),
					},
				},
				child,
			},
		}
	}
	// textInput 文本输入框（信号双向绑定）
	textInput := func(sig *core.Signal[string], hint string) core.Node {
		return core.Input{
			Placeholder: hint,
			Value:       sig.Get,
			OnChange:    sig.Set,
			Style: core.Style{
				FlexGrow: 1, Height: core.Pt(24), FontSize: 13, Color: p.textPrimary(),
			},
		}
	}
	// toggle 开/关切换按钮
	toggle := func(sig *core.Signal[bool]) core.Node {
		return base.Button{
			LabelFunc: func() string {
				if sig.Get() {
					return "开"
				}
				return "关"
			},
			OnPress: func(core.PressEvent) { sig.Set(!sig.Get()) },
			Style:   core.Style{FontSize: 13, Color: p.textPrimary()},
		}
	}

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			Padding:   core.Symmetric(16, 20),
			Gap:       12,
			MinWidth:  core.Pt(380),
		},
		Children: []core.Node{
			labelRow("快捷键", textInput(ps.hotkey, "如 ⇧⌘C 对应 shift+mod+c")),
			labelRow("搜索模式", textInput(ps.searchMode, "exact / fuzzy / regex / mixed")),
			labelRow("最大条目数", textInput(ps.maxItems, "")),
			labelRow("轮询间隔毫秒", textInput(ps.interval, "")),
			labelRow("图片行高", textInput(ps.imageHeight, "")),
			labelRow("显示标题", toggle(ps.showTitle)),
			labelRow("显示页脚", toggle(ps.showFooter)),
			labelRow("显示来源图标", toggle(ps.showAppIcons)),
			base.Button{
				Label:   "保存",
				OnPress: func(core.PressEvent) { ps.save() },
				Style: core.Style{
					FontSize:     13,
					AlignSelf:    core.AlignEnd,
					Padding:      core.Symmetric(4, 12),
					CornerRadius: core.Points(6),
					Background:   accentBg,
					Color:        accentText,
				},
			},
			core.Text{
				Content: ps.status.Get(),
				Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
			},
		},
	}
}

// save 解析表单并写回配置文件；数值解析失败时保留原值。
func (ps *prefsState) save() {
	// 窗口外的字段（面板尺寸等）以当前文件为准，避免误改
	s := settings.Load()
	s.HotkeyStr = ps.hotkey.Get()
	s.SearchMode = ps.searchMode.Get()
	if v, err := strconv.Atoi(ps.maxItems.Get()); err == nil && v > 0 {
		s.MaxItems = v
	}
	if v, err := strconv.Atoi(ps.interval.Get()); err == nil && v > 0 {
		s.CheckIntervalMS = v
	}
	if v, err := strconv.ParseFloat(ps.imageHeight.Get(), 64); err == nil && v > 0 {
		s.ImageHeight = v
	}
	s.ShowTitle = ps.showTitle.Get()
	s.ShowFooter = ps.showFooter.Get()
	s.ShowAppIcons = ps.showAppIcons.Get()

	if err := settings.Save(s); err != nil {
		ps.status.Set("保存失败：" + err.Error())
		return
	}
	ps.status.Set("已保存，重启应用后生效")
}
