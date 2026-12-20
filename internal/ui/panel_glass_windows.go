//go:build windows

package ui

import (
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"golang.org/x/sys/windows"
)

const (
	// dwmwaWindowCornerPreference 是 DwmSetWindowAttribute 的窗口圆角偏好属性。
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

// 面板毛玻璃：Windows 模糊桌面靠窗口级 DWM Acrylic，视图级 backdrop 只会复制
// Direct2D 目标（窗口内已绘制内容）并模糊它，会把面板自身内容糊掉，故不设视图级滤镜。
func panelGlassStyle() (core.BackdropMaterial, []core.Filter) {
	return core.BackdropUltraThin, nil
}

// 面板窗口级材质：Windows 11 22H2+ 用 DWM Acrylic 真正模糊桌面；
// 更早版本 DWM 无此能力，nsgo 会让窗口保持不透明，故退回无材质（透明窗口 + 视图级模糊）。
// 必须在面板创建时指定——nsgo 注释：带 backdrop 的窗口需 DirectComposition 与
// WS_EX_NOREDIRECTIONBITMAP，后者只在窗口创建时定下，创建时不带材质的窗口后续也无法变透明。
func panelWindowMaterial() core.WindowMaterial {
	if panelHasAcrylic() {
		return core.WindowMaterialAcrylic
	}
	return core.WindowMaterialNone
}

// panelWindowHandle 是面板原生窗口句柄（Windows 为 HWND）。
type panelWindowHandle = uintptr

// capturePanelWindowHandle 在面板**自己的 scope** 里取原生窗口句柄：
// core.Window.NativeHandle 读的是 root（app 级）的 env，对面板无效。
func capturePanelWindowHandle(cx *core.Scope) panelWindowHandle {
	if cx == nil {
		return 0
	}
	if h, ok := cx.Env().NativeWindow(); ok {
		return h.Handle
	}
	return 0
}

// applyPanelWindowShape 让 DWM 圆角裁剪窗口（含 Acrylic 背景）：nsgo 对无边框窗口
// 不设圆角（其默认在隐藏标题栏后不圆角），Acrylic 铺满矩形会露出直角，这里补 DWMWCP_ROUND。
func applyPanelWindowShape(h panelWindowHandle) {
	if h == 0 {
		return
	}
	var pref uint32 = dwmCornerRound
	procDwmSetWindowAttribute.Call(h, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&pref)), 4)
}

// 衬底 alpha 平台系数：Windows 各版本统一 1.0 —— 透明度完全跟随用户设置。
// 曾有 1.4 放大系数，但设置值 ≥0.72 时乘后超过 1 被钳制成完全不透明，吞噬了设置空间。
func panelTintScale() float32 { return 1.0 }

// panelHasAcrylic 报告 DWM 原生材质（Acrylic）可用：需 Windows 11 22H2（build 22621）起。
func panelHasAcrylic() bool {
	return windowsBuild() >= dwmBackdropBuild
}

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
