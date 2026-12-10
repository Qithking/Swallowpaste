// File URL support for the clipboard poller: recognizing copied file URLs
// (as text or Finder's public.file-url representation) and recording them
// as file history items with the decoded local path.
// 文件 URL 支持：把复制的 file:// 内容识别为文件条目（解码本地路径）。
package clipboard

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/thking/swallowpaste/internal/history"
)

// parseFileURL 判断 text 是否为单行 file:// URL，返回解码后的本地路径。
// 仅接受指向本地绝对路径的 URL（拒绝远程主机、相对路径与多行文本）。
func parseFileURL(text string) (string, bool) {
	if !strings.HasPrefix(text, "file://") || strings.ContainsAny(text, "\n\r") {
		return "", false
	}
	path, err := url.PathUnescape(strings.TrimPrefix(text, "file://"))
	if err != nil || path == "" || !filepath.IsAbs(path) {
		return "", false
	}
	return path, true
}

// buildFileItem 从本地文件路径构建历史条目：文件名做预览，可取得时记录大小。
func buildFileItem(path string) history.Item {
	it := history.Item{
		Kind:     history.KindFile,
		FilePath: path,
		Preview:  filepath.Base(path),
		Hash:     contentHash([]byte("file://" + path)),
	}
	if fi, err := os.Stat(path); err == nil {
		it.FileSize = fi.Size()
	}
	return it
}

// extractFileURL 从 file:// URL 文本构建条目；不是合法本地文件 URL 时返回 false。
func extractFileURL(text string) (history.Item, bool) {
	path, ok := parseFileURL(text)
	if !ok {
		return history.Item{}, false
	}
	return buildFileItem(path), true
}
