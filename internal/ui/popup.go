// Package ui builds the clipboard history popup: a translucent panel with a
// search field, a scrollable history list with selection, and a footer.
// UI 规范参考 Maccy UI 交互文档（docs/Maccy_UI交互文档.md）。
package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/filepreview"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// ─── 配色常量 ───
// Maccy 使用系统强调色（accentColor）做选中背景，这里用 macOS 默认蓝色 #0a84ff。
var (
	// 亮色模式
	textPrimaryLight   = core.RGBA(0x1d1d1f, 1)   // 近黑
	textSecondaryLight = core.RGBA(0x86868b, 1)   // 灰色辅助文字
	textBadgeLight     = core.RGBA(0x86868b, 1)   // 快捷键徽章
	borderLight        = core.RGBA(0x000000, 0.1) // 分隔线
	emptyTextLight     = core.RGBA(0x86868b, 1)
	panelTintLight     = core.RGBA(0xf2f2f4, 0.55) // 面板浅色衬底：压住透出的壁纸，观感更实

	// 暗色模式
	textPrimaryDark   = core.RGBA(0xf5f5f7, 1)
	textSecondaryDark = core.RGBA(0x98989d, 1)
	textBadgeDark     = core.RGBA(0x98989d, 1)
	borderDark        = core.RGBA(0xffffff, 0.1)
	emptyTextDark     = core.RGBA(0x98989d, 1)
	panelTintDark     = core.RGBA(0x1e1e20, 0.55)

	// 选中样式（强调色）
	accentBg     = core.RGBA(0x0a84ff, 0.8) // 系统蓝色 0.8 透明度
	accentText   = core.RGBA(0xffffff, 1)   // 白色前景
	accentRadius = core.Points(4)           // 选中圆角 4pt
)

// PopupState holds the UI state for the clipboard popup.
type PopupState struct {
	cx       *core.Scope
	store    *history.Store
	s        settings.Settings
	panel    *core.Window
	selector *base.Selection
	dark     bool

	// 附属窗口（关于 / 偏好设置），归属应用作用域
	aboutWin *core.Window
	prefsWin *core.Window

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
		// 不设窗口级材质：磨砂由内容根视图按圆角提供（窗口级材质是全矩形，
		// 会磨砂到卡片圆角之外）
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

// panelTint 面板衬底色：叠加在毛玻璃上，让列表区域更接近参考图的实体感。
func (p *PopupState) panelTint() core.Color {
	if p.dark {
		return panelTintDark
	}
	return panelTintLight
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

	// IOS.BackdropMaterial：macOS 透明面板中按圆角磨砂显示背后的桌面
	// （官方文档标准写法，BackdropThin ≈ popover 材质）；
	// BackdropFilters 是其他平台的按半径模糊回退。
	// 注意不用 GlassEffect（Liquid Glass）：macOS 26+ 上它会替代背景模糊，
	// 透明度高、透出壁纸，不是参考图的磨砂观感。
	return core.View{
		IOS: core.IOSViewProps{BackdropMaterial: core.BackdropThin},
		Style: core.Style{
			Direction:    core.Column,
			FlexGrow:     1,
			CornerRadius: 12,
			Overflow:     core.Hidden,
			MinWidth:     core.Pt(320),
			MaxWidth:     core.Pt(450),
			MaxHeight:    core.Pt(800),
			Background:   p.panelTint(), // 衬底压住透出的背景
			BackdropFilters: []core.Filter{
				core.Blur(30),
				core.Saturate(1.2),
			},
		},
		Children: []core.Node{
			p.buildHeader(cx),
			p.buildList(cx, filtered),
			p.buildFooter(cx),
		},
	}
}

// buildHeader 创建搜索区。
// 参考截图：[🔍 搜索...] [装饰图标] 一行，无边框融入毛玻璃背景，下方细分隔线。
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

	// 放大镜图标（继承辅助文字色）
	children = append(children, core.Icon{
		SVG:   lucide.Search(),
		Label: "搜索",
		Style: core.Style{FontSize: 14, Color: p.textSecondary()},
	})

	// 搜索输入框：无背景、无圆角，融入毛玻璃
	children = append(children, core.Input{
		Placeholder:   "搜索...",
		Value:         p.search.Get,
		OnChange:      func(text string) { p.search.Set(text) },
		OnSubmit:      func(text string) { p.activateSelected(cx) },
		AutoFocus:     true,
		NoAutoCorrect: true,
		Style: core.Style{
			FlexGrow: 1,
			Height:   core.Pt(24),
			FontSize: 13,
			Color:    p.textPrimary(),
		},
	})

	// 右侧装饰图标（参考截图的边栏式小图标）
	children = append(children, core.Icon{
		SVG:   lucide.PanelLeft(),
		Label: "面板",
		Style: core.Style{FontSize: 14, Color: p.textSecondary()},
	})

	// 搜索区容器：下方 1pt 细分隔线
	return core.View{
		Style: core.Style{
			Direction:   core.Row,
			Padding:     core.Symmetric(6, 12),
			Gap:         8,
			AlignItems:  core.AlignCenter,
			BorderWidth: 1,
			BorderColor: p.borderColor(),
			Borders:     core.Symmetric(1, 0),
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
		EstimatedSize: 26,
		// 每行基础样式：高 26pt；选中行用 Selected 子样式着色
		// （Selected 是 nsgo 的行选中机制，只作用于选中的那一行）
		ItemStyleFunc: func() core.Style {
			return core.Style{
				CornerRadius: accentRadius,
				Padding:      core.Symmetric(0, 5),
				Selected:     &core.Style{Background: accentBg},
			}
		},
		ListStyle: core.Style{
			Padding: core.Symmetric(6, 6),
		},
		Empty: core.Text{
			Content: "暂无历史记录 — 复制点东西试试！",
			Style: core.Style{
				Color:    p.emptyTextColor(),
				FontSize: 13,
				Padding:  core.All(20),
			},
		},
	}
}

// buildRow 创建单行条目。
// 规范 §6.1：[App图标] [缩略图] 标题文本（单行截断） ⌥N
func (p *PopupState) buildRow(cx *core.Scope, it history.Item, index int) core.Node {
	// 图片条目：行内缩略图布局
	if it.Kind == history.KindImage && len(it.ImageData) > 0 {
		return p.buildImageRow(it, index)
	}

	// 文件条目：预览图标/缩略图 + 文件名
	if it.Kind == history.KindFile {
		return p.buildFileRow(it, index)
	}

	title := it.Preview
	if title == "" && it.Kind == history.KindImage {
		title = fmt.Sprintf("Image %dx%d", it.ImageW, it.ImageH)
	}

	// 判断当前行是否被选中（决定文字颜色）
	isSelected := p.selector.Cursor() == it.ID
	textColor, badgeColor := p.rowColors(isSelected)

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

	// 行首来源应用图标（参考截图）：16pt 彩色小图标
	if icon := p.sourceIcon(it); icon != nil {
		children = append([]core.Node{*icon}, children...)
	}

	if badge, ok := p.rowBadge(index, badgeColor); ok {
		children = append(children, *badge)
	}

	return p.rowView(children)
}

// buildFileRow 创建文件条目行：
// [来源图标] [Quick Look 缩略图或类型图标] 文件名 ⌥N
func (p *PopupState) buildFileRow(it history.Item, index int) core.Node {
	isSelected := p.selector.Cursor() == it.ID
	textColor, badgeColor := p.rowColors(isSelected)

	title := it.Preview
	if title == "" {
		title = filepath.Base(it.FilePath)
	}

	children := []core.Node{}
	if icon := p.sourceIcon(it); icon != nil {
		children = append(children, *icon)
	}
	children = append(children, p.filePreviewNode(it, isSelected), core.Text{
		Content:  title,
		MaxLines: 1,
		Style: core.Style{
			FontSize: 13,
			FlexGrow: 1,
			Color:    textColor,
		},
	})
	if badge, ok := p.rowBadge(index, badgeColor); ok {
		children = append(children, *badge)
	}

	return p.rowView(children)
}

// rowColors 返回行的文字与徽章颜色：选中时白色文字、半透明白徽章。
func (p *PopupState) rowColors(selected bool) (text, badge core.Color) {
	if selected {
		return accentText, core.RGBA(0xffffff, 0.7)
	}
	return p.textPrimary(), p.textBadge()
}

// rowBadge 返回快捷键徽章节点（⌥1 ~ ⌥9，参考截图）；超出范围返回 false。
func (p *PopupState) rowBadge(index int, color core.Color) (*core.Text, bool) {
	if index >= 9 {
		return nil, false
	}
	return &core.Text{
		Content: fmt.Sprintf("⌥%d", index+1),
		Style: core.Style{
			FontSize: 11,
			Color:    color,
			Margin:   core.Symmetric(0, 8),
		},
	}, true
}

// rowView 标准行容器：高 26pt、水平排列、内边距 8 与间距 6。
func (p *PopupState) rowView(children []core.Node) core.View {
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(0, 8),
			Height:     core.Pt(26),
			Gap:        6,
		},
		Children: children,
	}
}

// filePreviewNode 返回文件条目的行首预览节点：优先 Quick Look 缩略图，
// 否则回退到按扩展名选择的 lucide 类型图标。
func (p *PopupState) filePreviewNode(it history.Item, selected bool) core.Node {
	if data := filepreview.Thumb(it.FilePath); len(data) > 0 {
		return core.Image{
			Source: core.ImageSource{Data: data},
			Style: core.Style{
				Width:        core.Pt(16),
				Height:       core.Pt(16),
				CornerRadius: 2,
			},
		}
	}

	// 类型图标：目录/常见扩展名各配图标，其余用通用文件图标
	isDir := false
	if fi, err := os.Stat(it.FilePath); err == nil {
		isDir = fi.IsDir()
	}
	color := p.textSecondary()
	if selected {
		color = accentText
	}
	return core.Icon{
		SVG:   fileIcon(it.FilePath, isDir),
		Label: "文件",
		Style: core.Style{FontSize: 15, Color: color},
	}
}

// fileIcon 按扩展名选择文件类型图标。
func fileIcon(path string, isDir bool) *core.SVG {
	if isDir {
		return lucide.Folder()
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".tiff", ".svg", ".pdf":
		return lucide.Image()
	case ".zip", ".tar", ".gz", ".7z", ".rar", ".dmg":
		return lucide.FileArchive()
	case ".go", ".js", ".ts", ".py", ".rs", ".c", ".h", ".java",
		".sh", ".json", ".yaml", ".yml", ".xml", ".html", ".css":
		return lucide.FileCode()
	case ".txt", ".md", ".log", ".rtf", ".doc", ".docx":
		return lucide.FileText()
	default:
		return lucide.File()
	}
}

// sourceIcon 返回来源应用图标节点（16pt）；设置关闭或无法解析时返回 nil。
func (p *PopupState) sourceIcon(it history.Item) *core.Image {
	if !p.s.ShowAppIcons || it.SourceApp == "" {
		return nil
	}
	data, err := appicon.PNG(it.SourceApp)
	if err != nil || len(data) == 0 {
		return nil
	}
	return &core.Image{
		Source: core.ImageSource{Data: data},
		Style:  core.Style{Width: core.Pt(16), Height: core.Pt(16)},
	}
}

// buildImageRow 创建图片条目行（参考截图）：
// 行内缩略图（横图约两行高，Contain 适配，竖图自然更窄），行尾快捷键徽章。
func (p *PopupState) buildImageRow(it history.Item, index int) core.Node {
	_, badgeColor := p.rowColors(p.selector.Cursor() == it.ID)

	children := []core.Node{
		core.Image{
			Source:     core.ImageSource{Data: it.ImageData},
			ResizeMode: core.Contain,
			Style: core.Style{
				Height:   core.Pt(core.Points(p.s.ImageHeight)), // 设置值 float64 → 点值
				MaxWidth: core.Pt(200),                          // 约占面板宽度六成，超宽不挤压徽章
			},
		},
		core.View{Style: core.Style{FlexGrow: 1}},
	}
	// 行首来源应用图标（参考截图）
	if icon := p.sourceIcon(it); icon != nil {
		children = append([]core.Node{*icon}, children...)
	}
	if badge, ok := p.rowBadge(index, badgeColor); ok {
		children = append(children, *badge)
	}

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(4, 8),
			Gap:        4,
		},
		Children: children,
	}
}

// buildFooter 创建页脚。
// 参考截图：4 行纵排，左菜单文字右快捷键，无分隔边框：
// 清除 ⌥⌘⌫ / 偏好设置... ⌘, / 关于 / 退出 ⌘Q
func (p *PopupState) buildFooter(cx *core.Scope) core.Node {
	if !p.s.ShowFooter {
		return core.View{}
	}

	footerColor := p.textPrimary() // 参考图：菜单文字全部近黑色

	// menuItem 构造一行菜单项：左文字（按钮）右快捷键
	menuItem := func(label string, labelColor core.Color, shortcut string, onPress func(core.PressEvent)) core.Node {
		row := []core.Node{
			base.Button{
				Label:   label,
				OnPress: onPress,
				Style:   core.Style{FontSize: 13, Color: labelColor, FlexGrow: 1, AlignSelf: core.AlignStart},
			},
		}
		if shortcut != "" {
			row = append(row, core.Text{
				Content: shortcut,
				Style: core.Style{
					FontSize:  13,
					Color:     p.textBadge(),
					AlignSelf: core.AlignStart,
				},
			})
		}
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				Padding:    core.Symmetric(3, 12),
				AlignItems: core.AlignCenter,
			},
			Children: row,
		}
	}

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			Padding:   core.Symmetric(6, 0),
			Gap:       0,
		},
		Children: []core.Node{
			// 清除 — 清除未置顶条目
			menuItem("清除", footerColor, "⌥⌘⌫", func(core.PressEvent) {
				p.store.Clear()
				p.refresh()
			}),
			// 偏好设置... ⌘, — 打开偏好设置窗口
			menuItem("偏好设置...", footerColor, "⌘,", func(core.PressEvent) {
				p.openPreferences()
			}),
			// 关于 — 打开关于窗口
			menuItem("关于", footerColor, "", func(core.PressEvent) {
				p.openAbout()
			}),
			// 退出
			menuItem("退出", footerColor, "⌘Q", func(core.PressEvent) {
				desktop.RequestQuit(p.cx)
			}),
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
