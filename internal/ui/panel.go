// Package ui 的主面板窗口：显示/对齐锚点、可见性生命周期与底部拖高把手。
package ui

import (
	"runtime/debug"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/updater"
)

// PopupPanel wraps the panel window and exposes Refresh/Toggle.
type PopupPanel struct {
	Window *core.Window
	state  *PopupState
}

// SetTray 记录托盘图标，供显示面板时左对齐。
func (pp *PopupPanel) SetTray(tray *desktop.Tray) {
	pp.state.tray = tray
}

// SetAboutIcon 注入应用主图标 PNG（关于窗口展示用）。
func (pp *PopupPanel) SetAboutIcon(icon []byte) {
	pp.state.aboutIcon = icon
}

// SetUpdater 注入更新器实例（检查/下载/安装/重启）。
func (pp *PopupPanel) SetUpdater(u *updater.Updater) {
	pp.state.updater = u
}

// Paused 返回是否暂停记录（§3 ignoreEvents）。
func (pp *PopupPanel) Paused() bool {
	return pp.state.Paused()
}

// ConsumeIgnoreNext 消费「仅忽略下一次复制」标记（§3）。
func (pp *PopupPanel) ConsumeIgnoreNext() bool {
	return pp.state.ConsumeIgnoreNext()
}

// showAligned 显示面板：能取到托盘图标边界（首次原生点击托盘后才可用）时优先左对齐，左边空间不够才右对齐；之前回退主显示器可见区域右上角锚点。
func (pp *PopupPanel) showAligned() {
	pp.state.showAligned()
}

func (p *PopupState) showAligned() {
	// 打开前回收上一轮的图片缓存：blur 关闭平台不回传事件，Go 侧无法感知，
	// 上轮内存的回收延迟到这次打开执行
	p.imgCache.Clear()
	p.cx.SetImageCacheLimit(0)
	p.cx.AfterFunc(0, debug.FreeOSMemory)
	anchor := fallbackAnchorBounds(p.cx.Env().Displays())
	place := core.PlaceBottom
	if p.tray != nil {
		if b, ok := p.tray.ClickBounds(); ok {
			p.setAlignRight(b)
			panelW, extend := p.panelMetrics()
			displays := p.cx.Env().Displays()
			anchor, place = alignedAnchor(b, panelW, extend, p.alignRight.Get(), displays)
		} else {
			p.alignRight.Set(false)
		}
	} else {
		p.alignRight.Set(false)
	}
	// r86：记录面板展开方向（PlaceTop = 向上展开），拖拽把手按它翻转高度方向；测试环境信号为 nil 跳过
	if p.expandTop != nil {
		p.expandTop.Set(place == core.PlaceTop)
	}
	if p.panel == nil {
		return // 测试环境无面板：只算对齐方向，不做显示/移动
	}
	if p.panel.Visible() {
		_ = p.panel.MoveTo(anchor, place)
	} else {
		_ = p.panel.ShowAt(anchor, place)
	}
	// 本轮显示的渲染缓存预算恢复（与开头回收同路径保证次序）
	p.cx.SetImageCacheLimit(core.DefaultImageCacheLimit)
}

// scrollToTop 把列表视口滚回顶部（打开面板必经路径）：立即滚 + 延迟一拍再滚，
// 后者兜底 refresh() 行变化提交冲掉首个滚动指令的情况
func (p *PopupState) scrollToTop(cx *core.Scope) {
	if p.panel == nil || !p.panel.Visible() || p.listRef == nil {
		return
	}
	p.listRef.ScrollToIndex(0, false)
	cx.AfterFunc(0, func() {
		if p.panel != nil && p.panel.Visible() && p.listRef != nil {
			p.listRef.ScrollToIndex(0, false)
		}
	})
}

// setAlignRight 判断面板对齐方向：面板须完整落在图标所在屏幕可见区内——
// 左对齐面板区间 [iconX-extend, iconX-extend+panelW]（预览列向左扩展，面板左缘对齐图标左缘），
// 右对齐面板区间 [iconX+iconW+extend-panelW, iconX+iconW+extend]（预览列向右扩展，面板右缘对齐图标右缘）。
// 两个方向都放得下时优先左对齐（从图标下方自然展开）；仅一侧放得下选该侧（图标贴近右缘时自动改右对齐）；
// 两侧都溢出（屏宽小于面板总宽）取最坏溢出量较小的一侧（相等时保持左对齐）。
func (p *PopupState) setAlignRight(icon core.Bounds) {
	panelW, extend := p.panelMetrics()
	displays := p.cx.Env().Displays()
	iconX := float64(icon.Origin.X)
	iconW := float64(icon.Size.Width)
	for _, d := range displays {
		vf := d.VisibleFrame
		screenLeft := float64(vf.Origin.X)
		screenRight := screenLeft + float64(vf.Size.Width)
		// 图标在此屏幕范围内
		if iconX >= screenLeft && iconX < screenRight {
			// 左对齐两侧溢出量（>0 表示超出屏幕边界）
			leftOver := screenLeft - (iconX - extend)
			rightOver := (iconX - extend) + panelW - screenRight
			// 右对齐两侧溢出量（面板右缘 = iconX+iconW+extend）
			rLeftOver := screenLeft - (iconX + iconW + extend - panelW)
			rRightOver := (iconX + iconW + extend) - screenRight
			switch {
			case leftOver <= 0 && rightOver <= 0:
				p.alignRight.Set(false) // 左对齐完整可见：优先左对齐
			case rLeftOver <= 0 && rRightOver <= 0:
				p.alignRight.Set(true) // 左对齐放不下、右对齐完整可见 → 右对齐
			default:
				// 两侧都溢出（屏宽小于面板总宽，两个方向都无法完整显示）：
				// 总溢出量恒等于「面板宽 - 可见区宽」，故按最坏溢出量较小的一侧取齐，相等时保持左对齐
				p.alignRight.Set(max(leftOver, rightOver) > max(rLeftOver, rRightOver))
			}
			return
		}
	}
	// 未找到匹配显示器：默认左对齐
	p.alignRight.Set(false)
}

// panelMetrics 面板当前实际宽度与预览扩展偏移：预览关 = 主列宽；预览开 = 主列宽 + 预览列宽（预览列在主列的扩展侧），extend 用于锚点偏移计算。
func (p *PopupState) panelMetrics() (panelW float64, extend float64) {
	if p.preview.Get() {
		return float64(p.s.PopupWidth) + previewWidthPt, previewWidthPt
	}
	return float64(p.s.PopupWidth), 0
}

// togglePreview 切换预览面板并按切换后的宽度重摆锚点：preview.Set 触发 buildContent Dynamic 重建（引擎提交阶段处理 → fitPanel 以新宽度 refit），showAligned 同步 MoveTo 更新锚点。
func (p *PopupState) togglePreview() {
	p.preview.Set(!p.preview.Get())
	p.showAligned()
}

// trayPlacement 判断托盘图标贴在所在显示器可见区的哪条横边：图标垂直中点在上半 → 上边（macOS 菜单栏）返回 PlaceBottom；
// 在下半 → 下边（Windows 任务栏在底部）返回 PlaceTop；未命中显示器默认 PlaceBottom。
func trayPlacement(icon core.Bounds, displays []core.DisplayInfo) core.Placement {
	for _, d := range displays {
		vf := d.VisibleFrame
		if float64(icon.Origin.X) >= float64(vf.Origin.X) &&
			float64(icon.Origin.X) < float64(vf.Origin.X)+float64(vf.Size.Width) {
			midY := float64(icon.Origin.Y) + float64(icon.Size.Height)/2
			if midY >= float64(vf.Origin.Y)+float64(vf.Size.Height)/2 {
				return core.PlaceTop
			}
			return core.PlaceBottom
		}
	}
	return core.PlaceBottom
}

// alignedAnchor 反推锚点使面板与图标边缘水平对齐（不居中），并按托盘所在边给出放置方向：
// 上边（macOS 菜栏）→ PlaceBottom：锚点 Y = vf.Origin.Y - 6、H=0，使 panel.Y = vf.Origin.Y（面板顶紧贴菜单栏底部）；
// 下边（Windows 任务栏）→ PlaceTop：锚点保持图标矩形，nsgo PlaceTop 公式 panel.Y = anchor.Y - panelH - 6 使面板底悬于图标顶上方 6pt（上方空间不足时平台自动翻回 PlaceBottom）。
// X 反推公式与方向无关：左对齐 anchor.X = icon.X - extend + (panelW - iconW)/2（面板左缘对齐图标左缘），右对齐 anchor.X = icon.X + iconW/2 + extend - panelW/2（面板右缘对齐图标右缘）。
func alignedAnchor(icon core.Bounds, panelW, extend float64, alignRight bool, displays []core.DisplayInfo) (core.Bounds, core.Placement) {
	a := icon
	iconW := float64(icon.Size.Width)
	place := trayPlacement(icon, displays)
	if place == core.PlaceTop {
		// 下边托盘：锚点保持图标矩形（翻转回 PlaceBottom 时 panel.Y = icon.Y + iconH + 6 同样紧贴）
		a.Size.Height = icon.Size.Height
	} else {
		// 上边托盘：锚点 Y 抵消 PlaceBottom 硬编码 panelGap(6)，面板顶紧贴可见区顶边
		const panelGap = 6.0
		a.Origin.Y = icon.Origin.Y
		for _, d := range displays {
			vf := d.VisibleFrame
			if float64(icon.Origin.X) >= float64(vf.Origin.X) &&
				float64(icon.Origin.X) < float64(vf.Origin.X)+float64(vf.Size.Width) {
				a.Origin.Y = vf.Origin.Y - core.Points(panelGap)
				break
			}
		}
		a.Size.Height = core.Points(0)
	}
	if alignRight {
		a.Origin.X = icon.Origin.X + core.Points(iconW/2) + core.Points(extend) - core.Points(panelW/2)
	} else {
		a.Origin.X = icon.Origin.X - core.Points(extend) + core.Points((panelW-iconW)/2)
	}
	return a, place
}

// watchShown 面板可见性哨兵：读 panel.Visible()（信号，跟踪），隐藏变显示的转变瞬间经 AfterFunc(0) 调度 onPanelShown（shownFired 去重——任何信号变化都会全量重建树并重跑本 Dynamic，不去重会把刚展开的预览立即关闭）；托盘直显路径没有 Go 侧回调，这是统一三个打开路径的钩子。
func (p *PopupState) watchShown() core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		visible := p.panel != nil && p.panel.Visible()
		if visible && !p.shownFired {
			p.shownFired = true
			p.cx.SetImageCacheLimit(core.DefaultImageCacheLimit)
			cx.AfterFunc(0, func() { p.onPanelShown(cx) })
		} else if !visible {
			if p.shownFired {
				cx.AfterFunc(0, p.onPanelHidden)
			}
			p.shownFired = false
		}
		return core.View{Style: core.Style{Width: core.Pt(0), Height: core.Pt(0)}}
	})
}

// onPanelShown 面板每次显示时：重置展开状态（搜索词清空、预览收起、编辑器关闭）、刷新数据、光标置顶、左对齐重摆；watchShown 是三条打开路径的统一钩子，Toggle/OnHotKey 已有同样逻辑幂等无害。面板已不可见时直接返回（钩子经 AfterFunc(0) 异步调度，期间用户可能已关闭面板，继续走会把刚关闭的面板重新弹出）。
func (p *PopupState) onPanelShown(cx *core.Scope) {
	if p.panel != nil && !p.panel.Visible() {
		return // 已被关闭：不再重置/重摆（避免把面板重新弹出）
	}
	p.resetForShow()
	p.refresh()
	p.selector.SetCursor(p.firstItemID())
	p.showAligned()
	p.scrollToTop(cx)
	// 自动检查更新：设置开启时每次显示面板静默检查一次，发现新版本弹确认对话框
	p.autoCheckUpdate()
}

// resetForShow 面板每次显示时把展开状态重置为初始状态：搜索词清空、预览收起、编辑器关闭；先于 showAligned 执行（预览收起后 panelMetrics 按主列宽重摆锚点）。
func (p *PopupState) resetForShow() {
	p.search.Set("")
	p.preview.Set(false)
	p.closeEditor()
	// 预加载全部图片条目（异步限流）：滚动直接命中缓存不再出现读盘空白
	go p.preloadImages()
}

// onPanelHidden 面板隐藏时：①收起预览——若跨「关闭→再打开」保留，再次打开会先按展开态渲染出预览列再被 resetForShow 收起，用户看到预览闪烁，隐藏时就收起则下次打开即初始态；②回落内存——清空 Go 侧图片缓存、驱逐平台侧图片缓存（预算清零立即驱逐未固定条目），下一帧强制 GC 归还物理内存。经 watchShown 的显示→隐藏转变调度，幂等安全。
func (p *PopupState) onPanelHidden() {
	// 面板此刻仍不可见才收起预览：本钩子经 AfterFunc(0) 异步调度，若期间用户已重新打开面板，不应把刚展开的预览又关掉
	if p.panel == nil || !p.panel.Visible() {
		if p.preview.Get() {
			p.preview.Set(false)
		}
		// 隐藏时清掉待触发的预览自动展开定时器（否则关闭后定时器仍会展开预览）
		if p.previewTimer != nil {
			p.previewTimer()
			p.previewTimer = nil
		}
	}
	p.imgCache.Clear()
	p.cx.SetImageCacheLimit(0)
	p.cx.AfterFunc(0, debug.FreeOSMemory)
}

// clampPanelH 面板高度钳制到 panelMinH..panelMaxH。
func clampPanelH(h float64) float64 {
	if h < panelMinH {
		return panelMinH
	}
	if h > panelMaxH {
		return panelMaxH
	}
	return h
}

// dragThrottleInterval 拖动把手高度更新节流间隔：每次面板 frame 变化都让主线程同步等待引擎（≤16ms）+ 全画布毛玻璃重绘 + 系统 hit test，单轮成本超过 16.7ms 帧预算；节流到 30ms 让拖动节奏稳定不掉帧。
const dragThrottleInterval = 30 * time.Millisecond

// dragThrottle 时间节流器：fire 在间隔内拦截、到达间隔放行并记录时间；零值可用（间隔取包级常量 dragThrottleInterval，无初始化遗漏风险）。
type dragThrottle struct {
	last time.Time
}

// fire 报告 now 是否放行；零值 last（GestureBegan 重置）必然放行。
func (d *dragThrottle) fire(now time.Time) bool {
	if now.Sub(d.last) < dragThrottleInterval {
		return false
	}
	d.last = now
	return true
}

// buildResizeHandle 拖动把手（36×4pt 圆角条 + 12pt 热区），位置由 buildContent 按展开方向放到拉伸边（r88）：
// 图标在上半屏（PlaceBottom，面板向下展开、顶边固定）把手在面板底部，向下拖增高——参照 PagePosition（顶边固定稳定）；
// 图标在下半屏（PlaceTop，面板向上展开、底边固定）把手在面板顶部，向上拖增高——参照 dragY（PagePosition 实时扣除原点漂移）。
// GestureBegan 记方向/高度/参照起点快照，GestureChanged 实时钳制后 Set（panelH 是内容根 MaxHeight 的跟踪读），GestureEnded 存盘（PopupHeight + settings.yaml）；PanActivation 默认 10pt slop 防误触。
func (p *PopupState) buildResizeHandle() core.Node {
	return core.View{
		TestID: "resizeHandle",
		Style: core.Style{
			Direction:      core.Column,
			Height:         core.Pt(12),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Cursor:         core.CursorGrab, // 拖动把手：抓手指针
		},
		OnPan: func(e core.PanEvent) {
			switch e.Phase {
			case core.GestureBegan:
				// 方向 + 起点快照：expandTop 为 nil（测试环境）按向下展开处理
				p.dragPlaceTop = p.expandTop != nil && p.expandTop.Get()
				p.dragStartH = p.panelH.Get()
				p.dragStartPage = p.dragY(e)
				// 重置节流：新会话首个 Changed 立即生效
				p.drag.last = time.Time{}
			case core.GestureChanged:
				// 目标高度 = 起始高度 + 参照增量（见 dragDeltaY），节流放行才 Set，间隔内的中间值由下次放行或 Ended 补上
				if p.drag.fire(time.Now()) {
					p.panelH.Set(p.targetH(e))
				}
			case core.GestureEnded:
				p.panelH.Set(p.targetH(e))
				p.s.PopupHeight = p.panelH.Get()
				_ = settings.Save(p.s)
			}
		},
		Children: []core.Node{
			core.View{Style: core.Style{
				Width:        core.Pt(36),
				Height:       core.Pt(4),
				CornerRadius: 2,
				Background:   p.borderColor(),
			}},
		},
	}
}

// dragY 当前手势事件的稳定参照坐标：锚定「手势起点时的窗口顶边」（顶边不随高度移动的虚拟参照系）。
// PlaceBottom（把手在底部，顶边固定）直接用 PagePosition.Y；
// PlaceTop（把手在顶部，底边固定、窗口顶边随高度上移）PagePosition 原点漂移 = +(H_cur - H_start)，
// 实时减去已应用增量得稳定参照（panelH.Get 在事件回调读取，非响应式上下文，不触发重建）。
func (p *PopupState) dragY(e core.PanEvent) float64 {
	y := float64(e.PagePosition.Y)
	if p.dragPlaceTop {
		return y - (p.panelH.Get() - p.dragStartH)
	}
	return y
}

// dragDeltaY 本次事件相对手势起点的目标高度增量：PlaceBottom 参照增大（下拖）为正 → 下拖变高；
// PlaceTop 参照减小（上拖）为正 → 上拖变高。
func (p *PopupState) dragDeltaY(e core.PanEvent) float64 {
	if p.dragPlaceTop {
		return p.dragStartPage - p.dragY(e)
	}
	return p.dragY(e) - p.dragStartPage
}

// targetH 本次事件的目标高度：起点高度 + 增量，钳制到面板高度上下限。
func (p *PopupState) targetH(e core.PanEvent) float64 {
	return clampPanelH(p.dragStartH + p.dragDeltaY(e))
}

// fallbackAnchorBounds 返回主显示器可见区域右上角的 1×1 锚点矩形（托盘图标通常位于主屏右上角），面板沿锚点下方展开，平台自动 clamp 进可见区域；无显示器信息时返回零值。
func fallbackAnchorBounds(displays []core.DisplayInfo) core.Bounds {
	if len(displays) == 0 {
		return core.Bounds{}
	}
	d := displays[0]
	for i := range displays {
		if displays[i].Main {
			d = displays[i]
			break
		}
	}
	vf := d.VisibleFrame
	return core.Bounds{
		Origin: core.Point{X: vf.Origin.X + vf.Size.Width - 1, Y: vf.Origin.Y},
		Size:   core.Size{Width: 1, Height: 1},
	}
}

// Refresh reloads items from the store and updates the signal.
func (pp *PopupPanel) Refresh() {
	pp.state.refresh()
}

// Toggle 切换弹窗显隐（规范 §11 toggle 模式），每次显示时重新从数据库加载最新数据。
func (pp *PopupPanel) Toggle() {
	if pp.Window == nil {
		return
	}
	if pp.Window.Visible() {
		pp.state.hidePanel()
		return
	}
	pp.state.resetForShow()
	pp.state.refresh()
	pp.showAligned()
	pp.state.selector.SetCursor(pp.state.firstItemID())
	pp.state.scrollToTop(pp.state.cx)
}

// OnHotKey 全局快捷键 ⇧⌘C 回调（规范 §11 状态机）：弹窗关闭时按下 → 打开（opening）；打开且修饰键仍按住 → 循环下移（cycle）；打开但修饰键已松开 → 关闭（toggle）。
func (pp *PopupPanel) OnHotKey() {
	st := pp.state
	if pp.Window == nil {
		return
	}
	if !pp.Window.Visible() {
		// opening：打开弹窗
		st.resetForShow()
		st.refresh()
		pp.showAligned()
		st.selector.SetCursor(st.firstItemID())
		st.scrollToTop(st.cx)
		// 检测修饰键是否仍按住：若是则进入 cycle 状态
		st.startCycleWatch()
		return
	}
	// 弹窗已打开
	if st.cycleActive {
		// cycle：下移高亮
		st.cycleNext()
	} else {
		// toggle：关闭弹窗
		st.hidePanel()
	}
}

// hidePanel 关闭弹窗并清空搜索词；Go 侧主动关闭（Esc/托盘切换）立即可感知，直接回收内存（blur 关闭走 showAligned 打开前的兜底回收）。
func (p *PopupState) hidePanel() {
	p.search.Set("")
	if p.previewTimer != nil {
		p.previewTimer()
		p.previewTimer = nil
	}
	if p.panel != nil {
		p.panel.Hide()
		p.imgCache.Clear()
		p.cx.SetImageCacheLimit(0)
		p.cx.AfterFunc(0, debug.FreeOSMemory)
	}
}
