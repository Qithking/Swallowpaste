//go:build linux

// Linux 文件条目定位（r132 ①）：无统一「定位」接口，退而打开所在目录。
package ui

import (
	"os/exec"
	"path/filepath"

	"github.com/thking/swallowpaste/internal/history"
)

// revealItem 打开文件所在文件夹：xdg-open 目录。
func revealItem(it history.Item) {
	if path := pickRevealPath(it); path != "" {
		_ = exec.Command("xdg-open", filepath.Dir(path)).Start()
	}
}

// revealLabel 文件定位菜单文案（Linux）。
func revealLabel() string { return "打开所在文件夹" }
