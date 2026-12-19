// Package clipboard 轮询系统剪贴板并把新条目写入历史库（文件/图片提取在 file.go、image.go）。轮询以 ClipboardChangeCount 序列号门控：内容未变的 tick 零数据读取；序列号不可用（-1）时回退每 tick 读取并以内容哈希判重。
package clipboard

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// countGate 跟踪剪贴板序列号判断内容是否变化；-1（不可用）恒视为变化回退全量读取，首个有效序列号建立基线。
//
// 线程安全：无锁仅限单 goroutine 访问（watcher 与轮询均经 cx.Post 串行排队），并发化须加锁（P1-2.4 注释）。
type countGate struct {
	last int64
	seen bool
}

// changed 报告本 tick 是否需要完整读取剪贴板；count 有效时记录基线。
func (g *countGate) changed(count int64) bool {
	if count < 0 {
		return true // 序列号不可用：回退全量读取
	}
	if g.seen && count == g.last {
		return false // 内容未变：跳过读取
	}
	g.last, g.seen = count, true
	return true
}

// StartPoller 检查剪贴板变化并仅在内容变化时读取入库，新条目入库后回调 onRecord 刷新列表。paused / consumeIgnoreNext / ignoreSource / ignoreTypes / ignoreContent 由 UI 侧提供（§3 暂停、「仅忽略下一次复制」、r132 ①忽略来源应用与 r139 忽略生成器类型/内容正则，回调读最新名单避免快照过期）。
// 文档第 12 项：支持事件驱动的平台用原生事件监听替代轮询压低 CPU；不支持的平台回退纯轮询。
// P7-8.2：通过 ClipboardReader 接口抽象剪贴板读取，默认使用 autoReader（nsgo 原生 API 出错时自动回退分离 API），测试可注入 mock。
func StartPoller(cx *core.Scope, s settings.Settings, store *history.Store,
	onRecord func(), paused func() bool, consumeIgnoreNext func() bool, ignoreSource func(srcID string) bool,
	ignoreTypes func(types []string) bool, ignoreContent func(it history.Item) bool,
	sensitive func(it history.Item) (hit bool, drop bool),
	intervalMS func() int) {
	StartPollerWithReader(cx, s, store, NewAutoReader(cx), onRecord, paused, consumeIgnoreNext, ignoreSource, ignoreTypes, ignoreContent, sensitive, intervalMS)
}

// StartPollerWithReader 使用指定的 ClipboardReader 启动轮询器（P7-8.2：测试可注入 mock reader）。
func StartPollerWithReader(cx *core.Scope, s settings.Settings, store *history.Store, reader ClipboardReader,
	onRecord func(), paused func() bool, consumeIgnoreNext func() bool, ignoreSource func(srcID string) bool,
	ignoreTypes func(types []string) bool, ignoreContent func(it history.Item) bool,
	sensitive func(it history.Item) (hit bool, drop bool),
	intervalMS func() int) {
	var mu sync.Mutex
	lastHash := ""
	var gate countGate
	// currentInterval 每次调度读取最新间隔设置；提供器为 nil 时沿用启动快照
	currentInterval := func() time.Duration {
		ms := s.CheckIntervalMS
		if intervalMS != nil {
			ms = intervalMS()
		}
		return durationFromMS(ms)
	}

	// processItems 提取条目、判重、入库并回调刷新；返回是否处理了数据。src 为变化确认时刻的前台应用快照（r93）：在变化 tick 内立即抓取，等不到 ReadClipboardItems 异步往返——否则多错记一拍。
	processItems := func(items []core.ClipboardItem, src core.FrontmostAppInfo) {
		if len(items) == 0 {
			return
		}
		// 暂停记录（§3 ignoreEvents）：跳过本次
		if paused != nil && paused() {
			return
		}
		// 仅忽略下一次复制（§3 ignoreOnlyNextEvent）：消费后跳过
		if consumeIgnoreNext != nil && consumeIgnoreNext() {
			return
		}
		// 忽略来源应用（r132 ①）：名单命中的来源整批不入库，且不更新判重基线——名单移除后同内容仍可入库
		if ignoreSource != nil && ignoreSource(src.ID) {
			return
		}
		// 忽略剪贴板生成器类型（r139）：原始类型名集合命中忽略清单则整批不入库，在内容提取前短路，同样不动判重基线
		if ignoreTypes != nil && len(items) > 0 {
			ts := make([]string, 0, len(items)*2)
			for i := range items {
				for _, rep := range items[i].Representations {
					ts = append(ts, rep.Type)
				}
			}
			if ignoreTypes(ts) {
				return
			}
		}
		// 提取条目（可多条）：多文件复制时每个文件是一个 item
		got := extractItems(items)
		if len(got) == 0 {
			return
		}
		// 忽略内容正则（r139）：命中条目（文本匹配文本、文件匹配路径）丢弃，剩余照常入库；命中同样不动判重基线
		if ignoreContent != nil && len(got) > 0 {
			kept := make([]history.Item, 0, len(got))
			for i := range got {
				if !ignoreContent(got[i]) {
					kept = append(kept, got[i])
				}
			}
			got = kept
			if len(got) == 0 {
				return
			}
		}
		// 前台应用快照（bundle id + 名称）须先于敏感判定写入：来源命中依赖 SourceApp
		if src.ID != "" {
			for i := range got {
				got[i].SourceApp = src.ID
				got[i].SourceName = src.Name
			}
		}
		// 敏感数据防护（能力扩展 15）：在忽略链之后、入库之前。命中后按动作处置：
		// drop=true 丢弃该条目（不入库、不更新判重基线）；否则标记 Sensitive 入库（展示层打码）。
		if sensitive != nil && len(got) > 0 {
			kept := make([]history.Item, 0, len(got))
			for i := range got {
				hit, drop := sensitive(got[i])
				if hit {
					if drop {
						continue
					}
					got[i].Sensitive = true
				}
				kept = append(kept, got[i])
			}
			got = kept
			if len(got) == 0 {
				return
			}
		}
		// 多条目哈希串用于整体判重
		hash := ""
		for i := range got {
			hash += got[i].Hash
		}
		mu.Lock()
		same := hash == lastHash
		lastHash = hash
		mu.Unlock()
		if same {
			return
		}

		// Record the new items（Record 内 ON CONFLICT(hash) 兜底去重）
		for i := range got {
			if _, err := store.Record(&got[i]); err != nil {
				log.Printf("[clipboard] 记录条目 %d/%d 失败: %v", i+1, len(got), err)
			}
		}
		if onRecord != nil {
			onRecord()
		}
	}

	// checkAndProcess 执行一次剪贴板检查（序列号门控 → 读取 → processItems）。
	// watcher 事件和轮询超时都调用此函数；序列号门控去重避免重复读取（P7-8.2：通过 reader 接口抽象）。
	checkAndProcess := func() {
		if cx.Disposed() {
			return
		}
		reader.ChangeCount(func(count int64) {
			if cx.Disposed() {
				return
			}
			if !gate.changed(count) {
				return
			}
			// 来源优先取剪贴板写入者（owner，修复 RDP 等远程同步场景记成上次前台应用），不可用回退 r93 前台快照
			src := clipboardOwnerApp()
			if src.ID == "" {
				src = cx.FrontmostApp()
			}
			reader.ReadItems(func(items []core.ClipboardItem, err error) {
				if err != nil {
					return // 读取器内部已处理回退（autoReader）
				}
				processItems(items, src)
			})
		})
	}

	// 启动事件驱动监听器：事件可用即停轮询（Windows/Linux 独占），失败或不支持的平台回退纯轮询。
	pollActive := startWatcher(cx, func() {
		cx.Post(checkAndProcess)
	})

	// scheduleNext 在 interval 后重排单次检查（轮询模式）。
	var scheduleNext func()
	scheduleNext = func() {
		if cx.Disposed() {
			return
		}
		cx.AfterFunc(currentInterval(), func() {
			if cx.Disposed() {
				return
			}
			checkAndProcess()
			scheduleNext()
		})
	}

	if pollActive {
		// 轮询模式：首次检查立即启动（不等 interval），之后按间隔重排
		cx.AfterFunc(0, func() {
			checkAndProcess()
			scheduleNext()
		})
	} else {
		// 事件独占模式：仅一次初始入库（启动时剪贴板已有内容），后续全由事件驱动
		cx.AfterFunc(0, checkAndProcess)
	}
}

// startWatcher 启动平台剪贴板监听器，返回是否轮询兜底：
// 不可用（nil）或初始化失败回退轮询（true）；成功则事件独占（false，轮询不启动）。
func startWatcher(cx *core.Scope, onChange func()) bool {
	w := newClipboardWatcher()
	if w == nil {
		return true
	}
	if err := w.Start(cx, onChange); err != nil {
		return true
	}
	// 作用域销毁时停止监听（应用退出 / 测试清理）
	cx.Cleanup(w.Stop)
	return false
}

// durationFromMS 把毫秒转 Duration：≤0 取默认 250ms，下限 200ms。
func durationFromMS(ms int) time.Duration {
	if ms <= 0 {
		ms = 250
	}
	if ms < 200 {
		ms = 200
	}
	return time.Duration(ms) * time.Millisecond
}

// BuildItem 从文本构造文本条目（r132 ③ 批量复制拼接复用；剪贴板入库与 UI 拼接入库共用同一 hash/preview 口径）。
func BuildItem(text string) history.Item {
	return history.Item{
		Kind:    history.KindText,
		Text:    text,
		Preview: truncate(text, 80),
		Hash:    contentHash([]byte(text)),
	}
}

// contentHash 返回数据的十六进制 SHA-256 哈希。
func contentHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// truncate 把 s 截断到 maxChars 并加省略号。
func truncate(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars-1]) + "…"
}

// FilterItems 按搜索模式过滤条目（§6.3）：exact 大小写不敏感子串 / fuzzy 字符按序 / regex 正则 / mixed 依次尝试子串→正则→模糊。
// r100 L3：匹配全部走免分配的 fold 比较，条目侧不再逐条 ToLower。
func FilterItems(items []history.Item, query, mode string) []history.Item {
	q := query
	if q == "" {
		return items
	}
	// mixed：任一模式命中即返回，按子串 → 正则 → 模糊顺序尝试
	if mode == "mixed" {
		if r := FilterItems(items, query, "exact"); len(r) > 0 {
			return r
		}
		if r := FilterItems(items, query, "regex"); len(r) > 0 {
			return r
		}
		return FilterItems(items, query, "fuzzy")
	}
	// 无效正则降级为子串匹配
	var re *regexp.Regexp
	if mode == "regex" {
		if compiled, err := regexp.Compile(query); err == nil {
			re = compiled
		} else {
			mode = "exact"
		}
	}
	var result []history.Item
	// query 的 rune 序列只转换一次（r103 微优化：原先在循环内逐条目分配）
	fuzzyQuery := []rune(q)
	for _, it := range items {
		switch mode {
		case "fuzzy":
			if fuzzyMatchFold(it.Preview, fuzzyQuery) {
				result = append(result, it)
			}
		case "regex":
			if re.MatchString(it.Preview) {
				result = append(result, it)
			}
		default: // exact
			if foldContains(it.Preview, q) {
				result = append(result, it)
			}
		}
	}
	return result
}

// fuzzyMatchFold 检查 qi 的字符是否按序全部出现在 s 中（大小写不敏感，r100 L3；qi 由调用方一次转 rune，匹配过程免重复分配）。空 query 恒命中（与原实现一致）。
func fuzzyMatchFold(s string, qi []rune) bool {
	if len(qi) == 0 {
		return true
	}
	qidx := 0
	for _, r := range s {
		if foldEqualRune(r, qi[qidx]) {
			qidx++
			if qidx >= len(qi) {
				return true
			}
		}
	}
	return qidx >= len(qi)
}

// foldEqualRune 判断两个 rune 在 Unicode 大小写折叠意义下是否相等（SimpleFold 环遍历）。
func foldEqualRune(a, b rune) bool {
	if a == b {
		return true
	}
	for f := unicode.SimpleFold(a); f != a; f = unicode.SimpleFold(f) {
		if f == b {
			return true
		}
	}
	return false
}

// foldContains 判断 sub 是否作为子串出现在 s 中（大小写不敏感），滑动 rune 窗口逐位 foldEqualRune 比较（O(n·m)）。
// 按 rune 而非字节窗口切片：EqualFold 两侧 UTF-8 字节长度可能不同（如 KELVIN SIGN 与 'k' 折叠相等），截断窗口会漏匹配。
//
// 优化：对纯 ASCII 文本走快速路径 strings.Contains + strings.ToLower（内部用 SIMD 优化），
// 非文本包含非 ASCII 字符时回退到逐 rune foldEqualRune 滑动窗口。
func foldContains(s, sub string) bool {
	if sub == "" {
		return true
	}
	// 快速路径：s 和 sub 均为纯 ASCII 时，ToLower + Contains 足够（ASCII fold = ToLower）
	if isASCII(s) && isASCII(sub) {
		return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
	}
	subRunes := []rune(sub)
	nr := len(subRunes)
	sRunes := []rune(s)
	if nr > len(sRunes) {
		return false
	}
	for i := 0; i+nr <= len(sRunes); i++ {
		ok := true
		for j := 0; j < nr; j++ {
			if !foldEqualRune(sRunes[i+j], subRunes[j]) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// isASCII 报告 s 是否全部为 ASCII 字符（字节值 < 128）。
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return false
		}
	}
	return true
}
