// Package ui builds the clipboard history popup: a translucent panel with a
// search field, a scrollable history list with selection, and a footer.
// UI 规范参考 Maccy UI 交互文档（docs/Maccy_UI交互文档.md）。
package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/filepreview"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/paste"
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
	items   *core.Signal[[]history.Item]
	search  *core.Signal[string]
	preview *core.Signal[bool] // 左侧预览面板开关（用户要求）

	// iconReady 应用图标扫描表就绪信号：表异步构建（秒级），就绪后触发
	// 行重渲染补画来源图标（sourceIcon 跟踪读取该信号）
	iconReady *core.Signal[bool]

	// thumbBump 文件缩略图就绪信号（bump 计数）：ThumbAsync 后台生成
	// 完成后 +1，触发行/预览重渲染补画缩略图（渲染路径只读缓存不等待）
	thumbBump *core.Signal[int]

	// 设置变更信号：保存设置后 Set 触发，UI 响应式更新
	settingsSig *core.Signal[settings.Settings]

	// cycle 模式状态（规范 §11）
	cycleActive bool      // 弹窗已打开且修饰键仍按住
	cycleMods   modifiers // 进入 cycle 时的修饰键状态

	// 预览自动展开定时器（规范 §7）：光标停留超过延迟后展开预览
	previewTimer func() bool

	// 条目编辑器状态（规范 §8）：非 nil 时编辑器 Dialog 打开
	editor *editorState

	// 暂停状态（规范 §3）：ignoreEvents 开启时图标呈禁用态
	paused     *core.Signal[bool] // 暂停记录（⌥单击语义）
	ignoreNext *core.Signal[bool] // 仅忽略下一次复制（⌥⇧单击语义）

	// 托盘图标：面板左对齐其下方（用户要求）
	tray *desktop.Tray
}

// reloadSettings 重新加载设置文件并更新 UI 状态（设置保存后即时生效）。
func (p *PopupState) reloadSettings() {
	p.s = settings.Load()
	p.settingsSig.Set(p.s)
	p.refresh()
}

// PopupPanel wraps the panel window and exposes Refresh/Toggle.
type PopupPanel struct {
	Window *core.Window
	state  *PopupState
}

// SetTray 记录托盘图标，供显示面板时左对齐。
func (pp *PopupPanel) SetTray(tray *desktop.Tray) {
	pp.state.tray = tray
}

// Paused 返回是否暂停记录（§3 ignoreEvents）。
func (pp *PopupPanel) Paused() bool {
	return pp.state.Paused()
}

// ConsumeIgnoreNext 消费「仅忽略下一次复制」标记（§3）。
func (pp *PopupPanel) ConsumeIgnoreNext() bool {
	return pp.state.ConsumeIgnoreNext()
}

// showAligned 显示面板：能取到托盘图标边界时**左对齐**其下方（面板左缘
// 对齐图标左缘，用户要求）；托盘边界（ClickBounds）只在首次原生点击托盘
// 后可用（core/window.go），之前回退到主显示器可见区域右上角的锚点。
func (pp *PopupPanel) showAligned() {
	pp.state.showAligned()
}

func (p *PopupState) showAligned() {
	if p.tray != nil {
		if b, ok := p.tray.ClickBounds(); ok {
			panelW, extend := p.panelMetrics()
			_ = p.panel.ShowAt(leftAlignedAnchor(b, panelW, extend), core.PlaceBottom)
			return
		}
	}
	_ = p.panel.ShowAt(fallbackAnchorBounds(p.cx.Env().Displays()), core.PlaceBottom)
}

// panelMetrics 面板当前实际宽度与预览左扩偏移：预览关 = 主列宽（面板左缘
// 对齐图标左缘）；预览开 = 主列宽 + 预览列宽，预览列在主列左侧向左扩展
// （用户要求：主界面不动）。
func (p *PopupState) panelMetrics() (panelW, leftExtend float64) {
	if p.preview.Get() {
		return float64(p.s.PopupWidth) + previewWidthPt, previewWidthPt
	}
	return float64(p.s.PopupWidth), 0
}

// togglePreview 切换预览面板并按切换后的宽度重摆锚点：窗口适配新尺寸
// （refit）由平台按 ShowAt 记忆的锚点重摆（driver/services.go「keeping
// the edge it is placed by」），须先更新锚点，预览列才会向左扩展而主列不动。
func (p *PopupState) togglePreview() {
	p.preview.Set(!p.preview.Get())
	p.showAligned()
}

// leftAlignedAnchor 反推 PlaceBottom 锚点：预览关时面板左缘对齐图标左缘；
// 预览开时面板整体比主列宽 leftExtend（预览列在主列左侧），面板左缘需再
// 左移 leftExtend，使主列左缘保持与图标左缘重合。
// 平台公式 panel.X = anchor.X + (anchor.W - panelW)/2（沿边居中，
// nsgo internal/driver/geometry.go），令 panel.X = icon.X - leftExtend
// 反解得：anchor.X = icon.X - leftExtend + (panelW - iconW)/2。
func leftAlignedAnchor(icon core.Bounds, panelW, leftExtend float64) core.Bounds {
	a := icon
	a.Origin.X = icon.Origin.X - core.Points(leftExtend) + core.Points((panelW-float64(icon.Size.Width))/2)
	return a
}

// watchShown 面板可见性哨兵：读 panel.Visible()（信号，跟踪），面板显示
// 瞬间经 AfterFunc(0) 调度 onPanelShown。托盘 Panel 直显路径没有 Go 侧
// 回调（TrayOptions.Panel 由平台托管开合），这是统一三个打开路径的钩子。
func (p *PopupState) watchShown() core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if p.panel != nil && p.panel.Visible() {
			cx.AfterFunc(0, p.onPanelShown)
		}
		return core.View{Style: core.Style{Width: core.Pt(0), Height: core.Pt(0)}}
	})
}

// onPanelShown 面板每次显示时：刷新数据、光标置顶（首次打开显示最近一次
// 复制的数据）、左对齐重摆（覆盖平台默认的沿图标居中）。
// Toggle/OnHotKey 路径已有同样逻辑，此处幂等重复执行无害。
func (p *PopupState) onPanelShown() {
	p.refresh()
	p.selector.SetCursor(p.firstItemID())
	p.showAligned()
}

// fallbackAnchorBounds 返回主显示器可见区域右上角的 1×1 锚点矩形。
// 菜单栏托盘图标通常位于主屏右上角；面板沿锚点下方展开（PlaceBottom），
// 平台会自动把面板 clamp 进可见区域。无显示器信息时返回零值。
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

// Toggle 切换弹窗显隐（规范 §11 toggle 模式）。
// 每次显示时重新从数据库加载最新数据。
func (pp *PopupPanel) Toggle() {
	if pp.Window == nil {
		return
	}
	if pp.Window.Visible() {
		pp.state.hidePanel()
		return
	}
	pp.state.refresh()
	pp.showAligned()
	pp.state.selector.SetCursor(pp.state.firstItemID())
}

// OnHotKey 是全局快捷键 ⇧⌘C 的回调（规范 §11 状态机）。
// 弹窗关闭时按下 → 打开（opening）；
// 弹窗打开且修饰键仍按住 → 循环下移（cycle）；
// 弹窗打开但修饰键已松开 → 关闭（toggle）。
func (pp *PopupPanel) OnHotKey() {
	st := pp.state
	if pp.Window == nil {
		return
	}
	if !pp.Window.Visible() {
		// opening：打开弹窗
		st.refresh()
		pp.showAligned()
		st.selector.SetCursor(st.firstItemID())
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

// firstItemID 返回列表第一条的 ID（无条目返回 nil）。
func (p *PopupState) firstItemID() any {
	items := p.items.Get()
	if len(items) == 0 {
		return nil
	}
	return items[0].ID
}

// startCycleWatch 检测修饰键松开：松开后自动确认选中（规范 §11）。
// 用短间隔轮询 KeyHeld，直到修饰键全部松开或弹窗关闭。
func (p *PopupState) startCycleWatch() {
	p.cycleActive = true
	p.cycleMods = p.heldModifiers()
	if !p.cycleMods.alt && !p.cycleMods.shift {
		// 无修饰键：直接退出 cycle 监测
		p.cycleActive = false
		return
	}
	p.watchCycle()
}

// watchCycle 轮询修饰键状态，松开后确认选中。
func (p *PopupState) watchCycle() {
	if !p.cycleActive {
		return
	}
	if p.panel == nil || !p.panel.Visible() {
		p.cycleActive = false
		return
	}
	// 检查修饰键是否仍按住
	if !p.cycleMods.stillHeld(p.cx) {
		// 修饰键已松开：确认选中
		p.cycleActive = false
		p.cx.AfterFunc(0, func() { p.activateWith(p.cx, p.cycleMods) })
		return
	}
	// 继续轮询
	p.cx.AfterFunc(50*time.Millisecond, p.watchCycle)
}

// schedulePreviewAuto 光标变化后启动自动展开预览定时器（规范 §7）。
// 开启「Open Preview automatically」时，高亮停留超过延迟即展开预览。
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

// moveCursor 相对移动高亮（规范 §12.3），delta 为行数。
func (p *PopupState) moveCursor(delta int) {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	idx := p.cursorIndex()
	if idx < 0 {
		idx = 0
	}
	next := idx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(items) {
		next = len(items) - 1
	}
	p.selector.SetCursor(items[next].ID)
	p.schedulePreviewAuto()
}

// moveCursorToStart 高亮第一条（规范 §12.3）。
func (p *PopupState) moveCursorToStart() {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	p.selector.SetCursor(items[0].ID)
	p.schedulePreviewAuto()
}

// moveCursorToEnd 高亮最后一条（规范 §12.3）。
func (p *PopupState) moveCursorToEnd() {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	p.selector.SetCursor(items[len(items)-1].ID)
	p.schedulePreviewAuto()
}

// cursorIndex 返回当前高亮在列表中的下标，无高亮返回 -1。
func (p *PopupState) cursorIndex() int {
	items := p.items.Get()
	cursorKey := p.selector.Cursor()
	for i := range items {
		if items[i].ID == cursorKey {
			return i
		}
	}
	return -1
}

// deleteSearchLastChar 删除搜索词最后一个字符（⌃H，规范 §12.5）。
func (p *PopupState) deleteSearchLastChar() {
	q := p.search.Get()
	if q == "" {
		return
	}
	runes := []rune(q)
	p.search.Set(string(runes[:len(runes)-1]))
}

// deleteSearchLastWord 删除搜索词最后一个单词（⌃W，规范 §12.5）。
// 保留结尾空格习惯（兼容 shell 习惯）：先删尾部空格，再删到上一个空格。
func (p *PopupState) deleteSearchLastWord() {
	q := p.search.Get()
	if q == "" {
		return
	}
	runes := []rune(q)
	// 先删尾部空格
	i := len(runes)
	for i > 0 && runes[i-1] == ' ' {
		i--
	}
	// 再删到上一个空格（不含）
	for i > 0 && runes[i-1] != ' ' {
		i--
	}
	p.search.Set(string(runes[:i]))
}

// cycleNext 循环下移高亮（规范 §11）。
func (p *PopupState) cycleNext() {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	cursorKey := p.selector.Cursor()
	// 找到当前索引
	idx := 0
	for i := range items {
		if items[i].ID == cursorKey {
			idx = i
			break
		}
	}
	// 下移一条，到底循环回第一条
	next := (idx + 1) % len(items)
	p.selector.SetCursor(items[next].ID)
	p.schedulePreviewAuto()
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
	state.preview = core.NewSignal(cx, false)
	state.settingsSig = core.NewSignal(cx, s)
	// 暂停状态信号（规范 §3）
	state.paused = core.NewSignal(cx, s.IgnoreEvents)
	state.ignoreNext = core.NewSignal(cx, s.IgnoreOnlyNextEvent)
	// 图标表就绪信号 + 回调注册：回调可能在任意 goroutine 触发（后台扫描
	// goroutine），必须经 cx.Post 回主循环再 Set（Set 仅限主循环调用）
	state.iconReady = core.NewSignal(cx, false)
	appicon.SetReadyCallback(func() {
		cx.Post(func() { state.iconReady.Set(true) })
	})
	// 缩略图就绪 bump 信号（ThumbAsync 回调经 cx.Post 回主循环递增）
	state.thumbBump = core.NewSignal(cx, 0)

	content := func(cx *core.Scope) core.Node {
		return state.buildContent(cx)
	}

	// Width 是 FitContent 的尺寸上限（core/tree.go fitted 把面板钳到 fit）：
	// 预览开时内容宽 = 主列 + 预览列，上限必须抬到两者之和，否则预览开
	// 被钳回主列宽、挤压主界面。实际宽度仍由内容 MaxWidth 决定
	// （预览关 = PopupWidth，预览开 = PopupWidth + previewWidthPt）。
	panel := desktop.OpenPanel(cx, desktop.PanelOptions{
		Width:       core.Points(s.PopupWidth + previewWidthPt),
		Height:      core.Points(s.PopupHeight),
		FitContent:  true,
		Transparent: true,
		HideOnBlur:  true,
		// 不设窗口级材质：磨砂由内容根视图按圆角提供（窗口级材质是全矩形，
		// 会磨砂到卡片圆角之外）
	}, content)

	panel.Hide()
	state.panel = panel
	state.bindKeys()
	return &PopupPanel{Window: panel, state: state}
}

// bindKeys 注册弹窗内快捷键（规范 §10/§12）。
// enter / backspace 是编辑键，必须 KeyAlways 才能在 Input 聚焦时触发；
// ⌘1-9 等带修饰键的组合用 KeyAuto 即可。
func (p *PopupState) bindKeys() {
	cx := p.cx
	// ⏎ / ⌅：以当前修饰键选中（§10）
	cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, func() { p.activateSelected(cx) })
	cx.OnKeyWith("alt+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		p.activateWith(cx, modifiers{alt: true})
	})
	cx.OnKeyWith("alt+shift+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		p.activateWith(cx, modifiers{alt: true, shift: true})
	})

	// ⌥⌫：删除高亮条目（§12.2）
	cx.OnKeyWith("alt+backspace", core.KeyOptions{When: core.KeyAlways}, func() { p.deleteSelected() })
	// ⌥P：置顶 / 取消置顶（§12.2）
	cx.OnKeyWith("alt+p", core.KeyOptions{When: core.KeyAlways}, func() { p.togglePinSelected() })

	// ⌘1-9：选中第 n 条（§12.4）
	for i := 1; i <= 9; i++ {
		n := i
		cx.OnKeyWith(fmt.Sprintf("mod+%d", n), core.KeyOptions{}, func() { p.activateIndex(cx, n-1) })
	}

	// ⌘A–⌘Z：选中对应置顶条目（自定义键，§12.4 / §6.2）。
	// 回调按当前列表查找 PinKey 匹配的置顶条目。
	for c := 'a'; c <= 'z'; c++ {
		key := string(c)
		cx.OnKeyWith("mod+"+key, core.KeyOptions{}, func() { p.activatePinKey(cx, key) })
	}

	// 列表导航（§12.3）：搜索框始终聚焦，故用 KeyAlways。
	// ↓ / ⌃N / ⌃J：高亮下一条
	cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	cx.OnKeyWith("ctrl+n", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	cx.OnKeyWith("ctrl+j", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	// ↑ / ⌃P：高亮上一条
	cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-1) })
	cx.OnKeyWith("ctrl+p", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-1) })
	// ⌘↓ / ⌥↓ / Page Down：高亮最后一条
	cx.OnKeyWith("mod+down", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToEnd() })
	cx.OnKeyWith("alt+down", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToEnd() })
	cx.OnKeyWith("pagedown", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(10) })
	// ⌘↑ / ⌥↑ / Page Up：高亮第一条
	cx.OnKeyWith("mod+up", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToStart() })
	cx.OnKeyWith("alt+up", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToStart() })
	cx.OnKeyWith("pageup", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-10) })
	// Home / End：第一条 / 最后一条
	cx.OnKeyWith("home", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToStart() })
	cx.OnKeyWith("end", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToEnd() })

	// ⌃Space：切换预览侧栏（§12.2 / §7）
	cx.OnKeyWith("ctrl+space", core.KeyOptions{When: core.KeyAlways}, func() {
		p.togglePreview()
	})

	// 搜索编辑（§12.5）：Input 聚焦时生效，必须 KeyAlways。
	// ⌃U：清空搜索词
	cx.OnKeyWith("ctrl+u", core.KeyOptions{When: core.KeyAlways}, func() { p.search.Set("") })
	// ⌃H：删除搜索词最后一个字符
	cx.OnKeyWith("ctrl+h", core.KeyOptions{When: core.KeyAlways}, func() { p.deleteSearchLastChar() })
	// ⌃W：删除搜索词最后一个单词
	cx.OnKeyWith("ctrl+w", core.KeyOptions{When: core.KeyAlways}, func() { p.deleteSearchLastWord() })

	// Esc：关闭弹窗（§12.3）
	cx.OnKeyWith("escape", core.KeyOptions{}, func() { p.hidePanel() })

	// ⌘,：打开偏好设置（§12.4）
	cx.OnKeyWith("mod+,", core.KeyOptions{}, func() { p.openPreferences() })
	// ⌘Q：退出应用（§12.4）
	cx.OnKeyWith("mod+q", core.KeyOptions{}, func() { desktop.RequestQuit(cx) })
	// ⌘⌥⌫：清除未置顶条目（§12.4）
	cx.OnKeyWith("mod+alt+backspace", core.KeyOptions{When: core.KeyAlways}, func() { p.clearUnpinned() })
	// ⌘⌥⇧⌫：清除全部条目（§12.4）
	cx.OnKeyWith("mod+alt+shift+backspace", core.KeyOptions{When: core.KeyAlways}, func() { p.clearAll() })
}

// hidePanel 关闭弹窗并清空搜索词。
func (p *PopupState) hidePanel() {
	p.search.Set("")
	if p.previewTimer != nil {
		p.previewTimer()
		p.previewTimer = nil
	}
	if p.panel != nil {
		p.panel.Hide()
	}
}

// activateIndex 选中并激活第 index 条（⌘n 语义）。
func (p *PopupState) activateIndex(cx *core.Scope, index int) {
	items := p.items.Get()
	if index < 0 || index >= len(items) {
		return
	}
	p.selector.SetCursor(items[index].ID)
	p.activateSelected(cx)
}

// activatePinKey 选中并激活 PinKey 匹配的置顶条目（⌘A–⌘Z 语义，§12.4）。
func (p *PopupState) activatePinKey(cx *core.Scope, key string) {
	items := p.items.Get()
	want := strings.ToUpper(key)
	for i := range items {
		if items[i].Pinned && items[i].PinKey == want {
			p.selector.SetCursor(items[i].ID)
			p.activateSelected(cx)
			return
		}
	}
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
//
// Bug4 修复：窗口内容只挂载一次（Func.Render 直接调用），本函数若直接执行
// body，preview 信号变化不会触发重建。外层 Dynamic 只跟踪 preview 布局开关；
// 预览列单独包内层 Dynamic —— 其 body 直接读 filtered/光标信号，
// 若混入外层跟踪会导致搜索输入/复制时整体重建（搜索框失焦）。
func (p *PopupState) buildContent(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		filtered := core.NewMemoFunc(cx, func() []history.Item {
			q := p.search.Get()
			all := p.items.Get()
			if q == "" {
				return all
			}
			return clipboard.FilterItems(all, q, p.s.SearchMode)
		}, nil)

		// 主列：Header（搜索区）→ 历史列表 → Footer（页脚）
		mainChildren := []core.Node{
			p.buildHeader(cx),
			p.buildList(cx, filtered),
			p.buildFooter(cx),
			// 可见性哨兵（零尺寸，不占布局）：面板每次显示时刷新数据、
			// 光标置顶并左对齐重摆——覆盖托盘 Panel 直显这条无 Go 回调的路径
			p.watchShown(),
		}

		// 预览面板（用户要求，参考图2）：点击展开按钮在主界面左侧展开，
		// 整体宽度 = 列表列宽 + 预览列宽
		// 主界面宽 350（用户要求）；预览开时整体 = 主列 + 预览列
		maxWidth := 350.0
		direction := core.Column
		rootChildren := mainChildren
		if p.preview.Get() {
			maxWidth += previewWidthPt
			direction = core.Row
			rootChildren = []core.Node{
				p.buildPreviewCol(cx, filtered), // 左：预览列（内层 Dynamic）
				core.View{ // 右：主列
					Style:    core.Style{Direction: core.Column, FlexGrow: 1},
					Children: mainChildren,
				},
			}
		}

		// IOS.BackdropMaterial：macOS 透明面板中按圆角磨砂显示背后的桌面
		// （官方文档标准写法，BackdropThin ≈ popover 材质）；
		// BackdropFilters 是其他平台的按半径模糊回退。
		// 注意不用 GlassEffect（Liquid Glass）：macOS 26+ 上它会替代背景模糊，
		// 透明度高、透出壁纸，不是参考图的磨砂观感。
		return core.View{
			IOS: core.IOSViewProps{BackdropMaterial: core.BackdropThin},
			Style: core.Style{
				Direction:    direction,
				FlexGrow:     1,
				CornerRadius: 12,
				Overflow:     core.Hidden,
				MinWidth:     core.Pt(320),
				MaxWidth:     core.Pt(core.Points(maxWidth)),
				MaxHeight:    core.Pt(800),
				Background:   p.panelTint(), // 衬底压住透出的背景
				BackdropFilters: []core.Filter{
					core.Blur(30),
					core.Saturate(1.2),
				},
			},
			Children: rootChildren,
		}
	})
}

// buildPreviewCol 预览列（内层 Dynamic）：预览内容随选中条目/数据变化刷新。
// 单独隔离使 filtered 依赖不进入外层布局 Dynamic 的跟踪范围。
func (p *PopupState) buildPreviewCol(cx *core.Scope, filtered *core.Memo[[]history.Item]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return p.buildPreview(cx, filtered)
	})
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
			Height:   core.Pt(26),
			FontSize: 14,
			Color:    p.textPrimary(),
		},
	})

	// 右侧预览开关按钮（用户要求：点击在主界面左侧展开预览面板）
	children = append(children, base.Button{
		TestID:   "previewToggle",
		Selected: func() bool { return p.preview.Get() },
		OnPress:  func(core.PressEvent) { p.togglePreview() },
		Children: []core.Node{core.Icon{
			SVG:   lucide.PanelLeft(),
			Label: "预览",
			Style: core.Style{FontSize: 14, Color: p.textSecondary()},
		}},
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
			// cell 只在创建时执行一次 Row（core/list.go newCell 的 t.within
			// 无 renderEffect），位置复用/数据变化后内容会停留旧值 →
			// 用 Dynamic 跟踪 filtered 与 row.Index()，复用和数据刷新时重建行内容
			return core.Dynamic(func(cx *core.Scope) core.Node {
				items := filtered.Get()
				idx := row.Index()
				if idx >= len(items) {
					return core.View{}
				}
				it := items[idx]
				// 置顶区与普通区分隔线（规范 §6.2）：当前条目是置顶且为置顶区第一条时，
				// 行顶画一条分隔线。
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

	if badge, ok := p.rowBadge(it, index, badgeColor, p.heldModifiers()); ok {
		children = append(children, *badge)
	}

	row := p.rowView(children, p.hoverFollow(it))
	row.TestID = "row-" + strconv.Itoa(index) // 测试定位：悬停跟随
	return row
}

// buildFileRow 创建文件条目行：
// [来源图标] [Quick Look 缩略图或类型图标] 文件名 ⌥N
func (p *PopupState) buildFileRow(it history.Item, index int) core.Node {
	isSelected := p.selector.Cursor() == it.ID
	textColor, badgeColor := p.rowColors(isSelected)

	// 显示省略式完整路径（用户要求）：如 file:///Users/t.../swallowpaste.app
	title := fileURLPreview(it.FilePath)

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
	if badge, ok := p.rowBadge(it, index, badgeColor, p.heldModifiers()); ok {
		children = append(children, *badge)
	}

	row := p.rowView(children, p.hoverFollow(it))
	row.TestID = "row-" + strconv.Itoa(index) // 测试定位：悬停跟随
	return row
}

// rowColors 返回行的文字与徽章颜色：选中时白色文字、半透明白徽章。
func (p *PopupState) rowColors(selected bool) (text, badge core.Color) {
	if selected {
		return accentText, core.RGBA(0xffffff, 0.7)
	}
	return p.textPrimary(), p.textBadge()
}

// rowBadge 返回快捷键徽章节点（§10 说明 / §6.2）：
// 置顶条目有自定义键时显示 ⌘X（X 为 PinKey）；否则显示序号 ⌘n / ⌥n / ⌥⇧n。
// 非置顶条目超出 9 条返回 false。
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
		return nil, false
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

// rowView 标准行容器：高 26pt、水平排列、内边距 8 与间距 6。
// onEnter 行悬停回调（可为 nil）：预览跟随悬停行。
func (p *PopupState) rowView(children []core.Node, onEnter func(core.MouseEvent)) core.View {
	return core.View{
		OnMouseEnter: onEnter,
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

// hoverFollow 返回行悬停回调：悬停即把高亮移到该行，预览面板随之显示
// 对应内容（Maccy 交互语义：悬停 = 高亮，高亮 = 预览）。事件回调运行在
// 图形循环内，可直接改信号（同 OnPress/按键回调的既有模式）。
func (p *PopupState) hoverFollow(it history.Item) func(core.MouseEvent) {
	return func(core.MouseEvent) {
		// 同值跳过：SetCursor 无条件 bump version（base/selection.go，同值
		// 也通知），静止悬停重复 mouseEntered 会全列表重渲染（内容闪动）
		if p.selector.Cursor() == it.ID {
			return
		}
		p.selector.SetCursor(it.ID)
	}
}

// requestThumb 后台生成文件缩略图；完成后递增 thumbBump 触发重渲染补画。
// 渲染路径调用安全：ThumbAsync 未命中只发起后台生成，不阻塞。回调在后台
// goroutine，经 cx.Post 切回主循环再 Set（Set 仅限主循环）。生成失败
// （data 为 nil）不 bump：保持占位图标，避免「失败→重渲染→再生成」循环。
func (p *PopupState) requestThumb(path string) {
	filepreview.ThumbAsync(path, func(data []byte) {
		if data == nil {
			return
		}
		p.cx.Post(func() { p.thumbBump.Set(p.thumbBump.Get() + 1) })
	})
}

// filePreviewNode 返回文件条目的行首预览节点：缓存命中显示 Quick Look
// 缩略图；未命中后台生成，先回退到按扩展名选择的 lucide 类型图标占位。
func (p *PopupState) filePreviewNode(it history.Item, selected bool) core.Node {
	p.thumbBump.Get() // 跟踪：缩略图就绪时触发本行重渲染补画
	if data := filepreview.ThumbCached(it.FilePath); len(data) > 0 {
		return core.Image{
			Source: core.ImageSource{Data: data},
			Style: core.Style{
				Width:        core.Pt(16),
				Height:       core.Pt(16),
				CornerRadius: 2,
			},
		}
	}
	p.requestThumb(it.FilePath) // 未命中：发起后台生成（不阻塞渲染）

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
	p.iconReady.Get() // 跟踪读取：表就绪时触发行重渲染，补画此前缺图的行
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

	// 显式计算宽高：nsgo 的 Image 未声明尺寸时为 0x0，仅设单边不渲染
	dw, dh := imageDisplaySize(it.ImageW, it.ImageH, p.s.ImageHeight, imageMaxWidthPt)
	children := []core.Node{
		core.Image{
			Source:     core.ImageSource{Data: it.ImageData},
			ResizeMode: core.Contain,
			Style:      core.Style{Width: core.Pt(core.Points(dw)), Height: core.Pt(core.Points(dh))},
		},
		core.View{Style: core.Style{FlexGrow: 1}},
	}
	// 行首来源应用图标（参考截图）
	if icon := p.sourceIcon(it); icon != nil {
		children = append([]core.Node{*icon}, children...)
	}
	if badge, ok := p.rowBadge(it, index, badgeColor, p.heldModifiers()); ok {
		children = append(children, *badge)
	}

	return core.View{
		TestID:       "row-" + strconv.Itoa(index), // 测试定位：悬停跟随
		OnMouseEnter: p.hoverFollow(it),
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(4, 8),
			Gap:        4,
		},
		Children: children,
	}
}

// 图片行显示尺寸上限：高按设置值，宽约占面板宽度六成
const imageMaxWidthPt = 200

// imageDisplaySize 计算图片的显示尺寸：按 ImageW/ImageH 等比缩放适配
// maxH×maxW 区域；不放大小图（避免模糊）；尺寸异常时回退为 maxH 正方形。
func imageDisplaySize(w, h int, maxH, maxW float64) (float64, float64) {
	if w <= 0 || h <= 0 {
		return maxH, maxH
	}
	scale := min(maxH/float64(h), maxW/float64(w), 1)
	return float64(w) * scale, float64(h) * scale
}

// 文件条目 URL 显示的中段省略参数：整串超过上限时，
// 头部保留到用户目录前缀，尾部保留文件名（参考 Maccy 图）。
const (
	fileURLMaxRunes = 48
	fileURLHead     = 22
	fileURLTail     = 20
)

// fileURLPreview 返回文件条目的显示文本：file:// 全路径，
// 过长时头尾保留、中段以 ... 省略，如 file:///Users/thking/c.../swallowpaste.app。
func fileURLPreview(path string) string {
	if path == "" {
		return ""
	}
	full := "file://" + path
	runes := []rune(full)
	if len(runes) <= fileURLMaxRunes {
		return full
	}
	return string(runes[:fileURLHead]) + "..." + string(runes[len(runes)-fileURLTail:])
}

// ─── 预览面板（用户要求，参考图2）───

// previewWidthPt 预览面板列宽。
const previewWidthPt = 300

// selectedItem 返回当前高亮条目：优先在过滤列表中找光标，回退第一条。
func (p *PopupState) selectedItem(filtered []history.Item) *history.Item {
	cursor := p.selector.Cursor()
	for i := range filtered {
		if filtered[i].ID == cursor {
			return &filtered[i]
		}
	}
	if len(filtered) > 0 {
		return &filtered[0]
	}
	all := p.items.Get()
	if len(all) > 0 {
		return &all[0]
	}
	return nil
}

// buildPreview 创建主界面左侧的预览面板：
// 上（摘要，固定）→ 中（内容主体，自适应滚动）→ 下（元数据，固定）。
func (p *PopupState) buildPreview(cx *core.Scope, filtered *core.Memo[[]history.Item]) core.Node {
	it := p.selectedItem(filtered.Get())
	if it == nil {
		return core.View{Style: core.Style{Width: core.Pt(previewWidthPt)}}
	}

	// 摘要与列表行一致：文件用省略式 URL，图片用尺寸，文本用预览文本
	title := it.Preview
	switch {
	case it.Kind == history.KindFile:
		title = fileURLPreview(it.FilePath)
	case it.Kind == history.KindImage:
		title = fmt.Sprintf("图片 %dx%d", it.ImageW, it.ImageH)
	}

	return core.View{
		TestID: "previewPanel",
		Style: core.Style{
			Direction: core.Column,
			Width:     core.Pt(previewWidthPt),
			Padding:   core.Symmetric(10, 10),
			Gap:       8,
		},
		Children: []core.Node{
			// 上：摘要 + 工具栏（固定）
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					core.Text{
						Content:  title,
						MaxLines: 1,
						Style: core.Style{
							FontSize:   13,
							FontWeight: core.FontWeightSemibold,
							Color:      p.textPrimary(),
							FlexGrow:   1,
						},
					},
					// 编辑按钮（规范 §7.2 工具栏 pencil.and.list.clipboard）
					base.Button{
						Label: "编辑",
						OnPress: func(core.PressEvent) {
							p.openEditor(it)
						},
						Style: core.Style{
							FontSize: 12, Color: p.textSecondary(),
						},
						Children: []core.Node{core.Icon{
							SVG:   lucide.Pencil(),
							Label: "编辑",
							Style: core.Style{FontSize: 14, Color: p.textSecondary()},
						}},
					},
				},
			},
			// 中：内容主体（自适应滚动）
			p.previewBody(it),
			// 下：元数据（固定）
			p.previewMeta(it),
			// 条目编辑器 Dialog（规范 §8）：editor 非 nil 时渲染
			p.buildEditorDialog(),
		},
	}
}

// previewBody 预览中段：文本全文 / 图片大图 / 文件路径与缩略图，超出滚动。
func (p *PopupState) previewBody(it *history.Item) core.Node {
	var content core.Node
	switch {
	case it.Kind == history.KindImage && len(it.ImageData) > 0:
		// 大图：适配预览列宽（列宽减去左右内边距），高度上限 400pt 超出滚动
		dw, dh := imageDisplaySize(it.ImageW, it.ImageH, 400, previewWidthPt-20)
		content = core.Image{
			Source:     core.ImageSource{Data: it.ImageData},
			ResizeMode: core.Contain,
			Style:      core.Style{Width: core.Pt(core.Points(dw)), Height: core.Pt(core.Points(dh))},
		}
	case it.Kind == history.KindFile:
		p.thumbBump.Get() // 跟踪：缩略图就绪触发预览重渲染补画
		children := []core.Node{}
		// Quick Look 缩略图按原始尺寸展示（qlmanage 生成 64px 缓存）；
		// 未命中时后台生成，先只显示路径
		if data := filepreview.ThumbCached(it.FilePath); len(data) > 0 {
			children = append(children, core.Image{
				Source:     core.ImageSource{Data: data},
				ResizeMode: core.Contain,
				Style:      core.Style{Width: core.Pt(64), Height: core.Pt(64)},
			})
		} else {
			p.requestThumb(it.FilePath)
		}
		children = append(children, core.Text{
			Content: "file://" + it.FilePath,
			Style:   core.Style{FontSize: 12, Color: p.textPrimary()},
		})
		content = core.View{
			Style:    core.Style{Direction: core.Column, Gap: 8},
			Children: children,
		}
	default:
		content = core.Text{
			Content: it.Text,
			Style:   core.Style{FontSize: 13, Color: p.textPrimary()},
		}
	}
	return core.Scroll{
		Style:    core.Style{FlexGrow: 1},
		Children: []core.Node{content},
	}
}

// previewMeta 预览底部固定元数据（参考图2）：
// 应用 / 首次复制时间 / 上次复制时间 / 复制次数。
func (p *PopupState) previewMeta(it *history.Item) core.Node {
	metaRow := func(label string, icon *core.Image, value string) core.Node {
		valueChildren := []core.Node{}
		if icon != nil {
			valueChildren = append(valueChildren, *icon)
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
		// nsgo 的 Button 外观由 Style+Children 决定，Label 仅无障碍用，
		// 菜单文字必须作为 Children 提供
		row := []core.Node{
			base.Button{
				Label:   label,
				OnPress: onPress,
				Style:   core.Style{FlexGrow: 1, AlignSelf: core.AlignStart},
				Children: []core.Node{core.Text{
					Content: label,
					Style:   core.Style{FontSize: 13, Color: labelColor},
				}},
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

	// 修饰键互换（规范 §9）：按住 Clear all 的修饰键（⌘⌥⇧）时，
	// 「清除」原位切换为「全部清除」，松开恢复。
	clearLabel, clearShortcut := "清除", "⌥⌘⌫"
	clearAction := func(core.PressEvent) { p.clearUnpinned() }
	if p.clearAllChordHeld() {
		clearLabel, clearShortcut = "全部清除", "⌘⌥⇧⌫"
		clearAction = func(core.PressEvent) { p.clearAll() }
	}

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			Padding:   core.Symmetric(6, 0),
			Gap:       0,
		},
		Children: []core.Node{
			// 清除 / 全部清除（修饰键互换）
			menuItem(clearLabel, footerColor, clearShortcut, clearAction),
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

// ─── 选择语义（规范 §10）───

// action 是选中条目时执行的动作。
// 规范 §10：动作由「当前按住的修饰键」与两个设置开关共同决定。
type action int

const (
	actionCopy                   action = iota // 复制
	actionPaste                                // 复制并粘贴
	actionPasteWithoutFormatting               // 复制并粘贴纯文本
	actionNone                                 // 未定义组合：不生效
)

// modifiers 是当前按住的修饰键状态（仅关心 ⌥ 与 ⇧）。
type modifiers struct {
	alt   bool
	shift bool
}

// stillHeld 报告 m 中的修饰键是否仍被按住。
func (m modifiers) stillHeld(cx *core.Scope) bool {
	if m.alt && !core.KeyHeld(cx, "alt") {
		return false
	}
	if m.shift && !core.KeyHeld(cx, "shift") {
		return false
	}
	return true
}

// heldModifiers 读取当前按住的修饰键（⌥ / ⇧）。
// core.KeyHeld 是 tracked read，修饰键变化会触发重渲染，
// 用于徽章随修饰键实时切换。
func (p *PopupState) heldModifiers() modifiers {
	return modifiers{
		alt:   core.KeyHeld(p.cx, "alt"),
		shift: core.KeyHeld(p.cx, "shift"),
	}
}

// clearAllChordHeld 报告 Clear all 的修饰键（⌘⌥⇧）是否按住（规范 §9）。
// 按住时页脚「清除」原位切换为「全部清除」。core.KeyHeld 是 tracked read，
// 修饰键变化会触发重渲染。
func (p *PopupState) clearAllChordHeld() bool {
	return core.KeyHeld(p.cx, "meta") && core.KeyHeld(p.cx, "alt") && core.KeyHeld(p.cx, "shift")
}

// actionFor 按 §10 矩阵返回当前修饰键与设置下的动作。
//
// 无修饰键（⏎ / 单击）：直接由 PasteAutomatically / PasteWithoutFormatting 决定。
// 有修饰键：按「修饰键矩阵」执行，未定义组合返回 actionNone。
func (p *PopupState) actionFor(m modifiers) action {
	s := p.s
	if !m.alt && !m.shift {
		// 无修饰键：由两个设置开关决定
		switch {
		case s.PasteAutomatically && s.PasteWithoutFormatting:
			return actionPasteWithoutFormatting
		case s.PasteAutomatically:
			return actionPaste
		case s.PasteWithoutFormatting:
			return actionCopy // 去除格式后复制，不粘贴
		default:
			return actionCopy
		}
	}

	// 有修饰键：按矩阵（行 = 开关组合，列 = 修饰键）
	// 矩阵定义见 docs/Maccy_UI交互文档.md §10
	if m.alt && m.shift {
		// ⌥⇧
		switch {
		case !s.PasteAutomatically && !s.PasteWithoutFormatting:
			return actionPasteWithoutFormatting
		case s.PasteAutomatically && !s.PasteWithoutFormatting:
			return actionNone
		case !s.PasteAutomatically && s.PasteWithoutFormatting:
			return actionPaste
		default: // 开/开
			return actionNone
		}
	}
	if m.alt {
		// ⌥
		switch {
		case !s.PasteAutomatically && !s.PasteWithoutFormatting:
			return actionPaste
		case s.PasteAutomatically && !s.PasteWithoutFormatting:
			return actionCopy
		case !s.PasteAutomatically && s.PasteWithoutFormatting:
			return actionPasteWithoutFormatting
		default: // 开/开
			return actionCopy
		}
	}
	if m.shift {
		// ⇧（单独 Shift 不参与矩阵）
		return actionNone
	}
	return actionNone
}

// activateSelected 按当前修饰键与设置执行选中动作。
func (p *PopupState) activateSelected(cx *core.Scope) {
	p.activateWith(cx, p.heldModifiers())
}

// activateWith 按指定修饰键执行选中动作。
func (p *PopupState) activateWith(cx *core.Scope, m modifiers) {
	act := p.actionFor(m)
	if act == actionNone {
		return // 未定义组合：弹窗保持打开
	}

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

	// 执行动作
	p.performAction(cx, target, act)

	// 清空搜索词并关闭弹窗
	p.search.Set("")
	if p.panel != nil {
		p.panel.Hide()
	}
}

// performAction 执行具体动作：复制 / 粘贴 / 无格式粘贴。
func (p *PopupState) performAction(cx *core.Scope, target *history.Item, act action) {
	if target.Text == "" {
		return
	}

	// 无格式粘贴：剥离富文本格式（当前仅纯文本，直接复制）
	cx.SetClipboard(target.Text)

	if act == actionPaste || act == actionPasteWithoutFormatting {
		// 向之前聚焦的应用发送 ⌘V
		_ = paste.Paste()
	}
}

// ─── 条目操作（规范 §12.2 / §12.4）───

// deleteSelected 删除高亮条目（⌥⌫）。
func (p *PopupState) deleteSelected() {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	cursorKey := p.selector.Cursor()
	var target *history.Item
	for i := range items {
		if items[i].ID == cursorKey {
			target = &items[i]
			break
		}
	}
	if target == nil {
		target = &items[0]
	}
	p.store.Delete(target.ID)
	p.refresh()
	// 光标移到删除位置的第一条
	items = p.items.Get()
	if len(items) > 0 {
		p.selector.SetCursor(items[0].ID)
	}
}

// togglePinSelected 置顶 / 取消置顶高亮条目（⌥P）。
func (p *PopupState) togglePinSelected() {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	cursorKey := p.selector.Cursor()
	var target *history.Item
	for i := range items {
		if items[i].ID == cursorKey {
			target = &items[i]
			break
		}
	}
	if target == nil {
		target = &items[0]
	}
	p.store.TogglePin(target.ID)
	p.refresh()
}

// clearUnpinned 清除未置顶条目（⌘⌥⌫ / Footer「清除」）。
// 规范 §9：触发确认对话框（可抑制）。
func (p *PopupState) clearUnpinned() {
	if !p.confirmClear(false) {
		return
	}
	p.store.Clear()
	p.refresh()
}

// clearAll 清除全部条目（⌘⌥⇧⌫ / Footer「Clear all」）。
func (p *PopupState) clearAll() {
	if !p.confirmClear(true) {
		return
	}
	p.store.ClearAll()
	p.refresh()
}

// confirmClear 弹出清除确认对话框，返回是否确认。
// 若已抑制（SuppressClearAlert）直接返回 true。
func (p *PopupState) confirmClear(all bool) bool {
	if p.s.SuppressClearAlert {
		return true
	}
	title := "确定要清除历史记录吗？"
	if all {
		title = "确定要清除全部历史记录吗？"
	}
	confirmed := false
	base.ShowAlertDialog(p.cx, base.AlertDialog{
		Title:       title,
		Description: "此操作无法撤销。",
		Actions: []core.AlertAction{
			{Label: "取消", Role: core.AlertCancel},
			{Label: "清除", Role: core.AlertDestructive},
		},
	}, func(label string) {
		if label == "清除" {
			confirmed = true
		}
	})
	return confirmed
}
