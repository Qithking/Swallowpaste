package appicon

// 应用选择器条目与扫描分发（r139 忽略应用选择对话框）：各平台扫描已安装应用并提取 bundle id 与显示名。

import (
	"runtime"
	"sync"
)

// AppEntry 应用选择对话框条目：bundle id 与显示名（图标由 PNG(bundleID) 异步取，与来源图标同一缓存）。
type AppEntry struct {
	BundleID string
	Name     string
}

// ListInstalledApps 扫描本机已安装应用（名称按显示名排序，bundle id 去重），供忽略应用选择对话框；全盘扫描秒级操作，仅允许后台 goroutine 调用。
func ListInstalledApps() []AppEntry {
	switch runtime.GOOS {
	case "darwin":
		return appsFromDirs(appDirs())
	default:
		return nil
	}
}

// Name 按 bundle id 查应用显示名；未就绪返回 ""（非阻塞，渲染路径安全）。
// 调用方须先经 WarmNames 后台预热，就绪后通过 NamesReadyCallback 刷新 UI。
func Name(id string) string {
	namesMu.RLock()
	defer namesMu.RUnlock()
	if namesTable == nil {
		return ""
	}
	return namesTable[id]
}

// WarmNames 后台预热显示名缓存（全盘扫描秒级操作，不能在 UI 线程触发）。
// 完成后调用 onNamesReady 回调（UI 经 cx.Post 刷新）；并发调用只启动一次扫描。
func WarmNames() {
	namesMu.Lock()
	if namesTable != nil {
		cb := onNamesReady
		namesMu.Unlock()
		if cb != nil {
			cb()
		}
		return
	}
	if namesLoading {
		namesMu.Unlock()
		return
	}
	namesLoading = true
	namesMu.Unlock()
	go func() {
		m := map[string]string{}
		for _, a := range ListInstalledApps() {
			m[a.BundleID] = a.Name
		}
		namesMu.Lock()
		namesTable = m
		namesLoading = false
		cb := onNamesReady
		namesMu.Unlock()
		if cb != nil {
			cb()
		}
	}()
}

// SetNamesReadyCallback 注册表就绪回调（UI 刷新用）；已就绪时立即同步调用。
func SetNamesReadyCallback(fn func()) {
	namesMu.Lock()
	onNamesReady = fn
	ready := namesTable != nil
	namesMu.Unlock()
	if ready && fn != nil {
		fn()
	}
}

var (
	namesMu      sync.RWMutex
	namesTable   map[string]string
	namesLoading bool
	onNamesReady func()
)
