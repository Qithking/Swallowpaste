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

// Name 按 bundle id 查应用显示名（懒扫描缓存一次；未收录返回 ""）；UI 线程读取前须先经 WarmNames 后台预热。
func Name(id string) string {
	namesOnce.Do(func() {
		m := map[string]string{}
		for _, a := range ListInstalledApps() {
			m[a.BundleID] = a.Name
		}
		namesTable = m
	})
	return namesTable[id]
}

// WarmNames 后台预热显示名缓存（Name 首次调用是秒级全盘扫描，不能在 UI 线程触发）。
func WarmNames() {
	go func() { Name("") }()
}

var (
	namesOnce  sync.Once
	namesTable map[string]string
)
