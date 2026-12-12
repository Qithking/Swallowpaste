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
//     一次复制只产生一条数据（需求）：有文件路径 → 只记文件条目（多文件合为
//     一条、路径为全路径），文件名罗列文本（伴随表示）不单独记条目；没有
//     文件路径才记文本条目；两者皆无回退图片条目（image.go normalizeImage）；
//     混合场景（第二十八轮：文本 + 文件）→ 记**一条**条目，文本存 Text 字段、
//     文件路径存 Files 字段
//   - extractPlainText / dropPathLines：从文本中剔除「文件表示」（file:// URL
//     行、与文件路径相同的行），剩下的才是用户真正复制的独立文本
//   - textIsFileNames：报告文本是否只是文件名罗列（判伴随文本）
//   - resolveInodeAlias / realPathViaFGetpath：微信等应用写入的内核引用
//     路径 /.file/id=<inode> 经 open + fcntl(F_GETPATH) 解析真实全路径；
//     失败回退原地址（内部地址由内核兜底）
package clipboard

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// FileURL 把本地绝对路径转为 file:// URL 字符串（百分号编码特殊字符），
// 供写剪贴板 file-url 表示使用。public.file-url 表示的数据就是这个
// URL 字符串的 UTF-8 字节（第二十八轮实测确认，与系统 NSURL 写入一致）。
func FileURL(path string) string {
	u := url.URL{Scheme: "file", Path: path}
	return u.String()
}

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

// buildMixedItem 构造「文本 + 文件」混合条目（第二十八轮）：剪贴板同时含
// 文本与文件时只记**一条**数据——文本存 Text 字段、文件路径存 Files 字段
// （后端分开存，复制时再一起取出写回剪贴板）。哈希把文本与路径一起纳入，
// 避免「同文件不同文本」被 Record 的 hash 去重合并。
// 预览串为「文本 + 文件名」，使搜索既能命中文本也能命中文件名。
func buildMixedItem(text string, paths []string) history.Item {
	var size int64
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			size += fi.Size()
		}
		names = append(names, filepath.Base(p))
	}
	preview := strings.TrimSpace(text + " " + strings.Join(names, " "))
	return history.Item{
		Kind:     history.KindFile,
		Text:     text,
		FilePath: paths[0],
		Files:    paths,
		Preview:  truncate(preview, 80),
		FileSize: size,
		Hash:     contentHash([]byte("mixed\x00" + text + "\x00" + strings.Join(paths, "\n"))),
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
		// 文本先收集，是否为「文件名罗列」在收集完所有路径后统一判定
		// （需要全局路径集合：多文件复制时每个 item 只带自己那份文件名）
		if itemText != "" && text == "" {
			text = itemText
		}
	}

	// 文本若是文件名罗列（文件复制的伴随表示），不记文本条目——文件条目已含
	// 全路径（否则同一次复制在列表里会出现「路径一条 + 文件名一条」）。
	// 这一步也覆盖「访达分两次写入剪贴板」：第二次轮询读到文件名文本时，
	// 同样不会新增文本条目。
	if text != "" && textIsFileNames(text, paths) {
		text = ""
	}

	// 文本里的 file:// URL 行是「文件复制」的另一种表示（访达把路径写成
	// URL 文本），并入 paths 并从文本中剔除；剩下的文本才是用户真正复制的
	// 独立文本（混合场景里的「文本」部分）。
	text = extractPlainText(text, addPath)
	// 文本行与某个文件全路径完全相同（如某应用把路径以纯文本形式附带），
	// 同样属于「文件表示」而非独立文本，剔除以免与文件条目重复。
	text = dropPathLines(text, paths)

	// 一次复制只产生一条数据（需求）：有文件路径 → 只记文件条目（多文件合为
	// 一条，路径为全路径），伴随的文件名文本（访达多文件复制时文本是文件名
	// 无分隔符拼接，如 "a.zipb.png"）不再额外记一条文本条目；没有文件路径才
	// 记文本条目；两者皆无才是图片条目。
	// 混合场景（第二十八轮）：剪贴板同时含**独立文本**与文件 → 仍只记
	// **一条**数据，文本存 Text 字段、文件路径存 Files 字段（复制时再一起
	// 写回剪贴板）。
	var out []history.Item
	switch {
	case len(paths) > 0 && text != "":
		out = append(out, buildMixedItem(text, paths))
	case len(paths) > 0:
		if len(paths) == 1 {
			out = append(out, buildFileItem(paths[0]))
		} else {
			out = append(out, buildMultiFileItems(paths))
		}
	case text != "":
		out = append(out, buildItem(text))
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

// splitTextLines 按行分隔符切分剪贴板文本：兼容 \n、\r、\r\n。
//
// 关键（第二十九轮）：访达复制多个文件时，剪贴板的文本表示是**用回车 \r
// 分隔**的文件名列表（如 "a.svg\rb.png"），不是 \n。只按 \n 切行会把整串
// 当成一行，文件名识别失效 → 被误判为「独立文本」→ 产生「文本 + 文件」
// 混合条目（列表出现文件名行、预览出现 4 行）。
func splitTextLines(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		return r == '\n' || r == '\r'
	})
}

// extractPlainText 从剪贴板文本中剥离「文件表示」：逐行判断是否为
// file:// URL，是则把路径并入 addPath 并丢弃该行；其余行拼回剩余文本。
// 返回值即用户真正复制的独立文本（混合场景里的「文本」部分）。
//
// 说明：访达等应用复制文件时，文本表示可能就是 file:// URL 列表（与
// public.file-url 表示是同一批文件），不能既当路径又当用户文本。
func extractPlainText(text string, addPath func(string) string) string {
	if text == "" {
		return ""
	}
	kept := make([]string, 0, 4)
	for _, line := range splitTextLines(text) {
		if p, ok := parseFileURL(strings.TrimSpace(line)); ok {
			addPath(p)
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// dropPathLines 从文本中剔除与已收集文件路径完全相同的行（某应用把路径
// 以纯文本形式附带时，这属于「文件表示」的重复，不算用户独立复制的文本）。
func dropPathLines(text string, paths []string) string {
	if text == "" || len(paths) == 0 {
		return text
	}
	known := make(map[string]bool, len(paths))
	for _, p := range paths {
		known[p] = true
	}
	lines := splitTextLines(text)
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if known[strings.TrimSpace(line)] {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// textIsFileNames 判定文本是否只是文件名的罗列（文件复制的伴随表示，不是
// 用户复制的独立文本）：两种形态都算——
//  1. 每行等于某个文件名（Finder 单文件复制：文本 = 文件名）
//  2. 多个文件名无分隔符直接拼接（访达/微信多文件复制：文本 =
//     "Maccy.app.zippreview_png.png"，行判定不成立）
//
// paths 用**全部**剪贴板 item 收集到的文件路径（全局）：多文件复制时每个
// item 只带自己那份文件名文本，拼接文本出现在哪个 item 并不确定。
func textIsFileNames(text string, paths []string) bool {
	if len(paths) == 0 {
		return false
	}
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		if base := filepath.Base(p); base != "" {
			names = append(names, base)
		}
	}
	if len(names) == 0 {
		return false
	}
	// 形态1：逐行等于某个文件名（行分隔符兼容 \n / \r / \r\n——访达多文件
	// 复制时文件名列表是用 \r 分隔的，第二十九轮修正）
	nonEmpty := 0
	allLines := true
	for _, line := range splitTextLines(text) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		nonEmpty++
		if !containsString(names, line) {
			allLines = false
			break
		}
	}
	if allLines && nonEmpty > 0 {
		return true
	}
	// 形态2：文件名无分隔符拼接
	return textIsConcatenatedNames(text, names)
}

// textIsConcatenatedNames 判定文本能否由文件名依次拼接而成（无分隔符）：
// 回溯匹配（文件名按长度降序，长名优先），全部用完且文本恰好耗尽 → true。
func textIsConcatenatedNames(text string, names []string) bool {
	if text == "" {
		return false
	}
	sorted := append([]string(nil), names...)
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
	var match func(rem string) bool
	match = func(rem string) bool {
		if rem == "" {
			return true
		}
		for _, n := range sorted {
			if n != "" && strings.HasPrefix(rem, n) && match(rem[len(n):]) {
				return true
			}
		}
		return false
	}
	return match(text)
}

// containsString 判断切片中是否含指定字符串。
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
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
