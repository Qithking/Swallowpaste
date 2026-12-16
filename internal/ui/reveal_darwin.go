//go:build darwin

// macOS 文件条目定位（r132 ①）：Finder 显示并选中。
package ui

import (
	"os/exec"

	"github.com/thking/swallowpaste/internal/history"
)

// revealItem 在 Finder 中显示文件：open -R 选中该文件。
func revealItem(it history.Item) {
	if path := pickRevealPath(it); path != "" {
		_ = exec.Command("open", "-R", path).Start()
	}
}

// revealLabel 文件定位菜单文案（macOS）。
func revealLabel() string { return "在 Finder 中显示" }
