// Package ui 的主面板窗口：显示/对齐锚点、可见性生命周期与底部拖高把手。
package ui

import (
	"log"
	"runtime/debug"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/settings"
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
	log.Printf("[DEBUG-c4f2] showAligned 入口: panel=%v tray=%v", p.panel != nil, p.tray != nil)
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
			log.Printf("[DEBUG-c4f2] showAligned: 使用托盘图标边界对齐")
		} else {
			p.alignRight.Set(false)
			log.Printf("[DEBUG-c4f2] showAligned: ClickBounds 不可用，使用 fallback anchor")
		}
	} else {
		p.alignRight.Set(false)
		log.Printf("[DEBUG-c4f2] showAligned: 无托盘图标，使用 fallback anchor")
	}
	if p.panel == nil {
		log.Printf("[DEBUG-c4f2] showAligned: panel 为 nil，返回")
		return // 测试环境无面板：只算对齐方向，不做显示/移动
	}
	if p.panel.Visible() {
		log.Printf("[DEBUG-c4f2] showAligned: 面板已可见，MoveTo")
		_ = p.panel.MoveTo(anchor, place)
	} else {
		log.Printf("[DEBUG-c4f2] showAligned: 面板不可见，ShowAt")
		_ = p.panel.ShowAt(anchor, place)
		log.Printf("[DEBUG-c4f2] showAligned: ShowAt 返回后 panel.Visible=%v", p.panel.Visible())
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

// setAlignRight 判断面板对齐方向：优先左对齐，仅当左对齐后面板左缘会超出屏幕左边界时才右对齐；extend 为预览展开时面板左缘需左移的量（预览关时为 0）。
func (p *PopupState) setAlignRight(icon core.Bounds) {
	_, extend := p.panelMetrics()
	displays := p.cx.Env().Displays()
	iconX := float64(icon.Origin.X)
	for _, d := range displays {
		vf := d.VisibleFrame
		screenLeft := float64(vf.Origin.X)
		screenRight := float64(vf.Origin.X) + float64(vf.Size.Width)
		// 图标在此屏幕范围内
		if iconX >= screenLeft && iconX < screenRight {
			// 左对齐时面板左缘 = icon.X - extend，若 >= 屏幕左边界则空间足够，左对齐
			p.alignRight.Set(iconX-extend < screenLeft)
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
		log.Printf("[DEBUG-c4f2] watchShown: visible=%v shownFired=%v", visible, p.shownFired)
		if visible && !p.shownFired {
			p.shownFired = true
			p.cx.SetImageCacheLimit(core.DefaultImageCacheLimit)
			cx.AfterFunc(0, func() { p.onPanelShown(cx) })
		} else if !visible {
			if p.shownFired {
				log.Printf("[DEBUG-c4f2] watchShown: 面板从可见变为不可见，调度 onPanelHidden")
				cx.AfterFunc(0, p.onPanelHidden)
			}
			p.shownFired = false
		}
		return core.View{Style: core.Style{Width: core.Pt(0), Height: core.Pt(0)}}
	})
}

// onPanelShown 面板每次显示时：重置展开状态（搜索词清空、预览收起、编辑器关闭）、刷新数据、光标置顶、左对齐重摆；watchShown 是三条打开路径的统一钩子，Toggle/OnHotKey 已有同样逻辑幂等无害。面板已不可见时直接返回（钩子经 AfterFunc(0) 异步调度，期间用户可能已关闭面板，继续走会把刚关闭的面板重新弹出）。
func (p *PopupState) onPanelShown(cx *core.Scope) {
	log.Printf("[DEBUG-c4f2] onPanelShown 调用: panel=%v visible=%v", p.panel != nil, p.panel != nil && p.panel.Visible())
	if p.panel != nil && !p.panel.Visible() {
		log.Printf("[DEBUG-c4f2] onPanelShown: 面板已不可见，返回")
		return // 已被关闭：不再重置/重摆（避免把面板重新弹出）
	}
	p.resetForShow()
	p.refresh()
	p.selector.SetCursor(p.firstItemID())
	p.showAligned()
	p.scrollToTop(cx)
	log.Printf("[DEBUG-c4f2] onPanelShown 完成")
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
	log.Printf("[DEBUG-c4f2] onPanelHidden 调用: panel=%v visible=%v", p.panel != nil, p.panel != nil && p.panel.Visible())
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

// buildResizeHandle 底部拖动把手：热区高 12pt，居中 36×4pt 圆角条。向下拖增高面板（PlaceBottom 顶边固定底边延伸）：GestureBegan 记起点高度，GestureChanged 实时钳制后 Set（panelH 是内容根 MaxHeight 的跟踪读），GestureEnded 存盘（PopupHeight + settings.yaml）；PanActivation 默认 10pt slop 防误触。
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
				p.dragStartH = p.panelH.Get()
				p.lastPageY = float64(e.PagePosition.Y)
				// 重置节流：新会话首个 Changed 立即生效
				p.drag.last = time.Time{}
			case core.GestureChanged:
				// 用 PagePosition.Y（surface 坐标系，相对内容顶边）的增量驱动高度：窗口高度变化时窗口坐标系原点随底边移动，Translation 含原点移动误差会反馈振荡（闪动根因）；PagePosition 相对内容顶边不受影响。节流放行才 Set，间隔内的中间值由下次放行或 Ended 补上。
				if p.drag.fire(time.Now()) {
					h := clampPanelH(p.panelH.Get() + float64(e.PagePosition.Y-core.Points(p.lastPageY)))
					p.lastPageY = float64(e.PagePosition.Y)
					p.panelH.Set(h)
				}
			case core.GestureEnded:
				h := clampPanelH(p.panelH.Get() + float64(e.PagePosition.Y-core.Points(p.lastPageY)))
				p.lastPageY = float64(e.PagePosition.Y)
				p.panelH.Set(h)
				p.s.PopupHeight = h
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
		log.Printf("[DEBUG-c4f2] Toggle: Window 为 nil，返回")
		return
	}
	log.Printf("[DEBUG-c4f2] Toggle: Window.Visible=%v", pp.Window.Visible())
	if pp.Window.Visible() {
		pp.state.hidePanel()
		log.Printf("[DEBUG-c4f2] Toggle: 已隐藏面板")
		return
	}
	pp.state.resetForShow()
	pp.state.refresh()
	pp.showAligned()
	pp.state.selector.SetCursor(pp.state.firstItemID())
	pp.state.scrollToTop(pp.state.cx)
	log.Printf("[DEBUG-c4f2] Toggle: 面板显示完成 Window.Visible=%v", pp.Window.Visible())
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
	log.Printf("[DEBUG-c4f2] hidePanel 调用")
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
		log.Printf("[DEBUG-c4f2] hidePanel: 面板已隐藏")
	}
}
