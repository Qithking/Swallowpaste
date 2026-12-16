//go:build windows

// Windows 文件条目定位（r132 ①）：资源管理器显示并选中。
package ui

import (
	"os/exec"

	"github.com/thking/swallowpaste/internal/history"
)

// revealItem 在资源管理器中显示文件：explorer /select, 选中该文件。
func revealItem(it history.Item) {
	if path := pickRevealPath(it); path != "" {
		_ = exec.Command("explorer", "/select,", path).Start()
	}
}

// revealLabel 文件定位菜单文案（Windows）。
func revealLabel() string { return "在资源管理器中显示" }
