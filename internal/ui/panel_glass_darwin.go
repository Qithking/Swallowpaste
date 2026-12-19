//go:build darwin

package ui

import "github.com/nsgo-dev/nsgo/core"

// macOS 面板毛玻璃：视图级 BackdropMaterial 走 NSVisualEffectView，
// transparent 面板下 blendingMode=behindWindow，能模糊窗口外的桌面；
// BackdropFilters.Blur 是 nsgo 创建 backdrop 的触发条件（无 Blur 则不创建 backdrop），
// 在 material 路径下由 AppKit 的材质决定模糊强度。
func panelGlassStyle() (core.BackdropMaterial, []core.Filter) {
	return core.BackdropThin, []core.Filter{core.Blur(20)}
}

// 面板窗口级材质：macOS 不设——窗口级材质铺满窗口矩形会让面板四角变直角，
// 视图级材质配合 Overflow Hidden 才能裁出圆角。
func panelWindowMaterial() core.WindowMaterial { return core.WindowMaterialNone }

// 面板窗口外形修正：macOS 无需处理。
func applyPanelWindowShape(w *core.Window) {}

// 衬底 alpha 平台系数：macOS 由系统材质提供毛玻璃与色调，衬底只压薄薄一层色。
func panelTintScale() float32 { return 1.0 }

// panelTintOpaqueFallback：macOS 面板永远可透明（AppKit 原生支持），无需因能力缺失降级为不透明。
func panelTintOpaqueFallback(cx *core.Scope) bool { return false }
