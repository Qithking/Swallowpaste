// Package clipboard 的文件 URL 支持：识别复制的 file:// 内容为文件条目，解码本地路径，支持多文件。另含轮询器条目提取总入口 extractItems 与内核引用路径解析。
package clipboard

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// FileURL 把本地绝对路径转为 file:// URL 字符串（百分号编码），即 public.file-url 表示的 UTF-8 字节内容。
func FileURL(path string) string {
	u := url.URL{Scheme: "file", Path: path}
	return u.String()
}

// parseFileURL 判断 text 是否为指向本地绝对路径的单行 file:// URL，返回解码后的本地路径。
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

// buildFileItem 从本地路径构造文件条目：文件名做预览，可取时记录大小，Files 回填单元素全集。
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

// buildMultiFileItem 构造多文件条目：预览为「N 个文件」，大小为各文件之和，哈希按全路径列表。
func buildMultiFileItem(paths []string) history.Item {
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

// buildMixedItem 构造「文本 + 文件」混合条目：文本存 Text、路径存 Files；哈希纳入文本与路径避免「同文件不同文本」被去重合并。预览串为「文本 + 文件名」使搜索既能命中文本也能命中文件名。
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

// extractItems 从剪贴板快照提取条目（可多条）：收集全部 item 的文件 URL 与文本（去重保序）；文件路径 ≥1 记文件条目，独立文本记文本条目，两者皆无回退图片。
func extractItems(items []core.ClipboardItem) []history.Item {
	var text string
	var pngData, tiffData []byte
	var paths []string
	seen := map[string]bool{}
	addPath := func(p string) string {
		// 内核文件引用路径（/.file/id=<inode>）解析为真实全路径，失败回退原地址；返回值供伴随文本判定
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
				// Finder 复制文件时的 URL 表示；二进制 plist（bplist 开头）由 parseFileURL 自然拒绝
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
			default:
				// Windows 原生剪贴板格式（CF_UNICODETEXT / CF_HDROP / CF_DIB 等）
				var wfd windowsFormatData
				if extractWindowsFormats(rep.Type, rep.Data, &wfd) {
					if wfd.Text != "" && itemText == "" {
						itemText = wfd.Text
					}
					for _, p := range wfd.Paths {
						addPath(p)
					}
					if wfd.PNGData != nil && pngData == nil {
						pngData = wfd.PNGData
					}
				}
			}
		}
		// 文本先收集，是否为「文件名罗列」在收集完所有路径后统一判定（需全局路径集合）
		if itemText != "" && text == "" {
			text = itemText
		}
	}

	// 文本若是文件名罗列（文件复制的伴随表示）不记文本条目；也覆盖访达分两次写入剪贴板的场景
	if text != "" && textIsFileNames(text, paths) {
		text = ""
	}

	// 文本中的 file:// URL 行并入 paths 并剔除，剩下的才是用户独立文本
	text = extractPlainText(text, addPath)
	// 与文件全路径相同的文本行同属「文件表示」，剔除以免与文件条目重复
	text = dropPathLines(text, paths)

	// 一次复制只产生一条数据：文本与文件并存记混合条目（文本存 Text、路径存 Files），仅有文件记文件条目，仅有文本记文本条目
	var out []history.Item
	switch {
	case len(paths) > 0 && text != "":
		out = append(out, buildMixedItem(text, paths))
	case len(paths) > 0:
		if len(paths) == 1 {
			out = append(out, buildFileItem(paths[0]))
		} else {
			out = append(out, buildMultiFileItem(paths))
		}
	case text != "":
		out = append(out, BuildItem(text))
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
		// 超大图或解码失败不静默吞掉，记日志便于定位「截图未入库」类反馈
		log.Printf("图像解码失败，跳过入库: %v", err)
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

// splitTextLines 按行切分文本，兼容 \n、\r、\r\n——访达多文件复制的文本表示用 \r 分隔文件名，只按 \n 切会误判为独立文本。
func splitTextLines(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		return r == '\n' || r == '\r'
	})
}

// extractPlainText 逐行剥离 file:// URL 行（路径并入 addPath），返回用户真正复制的独立文本。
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

// dropPathLines 剔除与已收集文件路径完全相同的行（属「文件表示」而非独立文本）。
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

// textIsFileNames 判定文本是否只是文件名罗列（伴随表示）：每行等于某文件名，或多文件名无分隔符拼接；paths 用全部 item 收集的路径。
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
	// 形态1：逐行等于某个文件名（行分隔兼容 \n/\r/\r\n）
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

// textIsConcatenatedNamesMax 文件名拼接判定的文本长度上限：超过此值直接返回 false，
// 避免回溯匹配在极端场景（长文本 + 短文件名）下的指数级复杂度（P2-3.2 修复）。
const textIsConcatenatedNamesMax = 200

// textIsConcatenatedNames 判定文本能否由文件名无分隔符拼接而成（回溯匹配，长名优先）。
// 长度超过 textIsConcatenatedNamesMax 直接返回 false，避免指数级最坏复杂度（P2-3.2 修复）。
func textIsConcatenatedNames(text string, names []string) bool {
	if text == "" || len(text) > textIsConcatenatedNamesMax {
		return false
	}
	sorted := append([]string(nil), names...)
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
	// 动态规划记忆化：已访问的 rem 子串不再重复展开
	visited := make(map[string]bool)
	var match func(rem string) bool
	match = func(rem string) bool {
		if rem == "" {
			return true
		}
		if visited[rem] {
			return false
		}
		visited[rem] = true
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

// ─── 内核文件引用 URL 解析 ───

// fileRefCacheMax 文件引用路径缓存条目上限（P1-2.3 修复：防止无限增长）
const fileRefCacheMax = 256

// fileRefCache 缓存 /.file/id=... → 真实路径的解析结果（旧条目每次渲染都会解析，避免重复调用 Foundation）。
// LRU 缓存，上限 fileRefCacheMax 条，超限淘汰最久未访问（P1-2.3 修复：原 sync.Map 无上限无清理）。
var fileRefCache = newFileRefLRU(fileRefCacheMax)

// fileRefLRU 线程安全的字符串 LRU 缓存：order 维护访问序（尾部最近），超上限淘汰头部最旧条目。
type fileRefLRU struct {
	mu      sync.Mutex
	max     int
	entries map[string]string
	order   []string
}

// newFileRefLRU 创建上限为 max 的文件引用路径 LRU 缓存。
func newFileRefLRU(max int) *fileRefLRU {
	return &fileRefLRU{
		max:     max,
		entries: make(map[string]string),
	}
}

// load 查询缓存，命中时刷新访问序并返回值与 true。
func (c *fileRefLRU) load(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.entries[key]
	if !ok {
		return "", false
	}
	c.touchLocked(key)
	return v, true
}

// store 写入缓存，超上限时淘汰最久未访问的条目。
func (c *fileRefLRU) store(key, val string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; !exists {
		c.order = append(c.order, key)
	}
	c.entries[key] = val
	for len(c.entries) > c.max && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

// touchLocked 把 key 移到访问序尾部（调用方需持有 mu）。
func (c *fileRefLRU) touchLocked(key string) {
	for i, v := range c.order {
		if v == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			c.order = append(c.order, key)
			return
		}
	}
}

// resolveFileReferencePathCached 解析文件引用路径并缓存；普通路径直接返回。
func resolveFileReferencePathCached(path string) string {
	if !strings.Contains(path, "/.file/id=") {
		return path
	}
	if v, ok := fileRefCache.load(path); ok {
		return v
	}
	real := resolveFileReferencePath(path)
	if real == path || strings.Contains(real, "/.file/id=") {
		real = "" // Foundation 未解析（或原样返回）视为失败
	}
	fileRefCache.store(path, real)
	return real
}

// ResolveFileReferencePath 解析内核文件引用路径（/.file/id=...）为真实全路径；普通路径原样返回，无法解析返回空串（显示层绝不展示内部地址）。
func ResolveFileReferencePath(path string) string {
	return resolveFileReferencePathCached(path)
}

// resolveInodeAlias 把内核文件引用路径（/.file/id=<inode>）解析为真实全路径；非引用路径原样返回，解析失败回退原地址（点击复制仍可由内核解析）。
func resolveInodeAlias(path string) string {
	if !strings.Contains(path, "/.file/id=") {
		return path
	}
	// 首选 Foundation（NSURL 能解析 /.file 别名）；旧系统再尝试 fcntl(F_GETPATH) 兜底
	if real := resolveFileReferencePathCached(path); real != "" {
		return real
	}
	if real, err := realPathViaFGetpath(path); err == nil && real != "" {
		return real
	}
	return path
}
