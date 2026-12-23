//go:build darwin

package ui

import (
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/core"
)

// 毛玻璃走窗口级材质（NSVisualEffectView popover/behindWindow），圆角由 contentView 的 layer 裁剪；视图级 BackdropMaterial 的 roundedMask 用创建时 backing scale 光栅化，面板换到不同缩放比例的屏幕后四角错位，故弃用。
func panelGlassStyle() (core.BackdropMaterial, []core.Filter) {
	return core.BackdropUltraThin, nil
}

// 面板窗口级材质用 popover：跟随系统外观，深色外观下即深色半透明玻璃，与 Maccy 面板一致。
func panelWindowMaterial() core.WindowMaterial { return core.WindowMaterialPopover }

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

// applyPanelWindowShape 给窗口 contentView 设圆角裁剪：nsgo 只给不透明面板设圆角；圆角须设在 contentView 的 layer 上（材质视图 NSVisualEffectView 默认非 layer-backed，设它的 cornerRadius 无效），与视图层 12pt 圆角重合为单层轮廓。
func applyPanelWindowShape(h panelWindowHandle) {
	if h == 0 {
		return
	}
	content := objc.Send[objc.ID](h, sel("contentView"))
	if content == 0 {
		return
	}
	objc.Send[objc.ID](content, sel("setWantsLayer:"), true)
	layer := objc.Send[objc.ID](content, sel("layer"))
	if layer == 0 {
		return
	}
	objc.Send[objc.ID](layer, sel("setCornerRadius:"), 12.0)
	objc.Send[objc.ID](layer, sel("setMasksToBounds:"), true)
	requestPanelShadow(h)
}

func sel(name string) objc.SEL { return objc.RegisterName(name) }

// 衬底 alpha 平台系数：macOS 由系统材质提供毛玻璃与色调，衬底只压薄薄一层色。
func panelTintScale() float32 { return 1.0 }

// panelTintOpaqueFallback：macOS 面板永远可透明（AppKit 原生支持），无需因能力缺失降级为不透明。
func panelTintOpaqueFallback(cx *core.Scope) bool { return false }

// panelHasEdgeShadow：macOS 不自绘四边阴影——窗口级材质铺满整窗，让出透明边距只会变成玻璃外圈；阴影走系统自带（requestPanelShadow）。
func panelHasEdgeShadow() bool { return false }

// 面板系统阴影：nsgo 给透明面板强制关阴影，desktop 的阴影指令也只认普通窗口，只能在面板显示后自行补设。
var (
	shadowOnce  sync.Once
	shadowQueue uintptr
	shadowWork  uintptr
	shadowAsync func(queue, context, work uintptr)
	shadowWnd   atomic.Uintptr
)

// requestPanelShadow 把窗口句柄交给主队列回调开阴影：setHasShadow: 受 AppKit 主线程检查，引擎线程裸调会 SIGTRAP。
func requestPanelShadow(h panelWindowHandle) {
	shadowOnce.Do(initShadow)
	if shadowAsync == nil || shadowWork == 0 || h == 0 {
		return
	}
	shadowWnd.Store(uintptr(h))
	shadowAsync(shadowQueue, 0, shadowWork)
}

// initShadow 装载 libdispatch 主队列；回调指针只能注册一次（数量有上限且永不释放），故句柄走 shadowWnd。
func initShadow() {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return
	}
	purego.RegisterLibFunc(&shadowAsync, lib, "dispatch_async_f")
	shadowQueue, _ = purego.Dlsym(lib, "_dispatch_main_q")
	if shadowQueue == 0 {
		shadowAsync = nil // 取不到主队列就放弃补设，避免向空队列派发
		return
	}
	shadowWork = purego.NewCallback(func(uintptr) {
		if h := panelWindowHandle(shadowWnd.Load()); h != 0 {
			objc.Send[objc.ID](h, sel("setHasShadow:"), true)
		}
	})
}
