// 文件条目定位的共享路径挑选（r132 ①）：三平台各自实现 revealItem/revealLabel。
package ui

import (
	"os"
	"strings"

	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
)

// pickRevealPath 返回条目首个可定位的真实路径：内核引用路径（/.file/id=）先解析，源文件不存在的跳过；无可定位路径返回空串。
func pickRevealPath(it history.Item) string {
	for _, path := range it.Paths() {
		if r := clipboard.ResolveFileReferencePath(path); r != "" {
			path = r
		}
		if path == "" || strings.Contains(path, "/.file/id=") {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}
