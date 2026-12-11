// Package clipboard 的文件 URL 支持：识别复制的 file:// 内容（文本或
// Finder 的 public.file-url 表示）为文件条目，解码本地路径；第十轮问题2
// 起支持多文件（NSPasteboard 每个 item 一个 public.file-url）。
package clipboard

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"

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
// Files 回填单元素全集（第十轮问题2：统一用 Paths() 取全部路径）。
func buildFileItem(path string) history.Item {
	it := history.Item{
		Kind:     history.KindFile,
		FilePath: path,
		Files:    []string{path},
		Preview:  filepath.Base(path),
		Hash:     contentHash([]byte("file://" + path)),
	}
	if fi, err := os.Stat(path); err == nil {
		it.FileSize = fi.Size()
	}
	return it
}

// buildMultiFileItems 从多个本地文件路径构建一个多文件历史条目（第十轮
// 问题2）：预览为「N 个文件」，大小为各文件之和，哈希按全路径列表计算。
func buildMultiFileItems(paths []string) history.Item {
	var size int64
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			size += fi.Size()
		}
	}
	return history.Item{
		Kind:     history.KindFile,
		FilePath: paths[0],
		Files:    paths,
		Preview:  fmt.Sprintf("%d 个文件", len(paths)),
		FileSize: size,
		Hash:     contentHash([]byte(strings.Join(paths, "\n"))),
	}
}

// extractFileURL 从 file:// URL 文本构建条目；不是合法本地文件 URL 时返回 false。
func extractFileURL(text string) (history.Item, bool) {
	path, ok := parseFileURL(text)
	if !ok {
		return history.Item{}, false
	}
	return buildFileItem(path), true
}

// extractItems 从剪贴板快照提取历史条目（可产出多条，第十一轮需求：
// 剪贴板同时含普通文本与文件时各记一条，不再「文本优先丢弃文件」）。
// Finder 复制多个文件时每个文件是一个剪贴板 item（各含 public.file-url），
// 文本表示为多行 file:// URL。收集全部 item 的文件 URL 与 URL 文本行
// （去重保序）：普通文本 → KindText 条目；文件路径 ≥1 → KindFile 条目
// （单文件 Files=[路径]，多文件全集）；全 URL 文本是文件复制的伴随表示，
// 并入路径不产重复文本条目；两者皆无 → 图片（单元素切片）。
func extractItems(items []core.ClipboardItem) []history.Item {
	var text string
	var pngData, tiffData []byte
	var paths []string
	seen := map[string]bool{}
	addPath := func(p string) {
		// 第十四轮：内核文件引用路径（/.file/id=<inode>，微信等应用写入）
		// 解析为真实全路径（失败回退原地址），显示与点击复制都拿到真路径
		p = resolveInodeAlias(p)
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for _, it := range items {
		for _, rep := range it.Representations {
			if len(rep.Data) == 0 {
				continue // 跳过 presence-only 格式标记
			}
			switch rep.Type {
			case "public.utf8-plain-text", "text/plain", "text/plain;charset=utf-8":
				if text == "" {
					text = string(rep.Data)
				}
			case "public.file-url":
				// Finder 复制文件时的 URL 表示；可能是纯字符串，也可能是
				// 二进制 plist（bplist 开头则 parseFileURL 自然拒绝）
				if p, ok := parseFileURL(strings.TrimSpace(string(rep.Data))); ok {
					addPath(p)
				}
			case "public.png", "image/png", "PNG":
				if pngData == nil {
					pngData = rep.Data
				}
			case "public.tiff":
				if tiffData == nil {
					tiffData = rep.Data
				}
			}
		}
	}

	// 全 file:// URL 文本（Finder 复制文件的伴随表示）并入 paths
	if text != "" {
		for _, line := range strings.Split(text, "\n") {
			if p, ok := parseFileURL(strings.TrimSpace(line)); ok {
				addPath(p)
			}
		}
	}
	// 混合剪贴板各记一条（第十一轮需求）：普通文本 → 文本条目，
	// 文件路径 → 文件条目（单文件 Files=[路径]，多文件全集）
	var out []history.Item
	if text != "" && !textIsFileURLs(text) {
		out = append(out, buildItem(text))
	}
	if len(paths) > 0 {
		if len(paths) == 1 {
			out = append(out, buildFileItem(paths[0]))
		} else {
			out = append(out, buildMultiFileItems(paths))
		}
	}
	if len(out) > 0 {
		return out
	}

	data := pngData
	if data == nil {
		data = tiffData
	}
	if data == nil {
		return nil
	}
	stored, w, h, err := normalizeImage(data)
	if err != nil {
		return nil
	}
	return []history.Item{{
		Kind:      history.KindImage,
		ImageData: stored,
		ImageW:    w,
		ImageH:    h,
		Hash:      contentHash(stored),
	}}
}

// textIsFileURLs 报告文本是否每行（非空行）都是合法的 file:// URL。
func textIsFileURLs(text string) bool {
	lines := strings.Split(text, "\n")
	nonEmpty := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		nonEmpty++
		if _, ok := parseFileURL(line); !ok {
			return false
		}
	}
	return nonEmpty > 0
}

// ─── 第十四轮：内核文件引用 URL 解析 ───

// fcntlFGetpath 是 macOS fcntl 命令 F_GETPATH：把 fd 关联文件的真实全路径
// 写入缓冲区（NUL 结尾，PATH_MAX=1024）。darwin 标准库 syscall 未定义该常量。
const fcntlFGetpath = 50

// resolveInodeAlias 把 macOS 内核文件引用路径（/.file/id=<inode>，微信等
// 应用写入剪贴板的 file URL 形式）解析为真实文件系统全路径：该路径是内核
// 提供的按 inode 访问入口，open 后经 fcntl F_GETPATH 取回文件当前真实全
// 路径。非引用路径原样返回；文件已删除或解析失败时回退原地址（内部地址
// 兜底，点击复制仍可由内核解析）。
func resolveInodeAlias(path string) string {
	if !strings.HasPrefix(path, "/.file/id=") {
		return path
	}
	real, err := realPathViaFGetpath(path)
	if err != nil || real == "" {
		return path
	}
	return real
}

// realPathViaFGetpath open 路径后经 fcntl(F_GETPATH) 取真实全路径。
// F_GETPATH 把 NUL 结尾的路径写入缓冲区，无返回长度，需按 NUL 截断。
func realPathViaFGetpath(path string) (string, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY, 0)
	if err != nil {
		return "", err
	}
	defer syscall.Close(fd)
	var buf [1024]byte
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), fcntlFGetpath, uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return "", errno
	}
	end := 0
	for end < len(buf) && buf[end] != 0 {
		end++
	}
	return string(buf[:end]), nil
}
