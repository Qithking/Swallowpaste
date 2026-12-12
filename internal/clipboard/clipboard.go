// Package clipboard polls the system clipboard for changes and records new
// items into the history store. 轮询以 ClipboardChangeCount 序列号门控
// （第十二轮内存优化）：内容未变的 tick 完全不读取表示数据；序列号
// 不可用（-1）时回退为每 tick 读取并以内容哈希判重。
//
// 本文件职责：轮询主循环与搜索过滤（文件/图片提取在 file.go、image.go）。
// 调用关系：app.go main 启动 StartPoller（运行在 UI goroutine 的作用域上，
// 单链 AfterFunc 重排，无独立线程）；提取出的条目写入 history.Store，
// onRecord 回调通知 UI 刷新列表。
// 内容清单：
//   - countGate / changed：序列号门控，内容未变的 tick 零数据读取
//   - StartPoller：主循环——序列号变化时 ReadClipboardItems 取快照 →
//     extractItems 提取条目（可多条）→ 逐条补 FrontmostApp 来源（来源
//     图标用）→ 全量哈希判重（mu 保护的 lastHash，整体跳过）→
//     store.Record 入库（Record 内还有按 hash 的 SQL 级去重兜底）→
//     onRecord()；paused / consumeIgnoreNext 由 UI 侧提供（暂停与
//     「仅忽略下一次复制」，规范 §3）
//   - durationFromMS：轮询间隔解析（≤0 取默认 500ms，下限 200ms）
//   - buildItem / contentHash / truncate：文本条目构造、SHA-256 哈希、
//     预览截断（80 字符加省略号）
//   - FilterItems / fuzzyMatch：四种搜索模式过滤（exact/fuzzy/regex/
//     mixed，规范 §6.3），供 UI 搜索框实时调用
package clipboard

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// countGate 跟踪剪贴板序列号，判断内容是否变化（第十二轮内存优化）。
// 平台返回 -1（序列号不可用）时恒视为变化，回退全量读取旧逻辑；
// 首个有效序列号视为变化，用于建立基线。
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

// StartPoller watches the clipboard by periodically checking its change
// count and reading its items only when content changed. onRecord is called
// on the UI goroutine after each new item is stored, so the UI can refresh
// its list.
//
// paused returns true when recording is suspended (§3 ignoreEvents).
// consumeIgnoreNext returns true once when only the next copy should be
// skipped (§3 ignoreOnlyNextEvent), then auto-clears.
//
// 变化检测以 ClipboardChangeCount 序列号门控（第十二轮内存优化）：内容
// 未变的 tick 不读取任何表示数据——图片剪贴板免每次全量搬运与解码/编码
// 开销；序列号不可用（-1）时回退为每 tick 全量读取并以内容哈希判重。
func StartPoller(cx *core.Scope, s settings.Settings, store *history.Store,
	onRecord func(), paused func() bool, consumeIgnoreNext func() bool) {
	var mu sync.Mutex
	lastHash := ""
	var gate countGate
	interval := durationFromMS(s.CheckIntervalMS)

	// scheduleNext re-schedules a single check after interval.
	var scheduleNext func()
	scheduleNext = func() {
		if cx.Disposed() {
			return
		}
		cx.AfterFunc(interval, func() {
			if cx.Disposed() {
				return
			}
			// 序列号门控：内容未变时本 tick 直接结束（不读任何数据）
			cx.ClipboardChangeCount(func(count int64) {
				if cx.Disposed() {
					return
				}
				if !gate.changed(count) {
					scheduleNext()
					return
				}
				// Read clipboard items directly: text and image representations,
				// independent of the clipboardItems environment flag.
				cx.ReadClipboardItems(func(items []core.ClipboardItem, err error) {
					// Always schedule the next tick regardless of result
					scheduleNext()

					if err != nil || len(items) == 0 {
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
					// 提取条目（可多条）：遍历全部剪贴板 item（第十轮问题2：多
					// 文件复制时每个文件是一个 item；第十一轮：混合文本+文件各记一条）
					got := extractItems(items)
					if len(got) == 0 {
						return
					}
					// 记录复制时的前端应用（bundle id + 名称），用于来源图标；
					// 多条目 hash 串用于剪贴板内容未变时整体跳过
					hash := ""
					for i := range got {
						if app := cx.FrontmostApp(); app.ID != "" {
							got[i].SourceApp = app.ID
							got[i].SourceName = app.Name
						}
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
						store.Record(&got[i])
					}
					if onRecord != nil {
						onRecord()
					}
				})
			})
		})
	}

	// Kick off the first check immediately (not after interval)
	cx.AfterFunc(200*time.Millisecond, func() {
		scheduleNext()
	})
}

// durationFromMS converts milliseconds to a time.Duration, with a minimum
// of 200ms and default of 500ms when non-positive.
func durationFromMS(ms int) time.Duration {
	if ms <= 0 {
		ms = 500
	}
	if ms < 200 {
		ms = 200
	}
	return time.Duration(ms) * time.Millisecond
}

// buildItem creates a history.Item from clipboard text.
func buildItem(text string) history.Item {
	return history.Item{
		Kind:    history.KindText,
		Text:    text,
		Preview: truncate(text, 80),
		Hash:    contentHash([]byte(text)),
	}
}

// contentHash returns a hex SHA-256 hash.
func contentHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// truncate returns s truncated to maxChars with an ellipsis.
func truncate(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars-1]) + "…"
}

// FilterItems 按搜索模式过滤条目（规范 §6.3）：
// exact（默认，不区分大小写子串）/ fuzzy（字符按序出现）/
// regex（正则匹配）/ mixed（依次尝试 子串 → 正则 → 模糊，任一命中即返回）。
func FilterItems(items []history.Item, query, mode string) []history.Item {
	q := strings.ToLower(query)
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
	// regex：无效正则在编译期报错，这里降级为子串匹配
	var re *regexp.Regexp
	if mode == "regex" {
		if compiled, err := regexp.Compile(query); err == nil {
			re = compiled
		} else {
			mode = "exact"
		}
	}
	var result []history.Item
	for _, it := range items {
		text := strings.ToLower(it.Preview)
		switch mode {
		case "fuzzy":
			if fuzzyMatch(text, q) {
				result = append(result, it)
			}
		case "regex":
			if re.MatchString(it.Preview) {
				result = append(result, it)
			}
		default: // exact
			if strings.Contains(text, q) {
				result = append(result, it)
			}
		}
	}
	return result
}

// fuzzyMatch checks if all characters of query appear in order in text.
func fuzzyMatch(text, query string) bool {
	ti, qi := 0, 0
	for ti < len(text) && qi < len(query) {
		if text[ti] == query[qi] {
			qi++
		}
		ti++
	}
	return qi == len(query)
}
