//go:build darwin

package ui

import (
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/core"
)

// macOS 面板毛玻璃：走**窗口级**材质（NSVisualEffectView，material=popover，blendingMode=behindWindow），
// 它由窗口 contentView 的 layer 圆角裁剪——圆角是逻辑点，各屏幕缩放比例不同也不会错位。
//
// 不用视图级 BackdropMaterial 的原因：nsgo 给视图级材质裁圆角用的是 roundedMask()，
// 它以 NSImage.lockFocus 光栅化，密度取**创建时**屏幕的 backing scale，面板移到另一块
// 缩放比例不同的屏幕后 mask 的物理半径与视图自身圆角不重合，四角出现双层轮廓。
//
// 视图层因此不设 BackdropMaterial/BackdropFilters（视图级材质才会走那条 mask）。
func panelGlassStyle() (core.BackdropMaterial, []core.Filter) {
	return core.BackdropUltraThin, nil
}

// 面板窗口级材质：popover（NSVisualEffectMaterial.popover），跟随系统外观，
// 深色外观下即深色半透明玻璃，与 Maccy 面板一致。
func panelWindowMaterial() core.WindowMaterial { return core.WindowMaterialPopover }

// panelWindowHandle 是面板原生窗口句柄（macOS 为 NSWindow 指针）。
type panelWindowHandle = objc.ID

// capturePanelWindowHandle 在面板**自己的 scope** 里取原生窗口句柄：
// core.Window.NativeHandle 读的是 root（app 级）的 env，对面板无效（会拿到 app 主窗口），
// 面板的 scope 才是它的窗口所在，Env().NativeWindow 才是它的 NSWindow。
func capturePanelWindowHandle(cx *core.Scope) panelWindowHandle {
	if cx == nil {
		return 0
	}
	if h, ok := cx.Env().NativeWindow(); ok {
		return objc.ID(h.Object)
	}
	return 0
}

// applyPanelWindowShape 给窗口 contentView 设圆角裁剪：nsgo 只在**不透明**面板时给 contentView 设圆角，
// 透明面板的圆角原本由视图级材质的 mask 负责（那条路有跨屏错位问题）。
// 圆角设在 contentView 的 layer 上：材质视图（NSVisualEffectView）默认非 layer-backed，
// 设它的 layer.cornerRadius 不生效。视图层自身的 CornerRadius 与此一致（12pt），两者重合为单层轮廓。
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
