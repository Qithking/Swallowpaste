//go:build !darwin && !windows

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// 面板毛玻璃：GTK backdrop 只快照 widget 树内内容，无法模糊窗口外桌面，故视图级 Blur 仅对窗口内生效，桌面透出依赖面板透明（desktop.Capabilities.Transparent 报告）。
func panelGlassStyle() (core.BackdropMaterial, []core.Filter) {
	return core.BackdropUltraThin, []core.Filter{core.Blur(20)}
}

// panelGlassEffect：Linux 无 Liquid Glass。
func panelGlassEffect() core.GlassEffect { return core.GlassNone }

// 面板窗口级材质：Linux 无窗口级材质支持。
func panelWindowMaterial() core.WindowMaterial { return core.WindowMaterialNone }

// panelWindowHandle 是面板原生窗口句柄（Linux 无需使用）。
type panelWindowHandle = uintptr

// capturePanelWindowHandle：Linux 不需要原生句柄。
func capturePanelWindowHandle(cx *core.Scope) panelWindowHandle { return 0 }

// 面板窗口外形修正：Linux 无需处理。
func applyPanelWindowShape(h panelWindowHandle) bool { return true }

// 衬底 alpha 平台系数：无真毛玻璃能力时，衬底需独自承担不透明感。
func panelTintScale() float32 { return 2.2 }

// panelTintOpaqueFallback：无合成器时面板不可透明（nsgo 保留窗口背景），衬底需退化为不透明以保证文字对比度。
func panelTintOpaqueFallback(cx *core.Scope) bool {
	return !desktop.Capabilities(cx).Transparent
}

// panelTrayFallbackBounds：StatusNotifierItem 无图标矩形查询接口，热键打开沿用角落兜底锚点。
func panelTrayFallbackBounds() (core.Bounds, bool) { return core.Bounds{}, false }

// panelHasEdgeShadow：Linux 无窗口级材质（只有视图级模糊），与 Windows 无 Acrylic 时一致自绘四边阴影，无合成器不可透明时由 panelEdgeShadow 短路不留透明边距。
func panelHasEdgeShadow() bool { return true }
