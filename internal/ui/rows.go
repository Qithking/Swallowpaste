// Package ui 的复制列表行模板（文本/文件/图片）构建、悬停跟踪与异步缩略图。
package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/filepreview"
	"github.com/thking/swallowpaste/internal/history"
)

// buildList 创建可滚动历史列表（规范 §6：行高 22pt，选中样式强调色 0.8 背景 + 白色前景圆角 4pt）。
func (p *PopupState) buildList(cx *core.Scope, filtered *core.Memo[[]history.Item]) core.Node {
	if p.listRef == nil {
		p.listRef = &core.Ref{}
	}
	// 上下渐变阴影条（r92 修正）：inset box-shadow 的 blur 会四边晕开（左右也出现暗晕），
	// 改为两条全宽渐变条叠加在列表上层，只有上下边缘有暗晕。
	shade := core.RGBA(0x000000, 0.15)
	fade := core.RGBA(0xffffff, 0) // 全透明（非零 RGB 避开 Color 0 = currentColor 语义）
	list := base.List{
		// 复制列表区域最小高度 150pt：空列表/条目过少时面板不塌缩（FitContent 按内容高取窗口高）；
		// FlexGrow:1 保持拖高面板时列表伸展填满（衔接 base.List 内部滚动区自身的 FlexGrow 链）。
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
			// cell 只在创建时执行一次 Row（位置复用/数据变化后内容停留旧值）→ 用 Dynamic 跟踪 filtered 与 row.Index()，复用和数据刷新时重建行内容
			return core.Dynamic(func(cx *core.Scope) core.Node {
				items := filtered.Get()
				idx := row.Index()
				if idx >= len(items) {
					return core.View{}
				}
				it := items[idx]
				// 置顶区与普通区分隔线（§6.2）：当前条目置顶且为置顶区第一条时行顶画分隔线
				needsDivider := it.Pinned && (idx == 0 || !items[idx-1].Pinned)
				if needsDivider {
					return core.View{
						Style: core.Style{
							BorderWidth: 1,
							Borders:     core.Edges{Top: 1},
							BorderColor: p.borderColor(),
						},
						Children: []core.Node{p.buildRow(cx, it, idx)},
					}
				}
				return p.buildRow(cx, it, idx)
			})
		},
		Selection:     p.selector,
		OnActivate:    func(i int) { p.activateSelected(cx) },
		EstimatedSize: 36,
		// 每行基础样式高 26pt；文字颜色由原生选中机制驱动：Color 会被未显式设色的后代文字继承，Selected/Hover 子样式由 List 原生切换（仅重设样式不重建行内容），行内容因此不读取光标，跨行悬停不重建不闪动
		ItemStyleFunc: func() core.Style {
			return core.Style{
				CornerRadius: accentRadius,
				// 边距收紧：列表容器 4 + 行 cell 2 + 行内容 4 = 每侧 10pt
				Padding:  core.Symmetric(0, 2),
				Color:    p.textPrimary(),
				Selected: &core.Style{Background: accentBg, Color: accentText},
				// 蓝色选中样式同时应用于 hover：悬停行显示同款蓝背景（样式级状态切换，与 Selected 同机制不重建行）
				Hover: &core.Style{Background: accentBg, Color: accentText},
			}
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

// buildRow 创建单行条目（规范 §6.1）：[App图标] [缩略图] 标题文本（单行截断） ⌥N
func (p *PopupState) buildRow(cx *core.Scope, it history.Item, index int) core.Node {
	// 图片条目：行内缩略图布局（ListMeta 不含图片二进制，ImageW/ImageH>0 即有图，数据经 imageData 按需加载）
	if it.Kind == history.KindImage && it.ImageW > 0 && it.ImageH > 0 {
		return p.withRowCopy(cx, it, p.buildImageRow(it, index))
	}

	// 文件条目：预览图标/缩略图 + 文件名
	if it.Kind == history.KindFile {
		return p.withRowCopy(cx, it, p.buildFileRow(it, index))
	}

	title := it.Preview
	if title == "" && it.Kind == history.KindImage {
		title = fmt.Sprintf("Image %dx%d", it.ImageW, it.ImageH)
	}

	// 文字颜色不按选中态计算：行内容禁止读取光标——颜色由 ItemStyleFunc 的 Color/Selected 子样式经继承原生切换，避免跨行悬停时全列表行内容重建（闪动）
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
	if icon := p.sourceIcon(it); icon != nil {
		children = append([]core.Node{icon}, children...)
	}

	if badge, ok := p.rowBadge(it, index, p.textBadge(), p.heldModifiers()); ok {
		children = append(children, *badge)
	}

	row := p.rowView(children, p.hoverFollow(it), it.ID)
	row.TestID = "row-" + strconv.Itoa(index) // 测试选择器挂载点：popup_reactive_test 经 id:row-N 悬停/按下
	// 单击行直接复制并关闭面板：base.List 桌面语义单击仅选中（双击才 activate），行 View OnPress 补上单击复制，双击序列第一次按压即复制关面板，双击自然失效为单击行为
	row.OnPress = func(e core.PressEvent) { p.rowCopyAction(cx, it) }
	return row
}

// withRowCopy 给文件行/图片行附加单击复制（与文字行一致）：buildFileRow/buildImageRow 返回的行 View 经此补 OnPress。
func (p *PopupState) withRowCopy(cx *core.Scope, it history.Item, row core.Node) core.Node {
	if v, ok := row.(core.View); ok {
		v.OnPress = func(e core.PressEvent) { p.rowCopyAction(cx, it) }
		v.Style.Cursor = core.CursorPointer
		return v
	}
	return row
}

// rowCopyAction 单击行直接复制该条目内容：纯复制不粘贴（actionCopy），随后清空搜索词并关闭面板（与激活动作 activateWith 尾部一致）；测试环境 panel 为 nil 时跳过关闭。
func (p *PopupState) rowCopyAction(cx *core.Scope, it history.Item) {
	target := it
	p.performAction(cx, &target, actionCopy)
	p.search.Set("")
	if p.panel != nil {
		p.panel.Hide()
	}
}

// buildFileRow 创建文件条目行：[来源图标] file:/// 全路径（多文件用「，」连接成一行，超长按前段+...+后段截断） ⌥N；混合条目（文本+文件）两行——上行伴随文本，下行 file:/// 全路径。
func (p *PopupState) buildFileRow(it history.Item, index int) core.Node {
	children := []core.Node{}
	if icon := p.sourceIcon(it); icon != nil {
		children = append(children, icon)
	}
	if it.IsMixed() {
		// 混合条目：伴随文本与文件全路径分两行（文本在上只显示前段、路径在下），路径行与普通文件条目一致（多文件合并 + 中间省略）
		children = append(children, core.View{
			Style: core.Style{Direction: core.Column, FlexGrow: 1, Gap: 2},
			Children: []core.Node{
				core.Text{
					Content:  truncateTextHead(it.Text, mixedTextMaxChars),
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
			// 多文件也只显示一行：路径用「，」连接，整串超长已在 fileRowLines 按「前段+...+后段」截断（前后可见）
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

// rowBadge 返回快捷键徽章节点（§10 / §6.2）：置顶条目有自定义键时显示 ⌘X（X 为 PinKey）；否则显示序号 ⌘n / ⌥n / ⌥⇧n；非置顶条目超出 9 条返回 false。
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
		// 超过 9 项无快捷键时返回空白占位徽章：与有徽章行同宽（Margin 0,8 + 文字宽估算），使右侧内容列与上方有徽章行对齐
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

// rowView 标准行容器：高 26pt、水平排列、内边距与间距 6；onEnter 行悬停回调可为 nil（预览跟随悬停行），itemID 用于绑定鼠标推动预览的行（cell 复用时行 ID 会变）。
func (p *PopupState) rowView(children []core.Node, onEnter func(core.MouseEvent), itemID int64) core.View {
	return p.rowViewH(children, onEnter, 26, itemID)
}

// rowViewH 行容器变体：h>0 固定行高；h<=0 行高随内容自适应（多文件全路径多行）并加垂直内边距 2pt 使自适应行上下不紧贴相邻行。
func (p *PopupState) rowViewH(children []core.Node, onEnter func(core.MouseEvent), h float64, itemID int64) core.View {
	st := core.Style{
		Direction:  core.Row,
		AlignItems: core.AlignCenter,
		Padding:    core.Symmetric(0, 4), // 左右边距 4
		Gap:        6,
		Cursor:     core.CursorPointer, // 行可点击：手型指针
	}
	if h > 0 {
		st.Height = core.Pt(core.Points(h))
	} else {
		st.Padding = core.Symmetric(2, 4) // 自适应行上下留 2pt 间距
	}
	return core.View{
		OnMouseEnter: onEnter,
		OnMouseMove:  p.trackRowMouseMove(history.Item{ID: itemID}),
		Style:        st,
		Children:     children,
	}
}

// trackRowMouseMove 列表项上的鼠标移动回调：朝预览列所在侧（alignRight 决定左右，dir=-1 左 / dir=+1 右）净推动 mouseMoveExpandDistance 时展开预览，已展开时反方向推动足够距离关闭。用净位移而非累计位移（锚点 = 进入该行时的位置，纵向漂移超容差重新锚定），随手晃动互相抵消不会误判；返回绑定条目 ID 的闭包，cell 复用后行 ID 不匹配不触发。
func (p *PopupState) trackRowMouseMove(it history.Item) func(core.MouseEvent) {
	return func(e core.MouseEvent) {
		x := float64(e.PagePosition.X)
		y := float64(e.PagePosition.Y)
		if !p.mouseAnchorValid || p.mouseAnchorRowID != it.ID {
			// 尚无锚点或锚点属于别的行 → 以当前位置为基准
			p.mouseAnchorValid = true
			p.mouseAnchorRowID = it.ID
			p.mouseAnchorX, p.mouseAnchorY = x, y
			return
		}
		dx := x - p.mouseAnchorX
		dy := y - p.mouseAnchorY
		if math.Abs(dy) > mouseMoveVerticalTolerance {
			// 纵向漂移过大 → 用户在纵向浏览列表，不是横向推动：重新锚定
			p.mouseAnchorX, p.mouseAnchorY = x, y
			return
		}
		// dir = ±1 预览列在主列右/左侧（朝预览侧推动触发展开）
		dir := -1.0
		if p.alignRight.Get() {
			dir = 1.0
		}
		if p.preview.Get() {
			// 预览已展开：朝反方向（远离预览列）推动足够距离 → 关闭
			if dx*dir <= -mouseMoveExpandDistance {
				p.mouseAnchorValid = false
				p.togglePreview()
			}
		} else {
			// 预览未展开：朝对齐方向（推向预览列）推动足够距离 → 展开
			if dx*dir >= mouseMoveExpandDistance {
				p.mouseAnchorValid = false
				p.togglePreview()
			}
		}
	}
}

// hoverFollow 返回行悬停回调：悬停即把高亮移到该行，预览面板随之显示对应内容（Maccy 交互语义：悬停 = 高亮，高亮 = 预览）；同时重置鼠标推动锚点（进入新行时以当前位置为基准，纵向浏览换行不会被当成横向推动）。事件回调运行在图形循环内，可直接改信号。
func (p *PopupState) hoverFollow(it history.Item) func(core.MouseEvent) {
	return func(e core.MouseEvent) {
		// 锚点重置（进入该行的位置）
		p.mouseAnchorValid = true
		p.mouseAnchorRowID = it.ID
		p.mouseAnchorX = float64(e.PagePosition.X)
		p.mouseAnchorY = float64(e.PagePosition.Y)
		// 同值跳过：SetCursor 无条件 bump version（同值也通知），静止悬停重复 mouseEntered 会全列表重渲染（内容闪动）
		if p.selector.Cursor() == it.ID {
			return
		}
		p.selector.SetCursor(it.ID)
	}
}

// requestThumb 后台生成文件缩略图，完成后递增 thumbBump 触发重渲染补画；渲染路径调用安全（未命中只发起后台生成不阻塞）。回调在后台 goroutine，经 cx.Post 切回主循环再 Set（Set 仅限主循环）；失败不 bump 保持占位图标，避免「失败→重渲染→再生成」循环。
func (p *PopupState) requestThumb(path string) {
	filepreview.ThumbAsync(path, func(data []byte) {
		if data == nil {
			return
		}
		p.cx.Post(func() { p.thumbBump.Set(p.thumbBump.Get() + 1) })
	})
}

// imageData 按需返回条目图片二进制：缓存命中直接返回；未命中异步 store.GetImage 加载，成功后写缓存并递增 imgBump 触发重渲染补画，本次先返回 nil（占位尺寸由 ImageW/ImageH 元数据保证）；失败只记 failed 不 bump，避免「失败→重渲染→再加载」循环。
func (p *PopupState) imageData(it history.Item) []byte {
	p.imgBump.Get() // 跟踪读取：图片异步就绪时触发本行重渲染补画
	if data, ok := p.imgCache.get(it.ID); ok {
		return data
	}
	if p.imgCache.hasFailed(it.ID) {
		return nil
	}
	id := it.ID
	go func() {
		data, ok := p.store.GetImage(id)
		if !ok {
			p.cx.Post(func() { p.imgCache.markFailed(id) })
			return
		}
		p.cx.Post(func() {
			p.imgCache.put(id, data)
			p.imgBump.Set(p.imgBump.Get() + 1)
		})
	}()
	return nil
}

// sourceIcon 返回来源应用图标节点（16pt）；设置关闭时返回 nil；找不到图标数据时返回默认占位 core.Icon，使无图标的行与有图标的行左缘对齐。
func (p *PopupState) sourceIcon(it history.Item) core.Node {
	p.iconReady.Get() // 跟踪读取：表就绪时触发行重渲染，补画缺图的行
	if !p.s.ShowAppIcons {
		return nil
	}
	if it.SourceApp != "" {
		if data, err := appicon.PNG(it.SourceApp); err == nil && len(data) > 0 {
			return core.Image{
				Source: core.ImageSource{Data: data},
				Style:  core.Style{Width: core.Pt(16), Height: core.Pt(16)},
			}
		}
	}
	// 默认占位图标：与其他行的应用图标尺寸一致（16pt）
	return core.Icon{
		SVG:   lucide.AppWindow(),
		Label: "未知应用",
		Style: core.Style{FontSize: 16, Color: p.textSecondary()},
	}
}

// buildImageRow 创建图片条目行：行内缩略图（横图约两行高，Contain 适配，竖图自然更窄），行尾快捷键徽章；布局与标准行对齐（水平 padding 4、Gap 6，应用图标左缘一致）。
func (p *PopupState) buildImageRow(it history.Item, index int) core.Node {
	// 徽章恒用辅助色（行内容不读取光标，颜色原生切换）
	badgeColor := p.textBadge()

	// 显式计算宽高：nsgo 的 Image 未声明尺寸时为 0x0，仅设单边不渲染
	dw, dh := imageDisplaySize(it.ImageW, it.ImageH, p.s.ImageHeight, imageMaxWidthPt)
	children := []core.Node{
		core.Image{
			Source:     core.ImageSource{Data: p.imageData(it)},
			ResizeMode: core.Contain,
			Style:      core.Style{Width: core.Pt(core.Points(dw)), Height: core.Pt(core.Points(dh))},
		},
		core.View{Style: core.Style{FlexGrow: 1}},
	}
	// 行首来源应用图标（或默认占位图标，与其他行对齐）
	if icon := p.sourceIcon(it); icon != nil {
		children = append([]core.Node{icon}, children...)
	}
	if badge, ok := p.rowBadge(it, index, badgeColor, p.heldModifiers()); ok {
		children = append(children, *badge)
	}

	// 图片行垂直间距 6pt：默认 2pt 使连续图片行之间仅 4pt 间隙过于紧凑，6pt 与文字行 26pt 行高的视觉间距一致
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

// imageDisplaySize 计算图片的显示尺寸：按 ImageW/ImageH 等比缩放适配 maxH×maxW 区域；不放大小图（避免模糊）；尺寸异常时回退为 maxH 正方形。
func imageDisplaySize(w, h int, maxH, maxW float64) (float64, float64) {
	if w <= 0 || h <= 0 {
		return maxH, maxH
	}
	scale := min(maxH/float64(h), maxW/float64(w), 1)
	return float64(w) * scale, float64(h) * scale
}

// fileRowMaxWidth 文件行路径显示宽度上限（半角单位，中文/全角按 2 计）：面板宽 350pt 扣除行内边距、来源图标与快捷键徽章后按 13 号字体估算（43 = 前段 15 + 省略号 3 + 后段 25）。
const fileRowMaxWidth = 43

// fileRowLines 返回文件条目行的显示文本：所有 file:/// 路径用「，」连接成一行，整串超长按「前段 + ... + 后段」中间省略；旧条目的内核文件引用地址（/.file/id=...）在显示层解析为真实路径，解析失败用占位绝不展示内部地址；点击复制仍用原始路径。
func fileRowLines(paths []string) string {
	urls := make([]string, len(paths))
	for i, p := range paths {
		urls[i] = fileDisplayURL(p)
	}
	return truncatePathMiddle(strings.Join(urls, "，"), fileRowMaxWidth)
}

// fileDisplayURL 把本地路径转成列表展示用 file:/// URL：内核文件引用路径先解析为真实全路径；无法解析时用 file:///... 占位，避免把 file:///.file/id=... 内部地址暴露给用户。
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

// ─── 路径显示截断 ───

// mixedTextMaxChars 混合条目（文本+文件）在列表里显示的文本最大字符数：文本只显示前段让用户看出大概意思，不整段铺开。
const mixedTextMaxChars = 30

// truncateTextHead 取文本前 maxChars 个字符，超长时以省略号结尾（混合条目的列表显示用）。
func truncateTextHead(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars]) + "…"
}

// truncatePathMiddle 文件地址显示截断：超宽时保留「前段 + ... + 后段」——后段占 5/8 预算（保留文件名与扩展名），前段占 3/8（保留 file:/// 与上级目录）。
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
