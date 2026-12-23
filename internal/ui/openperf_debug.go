//go:build openperf

package ui

// debugPrefs 最近一次创建的偏好设置状态，供 openperf_hook.go 取证钩子访问：仅 -tags openperf 构建编译，生产构建由 openperf_noop.go 提供空实现避免包级全局状态泄漏。

var debugPrefs *prefsState

// setDebugPrefs 在 openperf 构建中赋值给全局变量供取证钩子使用。
func setDebugPrefs(ps *prefsState) { debugPrefs = ps }
