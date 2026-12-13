// Package ui builds the clipboard history popup: a translucent panel with a
// search field, a scrollable history list with selection, and a footer.
// UI 规范参考 Maccy UI 交互文档（docs/Maccy_UI交互文档.md）。
//
// 本文件是 UI 层核心（最大最复杂），主面板的全部状态、渲染与交互：
// PopupState（状态与信号）→ buildContent（响应式根节点）→ 三列布局
// （预览列 / 主列 header+list+footer / 拖动把手），行模板三种
// （文本 buildRow / 文件 buildFileRow / 图片 buildImageRow）。
// app.go 通过 PopupPanel（窗口包装）接入：Toggle/OnHotKey/TrayMenu/Refresh。
// 数据来源：items signal ← poller onRecord；过滤用 clipboard.FilterItems
// （Memo 派生）；来源图标 appicon.PNG、文件缩略图 filepreview.ThumbAsync、
// 图片二进制 store.GetImage+imgCache（都异步，bump 信号触发补渲染）。
// 内容清单（按功能分组）：
//   - 配色：亮/暗两套常量 + accentBg 选中样式，textPrimary 等方法按 dark 取
//   - 状态：PopupState（信号 items/search/preview/iconReady/thumbBump/
//     imgBump/panelH/paused/ignoreNext + cycle/编辑器/拖动等）；PopupPanel
//   - 显示与对齐：showAligned/setAlignRight/panelMetrics/alignedAnchor/
//     leftAlignedAnchor/fallbackAnchorBounds（托盘图标左右对齐 + 屏幕边界）
//   - 显示周期：watchShown（onShown 钩子）/onPanelShown/resetForShow/
//     onPanelHidden（重置搜索词/预览/光标）；Toggle/OnHotKey/hidePanel
//   - 键盘交互：bindKeys（全部按键）；光标移动/搜索删除；⌘ 按住循环
//     cycleNext（§11）；activateIndex/activatePinKey（置顶字母）
//   - 渲染构建：buildContent/buildHeader/buildList/buildRow/buildFileRow/
//     buildImageRow/rowBadge/rowView/rowViewH/withRowCopy/rowCopyAction/
//     buildPreviewCol/buildPreview/previewBody/previewMeta/buildFooter/
//     buildResizeHandle/panelMaxHeightStyle（r18：MaxHeight 走 StyleFunc
//     样式级更新，拖动不重建行）
//   - 行为动作：modifiers/actionFor/activateWith/performAction（复制/粘贴/
//     自动粘贴，skipNextPoll 防自写自记）/imageFileClipboardItems（图片
//     文件复制为图片内容）/readImageFile/imageDataUTI（图片格式识别）；
//     deleteSelected/togglePinSelected/
//     clearUnpinned/clearAll/confirmClear
//   - 纯函数：imageDisplaySize/fileRowLines/truncatePathMiddle/displayWidth/
//     headByWidth/tailByWidth/formatCopyTime/clampPanelH/dragThrottle
package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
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
	panelTintLight     = core.RGBA(0xf2f2f4, 0.9) // 配合 BackdropRegular 压底但不盖 vibrancy

	// 暗色模式
	textPrimaryDark   = core.RGBA(0xf5f5f7, 1)
	textSecondaryDark = core.RGBA(0x98989d, 1)
	textBadgeDark     = core.RGBA(0x98989d, 1)
	borderDark        = core.RGBA(0xffffff, 0.1)
	emptyTextDark     = core.RGBA(0x98989d, 1)
	panelTintDark     = core.RGBA(0x1e1e20, 0.9) // 同上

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
	// sysDark 系统外观是否为暗色（启动时快照）：Theme=system 时据此取色
	sysDark bool

	// trayAppIcon 应用图标 PNG 字节缓存：main 包的托盘图标变量 ui 不可
	// 导入，经 ApplyMenuIcon 传入，MenuIcon=app 时回填托盘图标
	trayAppIcon []byte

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

	// imgBump 图片二进制就绪信号（bump 计数，第十二轮内存优化）：
	// 图片按需经 store.GetImage 异步加载，完成后 +1 触发行/预览重渲染
	imgBump *core.Signal[int]

	// imgCache 图片二进制 LRU 缓存（上限 imageCacheMax 张）：
	// 条目仅存 ImageW/ImageH 元数据，图片按需加载避免常驻内存
	imgCache *imageCache

	// panelH 面板最大高度信号（第十七轮）：底部拖动把手实时 Set 驱动内容根
	// MaxHeight 重排（FitContent 面板高 = min(内容高, MaxHeight)）；启动取
	// clamp(s.PopupHeight)
	panelH *core.Signal[float64]

	// dragStartH 拖动把手会话开始时的高度（GestureBegan 记录，松手存盘用）
	dragStartH float64

	// lastPageY 把手会话中上一次 GestureChanged/Ended 的 PagePosition.Y
	// （surface 坐标系，相对内容顶边）。用于把 PanEvent.Translation 的
	// 窗口坐标系误差替换为 surface 坐标增量——窗口高度变化时窗口坐标系
	// 原点随底边移动，Translation 反馈振荡（闪动根因，第二十轮）
	lastPageY float64

	// drag 拖动节流器（第十九轮）：GestureChanged 按 dragThrottleInterval
	// 间隔放行 Set——每次高度变化触发主线程同步等待引擎+全画布重绘，逐事件
	// Set 的单轮成本超过帧预算导致拖动掉帧
	drag dragThrottle

	// 设置变更信号：保存设置后 Set 触发，UI 响应式更新
	settingsSig *core.Signal[settings.Settings]

	// cycle 模式状态（规范 §11）
	cycleActive bool      // 弹窗已打开且修饰键仍按住
	cycleMods   modifiers // 进入 cycle 时的修饰键状态

	// shownFired 面板显示钩子已触发标记（第十三轮回归修复）：preview/
	// search/settings 等信号变化会重建整棵面板树并重新执行 watchShown，
	// 若不去重会把刚展开的预览经 onPanelShown→resetForShow 立即关闭
	shownFired bool

	// 预览自动展开定时器（规范 §7）：光标停留超过延迟后展开预览
	previewTimer func() bool

	// 条目编辑器状态（规范 §8）：非 nil 时编辑器 Dialog 打开
	editor *editorState

	// 暂停状态（规范 §3）：ignoreEvents 开启时图标呈禁用态
	paused     *core.Signal[bool] // 暂停记录（⌥单击语义）
	ignoreNext *core.Signal[bool] // 仅忽略下一次复制（⌥⇧单击语义）

	// skipNextPoll 用户从列表点击复制时置位，让 poller 跳过下一次剪贴板
	// 变化检测——因为那是应用自己写入的（performAction），不是外部应用
	// 复制的。避免 poller 用 Swallowpaste 自己的来源覆盖原条目的
	// source_app/source_name（需求：点击复制后来源与原数据来源一致）。
	// 内存标志，不持久化。
	// atomic（第二十轮）：UI goroutine 写、poller goroutine 读+清，裸 bool
	// 无同步——读侧可见旧值导致 poller 记录自己写入的内容（列表出现来源
	// 错误的新条目）。
	// 存 Unix 毫秒时间戳（0 = 无标记）并按 skipNextPollWindow 窗口判定：
	// 若写入内容与剪贴板当前完全相同（无变化，轮询器检测不到），一次性标记
	// 会滞留并吞掉下一次真正的外部复制——加窗口后标记自动过期。
	skipNextPoll atomic.Int64

	// 托盘图标：面板根据其位置左对齐或右对齐（用户要求）
	tray *desktop.Tray

	// alignRight 面板右对齐信号：优先左对齐（false），仅当左对齐后面板
	// 左缘会超出屏幕左边界时才 Set(true)（面板右缘对齐图标右缘）。
	// 根容器 StyleFunc（rootStyleFunc）跟踪读它决定 Direction 与
	// Row/RowReverse 切换，响应式更新不重建子树。
	alignRight *core.Signal[bool]

	// listRef 列表 Ref（第三十四轮）：用于 base.List 的程序化滚动定位
	listRef *core.Ref

	// 鼠标横向推动跟踪（第三十二轮）：以「鼠标进入该行时的位置」为锚点，
	// 测量此后**净水平位移**——只有明确朝预览方向推动足够距离才展开预览。
	// 用净位移而非累计位移：来回移动净位移会互相抵消，不会被随机移动触发。
	// mouseAnchorValid 为 false 表示尚未建立锚点（下一次移动时建立）。
	mouseAnchorValid bool
	mouseAnchorX     float64
	mouseAnchorY     float64
	mouseAnchorRowID int64
}

// reloadSettings 重新加载设置文件并更新 UI 状态（设置保存后即时生效）。
func (p *PopupState) reloadSettings() {
	p.s = settings.Load()
	// 主题切换即时生效：配色方法读 p.dark，须在 settingsSig.Set 触发
	// UI 重建之前更新
	p.dark = themeDark(p.s.Theme, p.sysDark)
	// 菜单栏图标切换即时生效
	p.applyMenuIcon()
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

// showAligned 显示面板：能取到托盘图标边界时优先左对齐（面板左缘对齐
// 图标左缘），左边空间不够时才右对齐（面板右缘对齐图标右缘）。用户要求
// 不居中。托盘边界（ClickBounds）只在首次原生点击托盘后可用
// （core/window.go），之前回退到主显示器可见区域右上角的锚点。
func (pp *PopupPanel) showAligned() {
	pp.state.showAligned()
}

func (p *PopupState) showAligned() {
	anchor := fallbackAnchorBounds(p.cx.Env().Displays())
	if p.tray != nil {
		if b, ok := p.tray.ClickBounds(); ok {
			p.setAlignRight(b)
			panelW, extend := p.panelMetrics()
			displays := p.cx.Env().Displays()
			anchor = alignedAnchor(b, panelW, extend, p.alignRight.Get(), displays)
		} else {
			p.alignRight.Set(false)
		}
	} else {
		p.alignRight.Set(false)
	}
	if p.panel == nil {
		return // 测试环境无面板：只算对齐方向，不做显示/移动
	}
	if p.panel.Visible() {
		_ = p.panel.MoveTo(anchor, core.PlaceBottom)
	} else {
		_ = p.panel.ShowAt(anchor, core.PlaceBottom)
	}
}

// setAlignRight 判断面板对齐方向：优先左对齐（面板左缘对齐图标左缘），
// 仅当左对齐后面板左缘会超出屏幕左边界时才改为右对齐（面板右缘对齐
// 图标右缘）。extend 为预览展开时面板左缘需左移的量（预览关时为 0）。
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
			// 左对齐时面板左缘 = icon.X - extend
			// 若面板左缘 >= 屏幕左边界，空间足够，左对齐
			p.alignRight.Set(iconX-extend < screenLeft)
			return
		}
	}
	// 未找到匹配显示器：默认左对齐
	p.alignRight.Set(false)
}

// panelMetrics 面板当前实际宽度与预览扩展偏移：预览关 = 主列宽；
// 预览开 = 主列宽 + 预览列宽，预览列在主列的扩展侧（alignRight 时向右
// 扩展，否则向左扩展）。extend 为面板超出主列的宽度（预览列宽），
// 用于锚点偏移计算。
func (p *PopupState) panelMetrics() (panelW float64, extend float64) {
	if p.preview.Get() {
		return float64(p.s.PopupWidth) + previewWidthPt, previewWidthPt
	}
	return float64(p.s.PopupWidth), 0
}

// togglePreview 切换预览面板并按切换后的宽度重摆锚点：preview.Set 触发
// buildContent Dynamic 重建（引擎提交阶段处理→fitPanel 以新宽度 refit），
// showAligned 同步调用 MoveTo 更新锚点。
func (p *PopupState) togglePreview() {
	p.preview.Set(!p.preview.Get())
	p.showAligned()
}

// alignedAnchor 反推 PlaceBottom 锚点使面板与图标边缘水平对齐（不居中），
// 垂直方向紧贴菜单栏底部下方 6pt（panelGap）。
//
// 平台 PlaceBottom 公式（nsgo internal/driver/geometry.go）：
//
//	panel.X = anchor.X + (anchor.W - panelW) / 2
//	panel.Y = anchor.Y + anchor.H + panelGap(6)
//
// Y 间距问题：nsgo PlaceBottom 硬编码 panelGap=6pt，面板顶部 =
// anchorY + 0 + 6。要让面板顶部紧贴菜单栏底部（gap=0），需把锚点 Y
// 设为 vf.Origin.Y - 6，抵消 panelGap。
//
// 左对齐（alignRight=false）：面板左缘 = icon.X - leftExtend
//
//	反解得 anchor.X = icon.X - leftExtend + (panelW - iconW) / 2
//
// 右对齐（alignRight=true）：面板右缘 = icon.X + iconW + rightExtend
//
//	反解得 anchor.X = icon.X + iconW/2 + rightExtend - panelW/2
func alignedAnchor(icon core.Bounds, panelW, extend float64, alignRight bool, displays []core.DisplayInfo) core.Bounds {
	a := icon
	iconW := float64(icon.Size.Width)
	// 锚点 Y = VisibleFrame.Origin.Y - panelGap(6)，Height=0，
	// 使 panel.Y = (vfOrigin.Y - 6) + 0 + 6 = vfOrigin.Y（紧贴菜单栏底部）
	const panelGap = 6.0
	anchorY := icon.Origin.Y
	for _, d := range displays {
		vf := d.VisibleFrame
		if float64(icon.Origin.X) >= float64(vf.Origin.X) &&
			float64(icon.Origin.X) < float64(vf.Origin.X)+float64(vf.Size.Width) {
			anchorY = vf.Origin.Y - core.Points(panelGap)
			break
		}
	}
	a.Origin.Y = anchorY
	a.Size.Height = core.Points(0)
	if alignRight {
		a.Origin.X = icon.Origin.X + core.Points(iconW/2) + core.Points(extend) - core.Points(panelW/2)
	} else {
		a.Origin.X = icon.Origin.X - core.Points(extend) + core.Points((panelW-iconW)/2)
	}
	return a
}

// leftAlignedAnchor 保持向后兼容（测试引用）。
func leftAlignedAnchor(icon core.Bounds, panelW, leftExtend float64) core.Bounds {
	return alignedAnchor(icon, panelW, leftExtend, false, nil)
}

// watchShown 面板可见性哨兵：读 panel.Visible()（信号，跟踪），面板从
// 隐藏变显示的**转变瞬间**经 AfterFunc(0) 调度 onPanelShown（shownFired
// 去重，第十三轮回归修复）。托盘 Panel 直显路径没有 Go 侧回调（TrayOptions.
// Panel 由平台托管开合），这是统一三个打开路径的钩子。
//
// 为什么必须去重：preview/search/settings 等任何信号变化都会让外层
// buildContent Dynamic 全量重建树（nsgo mountDynamic 每次 clear+mount，
// 无节点复用），本 Dynamic 随之重新执行——面板显示期间重建时 Visible()
// 恒为 true，不去重会重复触发 onPanelShown，把刚展开的预览立即关闭。
func (p *PopupState) watchShown() core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		visible := p.panel != nil && p.panel.Visible()
		if visible && !p.shownFired {
			p.shownFired = true
			p.cx.SetImageCacheLimit(core.DefaultImageCacheLimit)
			cx.AfterFunc(0, p.onPanelShown)
		} else if !visible {
			if p.shownFired {
				cx.AfterFunc(0, p.onPanelHidden)
			}
			p.shownFired = false
		}
		return core.View{Style: core.Style{Width: core.Pt(0), Height: core.Pt(0)}}
	})
}

// onPanelShown 面板每次显示时：重置展开状态（第十轮问题1：搜索词清空、
// 预览收起、编辑器关闭——回到初始状态）、刷新数据、光标置顶（首次打开
// 显示最近一次复制的数据）、左对齐重摆（覆盖平台默认的沿图标居中）。
// watchShown 是托盘直显 / Toggle / 快捷键三条打开路径的统一钩子。
// Toggle/OnHotKey 路径已有同样逻辑，此处幂等重复执行无害。
//
// 面板已不可见时直接返回：本钩子经 AfterFunc(0) 异步调度，若期间用户已
// 关闭面板，继续走 showAligned 会把刚关闭的面板重新显示出来。
func (p *PopupState) onPanelShown() {
	if p.panel != nil && !p.panel.Visible() {
		return // 已被关闭：不再重置/重摆（避免把面板重新弹出）
	}
	p.resetForShow()
	p.refresh()
	p.selector.SetCursor(p.firstItemID())
	p.showAligned()
}

// resetForShow 面板每次显示时把展开状态重置为初始状态（第十轮问题1）：
// 搜索词清空、预览收起、编辑器关闭。先于 showAligned 执行（预览收起后
// panelMetrics 按主列宽重摆锚点）。
func (p *PopupState) resetForShow() {
	p.search.Set("")
	p.preview.Set(false)
	p.closeEditor()
}

// onPanelHidden 面板隐藏时：①收起预览面板（第三十轮）；②回落内存（第十六
// 轮）：清空 Go 侧图片缓存、驱逐平台侧图片缓存（预算清零立即驱逐全部未固定
// 条目），下一帧再强制 GC 归还物理内存（debug.FreeOSMemory），使常驻内存
// 回到最低水平。经 watchShown 的显示→隐藏转变调度，幂等安全。
//
// ③ 为什么隐藏时就要收起预览（第三十轮）：预览展开状态若跨「关闭→再打开」
// 保留，再次打开时面板会**先按展开态渲染出预览列**，紧接着 onPanelShown 的
// resetForShow 才把预览收起 → 用户看到「预览面板闪一下又消失」。在隐藏
// 这一刻就把预览收起，下次打开即是初始态，无闪烁。
func (p *PopupState) onPanelHidden() {
	// 面板此刻仍不可见才收起预览（第三十轮）：本钩子经 AfterFunc(0) 异步
	// 调度，若期间用户已重新打开面板，不应把刚展开的预览又关掉。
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

// ─── 面板高度拖动（第十七轮）───

// panelMinH/panelMaxH 面板高度可拖动区间（pt）：下限保证搜索框与几行列表
// 可用；上限与 OpenPanel 的 Height 宽松上限一致。
const (
	panelMinH = 240
	panelMaxH = 1000
)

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

// dragThrottleInterval 拖动把手高度更新节流间隔（第十九轮）：每次面板 frame
// 变化都让主线程同步等待引擎（≤16ms）+ 全画布毛玻璃重绘 + 系统 hit test，
// 单轮成本超过 16.7ms 帧预算；节流到 30ms（约 30fps 更新）让单轮成本落入
// 间隔预算，拖动节奏稳定不掉帧。
const dragThrottleInterval = 30 * time.Millisecond

// dragThrottle 时间节流器：fire 在间隔内拦截、到达间隔放行并记录时间。
// 零值可用（间隔取包级常量 dragThrottleInterval，无初始化遗漏风险）。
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

// buildResizeHandle 底部拖动把手（第十七轮）：热区高 12pt，居中 36×4pt
// 圆角条（分隔线色，低调不抢眼）。OnPan 向下拖增高面板（PlaceBottom 顶边
// 固定、底边向下延伸）：GestureBegan 记起点高度；GestureChanged 实时钳制后
// Set——panelH 是内容根 MaxHeight 的跟踪读，Set 即驱动 FitContent 面板随动；
// GestureEnded 存盘（PopupHeight + settings.yaml）。PanActivation 默认
// 10pt slop，避免误触。
func (p *PopupState) buildResizeHandle() core.Node {
	return core.View{
		TestID: "resizeHandle",
		Style: core.Style{
			Direction:      core.Column,
			Height:         core.Pt(12),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		OnPan: func(e core.PanEvent) {
			switch e.Phase {
			case core.GestureBegan:
				p.dragStartH = p.panelH.Get()
				p.lastPageY = float64(e.PagePosition.Y)
				// 重置节流：新会话首个 Changed 立即生效
				p.drag.last = time.Time{}
			case core.GestureChanged:
				// 用 PagePosition.Y（surface 坐标系，相对内容顶边）的增量
				// 驱动高度：窗口高度变化时窗口坐标系原点随底边移动，
				// Translation 含原点移动误差会反馈振荡（闪动根因）。
				// PagePosition 相对内容顶边，不受窗口高度变化影响。
				// 节流放行才 Set；间隔内的中间值由下次放行或 Ended 补上。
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
	pp.state.resetForShow()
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
		st.resetForShow()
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
		// 主题：dark/light 显式设置优先，system 跟随系统外观
		sysDark: cx.Dark(),
		dark:    themeDark(s.Theme, cx.Dark()),
	}
	// 列表只取元数据不含 image 二进制（第十二轮内存优化）：图片经
	// imageData 按需加载 + imgCache 缓存，避免 200 张图片常驻内存
	state.items = core.NewSignalFunc(cx, store.ListMeta(s.MaxItems), nil)
	state.search = core.NewSignal(cx, "")
	state.preview = core.NewSignal(cx, false)
	state.alignRight = core.NewSignal(cx, false)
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
	// 图片二进制就绪 bump 信号 + LRU 缓存（第十二轮内存优化）
	state.imgBump = core.NewSignal(cx, 0)
	state.imgCache = newImageCache(imageCacheMax)
	// 面板最大高度（第十七轮）：启动取设置值并钳制到可拖动区间
	state.panelH = core.NewSignal(cx, clampPanelH(s.PopupHeight))

	content := func(cx *core.Scope) core.Node {
		return state.buildContent(cx)
	}

	// Width/Height 是 FitContent 的尺寸上限（core/tree.go fitted 把面板钳到
	// fit）：预览开时内容宽 = 主列 + 预览列，上限必须抬到两者之和，否则预览开
	// 被钳回主列宽、挤压主界面。实际宽度仍由内容 MaxWidth 决定。
	// Height 第十七轮起不再引用 s.PopupHeight（启动快照会钳死拖大后的结果），
	// 改传 panelMaxH 宽松上限；运行时高度由内容根 MaxHeight（panelH 信号）驱动。
	panel := desktop.OpenPanel(cx, desktop.PanelOptions{
		Width:       core.Points(s.PopupWidth + previewWidthPt),
		Height:      core.Points(panelMaxH),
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

// #region debug-point DP-R 临时调试上报（⌘1-9 派发链路取证，验证后删除）
func dbgReport(event string, data map[string]any) {
	go func() {
		payload, _ := json.Marshal(map[string]any{
			"sessionId": "hotkey-mod-digit-panel", "ts": time.Now().UnixMilli(),
			"event": event, "data": data,
		})
		req, err := http.NewRequest("POST", "http://127.0.0.1:7777/event", bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
		if err == nil {
			resp.Body.Close()
		}
	}()
}

// #endregion

// bindKeys 注册弹窗内快捷键（规范 §10/§12）。
//
// 关键（真机调试实锤）：本应用是托盘应用，没有主窗口，bindKeys 注册在
// 应用根作用域（main → NewPopupPanel），而根作用域不属于任何 surface。
// 不带 AllSurfaces 的绑定只存在于「注册它的那个 surface」，导致所有绑定
// 根本进不了面板的 keymap（平台侧 len(s.keys)==0 直接短路）——快捷键
// 全部失效。AllSurfaces 让应用根绑定进入每个 surface 的 keymap（框架
// 文档：one bound at the app's root, which shows nothing, fires
// everywhere）。已知边缘情况：偏好设置/关于窗口聚焦时这些快捷键同样会
// 触发（如 ⌘1 会复制面板选中项），可接受。
//
// enter / backspace 是编辑键，必须 KeyAlways 才能在 Input 聚焦时触发。
func (p *PopupState) bindKeys() {
	cx := p.cx
	// ⏎ / ⌅：以当前修饰键选中（§10）
	cx.OnKeyWith("enter", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.activateSelected(cx) })
	cx.OnKeyWith("alt+enter", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() {
		p.activateWith(cx, modifiers{alt: true})
	})
	cx.OnKeyWith("alt+shift+enter", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() {
		p.activateWith(cx, modifiers{alt: true, shift: true})
	})

	// 删除快捷键（可设置，默认 ⌥⌫）：删除高亮条目（§12.2）。bindKeys 仅在
	// NewPopupPanel 时执行一次（设置已加载），修改快捷键保存后重启生效
	cx.OnKeyWith(hotkeyOrDefault(p.s.DeleteHotkey, "alt+backspace"), core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.deleteSelected() })
	// 置顶快捷键（可设置，默认 ⌥P）：置顶 / 取消置顶（§12.2）
	cx.OnKeyWith(hotkeyOrDefault(p.s.PinHotkey, "alt+p"), core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.togglePinSelected() })

	// ⌘1-9：选中第 n 条（§12.4）。KeyAuto（零值 When）即可：mod+数字
	// 不是编辑键（EditsText=false），搜索框聚焦时同样触发，也不与搜索
	// Input 的任何按键冲突。
	for i := 1; i <= 9; i++ {
		n := i
		cx.OnKeyWith(fmt.Sprintf("mod+%d", n), core.KeyOptions{AllSurfaces: true}, func() {
			dbgReport("digit-hotkey-fired", map[string]any{"n": n}) // debug-point DP3
			p.activateIndex(cx, n-1)
		})
	}
	dbgReport("bindKeys-registered", map[string]any{"marker": "dbg1"}) // debug-point DP0

	// ⌘A–⌘Z：选中对应置顶条目（自定义键，§12.4 / §6.2）。
	// 回调按当前列表查找 PinKey 匹配的置顶条目。
	// 让位（KeyAuto）：a/c/v/x/y/z 是搜索框编辑键（全选/复制/粘贴/剪切/
	// 撤销/重做），EditsText=true → 搜索框聚焦时不触发；q 被末尾 ⌘Q 退出
	// 同键覆盖（框架 newest-matching-wins，后注册者胜）。实际生效 20 字母。
	for c := 'a'; c <= 'z'; c++ {
		key := string(c)
		cx.OnKeyWith("mod+"+key, core.KeyOptions{AllSurfaces: true}, func() { p.activatePinKey(cx, key) })
	}

	// 列表导航（§12.3）：搜索框始终聚焦，故用 KeyAlways。
	// ↓ / ⌃N / ⌃J：高亮下一条
	cx.OnKeyWith("down", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	cx.OnKeyWith("ctrl+n", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	cx.OnKeyWith("ctrl+j", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	// ↑ / ⌃P：高亮上一条
	cx.OnKeyWith("up", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-1) })
	cx.OnKeyWith("ctrl+p", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-1) })
	// ⌘↓ / ⌥↓ / Page Down：高亮最后一条
	cx.OnKeyWith("mod+down", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.moveCursorToEnd() })
	cx.OnKeyWith("alt+down", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.moveCursorToEnd() })
	cx.OnKeyWith("pagedown", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(10) })
	// ⌘↑ / ⌥↑ / Page Up：高亮第一条
	cx.OnKeyWith("mod+up", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.moveCursorToStart() })
	cx.OnKeyWith("alt+up", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.moveCursorToStart() })
	cx.OnKeyWith("pageup", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-10) })
	// Home / End：第一条 / 最后一条
	cx.OnKeyWith("home", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.moveCursorToStart() })
	cx.OnKeyWith("end", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.moveCursorToEnd() })

	// ⌃Space（可设置，默认 ⌃Space）：切换预览侧栏（§12.2 / §7）
	cx.OnKeyWith(hotkeyOrDefault(p.s.PreviewHotkey, "ctrl+space"), core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() {
		p.togglePreview()
	})

	// 搜索编辑（§12.5）：Input 聚焦时生效，必须 KeyAlways。
	// ⌃U：清空搜索词
	cx.OnKeyWith("ctrl+u", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.search.Set("") })
	// ⌃H：删除搜索词最后一个字符
	cx.OnKeyWith("ctrl+h", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.deleteSearchLastChar() })
	// ⌃W：删除搜索词最后一个单词
	cx.OnKeyWith("ctrl+w", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.deleteSearchLastWord() })

	// Esc：关闭弹窗（§12.3）
	cx.OnKeyWith("escape", core.KeyOptions{AllSurfaces: true}, func() { p.hidePanel() })

	// ⌘,：打开偏好设置（§12.4）
	cx.OnKeyWith("mod+,", core.KeyOptions{AllSurfaces: true}, func() {
		dbgReport("prefs-cmdcomma-fired", nil) // debug-point DP2
		p.openPreferences()
	})
	// ⌘Q：退出应用（§12.4）——退出前按设置清理历史/系统剪贴板
	cx.OnKeyWith("mod+q", core.KeyOptions{AllSurfaces: true}, func() {
		p.quitCleanup()
		desktop.RequestQuit(cx)
	})
	// ⌘⌥⌫：清除未置顶条目（§12.4）
	cx.OnKeyWith("mod+alt+backspace", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.clearUnpinned() })
	// ⌘⌥⇧⌫：清除全部条目（§12.4）
	cx.OnKeyWith("mod+alt+shift+backspace", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways}, func() { p.clearAll() })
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
	dbgReport("activateIndex-enter", map[string]any{"index": index, "n": len(items)}) // debug-point DP4
	if index < 0 || index >= len(items) {
		dbgReport("activateIndex-oob", map[string]any{"index": index, "n": len(items)}) // debug-point DP4
		return
	}
	p.selector.SetCursor(items[index].ID)
	p.activateSelected(cx)
	dbgReport("activateIndex-activated", map[string]any{"id": items[index].ID}) // debug-point DP4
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
	// 按存储页「排序方式」排展示顺序（置顶保持在最前）；
	// last_copy 与 ListMeta 的 SQL 默认顺序（pinned DESC, updated_at DESC）一致
	p.items.Set(sortItemsForDisplay(p.store.ListMeta(p.s.MaxItems), p.s.SortBy))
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
// 第三十四轮根治：preview/alignRight 不再在 buildContent Dynamic 中直接读取
// （之前读取会让每次 preview.Set 触发整树重建），改由 rootStyleFunc（StyleFunc，
// renderEffect 中执行）跟踪读这两个信号，Direction/MaxWidth/Row/RowReverse
// 切换只做 restyle+markLayout，不重建子树。
// 外层 Dynamic 只跟踪 settingsSig——设置变化才整体重建。
func (p *PopupState) buildContent(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		// 读取 settingsSig 使设置变化（reloadSettings）时整体重建，
		// 让 p.s 的新值（ShowTitle/PopupWidth/ImageHeight 等）生效。
		p.settingsSig.Get()
		filtered := core.NewMemoFunc(cx, func() []history.Item {
			q := p.search.Get()
			all := p.items.Get()
			if q == "" {
				return all
			}
			return clipboard.FilterItems(all, q, p.s.SearchMode)
		}, nil)

		// 主列：Header（搜索区）→ 历史列表 → Footer（页脚）→ 拖动把手
		mainChildren := []core.Node{
			p.buildHeader(cx),
			p.buildList(cx, filtered),
			p.buildFooter(cx),
			// 底部拖动把手（第十七轮）：调整面板最大高度，实时适配
			p.buildResizeHandle(),
			// 可见性哨兵（零尺寸，不占布局）：面板每次显示时刷新数据、
			// 光标置顶并左对齐重摆——覆盖托盘 Panel 直显这条无 Go 回调的路径
			p.watchShown(),
		}

		// 主列容器固定宽（第九轮问题2+3）：主界面宽度任何时候不变——
		// 预览关时面板=主列宽；预览开时预览列在主列侧扩展，
		// 主列宽不受预览开关影响（FitContent 按固定宽取面板宽）
		mainColumn := core.View{
			TestID: "mainColumn",
			Style: core.Style{
				Direction: core.Column,
				Width:     core.Pt(core.Points(float64(p.s.PopupWidth))),
			},
			Children: mainChildren,
		}

		// 预览分支：divider + 预览列
		divider := core.View{Style: core.Style{
			Width:      core.Pt(1),
			AlignSelf:  core.AlignStretch,
			Background: p.borderColor(),
		}}
		previewContent := p.buildPreviewCol(cx, filtered)
		previewBranch := core.Show{
			When: p.preview.Get,
			Then: func(cx *core.Scope) core.Node {
				return core.Group{divider, previewContent}
			},
		}

		// IOS.BackdropMaterial：macOS 透明面板中按圆角磨砂显示背后的桌面
		// （官方文档标准写法，BackdropThin ≈ popover 材质）；
		// BackdropFilters 是其他平台的按半径模糊回退。
		// 注意不用 GlassEffect（Liquid Glass）：macOS 26+ 上它会替代背景模糊，
		// 透明度高、透出壁纸，不是参考图的磨砂观感。
		// base Style 固定 Direction=Column + 最大宽给足两者之和（含 10pt 余量），
		// 真实 Direction/Row/RowReverse 由 rootStyleFunc 按 preview/alignRight 决定。
		return core.View{
			IOS: core.IOSViewProps{BackdropMaterial: core.BackdropRegular},
			Style: core.Style{
				Direction:    core.Column,
				FlexGrow:     1,
				CornerRadius: 12,
				Overflow:     core.Hidden,
				MinWidth:     core.Pt(320),
				MaxWidth:     core.Pt(core.Points(float64(p.s.PopupWidth) + previewWidthPt + 10)),
				Background:   p.panelTint(), // 衬底压住透出的背景
			},
			// 根容器样式函数（第三十四轮）：在 renderEffect 中执行，
			// 跟踪读 preview/alignRight/panelH——这些信号变化只触发
			// 本节点 restyle+markLayout，不重建子树（预览开关丝滑）。
			StyleFunc: p.rootStyleFunc,
			Children:  []core.Node{mainColumn, previewBranch},
		}
	})
}

// rootStyleFunc 根容器样式函数（第三十四轮根治）：StyleFunc 在
// renderEffect 中执行（tree.go bindStyle），跟踪读 preview/alignRight/panelH
// 三个信号。预览开关、对齐方向切换、面板高度变化都只触发本节点 restyle
// + markLayout，不重建子树——解决了 preview.Set 触发整树重建导致的预览闪动
// 以及拖动卡顿。
func (p *PopupState) rootStyleFunc() core.Style {
	s := core.Style{MaxHeight: core.Pt(core.Points(p.panelH.Get()))}
	s.Direction = core.Column
	s.MaxWidth = core.Pt(core.Points(float64(p.s.PopupWidth)))
	if p.preview.Get() {
		s.Direction = core.Row
		s.MaxWidth = core.Pt(core.Points(float64(p.s.PopupWidth) + previewWidthPt))
		if !p.alignRight.Get() {
			s.Direction = core.RowReverse
		}
	}
	return s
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
		TestID:        "popup-search",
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
	if p.listRef == nil {
		p.listRef = &core.Ref{}
	}
	return base.List{
		Ref: p.listRef,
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
		// 每行基础样式：高 26pt；文字颜色由原生选中机制驱动（第九轮问题1）：
		// Color 会被未显式设色的后代文字继承（core/style.go），Selected 子样式
		// 在行选中时由 List 原生切换（bindBool + renderEffect，仅重设样式不
		// 重建行内容）——行内容因此不再读取光标，跨行悬停不重建不闪动
		ItemStyleFunc: func() core.Style {
			return core.Style{
				CornerRadius: accentRadius,
				// 第十八轮问题2：边距收紧（列表容器 4 + 行 cell 2 + 行内容 4
				// = 每侧 10pt，原 19pt 两侧太空）
				Padding:  core.Symmetric(0, 2),
				Color:    p.textPrimary(),
				Selected: &core.Style{Background: accentBg, Color: accentText},
				// 第十八轮问题3：蓝色选中样式同时应用于 hover 状态（用户澄清
				// 「状态」=蓝色背景样式，改为 hover 时显示）——样式级状态切换
				// 与 Selected 同机制，鼠标悬停行显示同款蓝背景，不重建行
				Hover: &core.Style{Background: accentBg, Color: accentText},
			}
		},
		ListStyle: core.Style{
			// 第十八轮问题2：左右边距 6→4（配合行 cell 2、行内容 4 收紧）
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
}

// buildRow 创建单行条目。
// 规范 §6.1：[App图标] [缩略图] 标题文本（单行截断） ⌥N
func (p *PopupState) buildRow(cx *core.Scope, it history.Item, index int) core.Node {
	// 图片条目：行内缩略图布局（元数据判断：ListMeta 不含图片二进制，
	// ImageW/ImageH>0 即有图，数据经 imageData 按需加载）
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

	// 文字颜色不再按选中态计算（第九轮问题1）：行内容禁止读取光标——
	// 颜色由 ItemStyleFunc 的 Color/Selected 子样式经继承原生切换，
	// 避免跨行悬停时全列表行内容重建（闪动）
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
	row.TestID = "row-" + strconv.Itoa(index) // 测试定位：悬停跟随
	// 单击行直接复制并关闭面板（第十八轮问题2）：base.List 桌面语义单击仅
	// 选中（双击才 activate），行 View OnPress 补上单击复制。双击序列第一次
	// 按压即复制关面板，双击自然失效为单击行为。
	row.OnPress = func(e core.PressEvent) { p.rowCopyAction(cx, it) }
	return row
}

// withRowCopy 给文件行/图片行附加单击复制（第十八轮问题2，与文字行一致）：
// buildFileRow/buildImageRow 返回的行 View 经此补 OnPress。
func (p *PopupState) withRowCopy(cx *core.Scope, it history.Item, row core.Node) core.Node {
	if v, ok := row.(core.View); ok {
		v.OnPress = func(e core.PressEvent) { p.rowCopyAction(cx, it) }
		return v
	}
	return row
}

// rowCopyAction 单击行直接复制该条目内容（第十八轮问题2）：纯复制不粘贴
// （actionCopy），随后清空搜索词并关闭面板（与激活动作 activateWith 尾部
// 一致）。测试环境 panel 为 nil 时跳过关闭。
func (p *PopupState) rowCopyAction(cx *core.Scope, it history.Item) {
	target := it
	p.performAction(cx, &target, actionCopy)
	p.search.Set("")
	if p.panel != nil {
		p.panel.Hide()
	}
}

// buildFileRow 创建文件条目行（第十五轮：移除行首类型图标/缩略图，用户
// 要求标识不再显示，点击复制仍按 history.Item.Kind 识别复制文件本身）：
// [来源图标] file:/// 全路径（多文件用「，」连接成一行，超长按前段+...+后段截断） ⌥N
// 混合条目（文本 + 文件，第二十八轮）：两行——上行伴随文本，下行 file:/// 全路径。
func (p *PopupState) buildFileRow(it history.Item, index int) core.Node {
	children := []core.Node{}
	if icon := p.sourceIcon(it); icon != nil {
		children = append(children, icon)
	}
	if it.IsMixed() {
		// 混合条目：伴随文本与文件全路径分两行展示（文本在上、路径在下）
		// 第二十九轮：文本只显示**部分**（用户要求「直接显示部分文本和文件
		// 全路径即可，只要让用户知道这个复制内容大概意思是什么」），路径行
		// 与普通文件条目一致（多文件合并为一个字符串 + 中间省略）。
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
		// 文字颜色经继承原生切换（第九轮问题1，见 ItemStyleFunc 注释）
		children = append(children, core.Text{
			Content: fileRowLines(it.Paths()),
			// 多文件也只显示一行（需求4）：路径用「，」连接成一行，整串超长时
			// 已在 fileRowLines 中按「前段 + ... + 后段」截断（前后可见）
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
	row.TestID = "row-" + strconv.Itoa(index) // 测试定位：悬停跟随
	return row
}

// rowColors 已移除（第九轮问题1）：行文字颜色改由 ItemStyleFunc 的
// Color/Selected 子样式经继承原生切换，行内容不再按选中态计算颜色。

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
		// 超过 9 项无快捷键时返回空白占位徽章：与有徽章行同宽度（Margin 0,8 +
		// 文字宽估算），使右侧内容列与上方有徽章行对齐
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

// rowView 标准行容器：高 26pt、水平排列、内边距 8 与间距 6。
// onEnter 行悬停回调（可为 nil）：预览跟随悬停行。
// itemID 条目 ID：用于绑定鼠标推动预览的行（cell 复用时行 ID 会变）。
func (p *PopupState) rowView(children []core.Node, onEnter func(core.MouseEvent), itemID int64) core.View {
	return p.rowViewH(children, onEnter, 26, itemID)
}

// rowViewH 行容器变体：h>0 固定行高；h<=0 行高随内容自适应（多文件全路径
// 多行显示，第十轮问题2）。h<=0 时加垂直内边距 2pt，使自适应行（文件行）
// 上下不紧贴相邻行（第二十轮问题2）。
func (p *PopupState) rowViewH(children []core.Node, onEnter func(core.MouseEvent), h float64, itemID int64) core.View {
	st := core.Style{
		Direction:  core.Row,
		AlignItems: core.AlignCenter,
		Padding:    core.Symmetric(0, 4), // 第十八轮问题2：左右边距 8→4
		Gap:        6,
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

// ─── 鼠标横向推动自动展开预览（第三十二轮）───

const (
	// mouseMoveExpandDistance 触发自动展开预览所需的**净水平位移**（pt）：
	// 鼠标以进入该行时的位置为基准，朝预览将要出现的一侧推动这么远才展开。
	// 60pt ≈ 主列宽（350pt）的 1/6，是「明确意图」而非随手晃动的量级。
	mouseMoveExpandDistance = 60.0

	// mouseMoveVerticalTolerance 允许的垂直偏移（pt）：净水平位移判定期间，
	// 鼠标上下漂移超过此值说明用户是在**纵向浏览列表**（或滚动），不是
	// 横向推动预览 → 重新锚定，不再累计。
	mouseMoveVerticalTolerance = 20.0
)

// trackRowMouseMove 列表项上的鼠标移动回调（第三十二轮 + 需求第5条完善）：
// 鼠标**朝菜单与主面板对齐方向**（即预览列所在的那一侧）**推动足够距离**时，
// 自动展开预览面板；预览已展开时朝**反方向**（远离预览列）推动足够距离关闭。
//
// 方向规则：预览列在主列的哪一侧由 alignRight 决定——右对齐（alignRight.Get()
// 为 true，图标在屏幕左半区）时预览列在主列**右侧**；左对齐时预览列在主列**左侧**。
// dir = -1 表示预览列在主列左侧，dir = +1 表示在右侧。
//   - 未展开：dx*dir >= 阈值 → 朝预览列方向推动 → 展开
//   - 已展开：dx*dir <= -阈值 → 反方向（远离预览列）推动 → 关闭
//
// 位移判定（用**净位移**而非累计位移，随手晃动/来回移动互相抵消，不会
// 被误判为推动意图）：
//   - 锚点：鼠标进入该行时的位置（hoverFollow 的 OnMouseEnter 重置），
//     跨行浏览（纵向移动换行）会重新锚定，不会把浏览动作当成推动
//   - 水平：净水平位移需达到 mouseMoveExpandDistance 且方向正确
//   - 垂直：偏移超过 mouseMoveVerticalTolerance 视为纵向浏览 → 重新锚定
//
// 返回绑定条目 ID 的闭包：cell 被复用（列表滚动后同一行节点显示别的
// 条目）时，锚点里的行 ID 不匹配 → 不触发，避免误展开。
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
		// dir = +1 表示预览列在主列右侧（向右推动触发展开），
		// dir = -1 表示预览列在主列左侧（向左推动触发展开）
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

// hoverFollow 返回行悬停回调：悬停即把高亮移到该行，预览面板随之显示
// 对应内容（Maccy 交互语义：悬停 = 高亮，高亮 = 预览）。事件回调运行在
// 图形循环内，可直接改信号（同 OnPress/按键回调的既有模式）。
//
// 同时重置「鼠标推动预览」的锚点：进入新行时以当前位置为基准，这样纵向
// 浏览列表（换行）不会被当成横向推动。
func (p *PopupState) hoverFollow(it history.Item) func(core.MouseEvent) {
	return func(e core.MouseEvent) {
		// 锚点重置（进入该行的位置）
		p.mouseAnchorValid = true
		p.mouseAnchorRowID = it.ID
		p.mouseAnchorX = float64(e.PagePosition.X)
		p.mouseAnchorY = float64(e.PagePosition.Y)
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

// imageData 按需返回条目图片二进制（第十二轮内存优化）。缓存命中直接
// 返回；未命中异步 store.GetImage 加载，成功后写缓存并递增 imgBump 触发
// 重渲染补画，本次先返回 nil（占位尺寸由 ImageW/ImageH 元数据保证，与
// requestThumb 的「先占位后补画」模式一致）。加载失败（无图/已删）只记
// failed 不 bump：避免「失败→重渲染→再加载」循环。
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

// sourceIcon 返回来源应用图标节点（16pt）；设置关闭时返回 nil。
// 有图标数据返回 core.Image；找不到图标数据时返回默认占位 core.Icon，
// 使无图标的行与有图标的行左缘对齐。
func (p *PopupState) sourceIcon(it history.Item) core.Node {
	p.iconReady.Get() // 跟踪读取：表就绪时触发行重渲染，补画此前缺图的行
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

// buildImageRow 创建图片条目行（参考截图）：
// 行内缩略图（横图约两行高，Contain 适配，竖图自然更窄），行尾快捷键徽章。
// 布局与标准行（rowViewH）对齐：水平 padding 4、Gap 6，应用图标左缘一致。
func (p *PopupState) buildImageRow(it history.Item, index int) core.Node {
	// 徽章恒用辅助色（第九轮问题1：行内容不读取光标，颜色原生切换）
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

	// 图片行垂直间距 6pt：图片缩略图本身高度小（设置上限 40pt），
	// 2pt（文件行默认）在连续图片行之间只有 4pt 间隙，视觉上过于紧凑。
	// 6pt 使连续图片行之间有 12pt 间隙，与文字行 26pt 行高的视觉间距一致。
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

// imageDisplaySize 计算图片的显示尺寸：按 ImageW/ImageH 等比缩放适配
// maxH×maxW 区域；不放大小图（避免模糊）；尺寸异常时回退为 maxH 正方形。
func imageDisplaySize(w, h int, maxH, maxW float64) (float64, float64) {
	if w <= 0 || h <= 0 {
		return maxH, maxH
	}
	scale := min(maxH/float64(h), maxW/float64(w), 1)
	return float64(w) * scale, float64(h) * scale
}

// fileRowMaxWidth 文件行路径显示宽度上限（半角单位，中文/全角按 2 计）：
// 面板宽 350pt，扣除行内边距、来源图标与快捷键徽章后按 13 号字体估算。
// 43 = 前段 15 + 省略号 3 + 后段 25，与需求示例
// file:///Users/t...1.4.2-macos-universal.dmg 的宽度一致。
const fileRowMaxWidth = 43

// fileRowLines 返回文件条目行的显示文本：所有文件的 file:/// 路径用「，」
// 连接成**一行**（多文件不再每文件一行），整串超长时按「前段 + ... + 后段」
// 中间省略（fileRowMaxWidth）。旧历史条目里的内核文件引用地址
// （/.file/id=...）在显示层解析为真实路径；解析失败也绝不展示 id 内部地址
// （改用占位）。点击复制仍用条目原始路径。
func fileRowLines(paths []string) string {
	urls := make([]string, len(paths))
	for i, p := range paths {
		urls[i] = fileDisplayURL(p)
	}
	return truncatePathMiddle(strings.Join(urls, "，"), fileRowMaxWidth)
}

// fileDisplayURL 把本地路径转成列表展示用 file:/// URL：内核文件引用路径
// 先经 Foundation 解析为真实全路径；无法解析时用 file:///... 占位，避免把
// file:///.file/id=... 内部地址暴露给用户。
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

// mixedTextMaxChars 混合条目（文本 + 文件）在列表里显示的文本最大字符数
// （第二十九轮）：用户要求「直接显示部分文本和文件全路径即可，只要让用户
// 知道这个复制内容大概意思是什么就行」——文本不整段铺开。
const mixedTextMaxChars = 30

// truncateTextHead 取文本前 maxChars 个字符，超长时以省略号结尾（混合条目
// 的列表显示用：只让用户看出大概意思）。
func truncateTextHead(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars]) + "…"
}

// truncatePathMiddle 文件地址显示截断：显示宽不超 maxW 时原样返回；超宽
// 时保留「前段 + ... + 后段」——后段占 5/8 预算（保留文件名与扩展名），
// 前段占 3/8（保留 file:/// 与上级目录），与需求示例
// file:///Users/t...1.4.2-macos-universal.dmg 的写法一致。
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

// displayWidth 估算字符串显示宽度：ASCII 按 1，其余（中文/全角等）按 2。
// 仅用于截断预算，不追求精确排版宽度。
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

// ─── 预览面板（用户要求，参考图2）───

// previewWidthPt 预览面板列宽。
const previewWidthPt = 280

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

	// 预览面板结构（第九轮问题4）：不显示标题，内容直接显示；
	// 顶部为操作工具栏：复制 + 删除（替代原标题 + 编辑按钮行）
	return core.View{
		TestID: "previewPanel",
		Style: core.Style{
			Direction: core.Column,
			Width:     core.Pt(previewWidthPt),
			Padding:   core.Symmetric(10, 10),
			Gap:       8,
		},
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
							p.performAction(cx, it, actionCopy)
							p.search.Set("")
							if p.panel != nil {
								p.panel.Hide()
							}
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
						Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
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

// previewBody 预览中段：文本全文 / 图片大图 / 文件路径与缩略图，超出滚动。
func (p *PopupState) previewBody(it *history.Item) core.Node {
	var content core.Node
	switch {
	case it.Kind == history.KindImage && it.ImageW > 0 && it.ImageH > 0:
		// 大图：适配预览列宽（列宽减去左右内边距），高度上限 400pt 超出滚动
		dw, dh := imageDisplaySize(it.ImageW, it.ImageH, 400, previewWidthPt-20)
		content = core.Image{
			Source:     core.ImageSource{Data: p.imageData(*it)},
			ResizeMode: core.Contain,
			Style:      core.Style{Width: core.Pt(core.Points(dw)), Height: core.Pt(core.Points(dh))},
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
			// 用户可鼠标选择文本并 ⌘C 复制（第二十轮问题2）
			Selectable: core.SelectableOn,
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
				// 左 Margin 4pt 让 footer 文字对齐列表行图标左边缘：
				// 图标左边缘 = ListStyle(4)+ItemStyleFunc(2)+rowView(4)=10pt，
				// footer 文字 = 容器(4)+menuItem(2)+Button(4)=10pt
				Style: core.Style{FlexGrow: 1, Margin: core.Edges{Left: 4}},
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
					FontSize: 13,
					Color:    p.textBadge(),
				},
			})
		}
		return core.View{
			Style: core.Style{
				Direction: core.Row,
				// 行高 26pt 与列表行（rowViewH h=26）一致：上下留白和 hover 高度都与复制项相同
				Padding:      core.Symmetric(0, 2),
				Height:       core.Pt(core.Points(26)),
				AlignItems:   core.AlignCenter,
				CornerRadius: accentRadius,
				Hover:        &core.Style{Background: accentBg},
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
			// 与 buildList 的 ListStyle.Padding 对齐：上下 4，左右 4
			Padding: core.Symmetric(4, 4),
			Gap:     0,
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
			// 退出——退出前按设置清理历史/系统剪贴板
			menuItem("退出", footerColor, "⌘Q", func(core.PressEvent) {
				p.quitCleanup()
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

// skipNextPollWindow 是「点击复制自写内容」的跳过窗口：poller 在窗口内
// 检测到的第一次剪贴板变化视为应用自写（跳过记录，原条目来源保持一致）。
// 超过窗口的标记失效——写入内容与剪贴板当前完全相同（无变化、轮询器不会
// 检测到）时标记不会立即被消费，若无窗口会滞留并吞掉下一次外部复制。
const skipNextPollWindow = time.Second

// performAction 执行具体动作：复制 / 粘贴 / 无格式粘贴。
// 内部标识按条目 Kind 分派：文件条目写剪贴板为文件引用（public.file-url，
// nsgo WriteClipboardItems），粘贴到 Finder 即复制文件本身；图片条目写
// PNG 表示；文本条目写文本。
//
// 需求铁律「点击复制项重新复制到剪贴板，且应用来源与原数据来源一致」：
// 本函数写入剪贴板的内容来自历史列表，不是外部应用的新复制，因此先置
// skipNextPoll（原子标志）——轮询器下一次检测到剪贴板变化时消费该标志并
// 跳过记录，从而不产生「新条目」、也不用 Swallowpaste 自己的来源覆盖原
// 条目的 source_app/source_name（来源图标与来源应用保持原样）。写入失败
// 时撤销标志，避免下一次真正的外部复制被误吞。
//
// 注意：使用 p.cx（PopupState 持久 scope）而非参数 cx（build 时捕获的
// Dynamic scope）——Dynamic 重建后旧 scope 可能已 disposed，导致
// WriteClipboardItems / SetClipboard 静默失败。p.cx 在 PopupState 生命周期
// 内始终有效。
func (p *PopupState) performAction(cx *core.Scope, target *history.Item, act action) {
	// 标记跳过下一次 poller 检测（写入前置位：写入完成与轮询检测存在
	// 延迟，若写入后才置位，轮询可能先把这次自写内容记成新条目）。
	p.skipNextPoll.Store(time.Now().UnixMilli())
	// 写入失败时撤销标记：标志只应屏蔽「本次自写」的这一次变化。
	onWriteErr := func(err error) {
		if err != nil {
			p.skipNextPoll.Store(0)
		}
	}
	if target.Kind == history.KindFile {
		paths := target.Paths()
		if len(paths) == 0 {
			p.skipNextPoll.Store(0)
			return
		}
		// 旧条目存内核引用路径（/.file/id=...）：写入前解析为真实全路径，
		// 否则目标应用无法定位文件；解析失败（源文件已删等）则跳过该路径，
		// 不写入无效引用。
		resolved := make([]string, 0, len(paths))
		for _, pth := range paths {
			if r := clipboard.ResolveFileReferencePath(pth); r != "" {
				pth = r
			} else if strings.Contains(pth, "/.file/id=") {
				continue
			}
			// 源文件已不存在则跳过（需求4：文件不存在了不复制，其余仍可粘贴）
			if _, err := os.Stat(pth); err != nil {
				continue
			}
			resolved = append(resolved, pth)
		}
		paths = resolved
		if len(paths) == 0 {
			p.skipNextPoll.Store(0)
			return
		}
		// 混合条目（文本 + 文件，第二十八轮）：把**文本与文件一起**写回剪贴板
		// —— 一个 item 同时携带 public.utf8-plain-text（文本）与
		// public.file-url（文件），粘贴到文本框得到文本、粘贴到访达得到文件。
		// 类型名均不含 '/'，nsgo 原样透传（r25 的类型映射坑）。
		if target.IsMixed() {
			p.cx.WriteClipboardItems(mixedClipboardItems(target.Text, paths), onWriteErr)
			p.markCopied(target.ID)
			if act == actionPaste || act == actionPasteWithoutFormatting {
				_ = paste.Paste()
			}
			return
		}
		// 图片文件：写图片内容表示——粘贴到聊天/文档得到图片本身（需求2）。
		if items, ok := imageFileClipboardItems(paths); ok {
			p.cx.WriteClipboardItems(items, onWriteErr)
		} else {
			// 普通文件：写 NSURL 文件引用（writeObjects: NSURL，系统标准路径，
			// 本机实测跨进程可见且被识别为文件）。不用 public.file-url 表示：
			// nsgo 的 PasteboardTypes 把含 '/' 的类型名当 MIME 查 UTType，查
			// 不到就在 clearContents 之前返回错误——剪贴板原封不动，粘贴得到
			// 的仍是旧内容（第二十四轮问题2 的根因）。
			p.cx.WriteClipboardFiles(paths)
		}
		p.markCopied(target.ID)
		if act == actionPaste || act == actionPasteWithoutFormatting {
			_ = paste.Paste()
		}
		return
	}

	if target.Kind == history.KindImage {
		// 图片条目：列表用 ListMeta（不含 ImageData），需按需加载。
		// 缓存命中直接用；未命中同步从 store 加载。
		var imgData []byte
		if data, ok := p.imgCache.get(target.ID); ok && len(data) > 0 {
			imgData = data
		} else {
			data, ok := p.store.GetImage(target.ID)
			if !ok || len(data) == 0 {
				p.skipNextPoll.Store(0)
				return
			}
			imgData = data
		}
		items := []core.ClipboardItem{{
			Representations: []core.ClipboardRepresentation{
				{Type: "public.png", Data: imgData},
			},
		}}
		p.cx.WriteClipboardItems(items, onWriteErr)
		p.markCopied(target.ID)
		if act == actionPaste || act == actionPasteWithoutFormatting {
			_ = paste.Paste()
		}
		return
	}

	if target.Text == "" {
		p.skipNextPoll.Store(0)
		return
	}

	// 无格式粘贴：剥离富文本格式（当前仅纯文本，直接复制）
	p.cx.SetClipboard(target.Text)
	p.markCopied(target.ID)

	if act == actionPaste || act == actionPasteWithoutFormatting {
		// 向之前聚焦的应用发送 ⌘V
		_ = paste.Paste()
	}
}

// markCopied 记一次「重新复制」：刷新 updated_at（条目按时间排到列表最前）、
// copy_count 加一，来源应用与来源名称保持不变（需求3：点击复制项等同于再
// 复制一次，走与正常复制一致的入库逻辑），随后刷新列表。
func (p *PopupState) markCopied(id int64) {
	if p.store == nil || id == 0 {
		return
	}
	p.store.Touch(id)
	p.refresh()
}

// mixedClipboardItems 混合条目（文本 + 文件）的剪贴板内容：第一个 item 同时
// 携带**文本表示**（public.utf8-plain-text）与**文件表示**（public.file-url，
// 数据为 file:// URL 字符串），其余文件各一个 item（仅文件表示）。
//
// 依据（第二十八轮本机实测）：同一 NSPasteboardItem 可同时携带
// public.utf8-plain-text 与 public.file-url 两个表示——跨进程 pbpaste 读到
// 文本、osascript「the clipboard as «class furl»」读到文件路径，粘贴到访达
// 得到文件、粘贴到文本框得到文本。两个类型名均不含 '/'，nsgo 原样透传
// （r25 的类型映射坑）。多文件时按访达习惯每文件一个 item，文本表示放在
// 第一个 item 上。
func mixedClipboardItems(text string, paths []string) []core.ClipboardItem {
	items := make([]core.ClipboardItem, 0, len(paths))
	for i, path := range paths {
		reps := []core.ClipboardRepresentation{}
		if i == 0 && text != "" {
			reps = append(reps, core.ClipboardRepresentation{
				Type: "public.utf8-plain-text",
				Data: []byte(text),
			})
		}
		reps = append(reps, core.ClipboardRepresentation{
			Type: "public.file-url",
			Data: []byte(clipboard.FileURL(path)),
		})
		items = append(items, core.ClipboardItem{Representations: reps})
	}
	return items
}

// imageFileClipboardItems 图片文件条目的剪贴板内容：按文件头魔数识别格式，
// 每个图片写一个 item、含一个图片表示（public.png / public.jpeg /
// public.gif / public.tiff），数据为文件原始字节（无损、格式不变）——
// 粘贴到聊天/文档得到图片本身。全部路径都是图片时返回 items；有任一非图片
// 则返回 false（调用方改写文件引用，粘贴到访达得到文件）。
func imageFileClipboardItems(paths []string) ([]core.ClipboardItem, bool) {
	items := make([]core.ClipboardItem, 0, len(paths))
	for _, path := range paths {
		data, ok := readImageFile(path)
		if !ok {
			return nil, false
		}
		items = append(items, core.ClipboardItem{
			Representations: []core.ClipboardRepresentation{
				{Type: imageDataUTI(data), Data: data},
			},
		})
	}
	return items, len(items) > 0
}

// imageFileMaxBytes 读为图片内容写入剪贴板的体积上限：超大文件只写文件
// 引用（整份图片塞进剪贴板会拖慢写入与粘贴）。
const imageFileMaxBytes = 32 << 20 // 32MB

// readImageFile 读取文件并按文件头魔数判断是否为图片；非图片、读取失败或
// 超过体积上限时返回 false（调用方只写文件引用）。
func readImageFile(path string) ([]byte, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > imageFileMaxBytes {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || imageDataUTI(data) == "" {
		return nil, false
	}
	return data, true
}

// imageDataUTI 按文件头魔数识别图片格式并返回对应 pasteboard 类型；
// 非图片返回空串。类型名均不含 '/'，保证 nsgo 原样透传。
func imageDataUTI(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "public.png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "public.jpeg"
	case len(data) >= 6 && (bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))):
		return "public.gif"
	case len(data) >= 4 && (bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*"))):
		return "public.tiff"
	}
	return ""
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

// ─── 退出清理与排序/主题辅助 ───

// quitCleanup 退出前清理钩子：按设置清除历史与系统剪贴板。
// 在所有 desktop.RequestQuit 调用点（⌘Q / Footer「退出」/ 托盘菜单 Quit）
// 之前调用。
func (p *PopupState) quitCleanup() {
	p.quitCleanupAt(time.Now())
}

// quitCleanupAt 按当前设置执行退出清理（now 便于测试注入时间）：
//   - ClearHistoryOnQuit 开启时清历史：清除天数为 0 走全清未置顶路径；
//     大于 0 只删 updated_at 早于「now - N 天」的未置顶条目
//   - ClearSystemClipboard 开启时清空系统剪贴板
func (p *PopupState) quitCleanupAt(now time.Time) {
	if p.s.ClearHistoryOnQuit {
		if p.s.ClearHistoryDays <= 0 {
			// 0 天 = 全部清除（未置顶）
			p.store.Clear()
		} else {
			cutoff := now.AddDate(0, 0, -p.s.ClearHistoryDays).UnixMilli()
			_, _ = p.store.ClearOlderThan(cutoff)
		}
		p.refresh()
	}
	if p.s.ClearSystemClipboard {
		p.clearSystemPasteboard()
	}
}

// clearSystemPasteboard 清空系统剪贴板。nsgo 无剪贴板 Clear API，走与
// 现有写剪贴板一致的可靠路径（WriteClipboardItems 内部先 clearContents
// 再经 NSPasteboardItem setData 写入）写一个空文本 item——写入前剪贴板
// 旧内容已全部清掉，跨进程表现为剪贴板被清空。
func (p *PopupState) clearSystemPasteboard() {
	items := []core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("")},
		},
	}}
	p.cx.WriteClipboardItems(items)
}

// sortItemsForDisplay 按存储页「排序方式」排展示顺序：置顶条目保持在最前
// 且相对顺序不变，未置顶按 sortBy 排序——last_copy=UpdatedAt 降序（与
// ListMeta 的 SQL 默认顺序一致，防回归）、first_copy=CreatedAt 降序、
// copy_count=CopyCount 降序；并列时以 UpdatedAt 降序为次序。
func sortItemsForDisplay(items []history.Item, sortBy string) []history.Item {
	out := make([]history.Item, len(items))
	copy(out, items)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		// 置顶条目始终排在未置顶之前
		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		// 置顶之间保持原相对顺序（ListMeta 已按 pinned DESC, updated_at
		// DESC 排好，last_copy 时整体与默认顺序一致）
		if a.Pinned {
			return false
		}
		switch sortBy {
		case "first_copy":
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt > b.CreatedAt
			}
		case "copy_count":
			if a.CopyCount != b.CopyCount {
				return a.CopyCount > b.CopyCount
			}
		default: // last_copy（未知值同默认）
		}
		return a.UpdatedAt > b.UpdatedAt
	})
	return out
}

// themeDark 按主题设置决定暗色渲染：dark→暗色、light→亮色、
// 其他（含 system）→跟随系统外观。
func themeDark(theme string, sysDark bool) bool {
	switch theme {
	case "dark":
		return true
	case "light":
		return false
	default:
		return sysDark
	}
}

// hotkeyOrDefault 快捷键设置值规整：去首尾空白并转小写，空串回退默认值。
func hotkeyOrDefault(v, fallback string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return fallback
	}
	return v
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
