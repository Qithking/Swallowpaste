//go:build windows

package ui

import (
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"golang.org/x/sys/windows"
)

const (
	dwmwaWindowCornerPreference = 33
	// dwmCornerRound 让 DWM 按 Windows 11 圆角裁剪窗口（含 DWM 背景材质）。
	dwmCornerRound = 2
	// dwmBackdropBuild 是 Windows 11 22H2 的 build：DWM Acrylic/Mica 从此版本起可用。
	dwmBackdropBuild = 22621
)

var (
	moddwmapi                 = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute = moddwmapi.NewProc("DwmSetWindowAttribute")
	modntdll                  = windows.NewLazySystemDLL("ntdll.dll")
	procRtlGetVersion         = modntdll.NewProc("RtlGetVersion")
)

// 面板毛玻璃靠窗口级 DWM Acrylic：视图级 backdrop 只会复制并模糊 Direct2D 目标（窗口内已绘内容），把面板自身内容糊掉，故不设视图级滤镜。
func panelGlassStyle() (core.BackdropMaterial, []core.Filter) {
	return core.BackdropUltraThin, nil
}

// panelGlassEffect：Windows 无 Liquid Glass。
func panelGlassEffect() core.GlassEffect { return core.GlassNone }

// 面板窗口级材质：22H2+ 用 DWM Acrylic 真模糊桌面，更早版本 DWM 无此能力（nsgo 会让窗口保持不透明）故退回无材质；材质必须在面板创建时指定——带 backdrop 的窗口需 DirectComposition 与只在创建时定下的 WS_EX_NOREDIRECTIONBITMAP，之后再补也无法变透明。
func panelWindowMaterial() core.WindowMaterial {
	if panelHasAcrylic() {
		return core.WindowMaterialAcrylic
	}
	return core.WindowMaterialNone
}

// panelWindowHandle 是面板原生窗口句柄（Windows 为 HWND）。
type panelWindowHandle = uintptr

// capturePanelWindowHandle 在面板自己的 scope 里取原生窗口句柄：core.Window.NativeHandle 读的是 root（app 级）的 env，对面板无效。
func capturePanelWindowHandle(cx *core.Scope) panelWindowHandle {
	if cx == nil {
		return 0
	}
	if h, ok := cx.Env().NativeWindow(); ok {
		return h.Handle
	}
	return 0
}

// applyPanelWindowShape 补 DWMWCP_ROUND 让 DWM 圆角裁剪窗口（含 Acrylic 背景）：nsgo 对无边框窗口不设圆角（默认在隐藏标题栏后不圆角），Acrylic 铺满矩形会露出直角；返回 DWM 调用是否成功。
func applyPanelWindowShape(h panelWindowHandle) bool {
	if h == 0 {
		return false
	}
	var pref uint32 = dwmCornerRound
	r, _, _ := procDwmSetWindowAttribute.Call(h, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&pref)), 4)
	return r == 0
}

// 衬底 alpha 平台系数各版本统一 1.0，透明度完全跟随用户设置：曾有 1.4 放大系数，但设置值 ≥0.72 时乘后超过 1 被钳制成完全不透明，吞噬了设置空间。
func panelTintScale() float32 { return 1.0 }

// panelHasAcrylic 报告 DWM 原生材质（Acrylic）可用：需 Windows 11 22H2（build 22621）起。
func panelHasAcrylic() bool {
	return windowsBuild() >= dwmBackdropBuild
}

// panelTrayFallbackBounds：Shell_NotifyIcon 无图标矩形查询接口，热键打开沿用角落兜底锚点。
func panelTrayFallbackBounds() (core.Bounds, bool) { return core.Bounds{}, false }

// panelHasEdgeShadow：Win11 22H2+ 由 Acrylic 材质自带边界感；更早版本纯半透明衬底与背景难区分，四边加阴影。
func panelHasEdgeShadow() bool { return !panelHasAcrylic() }

// panelTintOpaqueFallback：Windows 需 DirectComposition 才支持透明窗口，不支持时衬底退化为不透明。
func panelTintOpaqueFallback(cx *core.Scope) bool {
	return !desktop.Capabilities(cx).Transparent
}

// windowsBuild 返回 Windows build 号，用于判断 DWM backdrop（Acrylic/Mica）可用性。
func windowsBuild() uint32 {
	type osVersionInfo struct {
		size     uint32
		major    uint32
		minor    uint32
		build    uint32
		platform uint32
		csd      [128]uint16
	}
	var info osVersionInfo
	info.size = uint32(unsafe.Sizeof(info))
	if ret, _, _ := procRtlGetVersion.Call(uintptr(unsafe.Pointer(&info))); ret != 0 {
		return 0
	}
	return info.build
}
