// Package ui 的剪贴板历史弹窗：半透明面板，含搜索框、可滚动历史列表与页脚。数据由 poller 异步写入 items 信号，图片/缩略图/来源图标均异步加载后 bump 信号触发补渲染。
package ui

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/paste"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/updater"
)

// ─── 配色常量（Maccy 用系统强调色做选中背景，这里用 macOS 默认蓝色 #0a84ff）───
var (
	// 亮色模式
	textPrimaryLight          = core.RGBA(0x1d1d1f, 1)   // 近黑
	textSecondaryLight        = core.RGBA(0x86868b, 1)   // 灰色辅助文字
	textBadgeLight            = core.RGBA(0x86868b, 1)   // 快捷键徽章
	borderLight               = core.RGBA(0x000000, 0.1) // 分隔线
	emptyTextLight            = core.RGBA(0x86868b, 1)
	panelTintLightHex  uint32 = 0xf2f2f4 // 配合 BackdropRegular 压底但不盖 vibrancy（alpha 来自外观设置）

	// 暗色模式
	textPrimaryDark          = core.RGBA(0xf5f5f7, 1)
	textSecondaryDark        = core.RGBA(0x98989d, 1)
	textBadgeDark            = core.RGBA(0x98989d, 1)
	borderDark               = core.RGBA(0xffffff, 0.1)
	emptyTextDark            = core.RGBA(0x98989d, 1)
	panelTintDarkHex  uint32 = 0x1e1e20 // 同上

	// 选中样式（强调色）
	accentBg     = core.RGBA(0x0a84ff, 0.8) // 系统蓝色 0.8 透明度
	accentText   = core.RGBA(0xffffff, 1)   // 白色前景
	accentRadius = core.Points(4)           // 选中圆角 4pt
)

// popupDragState 面板拖动把手的手势会话状态：起点快照 + 节流器 + 方向标记。
// 仅在 panel.go 的 buildResizeHandle/dragY/dragDeltaY/targetH 中引用。
type popupDragState struct {
	// dragStartPage/dragStartH 把手手势会话起点快照：PagePosition.Y 参照值与面板起始高度。任何随面板高度移动的参照系都会反馈振荡。
	startPage float64
	startH    float64
	// placeTop 拖拽会话内的方向快照：GestureBegan 时从 expandTop 取值，会话内固定
	placeTop bool
	// throttle 拖动节流器：GestureChanged 按间隔放行 Set
	throttle dragThrottle
}

// popupQueueState 序列粘贴队列状态：队内条目 + 信号 + 推进中暂存。
// 仅在 popup.go 的 queue* 方法中引用。
type popupQueueState struct {
	// queue 队内条目（仅主循环访问）
	items []history.Item
	// sig 剩余条数信号供页脚徽标跟踪刷新
	sig *core.Signal[int]
	// taken/takenAt 队列推进中暂存的条目与时间：写板或模拟键失败时回插队首防丢失（5 秒窗口防残留误回插）
	taken   *history.Item
	takenAt time.Time
}

// popupUpdateState 更新窗口状态：更新对话/窗口生命周期与代次管理。
// 仅在 update_dialog.go 中引用（P4-5.1 拆分，P7-8.3 使用 auxiliaryWindow 管理窗口生命周期）。
type popupUpdateState struct {
	// dialog 更新窗口状态（非 nil 时窗口已打开）
	dialog *updateDialogState
	// aw 窗口生命周期管理器（scope + window）
	aw auxiliaryWindow
	// sig 跟踪窗口状态建立/销毁，驱动更新窗口内容重渲染
	sig *core.Signal[bool]
	// gen 窗口代次：窗口重建后递增，丢弃旧窗口下载 goroutine 的过期回调
	gen int
}

// popupImageState 图片缓存与预载状态：图片二进制就绪 bump 信号、去抖定时器、显示代次、LRU 缓存。
// 在 rows.go / preview.go / panel.go / popup.go 中引用（P4-5.1 拆分）。
type popupImageState struct {
	// bump 图片二进制就绪 bump 计数：图片按需经 store.GetImage 异步加载，完成后 +1 触发行/预览重渲染
	bump *core.Signal[int]
	// pendingBump/bumpTimer 图片就绪去抖（r100 H2）：主循环内累计，100ms 窗口统一 bump 一次
	pendingBump int
	bumpTimer   *time.Timer
	// bumpGen 面板显示代次：隐藏后递增，丢弃隐藏前的延迟图片 bump
	bumpGen int
	// cache 图片二进制 LRU 缓存（上限 imageCacheMax 张）：条目仅存 ImageW/ImageH 元数据，图片按需加载避免常驻内存
	cache *imageCache
}

// PopupState holds the UI state for the clipboard popup.
//
// 设计改进备注（P4-5.1）：结构体按职责拆分为子结构体——drag（拖动会话状态）、
// queue（序列粘贴队列）和 update（更新窗口状态）已拆出，后续迭代可继续拆分 ignoreState 等。
type PopupState struct {
	cx       *core.Scope
	store    *history.Store
	s        settings.Settings
	panel    *core.Window
	selector *base.Selection
	// panelScope 面板自己的 scope（其 env 在窗口创建后才填 NativeWindow，用于取面板原生窗口句柄）
	panelScope *core.Scope
	// nativeWindow 面板原生窗口句柄（macOS 为 NSWindow，Windows 为 HWND）
	nativeWindow panelWindowHandle

	// trayIcons 亮/暗托盘应用图标字节对：系统主题切换时按 dark() 选择
	trayIcons TrayIcons
	// trayBaseTooltip 托盘基础提示文案：暂停/热键失败状态在其后追加
	trayBaseTooltip string
	// hotkeyScope 全局热键注册作用域：设置变更时整体 Dispose 重建实现运行时重注册
	hotkeyScope *core.Scope
	// hotkeyErrs 各热键注册失败原因（主循环读写）：非空时同步到托盘与关于页
	hotkeyErrs map[string]string
	// saveFailed 设置写盘失败标记（主循环读写，L9）：true 时托盘 tooltip 追加提示，成功保存后复位
	saveFailed bool

	// aboutIcon 应用主图标 PNG（app.go embed 注入）：关于窗口顶部展示
	aboutIcon []byte

	// updResult 检查更新结果（关于窗口响应式展示）：Text 为展示文本，URL 非空时点击打开发布页
	updResult *core.Signal[updateResult]

	// updater 更新器实例（检查/下载/安装/重启），由 app.go 注入
	updater *updater.Updater

	// update 更新窗口状态（P4-5.1 拆分为 popupUpdateState 子结构体）
	update popupUpdateState

	// 附属窗口（关于 / 偏好设置），窗口作用域随打开创建、关闭释放（P7-8.3：使用 auxiliaryWindow 统一管理生命周期）
	about auxiliaryWindow
	prefs auxiliaryWindow

	// Signals
	items   *core.Signal[[]history.Item]
	search  *core.Signal[string]
	preview *core.Signal[bool] // 左侧预览面板开关
	// hint 底部临时提示（r132 ③ 批量复制跳过非文本条目时显示）
	hint *core.Signal[string]

	// iconReady 应用图标扫描表就绪信号（表异步构建，秒级）：就绪后触发行重渲染补画来源图标（sourceIcon 跟踪读取该信号）
	iconReady *core.Signal[bool]
	// namesReady 应用显示名表就绪信号（应用级单例）：偏好设置忽略应用列表据此刷新
	namesReady *core.Signal[bool]
	// hotkeyWarn 热键注册失败提示（关于窗口响应式展示，空串表示正常）
	hotkeyWarn *core.Signal[string]
	// iconBump 单应用图标就绪 bump 计数：WarmPNG 异步加载完成后 +1 触发行重渲染补画图标
	iconBump *core.Signal[int]

	// image 图片缓存与预载状态（P4-5.1 拆分为 popupImageState 子结构体）
	image popupImageState

	// ignoreMu 保护 IgnoredSourceApps 跨 goroutine 读写：poller 后台 goroutine 经 IgnoredSource 读，UI 线程增删写
	ignoreMu sync.Mutex
	// 忽略内容正则的编译缓存（r139）：名单变化时脏检查重编译一次，轮询 tick 复用，避免每 tick 重编译
	patternsCache    []*regexp.Regexp
	patternsCacheSrc []string

	// preloadStop 预载取消标记（r103 H1）：hide 时置位，后台预载 goroutine 每轮检查退出，防跨 Clear 重填缓存
	preloadStop atomic.Bool

	// 序列粘贴队列（r108 ⑧）：拆分为 popupQueueState 子结构体
	queue popupQueueState

	// previewReveal 敏感条目「显示原文」临时切换（能力扩展 15）：仅当前预览会话有效，切条目重置
	previewReveal *core.Signal[bool]
	// revealItemID 上次 reveal 所属条目 ID：切条目时重置 previewReveal
	revealItemID int64

	// pasteFn 模拟粘贴按键注入点：默认 paste.Paste，测试替换为空操作（避免测试向真实前台发 ⌘V）
	pasteFn func() error

	// deps 平台依赖注入点（P7-8.4）：生产走真实调用，测试注入 mock 避免副作用
	deps PlatformDeps

	// panelH 面板最大高度信号：底部拖动把手实时 Set 驱动内容根 MaxHeight 重排（FitContent 面板高 = min(内容高, MaxHeight)）；启动取 clamp(s.PopupHeight)
	panelH *core.Signal[float64]

	// panelNowH 面板当前内容高（pt，根容器 OnLayout 实测回填）：预览列 MaxHeight 与预览图片高度按它自适应，使预览开合不改变 FitContent 测量高；同值 Set 去重布局反馈环收敛。
	panelNowH *core.Signal[float64]

	// drag 面板拖动把手的手势会话状态（P4-5.1 拆分为 popupDragState 子结构体）
	drag popupDragState

	// 设置变更信号：UI 结构/内容字段变化后 Set 触发主面板重建（r132 ①改版本号计数：Settings 加切片字段后不再 comparable）
	settingsSig *core.Signal[int]
	// prefsSig 设置页专用重建信号（P7-8.1）：任意设置落盘后 bump，仅设置页 Dynamic 跟踪
	prefsSig *core.Signal[int]
	// appearanceSig 外观类设置变更信号（P7-8.1）：外观字段变化时递增，供样式级响应更新（见 reloadSettings）。
	appearanceSig *core.Signal[int]

	// cycle 模式状态（规范 §11）
	cycleActive bool      // 弹窗已打开且修饰键仍按住
	cycleMods   modifiers // 进入 cycle 时的修饰键状态

	// shownFired 面板显示钩子已触发标记：preview/search/settings 等信号变化会重建整棵面板树并重新执行 watchShown，不去重会把刚展开的预览经 onPanelShown→resetForShow 立即关闭
	shownFired bool

	// 预览自动展开定时器（规范 §7）：光标停留超过延迟后展开预览
	previewTimer func() bool

	// batchHideGen 批量复制隐藏定时器代次：每次打开面板 +1，定时器回调检查代次是否匹配才执行隐藏，防止旧定时器误关新打开的面板
	batchHideGen int

	// storeClosed 数据库已关闭标记：quitCleanup 多次调用时只关闭一次
	storeClosed bool

	// 暂停状态（规范 §3）：ignoreEvents 开启时图标呈禁用态
	paused     *core.Signal[bool] // 暂停记录（⌥单击语义）
	ignoreNext *core.Signal[bool] // 仅忽略下一次复制（⌥⇧单击语义）

	// skipNextPoll 用户从列表点击复制时置位，让 poller 跳过下一次剪贴板变化检测——避免覆盖原条目的 source_app/source_name；atomic（UI goroutine 写、poller goroutine 读+清），存 Unix 毫秒时间戳按 skipNextPollWindow 过期。
	skipNextPoll atomic.Int64

	// 托盘图标：面板根据其位置左对齐或右对齐
	tray *desktop.Tray

	// alignRight 面板右对齐信号：优先左对齐（false），仅当左对齐后面板左缘会超出屏幕左边界时才 Set(true)；根容器 StyleFunc 跟踪读它切换 Direction。
	alignRight *core.Signal[bool]

	// expandTop 面板向上展开信号（r86）：托盘图标在屏幕下半时为 true（PlaceTop），上半为 false（PlaceBottom）；showAligned 每次重摆时更新，拖拽把手按它翻转高度方向。
	expandTop *core.Signal[bool]

	// listRef 列表 Ref：用于 base.List 的程序化滚动定位
	listRef *core.Ref

	// menuRow 正在弹右键菜单的行（条目 ID，-1 无）：行高亮与菜单开合真值源，复位统一走 clearMenuRow（refresh / updateAfterCopy / hideCleanup / 过滤重建）；rows.go withContextMenu 另与实例级 opened 信号门控，防行实例重建残留
	menuRow *core.Signal[int64]

	// 鼠标横向推动跟踪：以「鼠标进入该行时的位置」为锚点测此后净水平位移，只有明确朝预览方向推动足够距离才展开预览；用净位移（来回移动互相抵消）不会被随机移动触发，mouseAnchorValid=false 表示尚未建立锚点
	mouseAnchorValid bool
	mouseAnchorX     float64
	mouseAnchorY     float64
	mouseAnchorRowID int64

	// 检查更新进行中标志（仅主循环读写）：防手动点击与自动检查并发重复请求
	checking bool

	// intervalMS 当前剪贴板轮询间隔（毫秒）：原子读写，供轮询器后台调度动态获取最新设置
	intervalMS atomic.Int64
}

// updateResult 检查更新的展示状态。
type updateResult struct {
	Text    string
	Version string               // 新版本 tag（如 v0.1.3），有值时表示发现新版本
	Release *updater.ReleaseInfo // 完整发布信息，用于更新对话框
}

// reloadSettings 重新加载设置文件并更新 UI 状态（设置保存后即时生效）。
func (p *PopupState) reloadSettings() {
	old := p.s
	newS := settings.Load()
	// 持 ignoreMu 替换 p.s：poller 经 IgnoredSource 等并发读切片字段，无锁替换存在竞态（P1-2.1 修复）
	p.ignoreMu.Lock()
	p.s = newS
	p.ignoreMu.Unlock()
	p.intervalMS.Store(int64(p.s.CheckIntervalMS))
	// 开机自启开关变更即时生效：同步系统登录项注册（文档第 13 项）。
	if p.s.LaunchAtLogin != old.LaunchAtLogin {
		p.deps.SetLaunchAtLogin(p.cx, p.s.LaunchAtLogin)
	}
	// 更新通道/版本轨道保存后即时生效：按新配置重建检查器（下载 URL 由检查结果携带通道前缀）。
	// 修复 r80：此前 Checker 仅在应用启动时创建，运行中改通道需重启才生效。
	if p.updater != nil {
		p.updater.Channel = p.s.UpdateChannel
		p.updater.Checker = updater.NewChecker(p.s.UpdateChannel, p.s.UpdateTrack)
	}
	// 主题切换即时生效：cx.SetAppearance 设置应用级外观（影响原生控件：标题栏、滚动条、Switch/Select/Input 等），
	// 须在 settingsSig.Set 触发 UI 重建之前调用，使重建后的原生控件以新外观渲染。
	p.cx.SetAppearance(themeAppearance(p.s.Theme))
	// 菜单栏图标切换即时生效
	p.applyMenuIcon()
	// 热键设置变更即时生效：整体重建热键注册作用域实现运行时重注册
	if old.Hotkey() != p.s.Hotkey() || old.PasteQueue != p.s.PasteQueue || old.PasteQueueHotkey != p.s.PasteQueueHotkey {
		p.registerHotkeys(p.cx)
	}
	// P7-8.1：外观字段变化时额外触发 appearanceSig 供样式级响应更新（衬底色等）；
	// settingsSig 收窄为仅 UI 结构/内容字段变化时 bump，其余字段由外观 restyle 或副作用直接生效。
	if p.appearanceSig != nil && (old.Theme != p.s.Theme || old.PanelOpacity != p.s.PanelOpacity ||
		old.MenuIcon != p.s.MenuIcon || old.ImageHeight != p.s.ImageHeight ||
		old.PopupWidth != p.s.PopupWidth || old.PopupHeight != p.s.PopupHeight ||
		old.ShowTitle != p.s.ShowTitle || old.ShowFooter != p.s.ShowFooter ||
		old.ShowAppIcons != p.s.ShowAppIcons) {
		p.appearanceSig.Set(p.appearanceSig.Get() + 1)
	}
	// UI 结构/内容字段：主面板 Dynamic/渲染闭包读取的设置字段，变化才触发整树重建（P7-8.1）
	if old.SearchMode != p.s.SearchMode || old.SortBy != p.s.SortBy ||
		old.PasteQueue != p.s.PasteQueue || old.ShowTitle != p.s.ShowTitle ||
		old.ShowFooter != p.s.ShowFooter || old.ShowAppIcons != p.s.ShowAppIcons ||
		old.ImageHeight != p.s.ImageHeight || old.PopupWidth != p.s.PopupWidth ||
		old.PopupHeight != p.s.PopupHeight {
		p.settingsSig.Set(p.settingsSig.Get() + 1)
	}
	p.prefsSig.Set(p.prefsSig.Get() + 1)
	p.refresh()
}

// themeAppearance 将主题设置值映射为 nsgo Appearance 常量：
// dark→AppearanceDark、light→AppearanceLight、system 及未知值→AppearanceSystem。
func themeAppearance(theme string) core.Appearance {
	switch theme {
	case "dark":
		return core.AppearanceDark
	case "light":
		return core.AppearanceLight
	default:
		return core.AppearanceSystem
	}
}

// ─── 面板高度拖动 ───

// NewPopupPanel creates and opens (hidden) the popup panel.
func NewPopupPanel(cx *core.Scope, store *history.Store, s settings.Settings) *PopupPanel {
	// 启动即应用主题设置到 nsgo（与 reloadSettings 保存后的调用同口径）。
	// 否则树级外观缺省跟随系统：系统暗色 + 应用浅色主题时，nsgo 原生控件
	// （Input/Select/文字色等按 cx.Palette 在 Theme.Light/Dark 中选取）按暗色
	// 调色板渲染，叠在自绘亮色界面（p.dark=false 的灰底白卡等）上明暗混搭。
	cx.SetAppearance(themeAppearance(s.Theme))
	state := &PopupState{
		cx:       cx,
		store:    store,
		s:        s,
		selector: base.NewSelection(cx, true), // 多选（r132 ③）：List 原生 ⌘ 点选 / ⇧ 连选依赖 Multiple
	}
	state.intervalMS.Store(int64(s.CheckIntervalMS))
	// 列表只取元数据不含图片二进制：图片经 imageData 按需加载 + image.cache LRU 缓存，避免大量图片常驻内存
	state.items = core.NewSignalFunc(cx, store.ListMeta(s.MaxItems), nil)
	state.search = core.NewSignal(cx, "")
	state.preview = core.NewSignal(cx, false)
	state.hint = core.NewSignal(cx, "")
	// 后台周期更新检查（L2 修复）：不依赖面板显示，每 24h 静默检查一次
	state.armAutoUpdateCheck()
	state.alignRight = core.NewSignal(cx, false)
	state.expandTop = core.NewSignal(cx, false)
	state.menuRow = core.NewSignal(cx, int64(-1))
	state.settingsSig = core.NewSignal(cx, 1)
	// 设置页专用重建信号（P7-8.1）
	state.prefsSig = core.NewSignal(cx, 1)
	// 外观类设置变更信号（P7-8.1）
	state.appearanceSig = core.NewSignal(cx, 1)
	// 敏感条目「显示原文」临时切换（能力扩展 15）
	state.previewReveal = core.NewSignal(cx, false)
	// 暂停状态信号（规范 §3）
	state.paused = core.NewSignal(cx, s.IgnoreEvents)
	state.ignoreNext = core.NewSignal(cx, s.IgnoreOnlyNextEvent)
	// 图标表就绪信号 + 回调注册：回调可能在后台扫描 goroutine 触发，必须经 cx.Post 回主循环再 Set（Set 仅限主循环调用）
	state.iconReady = core.NewSignal(cx, false)
	state.namesReady = core.NewSignal(cx, false)
	state.hotkeyWarn = core.NewSignal(cx, "")
	// 单应用图标异步加载就绪 bump：WarmPNG 完成后 +1 触发行重渲染
	state.iconBump = core.NewSignal(cx, 0)
	state.updResult = core.NewSignal(cx, updateResult{})
	state.update.sig = core.NewSignal(cx, false)
	// 序列粘贴队列徽标信号（r108 ⑧）
	state.queue.sig = core.NewSignal(cx, 0)
	// 模拟粘贴按键（r108 ⑥）：真实环境走平台实现，测试经 newTestPopupState 注入空操作
	state.pasteFn = paste.Paste
	// 平台依赖注入（P7-8.4）：生产走真实调用，测试注入 mock
	state.deps = defaultPlatformDeps{}
	state.deps.SetIconReadyCallback(func() {
		cx.Post(func() { state.iconReady.Set(true) })
	})
	// 单应用图标异步加载就绪回调：WarmPNG 完成后 bump 触发行重渲染
	state.deps.SetPNGReadyCallback(func(string) {
		cx.Post(func() { state.iconBump.Set(state.iconBump.Get() + 1) })
	})
	// 应用显示名表就绪回调：仅注册一次，避免偏好设置反复打开覆盖回调导致旧状态泄漏
	state.deps.SetNamesReadyCallback(func() {
		cx.Post(func() { state.namesReady.Set(true) })
	})
	// 图片二进制就绪 bump 信号 + LRU 缓存
	state.image.bump = core.NewSignal(cx, 0)
	state.image.cache = newImageCache(imageCacheMax)
	// 面板最大高度：启动取设置值并钳制到可拖动区间
	state.panelH = core.NewSignal(cx, clampPanelH(s.PopupHeight))
	// 面板当前内容高：根容器 OnLayout 实测回填（见字段注释）
	state.panelNowH = core.NewSignal[float64](cx, 0)

	content := func(cx *core.Scope) core.Node {
		// 快捷键注册在面板内容作用域：仅面板聚焦时生效（§12.2）
		state.bindKeys(cx)
		// 保存面板自己的 scope：其 env 在窗口创建后才填 NativeWindow，句柄需在显示时取
		state.panelScope = cx
		return state.buildContent(cx)
	}

	// Width/Height 是 FitContent 的尺寸上限：预览开时内容宽 = 主列 + 预览列，上限必须抬到两者之和否则预览开被钳回挤压主界面；Height 传 panelMaxH 宽松上限（不引用启动快照，运行时高度由内容根 MaxHeight/panelH 信号驱动）。两者另加阴影边距（panelShadowPad×2），无边距上限会挤掉阴影留白。
	// Material 必须在面板创建时指定：Windows 的 DWM backdrop 需窗口创建即带材质，之后无法再变透明。
	panel := desktop.OpenPanel(cx, desktop.PanelOptions{
		Width:       core.Points(s.PopupWidth + previewWidthPt + 2*panelShadowPad),
		Height:      core.Points(panelMaxH + 2*panelShadowPad),
		FitContent:  true,
		Transparent: true,
		HideOnBlur:  true,
		Material:    panelWindowMaterial(),
	}, content)

	panel.Hide()
	state.panel = panel
	return &PopupPanel{Window: panel, state: state}
}

// clearMenuRow 复位右键菜单行（menuRow 为菜单开合与行高亮唯一真值源）：列表重建或面板隐藏后统一经此复位，防残留无菜单蓝底行或未经右键自动弹出的菜单。
func (p *PopupState) clearMenuRow() { p.menuRow.Set(-1) }

// refresh reloads items from the store and updates the signal.
func (p *PopupState) refresh() {
	// 按存储页「排序方式」排展示顺序（置顶保持在最前）；last_copy 与 ListMeta 的 SQL 默认顺序（pinned DESC, updated_at DESC）一致
	p.items.Set(sortItemsForDisplay(p.store.ListMeta(p.s.MaxItems), p.s.SortBy))
	p.clearMenuRow() // 菜单受控于 menuRow：刷新重列后复位同时卸载弹层
}

// ─── 颜色辅助方法 ───
// 暗色判定统一走 dark()：系统外观变化只下发到窗口 surface 树环境，面板须读自身窗口环境。

func (p *PopupState) dark() bool {
	if p.panelScope != nil {
		return p.panelScope.Dark()
	}
	return p.cx.Dark()
}

func (p *PopupState) textPrimary() core.Color {
	if p.dark() {
		return textPrimaryDark
	}
	return textPrimaryLight
}

func (p *PopupState) textSecondary() core.Color {
	if p.dark() {
		return textSecondaryDark
	}
	return textSecondaryLight
}

func (p *PopupState) textBadge() core.Color {
	if p.dark() {
		return textBadgeDark
	}
	return textBadgeLight
}

func (p *PopupState) borderColor() core.Color {
	if p.dark() {
		return borderDark
	}
	return borderLight
}

func (p *PopupState) emptyTextColor() core.Color {
	if p.dark() {
		return emptyTextDark
	}
	return emptyTextLight
}

// panelOpacity 主界面透明度（外观设置 PanelOpacity，默认 0.35，范围 0.30-1.00）：越界值回退默认（UI 保存已钳制，此处兜底配置文件手改）。
func (p *PopupState) panelOpacity() float32 {
	v := p.s.PanelOpacity
	if v < 0.3 || v > 1 {
		v = 0.35
	}
	return float32(v)
}

// panelEdgeShadow 报告面板是否需自绘四边外阴影：仅无磨砂材质平台且窗口支持透明时启用（不可透明则留白无意义）。
func (p *PopupState) panelEdgeShadow() bool {
	return panelHasEdgeShadow() && !panelTintOpaqueFallback(p.cx)
}

// panelTint 面板衬底色：叠加在毛玻璃上让列表区域更有实体感；
// alpha 来自外观设置「主界面透明度」（默认 0.35）× 平台系数（仅 Linux 视图级模糊较弱需提高不透明感，macOS/Windows 为 1.0 完全跟随设置）；
// 平台不支持透明窗口时（无合成器等）退化为不透明，浅底浅字会看不清。
func (p *PopupState) panelTint() core.Color {
	alpha := p.panelOpacity() * panelTintScale()
	if alpha > 1 {
		alpha = 1
	}
	if panelTintOpaqueFallback(p.cx) {
		alpha = 1
	}
	if p.dark() {
		return core.RGBA(panelTintDarkHex, alpha)
	}
	return core.RGBA(panelTintLightHex, alpha)
}

// ─── 内容构建 ───

// buildContent constructs the popup's view tree: Header（搜索区）→ 历史列表 → Footer（页脚）；preview/alignRight 不在 Dynamic 中直接读取（会触发整树重建），改由 rootStyleFunc 跟踪读只做 restyle 不重建子树，外层 Dynamic 只跟踪 settingsSig。
func (p *PopupState) buildContent(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		// 读取 settingsSig 使设置变化（reloadSettings）时整体重建，让 p.s 新值生效
		p.settingsSig.Get()
		filtered := core.NewMemoFunc(cx, func() []history.Item {
			q := p.search.Get()
			all := p.items.Get()
			if q == "" {
				return all
			}
			return clipboard.FilterItems(all, q, p.s.SearchMode)
		}, nil)

		// 主列：Header（搜索区）→ 历史列表 → Footer（页脚）→ 拖动把手（按展开方向放拉伸边）：
		// PlaceTop（图标下半屏、向上拖变高）把手在面板顶部；PlaceBottom（图标上半屏、向下拖变高）把手在面板底部（r88）。
		// expandTop 在 Dynamic 内读取：仅方向翻转时整树重建（图标跨半屏移动才发生，低频可接受）。
		resizeHandle := p.buildResizeHandle()
		mainChildren := []core.Node{
			p.buildHeader(cx),
			p.buildList(cx, filtered),
			p.buildFooter(cx),
			p.buildHint(),
			// 可见性哨兵（零尺寸，不占布局）：面板每次显示时刷新数据、光标置顶并左对齐重摆——覆盖托盘 Panel 直显这条无 Go 回调的路径
			p.watchShown(),
		}
		if p.expandTop != nil && p.expandTop.Get() {
			mainChildren = append([]core.Node{resizeHandle}, mainChildren...)
		} else {
			mainChildren = append(mainChildren, resizeHandle)
		}

		// 主列容器固定宽：主界面宽度任何时候不变——预览关时面板=主列宽；预览开时预览列在主列侧扩展，主列宽不受预览开关影响（FitContent 按固定宽取面板宽）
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

		// 内层磨砂卡片：毛玻璃配置按平台分化（panel_glass_*.go）——
		// macOS 走 NSVisualEffectView material（behindWindow 模糊桌面），Windows/Linux 走视图级 BackdropFilters 模糊窗口内内容。
		// panelTint 叠在毛玻璃上压色，alpha 含平台系数，保证文字对比度。
		glassMaterial, glassFilters := panelGlassStyle()
		card := core.View{
			Style: core.Style{
				Direction:        core.Column,
				FlexGrow:         1,
				CornerRadius:     12,
				Overflow:         core.Hidden,
				MinWidth:         core.Pt(320),
				MaxWidth:         core.Pt(core.Points(float64(p.s.PopupWidth) + previewWidthPt + 10)),
				Background:       p.panelTint(),
				BackdropMaterial: glassMaterial,
				BackdropFilters:  glassFilters,
			},
			// 根容器样式函数：在 renderEffect 中执行，跟踪读 preview/alignRight/panelH/appearanceSig——这些信号变化只触发本节点 restyle+markLayout，不重建子树（预览开关丝滑，P7-8.1：外观变化只 restyle）
			StyleFunc: p.rootStyleFunc,
			// 实测面板内容高回填 panelNowH（预览列 MaxHeight 与预览图片高度自适应的数据源）；OnLayout 仅在移动/改尺寸后触发，同值 Set 去重不形成反馈环
			OnLayout: func(b core.Bounds) { p.panelNowH.Set(float64(b.Size.Height)) },
			Children: []core.Node{mainColumn, previewBranch},
		}
		if !p.panelEdgeShadow() {
			return card
		}
		// 无磨砂材质：卡片外让出透明边距画双层外阴影（近层定形、远层扩散），区分面板与桌面边界
		card.Style.Shadows = []core.BoxShadow{
			{Offset: core.Point{Y: 2}, Blur: 4, Color: core.RGBA(0x000000, 0.30)},
			{Offset: core.Point{Y: 5}, Blur: 12, Color: core.RGBA(0x000000, 0.25)},
		}
		return core.View{
			Style:    core.Style{Direction: core.Column, Padding: core.Symmetric(panelShadowPad, panelShadowPad)},
			Children: []core.Node{card},
		}
	})
}

// rootStyleFunc 根容器样式函数：StyleFunc 在 renderEffect 中执行，跟踪读 preview/alignRight/panelH/appearanceSig 信号，变化只触发本节点 restyle+markLayout 不重建子树（解决 preview.Set 整树重建导致的预览闪动与拖动卡顿；P7-8.1：appearanceSig 跟踪外观变化使衬底色只 restyle）。
func (p *PopupState) rootStyleFunc() core.Style {
	if p.appearanceSig != nil {
		p.appearanceSig.Get() // 跟踪外观信号：PanelOpacity/Theme 等变化时 restyle 衬底色
	}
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

// buildHeader 创建搜索区：[🔍 搜索...] [装饰图标] 一行，无边框融入毛玻璃背景，下方细分隔线。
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

	// 清空历史入口（r132 ②）：走「清除」同款确认弹窗；无未置顶条目时隐藏
	if len(p.items.Get()) > 0 {
		children = append(children, base.Button{
			TestID:  "clearHistory",
			OnPress: func(core.PressEvent) { p.clearUnpinned() },
			Style:   core.Style{Cursor: core.CursorPointer},
			Children: []core.Node{core.Icon{
				SVG:   lucide.Trash(),
				Label: "清空历史",
				Style: core.Style{FontSize: 14, Color: p.textSecondary()},
			}},
		})
	}

	// 右侧预览开关按钮：点击在主界面左侧展开预览面板
	children = append(children, base.Button{
		TestID:   "previewToggle",
		Selected: func() bool { return p.preview.Get() },
		OnPress:  func(core.PressEvent) { p.togglePreview() },
		Style:    core.Style{Cursor: core.CursorPointer},
		Children: []core.Node{core.Icon{
			SVG:   lucide.PanelLeft(),
			Label: "预览",
			Style: core.Style{FontSize: 14, Color: p.textSecondary()},
		}},
	})

	// 搜索区容器：上下横线全部去掉（r92），与列表的分隔感改由列表区上下内阴影承担
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			Padding:    core.Symmetric(6, 12),
			Gap:        8,
			AlignItems: core.AlignCenter,
		},
		Children: children,
	}
}

// ─── 鼠标横向推动自动展开预览 ───

const (
	// mouseMoveExpandDistance 触发自动展开预览所需的净水平位移（pt）：以进入该行时的位置为基准朝预览将要出现的一侧推动这么远才展开；60pt ≈ 主列宽的 1/6，是「明确意图」而非随手晃动的量级
	mouseMoveExpandDistance = 60.0

	// mouseMoveVerticalTolerance 允许的垂直偏移（pt）：判定期间上下漂移超过此值说明在纵向浏览列表（或滚动），重新锚定不再累计
	mouseMoveVerticalTolerance = 20.0
)

// ─── 预览面板 ───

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

// footerMenuItem 构造页脚一行菜单项：左文字（按钮）右快捷键，trailing 为右侧附加节点（如更新版本 badge）。
// 从 buildFooter 内联闭包提取为独立方法（P4-5.2 可读性改进）。
func (p *PopupState) footerMenuItem(label string, labelColor core.Color, shortcut string, onPress func(core.PressEvent), trailing ...core.Node) core.Node {
	// nsgo 的 Button 外观由 Style+Children 决定，Label 仅无障碍用，菜单文字必须作为 Children 提供
	row := []core.Node{
		base.Button{
			Label:   label,
			OnPress: onPress,
			// 左 Margin 4pt 使 footer 文字与列表行图标左边缘对齐（两边均合计 10pt）
			Style: core.Style{FlexGrow: 1, Margin: core.Edges{Left: 4}, Cursor: core.CursorPointer},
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
	row = append(row, trailing...)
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

// buildFooter 创建页脚：4 行纵排（清除 ⌥⌘⌫ / 偏好设置... ⌘, / 关于 / 退出 ⌘Q），左菜单文字右快捷键，无分隔边框。
func (p *PopupState) buildFooter(cx *core.Scope) core.Node {
	if !p.s.ShowFooter {
		return core.View{}
	}

	footerColor := p.textPrimary() // 参考图：菜单文字全部近黑色

	// 修饰键互换（规范 §9）：按住 ⌘⌥⇧ 时「清除」原位切换为「全部清除」，松开恢复
	clearLabel, clearShortcut := "清除", "⌥⌘⌫"
	clearAction := func(core.PressEvent) { p.clearUnpinned() }
	if p.clearAllChordHeld() {
		clearLabel, clearShortcut = "全部清除", "⌘⌥⇧⌫"
		clearAction = func(core.PressEvent) { p.clearAll() }
	}

	// 序列队列徽标行（r108 ⑧）：队列非空时显示剩余条数，点击清空；跟随 queueSig 变化自动刷新
	var footerItems []core.Node
	if label, ok := p.queueBadgeLabel(); ok {
		footerItems = append(footerItems, p.footerMenuItem(label, footerColor, "", func(core.PressEvent) { p.queueClear() }))
	}

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			// 与 buildList 的 ListStyle.Padding 对齐：上下 4，左右 4
			Padding: core.Symmetric(4, 4),
			Gap:     0,
		},
		Children: append(footerItems, []core.Node{
			// 清除 / 全部清除（修饰键互换）
			p.footerMenuItem(clearLabel, footerColor, clearShortcut, clearAction),
			// 偏好设置... ⌘, — 打开偏好设置窗口
			p.footerMenuItem("偏好设置...", footerColor, "⌘,", func(core.PressEvent) {
				p.openPreferences()
			}),
			// 关于 — 打开关于窗口；发现新版本时右侧显示可点击的版本号 badge（打开更新对话框）。
			// Dynamic 跟踪 updResult：检查结果变化时本行随之重建。
			core.Dynamic(func(cx *core.Scope) core.Node {
				onPress := func(core.PressEvent) { p.openAbout() }
				if res := p.updResult.Get(); res.Release != nil {
					badge := base.Button{
						TestID:  "footerUpdateBadge",
						OnPress: func(core.PressEvent) { p.openUpdateDialog(res.Release) },
						Style:   core.Style{FontSize: 13, Padding: core.Symmetric(0, 4), CornerRadius: core.Points(4), Cursor: core.CursorPointer},
						Children: []core.Node{
							core.Text{Content: res.Version, Style: core.Style{FontSize: 13, Color: core.RGBA(0x0a84ff, 1)}},
						},
					}
					return p.footerMenuItem("关于", footerColor, "", onPress, badge)
				}
				return p.footerMenuItem("关于", footerColor, "", onPress)
			}),
			// 退出——退出前按设置清理历史/系统剪贴板
			p.footerMenuItem("退出", footerColor, "⌘Q", func(core.PressEvent) {
				p.quitCleanup()
				p.CloseStore()
				p.deps.RequestQuit(p.cx)
			}),
		}...),
	}
}

// ─── 选择语义（规范 §10）───

// action 是选中条目时执行的动作（规范 §10：由当前按住的修饰键与两个设置开关共同决定）。
type action int

const (
	actionCopy                   action = iota // 复制
	actionPaste                                // 复制并粘贴
	actionPasteWithoutFormatting               // 复制并粘贴纯文本
	actionQueueAdd                             // 加入序列粘贴队列（r108 ⑧）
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

// heldModifiers 读取当前按住的修饰键（⌥ / ⇧）；core.KeyHeld 是 tracked read，修饰键变化触发重渲染，徽章随之实时切换。
func (p *PopupState) heldModifiers() modifiers {
	return modifiers{
		alt:   core.KeyHeld(p.cx, "alt"),
		shift: core.KeyHeld(p.cx, "shift"),
	}
}

// clearAllChordHeld 报告 Clear all 的修饰键（⌘⌥⇧）是否按住（规范 §9），按住时页脚「清除」原位切换为「全部清除」；core.KeyHeld 是 tracked read，修饰键变化触发重渲染。
func (p *PopupState) clearAllChordHeld() bool {
	return core.KeyHeld(p.cx, "meta") && core.KeyHeld(p.cx, "alt") && core.KeyHeld(p.cx, "shift")
}

// actionFor 按 §10 矩阵返回当前修饰键与设置下的动作：无修饰键（⏎/单击）由 PasteAutomatically/PasteWithoutFormatting 决定，有修饰键按矩阵执行，未定义组合返回 actionNone。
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

	// 有修饰键：按矩阵（行 = 开关组合，列 = 修饰键），矩阵定义见交互文档 §10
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
		// ⇧（单独 Shift 不参与矩阵）：PasteQueue 开启时用于序列队列收集（r108 ⑧）
		if s.PasteQueue {
			return actionQueueAdd
		}
		return actionNone
	}
	return actionNone
}

// performAction 执行具体动作：复制 / 粘贴 / 无格式粘贴（按条目 Kind 分派：文件写文件引用、图片写 PNG 表示、文本写文本）。铁律「点击复制项重新复制到剪贴板且应用来源与原数据来源一致」：写入内容来自历史列表而非外部复制，先置 skipNextPoll 让轮询器跳过这次自写变化（不产生新条目、不覆盖原条目来源），写入失败撤销标志。使用 p.cx 持久 scope——Dynamic 重建后旧 scope 可能已 disposed，WriteClipboardItems/SetClipboard 会静默失败。
func (p *PopupState) performAction(cx *core.Scope, target *history.Item, act action) {
	// 序列入队（r108 ⑧）：加入队列尾并刷新徽标，不写剪贴板、不触发轮询跳过
	if act == actionQueueAdd {
		p.queueAdd(*target)
		return
	}
	// 标记跳过下一次 poller 检测（写入前置位：写入完成与轮询检测存在延迟，若写入后才置位，轮询可能先把这次自写内容记成新条目）
	p.skipNextPoll.Store(time.Now().UnixMilli())
	// 写入失败时撤销标记：标志只应屏蔽「本次自写」的这一次变化。
	onWriteErr := func(err error) {
		if err != nil {
			p.skipNextPoll.Store(0)
			p.queueReinsert() // 队列推进中写板失败：条目回插队首防丢失
		}
	}
	if target.Kind == history.KindFile {
		paths := target.Paths()
		if len(paths) == 0 {
			p.skipNextPoll.Store(0)
			return
		}
		// 旧条目存内核引用路径（/.file/id=...）：写入前解析为真实全路径否则目标应用无法定位；解析失败（源文件已删等）跳过该路径，不写入无效引用
		resolved := make([]string, 0, len(paths))
		for _, pth := range paths {
			if r := clipboard.ResolveFileReferencePath(pth); r != "" {
				pth = r
			} else if strings.Contains(pth, "/.file/id=") {
				continue
			}
			// 源文件已不存在则跳过（文件不存在了不复制，其余仍可粘贴）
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
		// 混合条目：文本与文件一起写回剪贴板——一个 item 同时携带 public.utf8-plain-text（文本）与 public.file-url（文件），粘贴到文本框得到文本、访达得到文件；类型名均不含 '/'，nsgo 原样透传
		if target.IsMixed() {
			// 粘贴为纯文本（r108 ⑦）：开启后混合条目只写文本部分，剥离文件引用
			if p.s.CopyAsPlainText {
				p.cx.SetClipboard(target.Text)
				p.markCopied(target.ID)
				if act == actionPaste || act == actionPasteWithoutFormatting {
					p.performPaste()
				}
				return
			}
			p.cx.WriteClipboardItems(mixedClipboardItems(target.Text, paths), onWriteErr)
			p.markCopied(target.ID)
			if act == actionPaste || act == actionPasteWithoutFormatting {
				p.performPaste()
			}
			return
		}
		// 图片文件：写图片内容表示——粘贴到聊天/文档得到图片本身。
		// 大文件（>1MB）异步读取防阻塞主循环，读完后回主循环写板并重置跳过窗口（异步耗时可能超过 1 秒窗口）；
		// 小文件保持同步读，交互即时。
		if shouldAsyncCopyImageFiles(paths) {
			id := target.ID
			go func() {
				items, ok := imageFileClipboardItems(paths)
				p.cx.Post(func() {
					if p.cx.Disposed() {
						return
					}
					// 读图失败回退文件引用路径（普通文件标准写入）
					if ok {
						p.skipNextPoll.Store(time.Now().UnixMilli())
						p.cx.WriteClipboardItems(items, onWriteErr)
					} else {
						p.cx.WriteClipboardFiles(paths, onWriteErr)
					}
					p.markCopied(id)
					if act == actionPaste || act == actionPasteWithoutFormatting {
						p.performPaste()
					}
				})
			}()
			return
		}
		if items, ok := imageFileClipboardItems(paths); ok {
			p.cx.WriteClipboardItems(items, onWriteErr)
		} else {
			// 普通文件：写 NSURL 文件引用（系统标准路径，跨进程可见且被识别为文件）。不用 public.file-url 表示：nsgo 把含 '/' 的类型名当 MIME 查 UTType，查不到就在 clearContents 之前报错返回——剪贴板原封不动，粘贴得到旧内容
			p.cx.WriteClipboardFiles(paths, onWriteErr)
		}
		p.markCopied(target.ID)
		if act == actionPaste || act == actionPasteWithoutFormatting {
			p.performPaste()
		}
		return
	}

	if target.Kind == history.KindImage {
		// 图片条目：列表用 ListMeta 不含图片数据，需按需加载；缓存命中直接用，未命中同步从 store 加载
		var imgData []byte
		if data, ok := p.image.cache.get(target.ID); ok && len(data) > 0 {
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
			p.performPaste()
		}
		return
	}

	if target.Text == "" {
		p.skipNextPoll.Store(0)
		return
	}

	// 无格式粘贴：剥离富文本格式（当前仅纯文本，直接复制）
	// 敏感数据防护（能力扩展 15）：开启「复制也打码」时写掩码而非原文
	text := target.Text
	if target.Sensitive && p.s.SensitiveMask && p.s.SensitiveMaskOnCopy {
		text = clipboard.MaskText(text)
	}
	p.cx.SetClipboard(text)
	p.markCopied(target.ID)

	if act == actionPaste || act == actionPasteWithoutFormatting {
		// 向之前聚焦的应用发送 ⌘V
		p.performPaste()
	}
}

// performPaste 执行自动粘贴，失败时（macOS 多因未授权辅助功能）队列条目回插防丢失并后台发起权限引导。
func (p *PopupState) performPaste() {
	if err := p.pasteFn(); err != nil {
		p.queueReinsert() // 模拟按键失败：队列条目回插，下按触发键重试
		go p.deps.EnsureAccessibility()
	}
}

// queueReinsert 队列推进失败时把暂存条目插回队首并恢复徽标；5 秒窗口外的残留 taken 忽略，防非队列粘贴失败误回插。
func (p *PopupState) queueReinsert() {
	if p.queue.taken == nil || time.Since(p.queue.takenAt) > 5*time.Second {
		return
	}
	it := *p.queue.taken
	p.queue.taken = nil
	p.queue.items = append([]history.Item{it}, p.queue.items...)
	p.queue.sig.Set(len(p.queue.items))
}

// ─── 序列粘贴队列（r108 ⑧）───

// queueAdd 把条目加入序列队列尾并刷新页脚徽标；队内已有同 ID 条目时跳过（去重）。
func (p *PopupState) queueAdd(it history.Item) {
	for _, q := range p.queue.items {
		if q.ID == it.ID {
			return
		}
	}
	p.queue.items = append(p.queue.items, it)
	p.queue.sig.Set(len(p.queue.items))
}

// queueClear 清空序列队列并刷新徽标。
func (p *PopupState) queueClear() {
	p.queue.items = nil
	p.queue.sig.Set(0)
}

// queueNext 序列粘贴触发键回调（r108 ⑧）：队列空时唤起面板收集；非空取队首按 actionPaste 写入并模拟粘贴，队列耗尽自动清空。
func (p *PopupState) queueNext() {
	if len(p.queue.items) == 0 {
		if p.panel != nil && !p.panel.Visible() {
			p.openPanel()
		}
		return
	}
	it := p.queue.items[0]
	p.queue.items = p.queue.items[1:]
	p.queue.taken = &it
	p.queue.takenAt = time.Now()
	p.performAction(p.cx, &it, actionPaste)
	if len(p.queue.items) == 0 {
		p.queueClear()
		return
	}
	p.queue.sig.Set(len(p.queue.items))
}

// queueBadgeLabel 序列队列徽标文案（r108 ⑧）：PasteQueue 开启且队列非空时返回剩余条数提示；由 buildFooter 用局部 menuItem 构造行。
func (p *PopupState) queueBadgeLabel() (string, bool) {
	if !p.s.PasteQueue || p.queue.sig == nil || p.queue.sig.Get() == 0 {
		return "", false
	}
	return fmt.Sprintf("序列队列 %d 条 · 点击清空", p.queue.sig.Get()), true
}

// markCopied 记一次「重新复制」：刷新 updated_at（条目按时间排到列表最前）、copy_count 加一，来源应用与名称保持不变（等同再复制一次，走与正常复制一致的入库逻辑），随后轻量更新列表。
func (p *PopupState) markCopied(id int64) {
	if p.store == nil || id == 0 {
		return
	}
	if err := p.store.Touch(id); err != nil {
		p.reportStoreErr("更新复制记录", err)
	}
	p.updateAfterCopy(id)
}

// updateAfterCopy 复制后轻量更新（P5-6.2）：单条 Get 替换列表项并按排序模式调整位置，避免全量重查解密。
func (p *PopupState) updateAfterCopy(id int64) {
	it, ok := p.store.Get(id)
	if !ok {
		return
	}
	items := append([]history.Item(nil), p.items.Get()...)
	idx := -1
	for i := range items {
		if items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	// 下面要重排列表：复位使受控的右键菜单连带关闭且不残留高亮
	p.clearMenuRow()
	items[idx] = it
	switch p.s.SortBy {
	case "first_copy", "copy_count":
		// 排序字段与 refresh 全量重查同语义（同值时 UpdatedAt 兜底）：内存全量重排，不重查库
		p.items.Set(sortItemsForDisplay(items, p.s.SortBy))
	default: // last_copy：移到所属段（置顶段/未置顶段）头部，其余相对顺序不变
		segFirst := 0
		if !it.Pinned {
			for i := range items {
				if !items[i].Pinned {
					segFirst = i
					break
				}
			}
		}
		if segFirst < idx {
			item := items[idx]
			// 区间整体后移一位，再回填被移元素到段头
			copy(items[segFirst+1:idx+1], items[segFirst:idx])
			items[segFirst] = item
		}
		p.items.Set(items)
	}
}

// reportStoreErr 历史库写操作失败反馈：记录日志并在面板底部提示（p.hint 为空时仅记日志）。
func (p *PopupState) reportStoreErr(action string, err error) {
	if err == nil {
		return
	}
	log.Printf("历史库%s失败: %v", action, err)
	if p.hint != nil {
		p.hint.Set(action + "失败，请查看日志")
	}
}

// mixedClipboardItems 混合条目（文本+文件）的剪贴板内容：第一个 item 同时携带文本表示（public.utf8-plain-text）与文件表示（public.file-url），其余文件各一个 item——同一 NSPasteboardItem 可同时携带两个表示（跨进程 pbpaste 读文本、furl 读文件），类型名均不含 '/'，nsgo 原样透传。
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

// imageFileClipboardItems 图片文件条目的剪贴板内容：按文件头魔数识别格式，每图一个 item、一个图片表示（public.png/jpeg/gif/tiff），数据为文件原始字节（无损不变格式）——粘贴到聊天/文档得到图片本身；有任一非图片返回 false（调用方改写文件引用）。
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

// imageFileMaxBytes 读为图片内容写入剪贴板的体积上限：超大文件只写文件引用（整份图片塞进剪贴板会拖慢写入与粘贴）。
const imageFileMaxBytes = 32 << 20 // 32MB

// asyncImageFileMinBytes 图片文件异步读取阈值：超过时读图移出主循环，避免大文件 IO 卡 UI。
const asyncImageFileMinBytes = 1 << 20 // 1MB

// shouldAsyncCopyImageFiles 判断图片文件复制是否走异步读图路径：任一文件超过阈值即异步。
func shouldAsyncCopyImageFiles(paths []string) bool {
	for _, pth := range paths {
		if info, err := os.Stat(pth); err == nil && info.Size() > asyncImageFileMinBytes {
			return true
		}
	}
	return false
}

// readImageFile 读取文件并按文件头魔数判断是否为图片；非图片、读取失败或超过体积上限时返回 false（调用方只写文件引用）。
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

// imageDataUTI 按文件头魔数识别图片格式并返回对应 pasteboard 类型，非图片返回空串；类型名均不含 '/'，保证 nsgo 原样透传。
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

// extendSelection 把选择从锚点连选到 items[index]：锚点为空时以当前光标为锚（无光标则只选该行）；
// 锚点不在当前列表（如搜索过滤变化）退化为单选。鼠标 ⇧ 点击与键盘 ⇧↓/⇧↑ 共用此语义（对齐交互文档 §12.3）。
func (p *PopupState) extendSelection(items []history.Item, index int) {
	if index < 0 || index >= len(items) {
		return
	}
	s := p.selector
	anchor := s.Anchor()
	if anchor == nil {
		anchor = s.Cursor()
	}
	if anchor == nil {
		s.Set(items[index].ID)
		return
	}
	from := -1
	for i := range items {
		if items[i].ID == anchor {
			from = i
			break
		}
	}
	if from < 0 {
		s.Set(items[index].ID)
		return
	}
	lo, hi := min(from, index), max(from, index)
	keys := make([]any, 0, hi-lo+1)
	for j := lo; j <= hi; j++ {
		keys = append(keys, items[j].ID)
	}
	s.SetRange(anchor, items[index].ID, keys...)
}

// selectedItems 返回当前多选的完整条目（按列表顺序）；不足两条返回 nil（单条走高亮路径）。
func (p *PopupState) selectedItems() []history.Item {
	if p.selector.Len() <= 1 {
		return nil
	}
	var out []history.Item
	for _, it := range p.items.Get() {
		if p.selector.Has(it.ID) {
			out = append(out, it)
		}
	}
	return out
}

// selectedIDs 当前多选条目的 ID 列表（按列表顺序）。
func (p *PopupState) selectedIDs() []int64 {
	items := p.selectedItems()
	ids := make([]int64, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	return ids
}

// deleteSelected 删除高亮条目（⌥⌫ / 裸 ⌫）；多选（r132 ③）时批量删除全部选中并清空选择。
func (p *PopupState) deleteSelected() {
	if p.selector.Len() > 1 {
		p.batchDeleteSelected()
		return
	}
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
	if err := p.store.Delete(target.ID); err != nil {
		p.reportStoreErr("删除", err)
		return
	}
	p.refresh()
	// 光标移到删除位置的第一条
	p.cursorToFirst()
}

// cursorToFirst 把高亮移到列表第一条（删除/清空后的落点）。
func (p *PopupState) cursorToFirst() {
	if items := p.items.Get(); len(items) > 0 {
		p.selector.SetCursor(items[0].ID)
	}
}

// batchDeleteSelected 批量删除选中条目（r132 ③）并清空选择。
func (p *PopupState) batchDeleteSelected() {
	ids := p.selectedIDs()
	if len(ids) == 0 {
		return
	}
	if err := p.store.DeleteMany(ids); err != nil {
		p.reportStoreErr("批量删除", err)
		return
	}
	p.selector.Clear()
	p.refresh()
	p.cursorToFirst()
}

// batchPinSelected 批量置顶选中条目（r132 ③）。
func (p *PopupState) batchPinSelected() {
	ids := p.selectedIDs()
	if len(ids) == 0 {
		return
	}
	if err := p.store.SetPinnedMany(ids, true); err != nil {
		p.reportStoreErr("批量置顶", err)
		return
	}
	p.refresh()
}

// batchCopySelected 批量复制（r132 ③，决策 b：拼接且入库）：按列表顺序换行拼接选中文本，作为新条目入库并写回剪贴板；
// 混合选区跳过非文本条目时底部提示（1.2s 提示窗口后自动关面板），全文本与单条复制一致立即关面板。
func (p *PopupState) batchCopySelected(cx *core.Scope) {
	items := p.selectedItems()
	if len(items) == 0 {
		return
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		// 只拼文本条目：文件/图片条目即使带文件名（Text）也不拼入，跳过计数走提示
		if it.Kind == history.KindText && it.Text != "" {
			parts = append(parts, it.Text)
		}
	}
	if len(parts) == 0 {
		return
	}
	newItem := clipboard.BuildItem(strings.Join(parts, "\n"))
	// 先入库再写板：Record 失败时不置 skipNextPoll，避免标记吞掉下一次外部复制（P0-1.2 时序竞态修复）
	id, err := p.store.Record(&newItem)
	if err != nil {
		p.reportStoreErr("保存拼接条目", err)
		return
	}
	newItem.ID = id
	// 直接写剪贴板而非走 performAction：Record 已计 copy_count=1，performAction 的 markCopied 会再 +1 导致双计数
	// skipNextPoll 置位让 poller 跳过自写变化
	p.skipNextPoll.Store(time.Now().UnixMilli())
	p.cx.SetClipboard(newItem.Text)
	p.refresh()
	p.search.Set("")
	if skipped := len(items) - len(parts); skipped > 0 {
		p.hint.Set(fmt.Sprintf("已拼接 %d 条文本，跳过 %d 条非文本", len(parts), skipped))
		gen := p.batchHideGen // 记录当前代次
		p.cx.AfterFunc(batchHintDuration, func() {
			if gen != p.batchHideGen {
				return // 面板已被重新打开（代次变化）：不执行旧定时器的隐藏
			}
			p.hint.Set("")
			if p.panel != nil {
				p.panel.Hide()
			}
		})
	} else if p.panel != nil {
		p.panel.Hide()
	}
}

// buildHint 底部临时提示行（r132 ③）：hint 非空时渲染小字，空时零占位。
func (p *PopupState) buildHint() core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		msg := p.hint.Get()
		if msg == "" {
			return core.View{}
		}
		return core.Text{
			Content: msg,
			Style:   core.Style{FontSize: 11, Color: p.textSecondary(), Padding: core.Symmetric(2, 12)},
		}
	})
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
	if err := p.store.TogglePin(target.ID); err != nil {
		p.reportStoreErr("切换置顶", err)
		return
	}
	p.refresh()
}

// clearUnpinned 清除未置顶条目（⌘⌥⌫ / Footer「清除」，规范 §9：触发可抑制的确认对话框）。
func (p *PopupState) clearUnpinned() {
	p.confirmClear(false, func() {
		if err := p.store.Clear(); err != nil {
			p.reportStoreErr("清除历史", err)
		}
		p.refresh()
	})
}

// ─── 忽略来源应用（r132 ①）───

// IgnoredSource 报告来源应用是否命中忽略名单：供轮询器在入库前过滤（app.go 传入 StartPoller，后台 goroutine 读与 UI 写并发，加锁）。
func (p *PopupState) IgnoredSource(srcID string) bool {
	p.ignoreMu.Lock()
	defer p.ignoreMu.Unlock()
	return p.ignoredSourceLocked(srcID)
}

// ignoredSourceLocked 无锁版名单命中检查：调用方须持 ignoreMu。
func (p *PopupState) ignoredSourceLocked(srcID string) bool {
	for _, id := range p.s.IgnoredSourceApps {
		if id == srcID {
			return true
		}
	}
	return false
}

// addIgnoredSourceApp 把来源应用加入忽略名单并保存：该来源后续复制不入库（右键菜单入口）。
func (p *PopupState) addIgnoredSourceApp(srcID string) {
	if srcID == "" {
		return
	}
	p.ignoreMu.Lock()
	if p.ignoredSourceLocked(srcID) {
		p.ignoreMu.Unlock()
		return
	}
	p.s.IgnoredSourceApps = append(p.s.IgnoredSourceApps, srcID)
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
}

// removeIgnoredSourceApp 从忽略名单移除来源应用并保存（设置页名单管理入口）。
func (p *PopupState) removeIgnoredSourceApp(srcID string) {
	p.ignoreMu.Lock()
	list := p.s.IgnoredSourceApps[:0:0]
	for _, id := range p.s.IgnoredSourceApps {
		if id != srcID {
			list = append(list, id)
		}
	}
	p.s.IgnoredSourceApps = list
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
}

// removeIgnoredSourceAppAt 按索引删除忽略来源应用名单第 i 条（带边界保护，防重复点击越界 panic）。
func (p *PopupState) removeIgnoredSourceAppAt(i int) {
	p.ignoreMu.Lock()
	if i < 0 || i >= len(p.s.IgnoredSourceApps) {
		p.ignoreMu.Unlock()
		return
	}
	id := p.s.IgnoredSourceApps[i]
	p.ignoreMu.Unlock()
	p.removeIgnoredSourceApp(id)
}

// saveSettingsBump 就地改动落盘（忽略/敏感名单、规则开关共用）并 bump prefsSig 重建设置页清单区域；这些字段均为后端行为消费，无主面板渲染依赖，不触发整树重建（P7-8.1）。
func (p *PopupState) saveSettingsBump() {
	if err := settings.Save(p.s); err != nil {
		return
	}
	p.prefsSig.Set(p.prefsSig.Get() + 1)
}

// ─── 忽略生成器类型与内容正则（r139）───

// 忽略清单编辑错误（r139）：UI 据此显示提示文案。
var (
	errIgnoreEmpty = errors.New("条目不能为空")
	errIgnoreDup   = errors.New("条目已存在")
)

// IgnoredTypes 报告本次剪贴板原始类型名集合是否命中忽略清单：供轮询器在内容提取前短路（并发同 IgnoredSource 加锁）。
func (p *PopupState) IgnoredTypes(types []string) bool {
	p.ignoreMu.Lock()
	defer p.ignoreMu.Unlock()
	return clipboard.TypeIntersects(types, p.s.IgnoredPasteboardTypes)
}

// IgnoredContent 报告条目是否命中忽略正则：编译结果脏检查缓存，名单变化时重编译一次。
func (p *PopupState) IgnoredContent(it history.Item) bool {
	p.ignoreMu.Lock()
	defer p.ignoreMu.Unlock()
	if !slices.Equal(p.patternsCacheSrc, p.s.IgnoredPatterns) {
		p.patternsCacheSrc = append([]string(nil), p.s.IgnoredPatterns...)
		p.patternsCache = clipboard.CompilePatterns(p.patternsCacheSrc)
	}
	return clipboard.ContentMatches(it, p.patternsCache)
}

// Sensitive 报告条目是否命中敏感规则并给出处置动作（能力扩展 15）：丢弃优先（SensitiveDrop），否则打码入库；
// 两动作开关都关闭时即使命中也不处置。供轮询器在忽略链之后、入库之前调用（并发同 IgnoredSource 加锁）。
func (p *PopupState) Sensitive(it history.Item) (hit bool, drop bool) {
	p.ignoreMu.Lock()
	defer p.ignoreMu.Unlock()
	cfg := clipboard.SensitiveConfig{
		Enabled:      p.s.SensitiveEnabled,
		SourceApps:   p.s.SensitiveSourceApps,
		EnabledRules: p.s.SensitiveRules,
	}
	matched, _ := clipboard.SensitiveMatch(it, cfg)
	if !matched {
		return false, false
	}
	// 丢弃优先：SensitiveDrop 开启时丢弃；否则若 SensitiveMask 开启则打码入库；两者都关则不处置
	if p.s.SensitiveDrop {
		return true, true
	}
	if p.s.SensitiveMask {
		return true, false
	}
	return false, false
}

// 忽略清单通用编辑（r139）：三清单（来源应用/生成器类型/正则）共用就地改 + 落盘 + bump 模式；重复或非法条目拒绝并返回错误供 UI 提示。

// addToStringList 追加新条目：空值与重复拒绝。
func (p *PopupState) addToStringList(get func() []string, set func([]string), v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return errIgnoreEmpty
	}
	p.ignoreMu.Lock()
	for _, e := range get() {
		if e == v {
			p.ignoreMu.Unlock()
			return errIgnoreDup
		}
	}
	set(append(get(), v))
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
	return nil
}

// setStringListAt 行内编辑第 i 条：空值回退原值（spec r138 编辑不生效语义），与其他条目重复拒绝；正则清单由调用方先做合法性校验。
func (p *PopupState) setStringListAt(get func() []string, set func([]string), i int, v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return errIgnoreEmpty
	}
	p.ignoreMu.Lock()
	list := get()
	for j, e := range list {
		if j != i && e == v {
			p.ignoreMu.Unlock()
			return errIgnoreDup
		}
	}
	if i < 0 || i >= len(list) {
		p.ignoreMu.Unlock()
		return errIgnoreEmpty
	}
	cp := append([]string(nil), list...)
	cp[i] = v
	set(cp)
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
	return nil
}

// removeStringListAt 删除第 i 条。
func (p *PopupState) removeStringListAt(get func() []string, set func([]string), i int) {
	p.ignoreMu.Lock()
	list := get()
	if i < 0 || i >= len(list) {
		p.ignoreMu.Unlock()
		return
	}
	cp := append([]string(nil), list...)
	set(append(cp[:i], cp[i+1:]...))
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
}

// addIgnoredPasteboardType 追加生成器类型并保存（设置页忽略 tab 添加入口）。
func (p *PopupState) addIgnoredPasteboardType(v string) error {
	return p.addToStringList(func() []string { return p.s.IgnoredPasteboardTypes },
		func(l []string) { p.s.IgnoredPasteboardTypes = l }, v)
}

// removeIgnoredPasteboardType 删除生成器类型清单第 i 条。
func (p *PopupState) removeIgnoredPasteboardType(i int) {
	p.removeStringListAt(func() []string { return p.s.IgnoredPasteboardTypes },
		func(l []string) { p.s.IgnoredPasteboardTypes = l }, i)
}

// setIgnoredSourceAppAt 行内编辑忽略来源应用名单第 i 条（r139 统一行内编辑）。
func (p *PopupState) setIgnoredSourceAppAt(i int, v string) error {
	return p.setStringListAt(func() []string { return p.s.IgnoredSourceApps },
		func(l []string) { p.s.IgnoredSourceApps = l }, i, v)
}

// resetIgnoredSourceApps 清空忽略来源应用名单（默认空，重置即清空）。
func (p *PopupState) resetIgnoredSourceApps() {
	p.ignoreMu.Lock()
	p.s.IgnoredSourceApps = nil
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
}

// ─── 敏感数据防护名单与规则（能力扩展 15）───

// addSensitiveSourceApp 把应用加入敏感来源名单并保存。
func (p *PopupState) addSensitiveSourceApp(v string) error {
	return p.addToStringList(func() []string { return p.s.SensitiveSourceApps }, func(l []string) { p.s.SensitiveSourceApps = l }, v)
}

// sensitiveSourceAppExists 报告应用是否已在敏感来源名单中（供应用选择对话框置灰）。
func (p *PopupState) sensitiveSourceAppExists(id string) bool {
	p.ignoreMu.Lock()
	defer p.ignoreMu.Unlock()
	for _, e := range p.s.SensitiveSourceApps {
		if e == id {
			return true
		}
	}
	return false
}

// removeSensitiveSourceAppAt 按索引删除敏感来源名单第 i 条（带边界保护）。
func (p *PopupState) removeSensitiveSourceAppAt(i int) {
	p.removeStringListAt(func() []string { return p.s.SensitiveSourceApps },
		func(l []string) { p.s.SensitiveSourceApps = l }, i)
}

// resetSensitiveSourceApps 恢复敏感来源默认名单（预置常见密码管理器）。
func (p *PopupState) resetSensitiveSourceApps() {
	p.ignoreMu.Lock()
	p.s.SensitiveSourceApps = settings.Default().SensitiveSourceApps
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
}

// setSensitiveRule 启用/禁用某条内置敏感特征规则并保存。
func (p *PopupState) setSensitiveRule(id string, enabled bool) {
	p.ignoreMu.Lock()
	if p.s.SensitiveRules == nil {
		p.s.SensitiveRules = settings.Default().SensitiveRules
	}
	p.s.SensitiveRules[id] = enabled
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
}

// setIgnoredPasteboardType 行内编辑生成器类型清单第 i 条。
func (p *PopupState) setIgnoredPasteboardType(i int, v string) error {
	return p.setStringListAt(func() []string { return p.s.IgnoredPasteboardTypes },
		func(l []string) { p.s.IgnoredPasteboardTypes = l }, i, v)
}

// resetIgnoredPasteboardTypes 恢复生成器类型默认清单（两个瞬态类型）。
func (p *PopupState) resetIgnoredPasteboardTypes() {
	def := settings.Default()
	p.ignoreMu.Lock()
	p.s.IgnoredPasteboardTypes = def.IgnoredPasteboardTypes
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
}

// addIgnoredPattern 追加正则并保存：先校验合法性。
func (p *PopupState) addIgnoredPattern(v string) error {
	if _, err := regexp.Compile(strings.TrimSpace(v)); err != nil {
		return err
	}
	return p.addToStringList(func() []string { return p.s.IgnoredPatterns },
		func(l []string) { p.s.IgnoredPatterns = l }, v)
}

// removeIgnoredPattern 删除正则清单第 i 条。
func (p *PopupState) removeIgnoredPattern(i int) {
	p.removeStringListAt(func() []string { return p.s.IgnoredPatterns },
		func(l []string) { p.s.IgnoredPatterns = l }, i)
}

// setIgnoredPattern 行内编辑正则清单第 i 条：先校验合法性。
func (p *PopupState) setIgnoredPattern(i int, v string) error {
	if _, err := regexp.Compile(strings.TrimSpace(v)); err != nil {
		return err
	}
	return p.setStringListAt(func() []string { return p.s.IgnoredPatterns },
		func(l []string) { p.s.IgnoredPatterns = l }, i, v)
}

// resetIgnoredPatterns 清空正则清单（默认空，重置即清空）。
func (p *PopupState) resetIgnoredPatterns() {
	p.ignoreMu.Lock()
	p.s.IgnoredPatterns = nil
	p.ignoreMu.Unlock()
	p.saveSettingsBump()
}

// ─── 退出清理与排序/主题辅助 ───

// quitCleanup 退出前清理钩子：按设置清除历史与系统剪贴板；在所有 desktop.RequestQuit 调用点（⌘Q / Footer「退出」/ 托盘菜单 Quit）之前调用。
func (p *PopupState) quitCleanup() {
	p.quitCleanupAt(time.Now())
}

// CloseStore 关闭数据库（退出流程末尾调用，只关一次；store 为 nil 时跳过）。
func (p *PopupState) CloseStore() {
	if !p.storeClosed && p.store != nil {
		p.storeClosed = true
		p.store.Close()
	}
}

// quitCleanupAt 按当前设置执行退出清理（now 便于测试注入时间）：ClearHistoryOnQuit 开启时清历史（天数为 0 走全清未置顶路径，大于 0 只删 updated_at 早于 now-N 天的未置顶条目）；ClearSystemClipboard 开启时清空系统剪贴板。
func (p *PopupState) quitCleanupAt(now time.Time) {
	if p.s.ClearHistoryOnQuit {
		if p.s.ClearHistoryDays <= 0 {
			// 0 天 = 全部清除（未置顶）
			if err := p.store.Clear(); err != nil {
				log.Printf("退出清理历史失败: %v", err)
			}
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

// clearSystemPasteboard 清空系统剪贴板：nsgo 无 Clear API，经 WriteClipboardItems（内部先 clearContents）写一个空文本 item——写入前旧内容已全部清掉，跨进程表现为剪贴板被清空。
// 写入前设置 skipNextPoll 标记，防止 poller 把空内容入库。
func (p *PopupState) clearSystemPasteboard() {
	p.skipNextPoll.Store(time.Now().UnixMilli())
	items := []core.ClipboardItem{{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("")},
		},
	}}
	p.cx.WriteClipboardItems(items)
}

// sortItemsForDisplay 按存储页「排序方式」排展示顺序：置顶保持最前且相对顺序不变，未置顶按 last_copy/first_copy/copy_count 降序，并列时以 UpdatedAt 降序为次序（last_copy 与 ListMeta 的 SQL 默认顺序一致防回归）。
func sortItemsForDisplay(items []history.Item, sortBy string) []history.Item {
	out := make([]history.Item, len(items))
	copy(out, items)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		// 置顶条目始终排在未置顶之前
		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		// 置顶之间保持原相对顺序（ListMeta 已按 pinned DESC, updated_at DESC 排好）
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
	p.confirmClear(true, func() {
		if err := p.store.ClearAll(); err != nil {
			p.reportStoreErr("清除全部", err)
		}
		p.refresh()
	})
}

// confirmClear 弹出清除确认对话框，用户点「清除」后执行 onConfirm；已抑制（SuppressClearAlert）直接执行。
// base.ShowAlertDialog 是异步回调：done 经 answerAlert 在用户点击后才送达，无法同步等待返回值
// （同步收集 confirmed 的写法恒返回 false，表现为清除按钮点击无效）。
func (p *PopupState) confirmClear(all bool, onConfirm func()) {
	if p.s.SuppressClearAlert {
		onConfirm()
		return
	}
	title := "确定要清除历史记录吗？"
	if all {
		title = "确定要清除全部历史记录吗？"
	}
	base.ShowAlertDialog(p.cx, base.AlertDialog{
		Title:       title,
		Description: "此操作无法撤销。",
		Actions: []core.AlertAction{
			{Label: "取消", Role: core.AlertCancel},
			{Label: "清除", Role: core.AlertDestructive},
		},
	}, func(label string) {
		if label == "清除" {
			onConfirm()
		}
	})
}
