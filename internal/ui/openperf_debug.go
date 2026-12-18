//go:build openperf

package ui

// openperf 构建标签下的调试状态：debugPrefs 持有最近一次创建的偏好设置状态，
// 供 openperf_hook.go 取证钩子访问。仅在 -tags openperf 构建中编译，
// 生产构建由 openperf_noop.go 提供空实现，避免包级全局变量状态泄漏。

var debugPrefs *prefsState

// setDebugPrefs 在 openperf 构建中赋值给全局变量供取证钩子使用。
func setDebugPrefs(ps *prefsState) { debugPrefs = ps }
