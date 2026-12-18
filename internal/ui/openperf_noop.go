//go:build !openperf

package ui

// openperf_noop 生产构建的空实现：取证钩子仅在 -tags openperf 构建中生效（见 openperf_hook.go）。

import "github.com/nsgo-dev/nsgo/core"

// InstallOpenPerf 生产构建为空操作。
func InstallOpenPerf(_ *core.Scope, _ *PopupPanel) {}

// setDebugPrefs 生产构建为空操作（debugPrefs 全局变量仅在 openperf 构建中存在）。
func setDebugPrefs(_ *prefsState) {}
