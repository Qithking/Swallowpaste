// Package clipboard 的文件 URL 支持：识别复制的 file:// 内容（文本或
// Finder 的 public.file-url 表示）为文件条目，解码本地路径；第十轮问题2
// 起支持多文件（NSPasteboard 每个 item 一个 public.file-url）。
//
// 本文件职责：文件条目识别构造 + 轮询器的条目提取总入口 + 内核引用路径
// 解析。全部为纯函数（唯一系统调用在 resolveInodeAlias），测试友好。
// 内容清单：
//   - parseFileURL：单行 file:// URL → 本地绝对路径（拒绝远程主机、
//     相对路径、多行文本、二进制 plist）
//   - buildFileItem / buildMultiFileItems：构造 KindFile 条目——单文件
//     预览为文件名，多文件预览为「N 个文件」；FileSize 尽量取 os.Stat；
//     哈希按全路径（或路径列表）计算
//   - extractItems：轮询器条目提取总入口（clipboard.go StartPoller 调用）。
//     遍历全部剪贴板 item 的表示收集 utf8 文本 / file-url / png / tiff；
//     文本与文件各自成条（第十一轮：混合剪贴板各记一条，不再文本优先）；
//     全 URL 文本是 Finder 复制文件的伴随表示，并入路径不产重复文本条目；
//     无文本无文件时回退图片条目（image.go normalizeImage）
//   - textIsFileURLs：报告文本是否每非空行都是 file:// URL（判伴随文本）
//   - resolveInodeAlias / realPathViaFGetpath：微信等应用写入的内核引用
//     路径 /.file/id=<inode> 经 open + fcntl(F_GETPATH) 解析真实全路径；
//     失败回退原地址（内部地址由内核兜底）
package clipboard

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	addPath := func(p string) string {
		// 第十四轮：内核文件引用路径（/.file/id=<inode>，Finder/微信等应用
		// 写入）解析为真实全路径（失败回退原地址）；返回规范化后的路径供
		// 调用方判断伴随文本。
		p = resolveInodeAlias(p)
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
		return p
	}
	for _, it := range items {
		var itemText string
		var itemPaths []string
		hasFileURL := false
		for _, rep := range it.Representations {
			if len(rep.Data) == 0 {
				continue // 跳过 presence-only 格式标记
			}
			switch rep.Type {
			case "public.utf8-plain-text", "text/plain", "text/plain;charset=utf-8":
				if itemText == "" {
					itemText = string(rep.Data)
				}
			case "public.file-url":
				// Finder 复制文件时的 URL 表示；可能是纯字符串，也可能是
				// 二进制 plist（bplist 开头则 parseFileURL 自然拒绝）
				if p, ok := parseFileURL(strings.TrimSpace(string(rep.Data))); ok {
					hasFileURL = true
					if resolved := addPath(p); resolved != "" {
						itemPaths = append(itemPaths, resolved)
					}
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
		// Finder 复制文件时同一 item 还带 public.utf8-plain-text（= 文件名）
		// 作为伴随表示，不是用户复制的独立文本：文件条目已显示全路径，不再
		// 多记一条文件名条目。仅当文本确实等于该 item 文件名时才抑制，避免
		// 误伤「普通文本 + 文件」混合剪贴板。
		if itemText != "" && !(hasFileURL && textIsFileNames(itemText, itemPaths)) && text == "" {
			text = itemText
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

// textIsFileNames 报告文本每行（非空行）是否都是 paths 中某个文件的
// 文件名。Finder 复制文件时会在同一剪贴板 item 里附带文件名文本表示，
// 用它判断该文本是伴随表示而非用户复制的独立文本。
func textIsFileNames(text string, paths []string) bool {
	if len(paths) == 0 {
		return false
	}
	names := make(map[string]bool, len(paths))
	for _, p := range paths {
		names[filepath.Base(p)] = true
	}
	nonEmpty := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		nonEmpty++
		if !names[line] {
			return false
		}
	}
	return nonEmpty > 0
}

// ─── 第十四轮：内核文件引用 URL 解析 ───

// fcntlFGetpath 是 macOS fcntl 命令 F_GETPATH：把 fd 关联文件的真实全路径
// 写入缓冲区（NUL 结尾，PATH_MAX=1024）。darwin 标准库 syscall 未定义该常量。
const fcntlFGetpath = 50

// fileRefCache 缓存 /.file/id=... → 真实路径的解析结果（旧历史条目每次
// 渲染都会走显示层解析，避免重复调用 Foundation）。
var fileRefCache sync.Map

// resolveFileReferencePathCached 解析文件引用路径并缓存；普通路径直接返回。
func resolveFileReferencePathCached(path string) string {
	if !strings.Contains(path, "/.file/id=") {
		return path
	}
	if v, ok := fileRefCache.Load(path); ok {
		return v.(string)
	}
	real := resolveFileReferencePath(path)
	if real == path || strings.Contains(real, "/.file/id=") {
		real = "" // Foundation 未解析（或原样返回）视为失败
	}
	fileRefCache.Store(path, real)
	return real
}

// ResolveFileReferencePath 解析 macOS 内核文件引用路径（/.file/id=...）
// 为真实文件系统全路径；普通路径原样返回；无法解析返回空串。
// 供显示层处理已存入历史库的旧别名条目：列表永远不展示 .file/id 内部地址。
func ResolveFileReferencePath(path string) string {
	return resolveFileReferencePathCached(path)
}

// resolveInodeAlias 把 macOS 内核文件引用路径（/.file/id=<inode>，微信等
// 应用写入剪贴板的 file URL 形式）解析为真实文件系统全路径。非引用路径
// 原样返回；文件已删除或解析失败时回退原地址（内部地址兜底，点击复制仍
// 可由内核解析）。
func resolveInodeAlias(path string) string {
	if !strings.Contains(path, "/.file/id=") {
		return path
	}
	// 首选 Foundation（NSURL 持有文件引用记录，能解析 /.file 别名）；
	// 旧系统上再尝试 open + fcntl(F_GETPATH) 兜底。
	if real := resolveFileReferencePathCached(path); real != "" {
		return real
	}
	if real, err := realPathViaFGetpath(path); err == nil && real != "" {
		return real
	}
	return path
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
