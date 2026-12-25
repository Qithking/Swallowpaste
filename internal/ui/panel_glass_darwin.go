//go:build darwin

package ui

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/core"
)

// 毛玻璃走视图级 Liquid Glass（macOS 26+ NSGlassEffectView）：不经 maskImage 遮罩——遮罩会破坏 behindWindow 模糊采样（迭代 8/9 取证）；旧系统 drawsGlass 自动回退 BackdropThin。
func panelGlassStyle() (core.BackdropMaterial, []core.Filter) {
	return core.BackdropThin, nil
}

// panelGlassEffect 卡片玻璃效果：Regular 折射+模糊桌面，圆角随卡片 CornerRadius。
func panelGlassEffect() core.GlassEffect {
	return core.GlassRegular
}

// panelWindowMaterial 面板不用窗口级材质（迭代8 取证结论，见 panelGlassStyle 注释）：保持纯透明窗，毛玻璃全部交给视图级材质。
func panelWindowMaterial() core.WindowMaterial {
	return core.WindowMaterialNone
}

// panelWindowHandle 是面板原生窗口句柄（macOS 为 NSWindow 指针）。
type panelWindowHandle = objc.ID

// capturePanelWindowHandle 在面板自己的 scope 里取原生窗口句柄：core.Window.NativeHandle 读的是 root（app 级）env，对面板无效会拿到主窗口，须用 Env().NativeWindow。
func capturePanelWindowHandle(cx *core.Scope) panelWindowHandle {
	if cx == nil {
		return 0
	}
	if h, ok := cx.Env().NativeWindow(); ok {
		return objc.ID(h.Object)
	}
	return 0
}

// applyPanelWindowShape 给 contentView 及其 themeFrame 的 layer 设圆角裁剪内容绘制越界（玻璃圆角由 nsgo 原生负责，此处仅兜底）。返回 contentView 层读回验证结果，供 ensure 环决定续排或停止。
func applyPanelWindowShape(h panelWindowHandle) bool {
	if h == 0 {
		return false
	}
	content := objc.Send[objc.ID](h, sel("contentView"))
	if content == 0 {
		return false
	}
	if frame := objc.Send[objc.ID](content, sel("superview")); frame != 0 {
		setLayerCorners(frame) // 兜底裁掉 contentView 之外的越界绘制
	}
	return setLayerCorners(content)
}

// setLayerCorners 给视图 backing layer 设 panelCornerRadius 圆角裁剪并读回验证。
func setLayerCorners(v objc.ID) bool {
	objc.Send[objc.ID](v, sel("setWantsLayer:"), true)
	layer := objc.Send[objc.ID](v, sel("layer"))
	if layer == 0 {
		return false
	}
	r := float64(panelCornerRadius)
	objc.Send[objc.ID](layer, sel("setCornerRadius:"), r)
	objc.Send[objc.ID](layer, sel("setMasksToBounds:"), true)
	return objc.Send[float64](layer, sel("cornerRadius")) == r
}

func sel(name string) objc.SEL { return objc.RegisterName(name) }

// panelTrayFallbackBounds 查本进程状态栏按钮窗口矩形（左上角逻辑全局坐标，与 Env.Displays 同域）：nsgo ClickBounds 仅真实点击后上报，热键打开无锚点会落到主屏边角，图标在扩展屏时面板跨屏远离。
// NSStatusBar 读取须 AppKit 主线程：主线程直接查，否则 dispatch_async 主队列 + channel 等待（200ms 真超时，拥塞时放弃走角落兜底），无 AppKit 的 headless 测试进程快速失败。
func panelTrayFallbackBounds() (core.Bounds, bool) {
	if objc.GetClass("NSStatusBar") == 0 {
		return core.Bounds{}, false // AppKit 未装载（nsgotest 等无主循环进程）
	}
	trayOnce.Do(initTrayQuery)
	if mainNP != nil && mainNP() == 1 {
		return queryTrayIconBounds()
	}
	if trayAsync == nil || trayCb == 0 {
		return core.Bounds{}, false
	}
	req := &trayRequest{ch: make(chan struct{})}
	if !trayPending.CompareAndSwap(nil, req) {
		return core.Bounds{}, false // 上一次查询未结束：不排队，直接走角落兜底
	}
	trayAsync(trayMainQ, 0, trayCb)
	select {
	case <-req.ch:
		return req.b, req.ok
	case <-time.After(200 * time.Millisecond):
		trayPending.CompareAndSwap(req, nil) // 只清自己的请求；迟到的回调 Swap 到 nil 自动空转
		return core.Bounds{}, false
	}
}

type trayRequest struct {
	b  core.Bounds
	ok bool
	ch chan struct{}
}

var (
	trayOnce    sync.Once
	trayAsync   func(queue, context, work uintptr)
	trayMainQ   uintptr
	trayCb      uintptr
	mainNP      func() int32
	trayPending atomic.Pointer[trayRequest]
)

// initTrayQuery 装载 dispatch_async_f/主队列/pthread_main_np；回调指针只能注册一次，请求走 trayPending 句柄。
func initTrayQuery() {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return
	}
	purego.RegisterLibFunc(&trayAsync, lib, "dispatch_async_f")
	purego.RegisterLibFunc(&mainNP, lib, "pthread_main_np")
	trayMainQ, _ = purego.Dlsym(lib, "_dispatch_main_q")
	if trayMainQ == 0 {
		trayAsync = nil
		return
	}
	trayCb = purego.NewCallback(func(uintptr) { completeTrayQuery() })
}

func completeTrayQuery() {
	req := trayPending.Swap(nil)
	if req == nil {
		return
	}
	req.b, req.ok = queryTrayIconBounds()
	close(req.ch)
}

// queryTrayIconBounds 主线程执行：优先 NSStatusBar.items 取按钮窗口；系统状态栏私有类可能不响应 items（实测 macOS 27 崩溃点），回退扫描 NSApp.windows 里的 NSStatusBarWindow，最后统一 Cocoa 左下 → 左上逻辑全局换算。
func queryTrayIconBounds() (core.Bounds, bool) {
	if barCls := objc.GetClass("NSStatusBar"); barCls != 0 {
		bar := objc.ID(barCls).Send(sel("systemStatusBar"))
		if bar != 0 && objc.Send[bool](bar, sel("respondsToSelector:"), sel("items")) {
			if b, ok := boundsFromStatusItems(bar); ok {
				return b, true
			}
		}
	}
	appCls := objc.GetClass("NSApplication")
	sbCls := objc.GetClass("NSStatusBarWindow")
	if appCls == 0 || sbCls == 0 {
		return core.Bounds{}, false
	}
	wins := objc.Send[objc.ID](objc.ID(appCls).Send(sel("sharedApplication")), sel("windows"))
	n := objc.Send[int](wins, sel("count"))
	for i := 0; i < n && i < 64; i++ {
		w := objc.Send[objc.ID](wins, sel("objectAtIndex:"), uintptr(i))
		if !objc.Send[bool](w, sel("isKindOfClass:"), objc.ID(sbCls)) || !objc.Send[bool](w, sel("isVisible")) {
			continue
		}
		if b, ok := toTopLeftBounds(objc.Send[cgRect](w, sel("frame"))); ok {
			return b, true
		}
	}
	return core.Bounds{}, false
}

// boundsFromStatusItems 取最后一个状态项按钮窗口矩形。
func boundsFromStatusItems(bar objc.ID) (core.Bounds, bool) {
	items := objc.Send[objc.ID](bar, sel("items"))
	n := objc.Send[int](items, sel("count"))
	if items == 0 || n == 0 {
		return core.Bounds{}, false
	}
	it := objc.Send[objc.ID](items, sel("objectAtIndex:"), uintptr(n-1))
	btn := objc.Send[objc.ID](it, sel("button"))
	win := objc.Send[objc.ID](btn, sel("window"))
	if win == 0 || !objc.Send[bool](win, sel("isVisible")) {
		return core.Bounds{}, false
	}
	return toTopLeftBounds(objc.Send[cgRect](win, sel("frame")))
}

// toTopLeftBounds Cocoa 左下原点 frame → 左上逻辑全局坐标（与 Env.Displays 同域）：y_top = 主屏 Cocoa 顶缘 - 窗口 Cocoa 顶缘；状态项按钮窗口量级为图标尺寸，超宽矩形是整条菜单栏窗口，不可作锚点。
func toTopLeftBounds(f cgRect) (core.Bounds, bool) {
	if f.W <= 0 || f.W > 150 || f.H <= 0 || f.H > 100 {
		return core.Bounds{}, false
	}
	sc := objc.ID(objc.GetClass("NSScreen")).Send(sel("screens"))
	if sc == 0 || objc.Send[int](sc, sel("count")) == 0 {
		return core.Bounds{}, false
	}
	pf := objc.Send[cgRect](objc.Send[objc.ID](sc, sel("objectAtIndex:"), 0), sel("frame"))
	return core.Bounds{
		Origin: core.Point{X: core.Points(f.X - pf.X), Y: core.Points(pf.Y + pf.H - (f.Y + f.H))},
		Size:   core.Size{Width: core.Points(f.W), Height: core.Points(f.H)},
	}, true
}

type cgRect struct{ X, Y, W, H float64 }

// 衬底 alpha 平台系数：macOS 由系统材质提供毛玻璃与色调，衬底只压薄薄一层色。
func panelTintScale() float32 { return 1.0 }

// panelTintOpaqueFallback：macOS 面板永远可透明（AppKit 原生支持），无需因能力缺失降级为不透明。
func panelTintOpaqueFallback(cx *core.Scope) bool { return false }

// panelHasEdgeShadow：macOS 与 Linux/Windows 同路自绘双层 BoxShadow——系统阴影实测沿窗口轮廓投出硬边框线（透明带框 artifacts），已弃用；阴影边距保持真空透明落在壁纸上。
func panelHasEdgeShadow() bool { return true }
