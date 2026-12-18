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
// 调用方须先经 WarmupAll 后台预热，就绪后通过 NamesReadyCallback 刷新 UI。
func Name(id string) string {
	namesMu.RLock()
	defer namesMu.RUnlock()
	if namesTable == nil {
		return ""
	}
	return namesTable[id]
}

// WarmupAll 启动预热统一入口：darwin 一次全盘扫描同时回填显示名/应用列表与图标扫描表（含持久化），
// 子进程峰值较原 Warmup+WarmNames 双链减半（r160 立项）；其余平台仅走图标表预热，并发只启动一次。
func WarmupAll() {
	if runtime.GOOS == "windows" {
		return // Windows 图标走 exe 提取，无需扫描表（沿用原 Warmup 短路语义）
	}
	namesMu.Lock()
	if namesTable != nil || namesLoading {
		namesMu.Unlock()
		return
	}
	namesLoading = true
	namesMu.Unlock()
	go warmAll()
}

func warmAll() {
	// 单飞：扫描期间占住图标表构建权，ensureTable 不会并发起第二链（双链 plutil 风暴会拖垮 CI/慢机扫描）
	table.mu.Lock()
	claim := table.m == nil && !table.loading
	if claim {
		table.loading = true
	}
	table.mu.Unlock()

	list, tbl := warmScan()
	if len(list) > 0 {
		m := make(map[string]string, len(list))
		for _, a := range list {
			m[a.BundleID] = a.Name
		}
		namesMu.Lock()
		namesTable = m
		appsTable = list
		namesLoading = false
		cb := onNamesReady
		namesMu.Unlock()
		if cb != nil {
			cb()
		}
	} else {
		// 扫描失败/平台无应用列表：不写缓存保持可重试，也不触发就绪回调
		namesMu.Lock()
		namesLoading = false
		namesMu.Unlock()
	}
	if !claim {
		return // 未占到构建权：图标表已就绪或由后台链负责
	}
	if len(tbl) > 0 {
		fillTable(tbl) // 同一次扫描的投影直接落表，免二次扫描
		return
	}
	// 扫描失败：释放构建权，交 ensureTable 兜底（持久化命中或可重试）
	table.mu.Lock()
	table.loading = false
	table.mu.Unlock()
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

// Apps 返回已预热的已安装应用列表（WarmupAll 时一并构建）；未就绪返回 nil（非阻塞，渲染路径安全）。
// 选择应用对话框优先读它命中缓存秒开，避免打开对话框时才开始全盘扫描拖慢首帧。
func Apps() []AppEntry {
	namesMu.RLock()
	defer namesMu.RUnlock()
	if appsTable == nil {
		return nil
	}
	out := make([]AppEntry, len(appsTable))
	copy(out, appsTable)
	return out
}

// Prime 将外部扫描结果写入显示名与应用列表两表缓存（幂等，空结果忽略），供预热缺失时的兜底回填。
func Prime(list []AppEntry) {
	if len(list) == 0 {
		return
	}
	m := make(map[string]string, len(list))
	for _, a := range list {
		m[a.BundleID] = a.Name
	}
	namesMu.Lock()
	namesTable = m
	appsTable = list
	namesLoading = false
	namesMu.Unlock()
}

var (
	namesMu      sync.RWMutex
	namesTable   map[string]string
	appsTable    []AppEntry
	namesLoading bool
	onNamesReady func()
)
