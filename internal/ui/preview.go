// Package ui 的左侧预览列构建与预览自动展开/图片预载。
package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/thking/swallowpaste/internal/history"
)

// preloadImages 预加载全部图片条目进缓存：信号量限流 4 并发（避免几十张
// 同时读盘解码瞬时推高堆），完成后 bump 触发行补画。
func (p *PopupState) preloadImages() {
	items := p.items.Get()
	sem := make(chan struct{}, 4)
	for i := range items {
		it := &items[i]
		if it.Kind != history.KindImage {
			continue
		}
		id := it.ID
		if _, ok := p.imgCache.get(id); ok {
			continue
		}
		sem <- struct{}{}
		go func() {
			defer func() {
				<-sem
				// bump 必须回主循环再 Set：后台 goroutine 直接 Set 会与主线程响应式图并发变更撞车（subscribers 索引越界 panic），表现为点击托盘图标后面板显示约 2 秒即崩溃退出
				p.cx.Post(func() { p.imgBump.Set(p.imgBump.Get() + 1) })
			}()
			if b, ok := p.store.GetImage(id); ok {
				p.imgCache.put(id, b)
			}
		}()
	}
}

// schedulePreviewAuto 光标变化后启动自动展开预览定时器（规范 §7）：开启「Open Preview automatically」时，高亮停留超过延迟即展开预览。
func (p *PopupState) schedulePreviewAuto() {
	if !p.s.OpenPreviewAutomatically {
		return
	}
	// 取消上一个定时器
	if p.previewTimer != nil {
		p.previewTimer()
		p.previewTimer = nil
	}
	delay := p.s.PreviewDelayMS
	if delay < 200 {
		delay = 200
	}
	p.previewTimer = p.cx.AfterFunc(time.Duration(delay)*time.Millisecond, func() {
		p.previewTimer = nil
		if p.panel != nil && p.panel.Visible() && !p.preview.Get() {
			p.togglePreview()
		}
	})
}

// buildPreviewCol 预览列（内层 Dynamic）：预览内容随选中条目/数据变化刷新；单独隔离使 filtered 依赖不进入外层布局 Dynamic 的跟踪范围。
func (p *PopupState) buildPreviewCol(cx *core.Scope, filtered *core.Memo[[]history.Item]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return p.buildPreview(cx, filtered)
	})
}

// buildPreview 创建主界面左侧的预览面板：上（摘要，固定）→ 中（内容主体，自适应滚动）→ 下（元数据，固定）。
func (p *PopupState) buildPreview(cx *core.Scope, filtered *core.Memo[[]history.Item]) core.Node {
	it := p.selectedItem(filtered.Get())
	if it == nil {
		return core.View{Style: core.Style{Width: core.Pt(previewWidthPt)}}
	}

	// 预览面板结构：不显示标题内容直接显示，顶部为复制+删除操作工具栏
	return core.View{
		TestID: "previewPanel",
		Style: core.Style{
			Direction: core.Column,
			Width:     core.Pt(previewWidthPt),
			Padding:   core.Symmetric(10, 10),
			Gap:       8,
		},
		// 预览列自然高钳制在面板当前内容高内（previewColStyle 跟踪读 panelNowH，样式级更新不重建子树）：
		// FitContent 测量高不被预览内容撑高，开合预览与拖高把手时面板高度稳定（高度闪动根因）
		StyleFunc: p.previewColStyle,
		Children: []core.Node{
			// 上：操作工具栏（固定，右对齐）
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        4,
				},
				Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 1}}, // 左撑开：按钮靠右
					// 复制按钮：复制条目全文并关闭面板（与选中确认动作一致）
					base.Button{
						TestID: "previewCopy",
						OnPress: func(core.PressEvent) {
							p.performActionAndClose(cx, it, actionCopy)
						},
						Style: core.Style{FontSize: 12, Color: p.textSecondary()},
						Children: []core.Node{core.Icon{
							SVG:   lucide.Copy(),
							Label: "复制",
							Style: core.Style{FontSize: 14, Color: p.textSecondary()},
						}},
					},
					// 删除按钮：删除当前预览条目（预览跟随光标，语义同 ⌥⌫）
					base.Button{
						TestID:  "previewDelete",
						OnPress: func(core.PressEvent) { p.deleteSelected() },
						Style:   core.Style{FontSize: 12, Color: p.textSecondary(), Cursor: core.CursorPointer},
						Children: []core.Node{core.Icon{
							SVG:   lucide.Trash(),
							Label: "删除",
							Style: core.Style{FontSize: 14, Color: p.textSecondary()},
						}},
					},
				},
			},
			// 中：内容主体（自适应滚动），无标题直接显示
			p.previewBody(it),
			// 下：元数据（固定）
			p.previewMeta(it),
			// 条目编辑器 Dialog（规范 §8）：editor 非 nil 时渲染
			p.buildEditorDialog(),
		},
	}
}

// previewChromeH 预览列固定占高估算（pt）：上下内边距 20 + 两处间距 16 + 工具栏一行 + 底部元数据 4 行。
// 图片可用高 = 面板当前内容高 − 该值；估算略偏大宁可图片小于可用区（留少量留白），避免溢出出现滚动条闪动。
const previewChromeH = 150

// previewImageMaxH 预览图片高度上限（pt）：按面板当前内容高（panelNowH 实测）自适应，
// 未实测（首帧前/测试环境）回退原固定上限 400；下限保底 60 避免极矮面板把图片压没。
func (p *PopupState) previewImageMaxH() float64 {
	h := p.panelNowH.Get()
	if h <= 0 {
		return 400
	}
	if avail := h - previewChromeH; avail > 60 {
		return avail
	}
	return 60
}

// previewColStyle 预览列样式函数（renderEffect 中执行，跟踪读 panelNowH）：把预览列自然高钳制在面板
// 当前内容高内——预览开合与拖高把手只 restyle 本列不重建子树，FitContent 测量高不随预览内容剧变（高度闪动根因）。
func (p *PopupState) previewColStyle() core.Style {
	var st core.Style
	if h := p.panelNowH.Get(); h > 0 {
		st.MaxHeight = core.Pt(core.Points(h))
	}
	return st
}

// previewBody 预览中段：文本全文 / 图片大图 / 文件路径与缩略图，超出滚动。
func (p *PopupState) previewBody(it *history.Item) core.Node {
	var content core.Node
	switch {
	case it.Kind == history.KindImage && it.ImageW > 0 && it.ImageH > 0:
		// 大图：适配预览列宽（列宽减去左右内边距），高度自适应面板可用空间（previewImageMaxH），超出滚动
		content = core.Image{
			Source:     core.ImageSource{Data: p.imageData(*it)},
			ResizeMode: core.Contain,
			// StyleFunc 跟踪读 panelNowH：面板高度变化只重算图片显示尺寸（restyle）不重建预览列
			StyleFunc: func() core.Style {
				dw, dh := imageDisplaySize(it.ImageW, it.ImageH, p.previewImageMaxH(), previewWidthPt-20)
				return core.Style{Width: core.Pt(core.Points(dw)), Height: core.Pt(core.Points(dh))}
			},
		}
	case it.Kind == history.KindFile:
		// 不生成任何缩略图，只显示路径（需求：文件预览不显示缩略图）
		paths := it.Paths()
		if len(paths) == 0 {
			paths = []string{it.FilePath}
		}
		fullLines := make([]string, len(paths))
		for i, pp := range paths {
			fullLines[i] = "file://" + pp
		}
		content = core.Text{
			Content: strings.Join(fullLines, "\n"),
			Style:   core.Style{FontSize: 12, Color: p.textPrimary()},
		}
	default:
		content = core.Text{
			Content: it.Text,
			Style:   core.Style{FontSize: 13, Color: p.textPrimary()},
			// 用户可鼠标选择文本并 ⌘C 复制
			Selectable: core.SelectableOn,
		}
	}
	return core.Scroll{
		Style:    core.Style{FlexGrow: 1},
		Children: []core.Node{content},
	}
}

// previewMeta 预览底部固定元数据：应用 / 首次复制时间 / 上次复制时间 / 复制次数。
func (p *PopupState) previewMeta(it *history.Item) core.Node {
	metaRow := func(label string, icon core.Node, value string) core.Node {
		valueChildren := []core.Node{}
		if icon != nil {
			valueChildren = append(valueChildren, icon)
		}
		valueChildren = append(valueChildren, core.Text{
			Content:  value,
			MaxLines: 1,
			Style:    core.Style{FontSize: 12, Color: p.textPrimary(), FlexGrow: 1},
		})
		return core.View{
			Style: core.Style{Direction: core.Row, Gap: 4},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
				},
				core.View{
					Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexGrow: 1},
					Children: valueChildren,
				},
			},
		}
	}

	appName := it.SourceName
	if appName == "" {
		appName = it.SourceApp
	}
	if appName == "" {
		appName = "未知"
	}

	return core.View{
		Style: core.Style{Direction: core.Column, Gap: 6},
		Children: []core.Node{
			metaRow("应用:", p.sourceIcon(*it), appName),
			metaRow("首次复制时间:", nil, formatCopyTime(it.CreatedAt)),
			metaRow("上次复制时间:", nil, formatCopyTime(it.UpdatedAt)),
			metaRow("复制次数:", nil, strconv.Itoa(it.CopyCount)),
		},
	}
}

// formatCopyTime 把毫秒时间戳格式化为「2026年12月10日 15:19」。
func formatCopyTime(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Format("2006年01月02日 15:04")
}
