// Package ui 的主面板窗口：显示/对齐锚点、可见性生命周期与底部拖高把手。
package ui

import (
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/updater"
)

// PopupPanel wraps the panel window and exposes Refresh/Toggle.
type PopupPanel struct {
	Window *core.Window
	state  *PopupState
}

// PasteQueueNext 序列粘贴触发键回调（app.go 全局快捷键调用）：队列非空粘贴下一条并模拟粘贴，空时唤起面板收集。
func (pp *PopupPanel) PasteQueueNext() {
	pp.state.queueNext()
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

// CloseStore 关闭数据库（退出流程末尾调用）。
func (pp *PopupPanel) CloseStore() {
	pp.state.CloseStore()
}

// Paused 返回是否暂停记录（§3 ignoreEvents）。
func (pp *PopupPanel) Paused() bool {
	return pp.state.Paused()
}

// CheckIntervalMS 返回当前剪贴板轮询间隔（毫秒），供轮询器后台调度动态读取。
func (pp *PopupPanel) CheckIntervalMS() int {
	return pp.state.CheckIntervalMS()
}

// ConsumeIgnoreNext 消费「仅忽略下一次复制」标记（§3）。
func (pp *PopupPanel) ConsumeIgnoreNext() bool {
	return pp.state.ConsumeIgnoreNext()
}

// IgnoredSource 报告来源应用是否命中忽略名单（r132 ①，供轮询器入库前过滤）。
func (pp *PopupPanel) IgnoredSource(srcID string) bool {
	return pp.state.IgnoredSource(srcID)
}

// IgnoredTypes 报告本次剪贴板原始类型名集合是否命中忽略清单（r139，提取前短路）。
func (pp *PopupPanel) IgnoredTypes(types []string) bool {
	return pp.state.IgnoredTypes(types)
}

// IgnoredContent 报告条目是否命中忽略正则（r139）。
func (pp *PopupPanel) IgnoredContent(it history.Item) bool {
	return pp.state.IgnoredContent(it)
}

// Sensitive 报告条目是否命中敏感规则并给出处置动作（能力扩展 15）。
func (pp *PopupPanel) Sensitive(it history.Item) (hit bool, drop bool) {
	return pp.state.Sensitive(it)
}

// showAligned 显示面板：能取到托盘图标边界时优先左对齐，左边空间不够才右对齐；之前回退主显示器可见区域右上角锚点。
func (pp *PopupPanel) showAligned() {
	pp.state.showAligned()
}

func (p *PopupState) showAligned() {
	// 打开前回收上一轮的图片缓存：blur 关闭平台不回传事件，Go 侧无法感知，
	// 上轮内存的回收延迟到这次打开执行
	p.image.cache.Clear()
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
	// 纵向贴边语义下留白会把卡片推开，锚点同量外移抵消；横向居中自动抵消不补（见 shadowAnchorAdjust）
	if p.panelEdgeShadow() {
		anchor = shadowAnchorAdjust(anchor, place)
	}
	if p.panel == nil {
		return // 测试环境无面板：只算对齐方向，不做显示/移动
	}
	if p.panel.Visible() {
		// MoveTo/ShowAt 的 error 在此上下文无法恢复（面板已创建，位置计算失败无替代方案），安全忽略
		_ = p.panel.MoveTo(anchor, place)
	} else {
		_ = p.panel.ShowAt(anchor, place)
	}
	// 本轮显示的渲染缓存预算恢复（与开头回收同路径保证次序）
	p.cx.SetImageCacheLimit(core.DefaultImageCacheLimit)
	// 面板原生窗口句柄：面板 scope 的 env 在窗口创建后才填 NativeWindow，故显示时取
	p.nativeWindow = capturePanelWindowHandle(p.panelScope)
	// 窗口级材质的圆角补设：nsgo 首次渲染会重建 contentView 的 backing layer，
	// 早于渲染设置的圆角会丢失（材质露直角），故显示后连续补设若干次。
	p.ensurePanelWindowShape(0)
}

// ensurePanelWindowShape 连续补设窗口圆角：nsgo 首次渲染才最终建立 contentView 的 backing layer，
// 早于该时刻设置的圆角会落在旧 layer 上被丢弃，故按帧连续补设若干次（AfterFunc(0) 为下一帧）。
func (p *PopupState) ensurePanelWindowShape(attempt int) {
	if p.nativeWindow == 0 {
		return
	}
	applyPanelWindowShape(p.nativeWindow)
	if attempt < 12 {
		p.cx.AfterFunc(0, func() { p.ensurePanelWindowShape(attempt + 1) })
	}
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

// setAlignRight 判断面板对齐方向：面板须完整落在图标所在屏幕可见区内——左对齐优先，仅一侧放得下选该侧，两侧都溢出取最坏溢出量较小的一侧。
func (p *PopupState) setAlignRight(icon core.Bounds) {
	panelW, extend := p.panelMetrics()
	// 阴影平台上整窗比卡片宽 2pad：落屏判定按整窗口径，避免阴影被屏幕边缘裁掉
	pad := 0.0
	if p.panelEdgeShadow() {
		pad = panelShadowPad
	}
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
			leftOver := screenLeft - (iconX - extend - pad)
			rightOver := (iconX - extend) + panelW + 2*pad - screenRight
			// 右对齐两侧溢出量（面板右缘 = iconX+iconW+extend）
			rLeftOver := screenLeft - (iconX + iconW + extend - panelW - 2*pad)
			rRightOver := (iconX + iconW + extend + pad) - screenRight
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

// shadowAnchorAdjust 纵向锚点补偿：FitContent 保贴附边，留白把卡片推开 pad 需沿贴附边同量外移锚点；横向面板在锚点内居中，窗口加宽对称外扩自抵消不补。
func shadowAnchorAdjust(a core.Bounds, place core.Placement) core.Bounds {
	pad := core.Points(panelShadowPad)
	if place == core.PlaceTop {
		a.Origin.Y += pad
	} else {
		a.Origin.Y -= pad
	}
	return a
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

// alignedAnchor 反推锚点使面板与图标边缘水平对齐（不居中），并按托盘所在边给出放置方向。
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

// watchShown 面板可见性哨兵：读 panel.Visible()（信号，跟踪），隐藏变显示的转变瞬间经 AfterFunc(0) 调度 onPanelShown（shownFired 去重）；托盘直显路径没有 Go 侧回调，这是统一三个打开路径的钩子。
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

// onPanelShown 面板每次显示时：重置展开状态、刷新数据、光标置顶、左对齐重摆；watchShown 是三条打开路径的统一钩子。面板已不可见时直接返回（钩子经 AfterFunc(0) 异步调度，期间用户可能已关闭面板）。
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

// resetForShow 面板每次显示时把展开状态重置为初始状态：搜索词清空、预览收起；先于 showAligned 执行（预览收起后 panelMetrics 按主列宽重摆锚点）。
func (p *PopupState) resetForShow() {
	p.search.Set("")
	p.preview.Set(false)
	// 「显示原文」仅当前预览会话：面板重开即复位（能力扩展 15）
	p.revealItemID = 0
	p.previewReveal.Set(false)
	// 重开兜底重置选择（主复位在 onPanelHidden）：Clear 不动 cursor/anchor，空 SetRange 连锚点一起清
	p.selector.SetRange(nil, nil)
	if p.hint != nil {
		p.hint.Set("")
	}
	// 主循环内取 items 快照再传参（r105 竞态修复：后台 goroutine 不读响应式 Signal）
	items := p.items.Get()
	// 复位预载取消标记（r103 H1）后启动预载：异步限流，滚动直接命中缓存不再读盘空白
	p.preloadStop.Store(false)
	go p.preloadImages(items)
}

// onPanelHidden 面板隐藏时：收起预览（防跨「关闭→再打开」保留导致闪烁）、回落内存（清空 Go 侧图片缓存、驱逐平台侧图片缓存、强制 GC）。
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
		// 关闭即重置选择状态（选中集合/cursor/anchor）：不把上次多选带入下次会话，重开首帧也无残留闪动
		p.selector.SetRange(nil, nil)
	}
	p.hideCleanup()
}

// hideCleanup 面板隐藏后的内存回收：置预载取消标记（r103 H1 防存活预载循环重填）→ 清空 Go 侧图片缓存 → 驱逐平台侧缓存 → 强制 GC。
func (p *PopupState) hideCleanup() {
	p.preloadStop.Store(true)
	// 复位右键高亮行（受控菜单随之卸载）：仅面板确不可见时——钩子异步调度，「关闭→立刻重开→右键」后到时不清新菜单
	if p.panel == nil || !p.panel.Visible() {
		p.clearMenuRow()
	}
	p.image.bumpGen++
	p.image.pendingBump = 0
	if p.image.bumpTimer != nil {
		p.image.bumpTimer.Stop()
		p.image.bumpTimer = nil
	}
	p.image.cache.Clear()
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

// buildResizeHandle 拖动把手（36×4pt 圆角条 + 12pt 热区），位置由 buildContent 按展开方向放到拉伸边。GestureBegan 记方向/高度/参照起点快照，GestureChanged 实时钳制后 Set，GestureEnded 存盘。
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
				p.drag.placeTop = p.expandTop != nil && p.expandTop.Get()
				p.drag.startH = p.panelH.Get()
				p.drag.startPage = p.dragY(e)
				// 重置节流：新会话首个 Changed 立即生效
				p.drag.throttle.last = time.Time{}
			case core.GestureChanged:
				// 目标高度 = 起始高度 + 参照增量（见 dragDeltaY），节流放行才 Set，间隔内的中间值由下次放行或 Ended 补上
				if p.drag.throttle.fire(time.Now()) {
					p.panelH.Set(p.targetH(e))
				}
			case core.GestureEnded:
				p.panelH.Set(p.targetH(e))
				p.s.PopupHeight = p.panelH.Get()
				if err := settings.Save(p.s); err != nil {
					log.Printf("保存面板高度失败: %v", err)
				}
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
func (p *PopupState) dragY(e core.PanEvent) float64 {
	y := float64(e.PagePosition.Y)
	if p.drag.placeTop {
		return y - (p.panelH.Get() - p.drag.startH)
	}
	return y
}

// dragDeltaY 本次事件相对手势起点的目标高度增量：PlaceBottom 下拖为正→变高；PlaceTop 上拖为正→变高。
func (p *PopupState) dragDeltaY(e core.PanEvent) float64 {
	if p.drag.placeTop {
		return p.drag.startPage - p.dragY(e)
	}
	return p.dragY(e) - p.drag.startPage
}

// targetH 本次事件的目标高度：起点高度 + 增量，钳制到面板高度上下限。
func (p *PopupState) targetH(e core.PanEvent) float64 {
	return clampPanelH(p.drag.startH + p.dragDeltaY(e))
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

// openPanel 统一打开路径：递增批量复制定时器代次使旧定时器失效后对齐显示；刷新/重置由 watchShown 统一执行。
func (p *PopupState) openPanel() {
	p.batchHideGen++
	p.showAligned()
}

// Toggle 切换弹窗显隐（规范 §11 toggle 模式）。显示路径统一由 watchShown → onPanelShown 执行刷新/重摆，避免双重执行。
func (pp *PopupPanel) Toggle() {
	if pp.Window == nil {
		return
	}
	if pp.Window.Visible() {
		pp.state.hidePanel()
		return
	}
	pp.state.openPanel()
}

// OnHotKey 全局快捷键 ⇧⌘C 回调（规范 §11 状态机）：弹窗关闭时按下 → 打开（opening）；打开且修饰键仍按住 → 循环下移（cycle）；打开但修饰键已松开 → 关闭（toggle）。
func (pp *PopupPanel) OnHotKey() {
	pp.state.onHotKey()
}

// onHotKey 热键处理主体：状态机逻辑与注册回调共用（注册失败提示时也经此重注册绑定）。
func (p *PopupState) onHotKey() {
	if p.panel == nil {
		return
	}
	if !p.panel.Visible() {
		// opening：打开弹窗
		p.openPanel()
		// 检测修饰键是否仍按住：若是则进入 cycle 状态
		p.startCycleWatch()
		return
	}
	// 弹窗已打开
	if p.cycleActive {
		// cycle：下移高亮
		p.cycleNext()
	} else {
		// toggle：关闭弹窗
		p.hidePanel()
	}
}

// RegisterHotkeys 注册全局热键（主热键 + 序列粘贴热键）：重建注册作用域实现运行时重注册，失败状态同步托盘/关于页。
func (pp *PopupPanel) RegisterHotkeys(cx *core.Scope) {
	pp.state.registerHotkeys(cx)
}

// registerHotkeys 释放旧热键作用域并按当前设置重新注册。
func (p *PopupState) registerHotkeys(cx *core.Scope) {
	if p.hotkeyScope != nil {
		p.hotkeyScope.Dispose()
	}
	p.hotkeyScope = cx.Child()
	p.hotkeyErrs = map[string]string{}
	p.watchHotKey(p.hotkeyScope, p.s.Hotkey(), "全局热键", p.onHotKey)
	if p.s.PasteQueue {
		p.watchHotKey(p.hotkeyScope, p.s.PasteQueueHotkey, "序列粘贴热键", func() { p.queueNext() })
	}
	p.refreshHotkeyWarn()
}

// watchHotKey 注册单个热键并跟踪状态，失败时记录原因并刷新提示。
func (p *PopupState) watchHotKey(cx *core.Scope, key, label string, fn func()) {
	if key == "" {
		return
	}
	hk := desktop.RegisterHotKey(cx, key, fn)
	cx.Effect(func() {
		st := hk.State()
		if st == core.HotKeyPending || st == core.HotKeyRegistered {
			return
		}
		msg := fmt.Sprintf("%s %s 注册失败（%s）", label, key, st)
		log.Printf("%s", msg)
		p.hotkeyErrs[key] = msg
		p.refreshHotkeyWarn()
	})
}

// hotkeyWarning 拼接当前所有热键注册失败说明（空串表示正常）。
func (p *PopupState) hotkeyWarning() string {
	keys := []string{p.s.Hotkey()}
	if p.s.PasteQueue {
		keys = append(keys, p.s.PasteQueueHotkey)
	}
	var out []string
	for _, k := range keys {
		if m := p.hotkeyErrs[k]; m != "" {
			out = append(out, m)
		}
	}
	return strings.Join(out, "；")
}

// refreshHotkeyWarn 同步热键失败提示到关于页信号与托盘 Tooltip。
func (p *PopupState) refreshHotkeyWarn() {
	if p.hotkeyWarn != nil {
		p.hotkeyWarn.Set(p.hotkeyWarning())
	}
	p.refreshTrayTooltip()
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
		p.hideCleanup()
	}
}
