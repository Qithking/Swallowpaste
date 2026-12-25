// Package ui 的复制列表行模板（文本/文件/图片）构建、悬停跟踪与图片懒加载。
package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsgoui "github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
)

// maskSensitive 敏感条目打码展示：sensitive 时返回掩码，否则原样（能力扩展 15）。
func maskSensitive(display string, sensitive bool) string {
	if sensitive {
		return clipboard.MaskText(display)
	}
	return display
}

// buildList 创建可滚动历史列表（规范 §6：行高 22pt，选中样式强调色 0.8 背景 + 白色前景圆角 4pt）。
func (p *PopupState) buildList(cx *core.Scope, filtered *core.Memo[[]history.Item]) core.Node {
	if p.listRef == nil {
		p.listRef = &core.Ref{}
	}
	// 过滤结果变化（搜索词/items 重建）会重建行且不经 OnOpenChange：复位受控菜单，防行重建后 Open()=true 未经右键自动弹出
	cx.Effect(func() {
		filtered.Get()
		p.clearMenuRow()
	})
	// 上下渐变阴影条（r92 修正）：inset box-shadow 的 blur 会四边晕开，改为两条全宽渐变条叠加在列表上层，只有上下边缘有暗晕。
	shade := core.RGBA(0x000000, 0.15)
	fade := core.RGBA(0xffffff, 0) // 全透明（非零 RGB 避开 Color 0 = currentColor 语义）
	// rowSelectPress 带修饰键的行按下 → 选择动作：⇧ 从锚点连选到本行过滤区间；⌘/⌃ 切换本行。行内容视图自带 OnPress 且是按压命中的最内层（nsgo press 只派发最内层、不冒泡），List cell 上的原生 k.press 收不到事件，故在此自行实现选择语义（对齐 base.List k.press）。
	rowSelectPress := func(i int, e core.PressEvent) {
		items := filtered.Get()
		if i < 0 || i >= len(items) {
			return
		}
		switch {
		case e.Modifiers.Shift:
			p.extendSelection(items, i)
		case e.Modifiers.Platform || e.Modifiers.Control:
			p.selector.Toggle(items[i].ID)
		}
	}
	// 时间轴块更高（时间行 20 + 列表行 ~26 + 行距），虚拟滚动估算随内容上调；图片块含缩略图按显示高估算防滚动跳动
	estSize := 36
	if p.s.PanelLayout == "timeline" {
		estSize = 52
		for _, it := range filtered.Get() {
			if it.Kind == history.KindImage && it.ImageW > 0 && it.ImageH > 0 {
				_, dh := imageDisplaySize(it.ImageW, it.ImageH, p.s.ImageHeight, imageMaxWidthPt)
				if h := int(timelineTimeH+dh) + 14; h > estSize {
					estSize = h
				}
			}
		}
	}
	list := base.List{
		// 复制列表区域最小高度 150pt：空列表时面板不塌缩；FlexGrow:1 保持拖高面板时列表伸展填满。
		Style: core.Style{MinHeight: core.Pt(150), FlexGrow: 1},
		Ref:   p.listRef,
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
			// cell 只在创建时执行一次 Row，用 Dynamic 跟踪 filtered 与 row.Index()，复用和数据刷新时重建行内容
			return core.Dynamic(func(cx *core.Scope) core.Node {
				items := filtered.Get()
				idx := row.Index()
				if idx >= len(items) {
					return core.View{}
				}
				it := items[idx]
				timeline := p.s.PanelLayout == "timeline"
				var content core.Node
				switch {
				case timeline && !it.Pinned:
					// 非置顶渲染时间轴块，轴线在首末块节点中心收口；单次构建避免整行节点建两遍
					first := idx == 0 || items[idx-1].Pinned
					last := idx == len(items)-1
					content = p.buildTimelineRow(cx, it, idx, rowSelectPress, first, last)
				case timeline:
					// 置顶行保持普通行，高亮由行级包裹层承接
					content = p.wrapRowHighlight(p.buildRow(cx, it, idx, rowSelectPress, false), it, idx)
				default:
					content = p.buildRow(cx, it, idx, rowSelectPress, false)
				}
				// 置顶区与普通区分隔线（§6.2）：时间轴模式下另在首个时间轴块顶部画线（置顶区与轴区分界）
				needsDivider := it.Pinned && (idx == 0 || !items[idx-1].Pinned) ||
					(timeline && !it.Pinned && idx > 0 && items[idx-1].Pinned)
				if needsDivider {
					return core.View{
						Style: core.Style{
							BorderWidth: 1,
							Borders:     core.Edges{Top: 1},
							BorderColor: p.borderColor(),
						},
						Children: []core.Node{content},
					}
				}
				return content
			})
		},
		Selection:     p.selector,
		OnActivate:    func(i int) { p.activateSelected(cx) },
		EstimatedSize: core.Points(estSize),
		// 每行高 26pt；文字颜色由 List 原生 Selected/Hover 子样式切换，行内容不读取光标，跨行悬停不重建不闪动
		ItemStyleFunc: func() core.Style {
			st := core.Style{
				CornerRadius: accentRadius,
				// 边距收紧：列表容器 4 + 行 cell 2 + 行内容 4 = 每侧 10pt
				Padding: core.Symmetric(0, 2),
				Color:   p.textPrimary(),
			}
			// 时间轴模式高亮由行级包裹层承接（仅列表行蓝底），cell 不画整块背景避免时间行/轨道被染色
			if p.s.PanelLayout != "timeline" {
				hl := rowHighlightStyle()
				st.Selected = &hl
				st.Hover = &hl
			}
			return st
		},
		ListStyle: core.Style{
			// 左右边距 4（配合行 cell 2、行内容 4 收紧）
			Padding: core.Symmetric(4, 4),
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
	// 列表容器（相对定位锚）：叠加上下渐变条；MinHeight/FlexGrow 由容器承接
	return core.View{
		Style: core.Style{
			MinHeight: core.Pt(150),
			FlexGrow:  1,
			Position:  core.Relative,
		},
		Children: []core.Node{
			list,
			// 顶部渐变条：180°（自上而下）从阴影色渐透明
			core.View{Style: core.Style{
				Position:  core.Absolute,
				Top:       core.Pt(0),
				Left:      core.Pt(0),
				Right:     core.Pt(0),
				Height:    core.Pt(6),
				ZIndex:    1,
				Gradients: []core.Gradient{core.LinearGradient(180, shade, fade)},
			}},
			// 底部渐变条：0°（自下而上）从阴影色渐透明
			core.View{Style: core.Style{
				Position:  core.Absolute,
				Bottom:    core.Pt(0),
				Left:      core.Pt(0),
				Right:     core.Pt(0),
				Height:    core.Pt(6),
				ZIndex:    1,
				Gradients: []core.Gradient{core.LinearGradient(0, shade, fade)},
			}},
		},
	}
}

// buildRow 创建单行条目（规范 §6.1）：[App图标] [缩略图] 标题文本（单行截断） ⌥N；selectPress 为带修饰键按下的选择动作（见 buildList）；hideIcon 用于时间轴块（图标已作轴节点不在行首重复）
func (p *PopupState) buildRow(cx *core.Scope, it history.Item, index int, selectPress func(int, core.PressEvent), hideIcon bool) core.Node {
	// 图片条目：行内缩略图布局（ListMeta 不含图片二进制，ImageW/ImageH>0 即有图，数据经 imageData 按需加载）
	if it.Kind == history.KindImage && it.ImageW > 0 && it.ImageH > 0 {
		return p.withRowCopy(cx, it, p.buildImageRow(it, index, hideIcon), index, selectPress)
	}

	if it.Kind == history.KindFile {
		return p.withRowCopy(cx, it, p.buildFileRow(it, index, hideIcon), index, selectPress)
	}

	title := it.Preview
	if title == "" && it.Kind == history.KindImage {
		title = fmt.Sprintf("Image %dx%d", it.ImageW, it.ImageH)
	}
	// 敏感数据防护（能力扩展 15）：命中条目打码展示，不泄露明文
	title = maskSensitive(title, it.Sensitive)

	// 行内容禁止读取光标：颜色由 ItemStyleFunc 的 Color/Selected 子样式经继承原生切换，避免跨行悬停时全列表行内容重建闪动
	children := []core.Node{
		core.Text{
			Content:  title,
			MaxLines: 1,
			Style: core.Style{
				FontSize: 13,
				FlexGrow: 1,
			},
		},
	}

	// 行首来源应用图标（或默认占位图标，与其他行对齐）：16pt
	if !hideIcon {
		if icon := p.sourceIcon(it); icon != nil {
			children = append([]core.Node{icon}, children...)
		}
	}

	if badge, ok := p.rowBadge(it, index, p.textBadge(), p.heldModifiers()); ok {
		children = append(children, *badge)
	}

	row := p.rowView(children, p.hoverFollow(it), it.ID)
	row.TestID = "row-" + strconv.Itoa(index) // 测试选择器挂载点：popup_reactive_test 经 id:row-N 悬停/按下
	// 单击行直接复制并关闭面板；修饰键按住时转交选择逻辑（行内层 OnPress 是 press 命中的最内层，List cell 收不到，见 buildList rowSelectPress）
	row.OnPress = p.rowCopyOnPress(cx, it, index, selectPress)
	return p.withContextMenu(cx, it, row)
}

// rowCopyOnPress 行单击复制回调（文字/文件/图片行共用）：无修饰键复制；⇧/⌘/⌃ 转交 selectPress 执行连选/点选（行内层 OnPress 是 press 命中的最内层，不再「让位」给收不到事件的 List cell）。
func (p *PopupState) rowCopyOnPress(cx *core.Scope, it history.Item, index int, selectPress func(int, core.PressEvent)) func(core.PressEvent) {
	return func(e core.PressEvent) {
		if e.Modifiers.Platform || e.Modifiers.Control || e.Modifiers.Shift {
			if selectPress != nil {
				selectPress(index, e)
			}
			return
		}
		p.rowCopyAction(cx, it)
	}
}

// withRowCopy 给文件行/图片行附加单击复制/修饰键选择（与文字行一致）并挂右键菜单（r132 ①）。
func (p *PopupState) withRowCopy(cx *core.Scope, it history.Item, row core.Node, index int, selectPress func(int, core.PressEvent)) core.Node {
	if v, ok := row.(core.View); ok {
		v.OnPress = p.rowCopyOnPress(cx, it, index, selectPress)
		v.Style.Cursor = core.CursorPointer
		return p.withContextMenu(cx, it, v)
	}
	return row
}

// rowCopyAction 单击行执行动作：复制；复制后清空搜索词并关闭面板；测试环境 panel 为 nil 时跳过关闭。序列入队改由右键菜单提供（r132 决策 a：⇧ 单击让位范围连选）。
func (p *PopupState) rowCopyAction(cx *core.Scope, it history.Item) {
	target := it
	p.performAction(cx, &target, actionCopy)
	p.search.Set("")
	if p.panel != nil {
		p.panel.Hide()
	}
}

// withContextMenu 给行包一层受控右键菜单（r132 ①/③）：菜单项经 Dynamic 延迟到打开时构建，行渲染期不读选择状态避免全行重建闪动（r96）；StyleFunc 跟踪读 menuRow 叠回蓝底高亮（菜单接管指针使原生 Hover 失效）；opened 门控本实例右键，防行重建后残留 menuRow 使 request 早退或高亮残留。
func (p *PopupState) withContextMenu(cx *core.Scope, it history.Item, row core.View) core.Node {
	opened := core.NewSignal(cx, false)
	menuOpen := func() bool { return opened.Get() && p.menuRow.Get() == it.ID }
	row.StyleFunc = func() core.Style {
		if menuOpen() {
			return core.Style{Background: accentBg, Color: accentText, CornerRadius: accentRadius}
		}
		return core.Style{}
	}
	return nsgoui.ContextMenu{
		Open:    menuOpen,
		Trigger: row,
		OnOpenChange: func(open bool, _ base.Reason) {
			opened.Set(open)
			if open {
				p.menuRow.Set(it.ID)
			} else if p.menuRow.GetUntracked() == it.ID {
				// 不跟踪读防回调反向依赖信号；仅值仍属本行才复位，防 A 关闭误清已打开的 B
				p.clearMenuRow()
			}
		},
		Children: []core.Node{core.Dynamic(func(openCx *core.Scope) core.Node {
			return core.Group(p.rowMenuItems(openCx, it))
		})},
	}
}

// rowMenuItems 行右键菜单项：选中该行且多选时切换批量菜单（r132 ③），否则提供单条操作。
func (p *PopupState) rowMenuItems(cx *core.Scope, it history.Item) []core.Node {
	if p.selector.Len() > 1 && p.selector.Has(it.ID) {
		return p.batchMenuItems(cx)
	}
	items := []core.Node{
		nsgoui.MenuItem{TestID: "ctxCopy", Text: "复制", OnSelect: func() { p.rowCopyAction(cx, it) }},
		nsgoui.MenuItem{TestID: "ctxPin", Text: pinLabel(it), OnSelect: func() {
			if err := p.store.TogglePin(it.ID); err != nil {
				p.reportStoreErr("切换置顶", err)
				return
			}
			p.refresh()
		}},
	}
	if p.s.PasteQueue {
		items = append(items, nsgoui.MenuItem{TestID: "ctxQueueAdd", Text: "加入序列队列", OnSelect: func() { p.queueAdd(it) }})
	}
	if it.Kind == history.KindFile && len(it.Paths()) > 0 {
		items = append(items, nsgoui.MenuItem{TestID: "ctxReveal", Text: revealLabel(), OnSelect: func() { revealItem(it) }})
	}
	if it.SourceApp != "" {
		items = append(items, nsgoui.MenuItem{TestID: "ctxIgnoreSource", Text: "忽略来源应用", OnSelect: func() { p.addIgnoredSourceApp(it.SourceApp) }})
	}
	items = append(items, nsgoui.MenuItem{TestID: "ctxDelete", Text: "删除", Variant: nsgoui.MenuItemDanger, OnSelect: func() {
		if err := p.store.Delete(it.ID); err != nil {
			p.reportStoreErr("删除", err)
			return
		}
		p.refresh()
	}})
	return items
}

// batchMenuItems 多选批量菜单项（r132 ③）：作用于全部选中条目。
func (p *PopupState) batchMenuItems(cx *core.Scope) []core.Node {
	n := p.selector.Len()
	return []core.Node{
		nsgoui.MenuItem{TestID: "ctxBatchCopy", Text: fmt.Sprintf("复制并拼接 %d 条", n), OnSelect: func() { p.batchCopySelected(cx) }},
		nsgoui.MenuItem{TestID: "ctxBatchPin", Text: fmt.Sprintf("置顶 %d 条", n), OnSelect: func() { p.batchPinSelected() }},
		nsgoui.MenuItem{TestID: "ctxBatchDelete", Text: fmt.Sprintf("删除 %d 条", n), Variant: nsgoui.MenuItemDanger, OnSelect: func() { p.batchDeleteSelected() }},
	}
}

func pinLabel(it history.Item) string {
	if it.Pinned {
		return "取消置顶"
	}
	return "置顶"
}

// buildFileRow 创建文件条目行：[来源图标] file:/// 全路径（多文件用「，」连接，超长按前段+...+后段截断）；混合条目分两行（上行文本，下行路径）。
func (p *PopupState) buildFileRow(it history.Item, index int, hideIcon bool) core.Node {
	children := []core.Node{}
	if !hideIcon {
		if icon := p.sourceIcon(it); icon != nil {
			children = append(children, icon)
		}
	}
	if it.IsMixed() {
		// 混合条目：文本在上只显示前段，路径在下与普通文件条目一致
		children = append(children, core.View{
			Style: core.Style{Direction: core.Column, FlexGrow: 1, Gap: 2},
			Children: []core.Node{
				core.Text{
					Content:  maskSensitive(truncateTextHead(it.Text, mixedTextMaxChars), it.Sensitive),
					MaxLines: 1,
					Style:    core.Style{FontSize: 13},
				},
				core.Text{
					Content:       fileRowLines(it.Paths()),
					MaxLines:      1,
					EllipsizeMode: core.EllipsizeMiddle,
					Style:         core.Style{FontSize: 12, Color: p.textSecondary()},
				},
			},
		})
	} else {
		// 文字颜色经继承原生切换（见 ItemStyleFunc 注释）
		children = append(children, core.Text{
			Content: fileRowLines(it.Paths()),
			// 多文件也只显示一行：路径用「，」连接，超长按前段+...+后段截断
			MaxLines:      1,
			EllipsizeMode: core.EllipsizeMiddle,
			Style: core.Style{
				FontSize: 13,
				FlexGrow: 1,
			},
		})
	}
	if badge, ok := p.rowBadge(it, index, p.textBadge(), p.heldModifiers()); ok {
		children = append(children, *badge)
	}

	// 行高：普通文件条目固定 26pt；混合条目两行，行高自适应
	h := 26.0
	if it.IsMixed() {
		h = 0
	}
	row := p.rowViewH(children, p.hoverFollow(it), h, it.ID)
	row.TestID = "row-" + strconv.Itoa(index) // 测试选择器挂载点：popup_reactive_test 经 id:row-N 悬停/按下
	return row
}

// rowBadge 返回快捷键徽章节点（§10 / §6.2）：置顶条目有自定义键时显示 ⌘X，否则显示序号 ⌘n / ⌥n / ⌥⇧n。
func (p *PopupState) rowBadge(it history.Item, index int, color core.Color, m modifiers) (*core.Text, bool) {
	prefix := "⌘"
	if m.alt && m.shift {
		prefix = "⌥⇧"
	} else if m.alt {
		prefix = "⌥"
	}
	// 置顶条目：优先自定义键
	if it.Pinned && it.PinKey != "" {
		return &core.Text{
			Content: prefix + it.PinKey,
			Style: core.Style{
				FontSize: 11,
				Color:    color,
				Margin:   core.Symmetric(0, 8),
			},
		}, true
	}
	if index >= 9 {
		// 超过 9 项无快捷键时返回空白占位徽章（与有徽章行同宽对齐）
		return &core.Text{
			Content: "",
			Style: core.Style{
				FontSize: 11,
				Margin:   core.Symmetric(0, 8),
			},
		}, true
	}
	return &core.Text{
		Content: fmt.Sprintf("%s%d", prefix, index+1),
		Style: core.Style{
			FontSize: 11,
			Color:    color,
			Margin:   core.Symmetric(0, 8),
		},
	}, true
}

// rowView 标准行容器：高 26pt、水平排列、内边距与间距 6；onEnter 行悬停回调可为 nil，itemID 用于绑定鼠标推动预览的行。
func (p *PopupState) rowView(children []core.Node, onEnter func(core.MouseEvent), itemID int64) core.View {
	return p.rowViewH(children, onEnter, 26, itemID)
}

// rowViewH 行容器变体：h>0 固定行高；h<=0 行高随内容自适应并加垂直内边距 2pt。
func (p *PopupState) rowViewH(children []core.Node, onEnter func(core.MouseEvent), h float64, itemID int64) core.View {
	st := core.Style{
		Direction:  core.Row,
		AlignItems: core.AlignCenter,
		Padding:    core.Symmetric(0, 4),
		Gap:        6,
		Cursor:     core.CursorPointer,
	}
	if h > 0 {
		st.Height = core.Pt(core.Points(h))
	} else {
		st.Padding = core.Symmetric(2, 4)
	}
	return core.View{
		OnMouseEnter: onEnter,
		OnMouseMove:  p.trackRowMouseMove(history.Item{ID: itemID}),
		Style:        st,
		Children:     children,
	}
}

// trackRowMouseMove 列表项鼠标移动回调：朝预览列方向净推动 mouseMoveExpandDistance 时展开预览，反方向推动足够距离关闭；用净位移避免晃动误判，返回绑定条目 ID 的闭包。
func (p *PopupState) trackRowMouseMove(it history.Item) func(core.MouseEvent) {
	return func(e core.MouseEvent) {
		x := float64(e.PagePosition.X)
		y := float64(e.PagePosition.Y)
		if !p.mouseAnchorValid || p.mouseAnchorRowID != it.ID {
			// 尚无锚点或锚点属于别的行，以当前位置为基准
			p.mouseAnchorValid = true
			p.mouseAnchorRowID = it.ID
			p.mouseAnchorX, p.mouseAnchorY = x, y
			return
		}
		dx := x - p.mouseAnchorX
		dy := y - p.mouseAnchorY
		if math.Abs(dy) > mouseMoveVerticalTolerance {
			// 纵向漂移过大，用户在纵向浏览列表不是横向推动，重新锚定
			p.mouseAnchorX, p.mouseAnchorY = x, y
			return
		}
		// dir = ±1 预览列在主列右/左侧，朝预览侧推动触发展开
		dir := -1.0
		if p.alignRight.Get() {
			dir = 1.0
		}
		if p.preview.Get() {
			// 预览已展开：朝反方向推动足够距离关闭
			if dx*dir <= -mouseMoveExpandDistance {
				p.mouseAnchorValid = false
				p.togglePreview()
			}
		} else {
			// 预览未展开：朝对齐方向推动足够距离展开
			if dx*dir >= mouseMoveExpandDistance {
				p.mouseAnchorValid = false
				p.togglePreview()
			}
		}
	}
}

// hoverFollow 返回行悬停回调：悬停即高亮该行并显示预览（Maccy 语义），同时重置鼠标推动锚点。
func (p *PopupState) hoverFollow(it history.Item) func(core.MouseEvent) {
	return func(e core.MouseEvent) {
		p.mouseAnchorValid = true
		p.mouseAnchorRowID = it.ID
		p.mouseAnchorX = float64(e.PagePosition.X)
		p.mouseAnchorY = float64(e.PagePosition.Y)
		// 同值跳过：SetCursor 无条件 bump version，静止悬停重复 mouseEntered 会全列表重渲染闪动
		if p.selector.Cursor() == it.ID {
			return
		}
		p.selector.SetCursor(it.ID)
	}
}

// imageData 按需返回条目图片二进制：缓存命中直接返回；未命中异步加载，成功后去抖 bump 触发补画，失败不 bump 避免循环。bump 跟踪读取须落在调用方 Image 的 SourceFunc 内（节点级换源），构建期直调会引发整列重建闪动。
func (p *PopupState) imageData(it history.Item) []byte {
	p.image.bump.Get() // 跟踪读取：图片异步就绪时触发本行重渲染补画
	if data, ok := p.image.cache.get(it.ID); ok {
		return data
	}
	if p.image.cache.hasFailed(it.ID) {
		return nil
	}
	// in-flight 去重（r100 M2）：已有加载进行中则等待其结果后 bump 补画，不重复读库解密
	done, leader := p.image.cache.beginLoad(it.ID)
	if !leader {
		go func() {
			// 等待 inflight 结果，5 秒超时兜底（D8）：leader 异常退出时不永久阻塞
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
			p.cx.Post(p.scheduleImageBump)
		}()
		return nil
	}
	id, gen := it.ID, p.image.cache.generation()
	go func() {
		data, ok := p.store.GetImage(id)
		if ok {
			p.image.cache.endLoad(gen, id, true, data)
			p.cx.Post(p.scheduleImageBump)
			return
		}
		p.image.cache.endLoad(gen, id, false, nil)
	}()
	return nil
}

// sourceIcon 返回来源应用图标节点（16pt）：When 只跟踪信号并判定可用性（未命中触发 WarmPNG 异步预热，渲染路径绝不执行子进程），Then 重取内存缓存挂载，分支间不共享中间变量。
func (p *PopupState) sourceIcon(it history.Item) core.Node {
	if !p.s.ShowAppIcons {
		return nil
	}
	app := it.SourceApp
	return core.Show{
		When: func() bool {
			p.iconReady.Get() // 跟踪读取：表就绪翻转可用性结论时补画
			p.iconBump.Get()  // 跟踪读取：单应用图标异步加载完成时补画
			if app != "" {
				if data, err := appicon.PNG(app); err == nil && len(data) > 0 {
					return true
				}
				appicon.WarmPNG(app)
			}
			return false
		},
		Then: func(cx *core.Scope) core.Node {
			data, _ := appicon.PNG(app) // When 已确认可用：此处恒内存命中
			return core.Image{
				TestID: "sourceIcon",
				Source: core.ImageSource{Data: data},
				Style:  core.Style{Width: core.Pt(16), Height: core.Pt(16)},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			// 默认占位图标（16pt，与其他行对齐）
			return core.Icon{
				SVG:    lucide.AppWindow(),
				Label:  "未知应用",
				TestID: "sourceIcon",
				Style:  core.Style{FontSize: 16, Color: p.textSecondary()},
			}
		},
	}
}

// buildImageRow 创建图片条目行：行内缩略图（Contain 适配），行尾快捷键徽章；布局与标准行对齐。
func (p *PopupState) buildImageRow(it history.Item, index int, hideIcon bool) core.Node {
	// 徽章恒用辅助色（行内容不读取光标，颜色原生切换）
	badgeColor := p.textBadge()

	// 显式计算宽高：nsgo 的 Image 未声明尺寸时为 0x0，仅设单边不渲染
	dw, dh := imageDisplaySize(it.ImageW, it.ImageH, p.s.ImageHeight, imageMaxWidthPt)
	children := []core.Node{
		core.Image{
			// SourceFunc 内调 imageData：bump 跟踪落在缩略图节点自身，图片到账只换源不重建行（同预览大图防闪动根因）
			SourceFunc: func() core.ImageSource {
				return core.ImageSource{Data: p.imageData(it)}
			},
			ResizeMode: core.Contain,
			Style:      core.Style{Width: core.Pt(core.Points(dw)), Height: core.Pt(core.Points(dh))},
		},
		core.View{Style: core.Style{FlexGrow: 1}},
	}
	if !hideIcon {
		if icon := p.sourceIcon(it); icon != nil {
			children = append([]core.Node{icon}, children...)
		}
	}
	if badge, ok := p.rowBadge(it, index, badgeColor, p.heldModifiers()); ok {
		children = append(children, *badge)
	}

	// 图片行垂直间距 6pt：默认 2pt 过于紧凑，6pt 与文字行视觉间距一致
	return core.View{
		TestID:       "row-" + strconv.Itoa(index),
		OnMouseEnter: p.hoverFollow(it),
		OnMouseMove:  p.trackRowMouseMove(it),
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(6, 4),
			Gap:        6,
		},
		Children: children,
	}
}

// 图片行显示尺寸上限：高按设置值，宽约占面板宽度六成
const imageMaxWidthPt = 200

// imageDisplaySize 计算图片显示尺寸：等比缩放适配 maxH×maxW 区域，不放大小图，尺寸异常时回退为 maxH 正方形。
func imageDisplaySize(w, h int, maxH, maxW float64) (float64, float64) {
	if w <= 0 || h <= 0 {
		return maxH, maxH
	}
	scale := min(maxH/float64(h), maxW/float64(w), 1)
	return float64(w) * scale, float64(h) * scale
}

// fileRowMaxWidth 文件行路径显示宽度上限（半角单位，中文/全角按 2 计）。
const fileRowMaxWidth = 43

// fileRowLines 返回文件条目行的显示文本：所有路径用「，」连接成一行，超长按前段+...+后段截断；内核文件引用路径解析为真实路径，失败用占位。
func fileRowLines(paths []string) string {
	urls := make([]string, len(paths))
	for i, p := range paths {
		urls[i] = fileDisplayURL(p)
	}
	return truncatePathMiddle(strings.Join(urls, "，"), fileRowMaxWidth)
}

// fileDisplayURL 把本地路径转成展示用 file:/// URL：内核文件引用路径先解析为真实全路径，无法解析时用占位。
func fileDisplayURL(path string) string {
	if path == "" {
		return ""
	}
	resolved := clipboard.ResolveFileReferencePath(path)
	if resolved == "" || strings.Contains(resolved, "/.file/id=") {
		return "file:///..."
	}
	return "file://" + resolved
}

// mixedTextMaxChars 混合条目显示的文本最大字符数。
const mixedTextMaxChars = 30

// truncateTextHead 取文本前 maxChars 个字符，超长时以省略号结尾。
func truncateTextHead(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars]) + "…"
}

// truncatePathMiddle 文件地址显示截断：超宽时保留前段+...+后段，后段占 5/8 预算（保留文件名），前段占 3/8（保留路径前缀）。
func truncatePathMiddle(path string, maxW int) string {
	if displayWidth(path) <= maxW {
		return path
	}
	const ell = "..."
	budget := maxW - displayWidth(ell)
	if budget <= 0 {
		return ell
	}
	// 前段向上取整到 3/8 预算，保证 file:/// 前缀尽量完整。
	headW := (budget*3 + 7) / 8
	if headW < 1 {
		headW = 1
	}
	tailW := budget - headW
	return headByWidth(path, headW) + ell + tailByWidth(path, tailW)
}

// displayWidth 估算字符串显示宽度：ASCII 按 1，其余（中文/全角等）按 2；仅用于截断预算。
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if r < 128 {
			w++
		} else {
			w += 2
		}
	}
	return w
}

// headByWidth 从字符串头部取显示宽不超过 budget 的前缀（rune 对齐）。
func headByWidth(s string, budget int) string {
	w := 0
	for i, r := range s {
		rw := 1
		if r >= 128 {
			rw = 2
		}
		if w+rw > budget {
			return s[:i]
		}
		w += rw
	}
	return s
}

// tailByWidth 从字符串尾部取显示宽不超过 budget 的后缀（rune 对齐）。
func tailByWidth(s string, budget int) string {
	runes := []rune(s)
	w := 0
	start := len(runes)
	for i := len(runes) - 1; i >= 0; i-- {
		rw := 1
		if runes[i] >= 128 {
			rw = 2
		}
		if w+rw > budget {
			break
		}
		w += rw
		start = i
	}
	return string(runes[start:])
}
