// Package ui builds the clipboard history popup: a translucent panel with a
// search field, a scrollable history list with selection, and a footer.
// UI 规范参考 Maccy UI 交互文档（docs/Maccy_UI交互文档.md）。
package ui

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// ─── 配色常量 ───
// Maccy 使用系统强调色（accentColor）做选中背景，这里用 macOS 默认蓝色 #0a84ff。
var (
	// 亮色模式
	textPrimaryLight   = core.RGBA(0x1d1d1f, 1) // 近黑
	textSecondaryLight = core.RGBA(0x86868b, 1) // 灰色辅助文字
	textBadgeLight     = core.RGBA(0x86868b, 1) // 快捷键徽章
	searchBgLight      = core.RGBA(0x000000, 0.06) // 灰度 0.06 填充
	borderLight        = core.RGBA(0x000000, 0.1)
	emptyTextLight     = core.RGBA(0x86868b, 1)

	// 暗色模式
	textPrimaryDark   = core.RGBA(0xf5f5f7, 1)
	textSecondaryDark = core.RGBA(0x98989d, 1)
	textBadgeDark     = core.RGBA(0x98989d, 1)
	searchBgDark      = core.RGBA(0xffffff, 0.08)
	borderDark        = core.RGBA(0xffffff, 0.1)
	emptyTextDark     = core.RGBA(0x98989d, 1)

	// 选中样式（强调色）
	accentBg     = core.RGBA(0x0a84ff, 0.8) // 系统蓝色 0.8 透明度
	accentText   = core.RGBA(0xffffff, 1)   // 白色前景
	accentRadius = core.Points(4)    // 选中圆角 4pt
)

// PopupState holds the UI state for the clipboard popup.
type PopupState struct {
	cx       *core.Scope
	store    *history.Store
	s        settings.Settings
	panel    *core.Window
	selector *base.Selection
	dark     bool

	// Signals
	items  *core.Signal[[]history.Item]
	search *core.Signal[string]
}

// PopupPanel wraps the panel window and exposes Refresh/Toggle.
type PopupPanel struct {
	Window *core.Window
	state  *PopupState
}

// Refresh reloads items from the store and updates the signal.
func (pp *PopupPanel) Refresh() {
	pp.state.refresh()
}

// Toggle shows or hides the panel.
// 每次显示时重新从数据库加载最新数据。
func (pp *PopupPanel) Toggle() {
	if pp.Window != nil {
		pp.state.refresh()
		pp.Window.Toggle()
	}
}

// NewPopupPanel creates and opens (hidden) the popup panel.
func NewPopupPanel(cx *core.Scope, store *history.Store, s settings.Settings) *PopupPanel {
	state := &PopupState{
		cx:       cx,
		store:    store,
		s:        s,
		selector: base.NewSelection(cx, false),
		dark:     cx.Dark(),
	}
	state.items = core.NewSignalFunc(cx, store.List(s.MaxItems), nil)
	state.search = core.NewSignal(cx, "")

	content := func(cx *core.Scope) core.Node {
		return state.buildContent(cx)
	}

	panel := desktop.OpenPanel(cx, desktop.PanelOptions{
		Width:       core.Points(s.PopupWidth),
		Height:      core.Points(s.PopupHeight),
		FitContent:  true,
		Transparent: true,
		HideOnBlur:  true,
		Material:    core.WindowMaterialPopover,
	}, content)

	panel.Hide()
	state.panel = panel
	return &PopupPanel{Window: panel, state: state}
}

// refresh reloads items from the store and updates the signal.
func (p *PopupState) refresh() {
	p.items.Set(p.store.List(p.s.MaxItems))
}

// ─── 颜色辅助方法 ───

func (p *PopupState) textPrimary() core.Color {
	if p.dark {
		return textPrimaryDark
	}
	return textPrimaryLight
}

func (p *PopupState) textSecondary() core.Color {
	if p.dark {
		return textSecondaryDark
	}
	return textSecondaryLight
}

func (p *PopupState) textBadge() core.Color {
	if p.dark {
		return textBadgeDark
	}
	return textBadgeLight
}

func (p *PopupState) searchBg() core.Color {
	if p.dark {
		return searchBgDark
	}
	return searchBgLight
}

func (p *PopupState) borderColor() core.Color {
	if p.dark {
		return borderDark
	}
	return borderLight
}

func (p *PopupState) emptyTextColor() core.Color {
	if p.dark {
		return emptyTextDark
	}
	return emptyTextLight
}

// ─── 内容构建 ───

// buildContent constructs the popup's view tree.
// 布局：Header（搜索区）→ 历史列表 → Footer（页脚）
func (p *PopupState) buildContent(cx *core.Scope) core.Node {
	filtered := core.NewMemoFunc(cx, func() []history.Item {
		q := p.search.Get()
		all := p.items.Get()
		if q == "" {
			return all
		}
		return clipboard.FilterItems(all, q, p.s.SearchMode)
	}, nil)

	return core.View{
		Style: core.Style{
			Direction:    core.Column,
			FlexGrow:     1,
			CornerRadius: 12,
			Overflow:     core.Hidden,
			MinWidth:     core.Pt(320),
			MaxWidth:     core.Pt(450),
			MaxHeight:    core.Pt(800),
			// 毛玻璃材质：使用 GlassEffect（Apple Liquid Glass）
			GlassEffect:      core.GlassRegular,
			GlassInteractive: true,
		},
		Children: []core.Node{
			p.buildHeader(cx),
			p.buildList(cx, filtered),
			p.buildFooter(cx),
		},
	}
}

// buildHeader 创建搜索区。
// 规范 §5：可选标题 → 搜索框（高 23pt 圆角容器，灰度填充）→ 侧栏按钮
func (p *PopupState) buildHeader(cx *core.Scope) core.Node {
	children := []core.Node{}

	// 可选标题「Swallowpaste」
	if p.s.ShowTitle {
		children = append(children, core.Text{
			Content: "Swallowpaste",
			Style: core.Style{
				FontSize:   13,
				FontWeight: core.FontWeightSemibold,
				Color:      p.textSecondary(),
				Margin:     core.Symmetric(0, 8),
				AlignSelf:  core.AlignCenter,
			},
		})
	}

	// 搜索框：高 23pt，圆角 6pt，灰度填充
	children = append(children, core.Input{
		Placeholder:   "type to search…",
		Value:         p.search.Get,
		OnChange:      func(text string) { p.search.Set(text) },
		OnSubmit:      func(text string) { p.activateSelected(cx) },
		AutoFocus:     true,
		NoAutoCorrect: true,
		Style: core.Style{
			FlexGrow:     1,
			Height:       core.Pt(23),
			FontSize:     13,
			CornerRadius: 6,
			Padding:      core.Symmetric(0, 8),
			Color:        p.textPrimary(),
			Background:   p.searchBg(),
		},
	})

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			Padding:    core.Symmetric(8, 12),
			Gap:        8,
			AlignItems: core.AlignCenter,
		},
		Children: children,
	}
}

// buildList 创建可滚动历史列表。
// 规范 §6：行高 22pt，选中样式（强调色 0.8 背景 + 白色前景，圆角 4pt）
func (p *PopupState) buildList(cx *core.Scope, filtered *core.Memo[[]history.Item]) core.Node {
	return base.List{
		Count: func() int {
			return len(filtered.Get())
		},
		Key: func(i int) any {
			items := filtered.Get()
			if i < len(items) {
				return items[i].ID
			}
			return i
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			items := filtered.Get()
			idx := row.Index()
			if idx >= len(items) {
				return core.View{}
			}
			it := items[idx]
			return p.buildRow(cx, it, idx)
		},
		Selection:     p.selector,
		OnActivate:    func(i int) { p.activateSelected(cx) },
		EstimatedSize: 22,
		// 每行基础样式：高 22pt
		ItemStyle: core.Style{Height: core.Pt(22)},
		// 选中行样式：强调色背景 + 圆角 4pt + 水平内边距 5pt
		ItemStyleFunc: func() core.Style {
			cursorKey := p.selector.Cursor()
			items := filtered.Get()
			for _, it := range items {
				if it.ID == cursorKey {
					return core.Style{
						Background:   accentBg,
						CornerRadius: accentRadius,
						Padding:      core.Symmetric(0, 5),
					}
				}
			}
			return core.Style{
				CornerRadius: accentRadius,
				Padding:      core.Symmetric(0, 5),
			}
		},
		ListStyle: core.Style{
			Padding: core.Symmetric(4, 4),
		},
		Empty: core.Text{
			Content: "No history yet — copy something!",
			Style: core.Style{
				Color:    p.emptyTextColor(),
				FontSize: 13,
				Padding:  core.All(20),
			},
		},
	}
}

// buildRow 创建单行条目。
// 规范 §6.1：[App图标] [缩略图] 标题文本（单行截断） ⌘N
func (p *PopupState) buildRow(cx *core.Scope, it history.Item, index int) core.Node {
	title := it.Preview
	if title == "" {
		switch it.Kind {
		case history.KindImage:
			title = fmt.Sprintf("Image %dx%d", it.ImageW, it.ImageH)
		case history.KindFile:
			title = it.FilePath
		}
	}

	// 快捷键徽章：⌘1 ~ ⌘9
	badge := ""
	if index < 9 {
		badge = fmt.Sprintf("⌘%d", index+1)
	}

	// 判断当前行是否被选中（决定文字颜色）
	cursorKey := p.selector.Cursor()
	isSelected := cursorKey == it.ID

	textColor := p.textPrimary()
	if isSelected {
		textColor = accentText
	}

	badgeColor := p.textBadge()
	if isSelected {
		badgeColor = core.RGBA(0xffffff, 0.7)
	}

	children := []core.Node{
		core.Text{
			Content:  title,
			MaxLines: 1,
			Style: core.Style{
				FontSize: 13,
				FlexGrow: 1,
				Color:    textColor,
			},
		},
	}

	if badge != "" {
		children = append(children, core.Text{
			Content: badge,
			Style: core.Style{
				FontSize: 11,
				Color:    badgeColor,
				Margin:   core.Symmetric(0, 8),
			},
		})
	}

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(0, 8),
			Height:     core.Pt(22),
			Gap:        4,
		},
		Children: children,
	}
}

// buildFooter 创建页脚。
// 规范 §9：Clear ⌘⌥⌫ · Preferences… ⌘, · About · Quit ⌘Q
func (p *PopupState) buildFooter(cx *core.Scope) core.Node {
	if !p.s.ShowFooter {
		return core.View{}
	}

	footerColor := p.textSecondary()
	dangerColor := core.RGBA(0xff3b30, 1) // 系统红色

	return core.View{
		Style: core.Style{
			Direction:   core.Row,
			Padding:     core.Symmetric(6, 12),
			Gap:         16,
			AlignItems:  core.AlignCenter,
			BorderWidth: 1,
			BorderColor: p.borderColor(),
			Borders:     core.Symmetric(1, 0),
		},
		Children: []core.Node{
			// Clear — 清除未置顶条目
			base.Button{
				Label: "Clear",
				OnPress: func(core.PressEvent) {
					p.store.Clear()
					p.refresh()
				},
				Style: core.Style{FontSize: 12, Color: dangerColor},
			},
			core.Text{
				Content: "⌘⌥⌫",
				Style: core.Style{
					FontSize: 10,
					Color:    p.textBadge(),
				},
			},
			// Preferences…
			base.Button{
				Label:   "Preferences…",
				OnPress: func(core.PressEvent) {},
				Style:   core.Style{FontSize: 12, Color: footerColor},
			},
			core.Text{
				Content: "⌘,",
				Style: core.Style{
					FontSize: 10,
					Color:    p.textBadge(),
				},
			},
			// 弹性间隔
			core.View{Style: core.Style{FlexGrow: 1}},
			// About
			base.Button{
				Label: "About",
				OnPress: func(core.PressEvent) {
					// TODO: 打开系统关于面板
				},
				Style: core.Style{FontSize: 12, Color: footerColor},
			},
			// Quit
			base.Button{
				Label: "Quit",
				OnPress: func(core.PressEvent) {
					desktop.RequestQuit(p.cx)
				},
				Style: core.Style{FontSize: 12, Color: footerColor},
			},
			core.Text{
				Content: "⌘Q",
				Style: core.Style{
					FontSize: 10,
					Color:    p.textBadge(),
				},
			},
		},
	}
}

// ─── 选择语义 ───
// 规范 §10：选中条目时执行动作由修饰键决定。
// 当前实现：基础复制语义。⌥⏎ 粘贴、⌥⇧⏎ 无格式粘贴待后续实现。

// activateSelected copies the selected item's text to the clipboard and hides the popup.
func (p *PopupState) activateSelected(cx *core.Scope) {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}

	// 查找选中条目
	cursorKey := p.selector.Cursor()
	var target *history.Item
	for i := range items {
		if items[i].ID == cursorKey {
			target = &items[i]
			break
		}
	}
	// 无选中时回退到第一条
	if target == nil {
		target = &items[0]
	}

	// 复制到剪贴板
	if target.Text != "" {
		cx.SetClipboard(target.Text)
	}

	// 清空搜索词并关闭弹窗
	p.search.Set("")
	if p.panel != nil {
		p.panel.Hide()
	}
}
