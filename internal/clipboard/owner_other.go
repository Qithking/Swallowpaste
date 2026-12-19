//go:build !windows

package clipboard

import "github.com/nsgo-dev/nsgo/core"

// clipboardOwnerApp 非 Windows 平台不查剪贴板 owner，返回零值（来源保持前台快照语义）。
func clipboardOwnerApp() core.FrontmostAppInfo { return core.FrontmostAppInfo{} }
