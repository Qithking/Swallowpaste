// Package ui 的平台依赖注入（P7-8.4）：appicon 全局回调、paste.EnsureAccessibility、desktop.RequestQuit 抽象为接口。
// 测试注入 mock 避免触发真实 osascript / 全局回调覆盖 / 应用退出。
package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/paste"
)

// PlatformDeps 抽象平台级外部依赖，测试中注入 mock（P7-8.4）。
// 生产环境使用 defaultPlatformDeps 走真实调用；测试环境注入 mock 避免副作用。
type PlatformDeps interface {
	// SetIconReadyCallback 注册应用图标扫描表就绪全局回调（测试中避免覆盖全局回调）。
	SetIconReadyCallback(cb func())
	// SetPNGReadyCallback 注册单应用图标 PNG 加载就绪全局回调。
	SetPNGReadyCallback(cb func(string))
	// SetNamesReadyCallback 注册应用显示名表就绪全局回调。
	SetNamesReadyCallback(cb func())
	// EnsureAccessibility 引导用户授权辅助功能（macOS），测试中为空操作。
	EnsureAccessibility() error
	// RequestQuit 请求应用退出，测试中为空操作。
	RequestQuit(cx *core.Scope)
	// SetLaunchAtLogin 注册/取消系统登录项开机自启（底层无返回值，生效与否须经 LaunchAtLogin 回读确认）。
	SetLaunchAtLogin(cx *core.Scope, on bool)
	// LaunchAtLogin 异步回读系统实际开机自启状态（P1 真值校正 / P2 失败确认）。
	LaunchAtLogin(cx *core.Scope, done func(on bool))
}

// defaultPlatformDeps 生产环境实现：走真实 appicon / paste / desktop 调用。
type defaultPlatformDeps struct{}

// SetIconReadyCallback 注册应用图标扫描表就绪全局回调。
func (defaultPlatformDeps) SetIconReadyCallback(cb func()) {
	appicon.SetReadyCallback(cb)
}

// SetPNGReadyCallback 注册单应用图标 PNG 加载就绪全局回调。
func (defaultPlatformDeps) SetPNGReadyCallback(cb func(string)) {
	appicon.SetPNGReadyCallback(cb)
}

// SetNamesReadyCallback 注册应用显示名表就绪全局回调。
func (defaultPlatformDeps) SetNamesReadyCallback(cb func()) {
	appicon.SetNamesReadyCallback(cb)
}

// EnsureAccessibility 引导用户授权辅助功能（macOS）。
func (defaultPlatformDeps) EnsureAccessibility() error {
	return paste.EnsureAccessibility()
}

// RequestQuit 请求应用退出。
func (defaultPlatformDeps) RequestQuit(cx *core.Scope) {
	desktop.RequestQuit(cx)
}

// SetLaunchAtLogin 走真实 desktop 注册系统登录项。
func (defaultPlatformDeps) SetLaunchAtLogin(cx *core.Scope, on bool) {
	desktop.SetLaunchAtLogin(cx, on)
}

// LaunchAtLogin 走真实 desktop 异步回读系统登录项状态。
func (defaultPlatformDeps) LaunchAtLogin(cx *core.Scope, done func(on bool)) {
	desktop.LaunchAtLogin(cx, done)
}

// mockPlatformDeps 测试用 mock 实现：所有方法为空操作，避免副作用。
type mockPlatformDeps struct {
	// launchActual 为 LaunchAtLogin 回读返回的"系统真实状态"，测试可预设以模拟注册失败（P2）。
	launchActual bool
}

func (*mockPlatformDeps) SetIconReadyCallback(cb func())      {}
func (*mockPlatformDeps) SetPNGReadyCallback(cb func(string)) {}
func (*mockPlatformDeps) SetNamesReadyCallback(cb func())     {}
func (*mockPlatformDeps) EnsureAccessibility() error          { return nil }
func (*mockPlatformDeps) RequestQuit(cx *core.Scope)          {}
func (*mockPlatformDeps) SetLaunchAtLogin(cx *core.Scope, on bool) {
}
func (d *mockPlatformDeps) LaunchAtLogin(cx *core.Scope, done func(on bool)) {
	done(d.launchActual)
}
