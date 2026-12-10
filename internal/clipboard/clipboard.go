// Package clipboard polls the system clipboard for changes and records new
// items into the history store. It uses NSGo's native ReadClipboard API
// and content hash comparison to detect changes, instead of
// ClipboardChangeCount which depends on the clipboardItems environment
// flag (unavailable on some platforms).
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

// StartPoller watches the clipboard by periodically reading its text content
// and comparing the hash to the last recorded one. onRecord is called on the
// UI goroutine after each new item is stored, so the UI can refresh its list.
//
// paused returns true when recording is suspended (§3 ignoreEvents).
// consumeIgnoreNext returns true once when only the next copy should be
// skipped (§3 ignoreOnlyNextEvent), then auto-clears.
//
// This approach avoids ClipboardChangeCount, which returns -1 when the
// clipboardItems environment flag is false (the default on some platforms).
// ReadClipboard works regardless of that flag.
func StartPoller(cx *core.Scope, s settings.Settings, store *history.Store,
	onRecord func(), paused func() bool, consumeIgnoreNext func() bool) {
	var mu sync.Mutex
	lastHash := ""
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
				if hash == lastHash {
					mu.Unlock()
					return
				}
				lastHash = hash
				mu.Unlock()

				// Record the new items（Record 内 ON CONFLICT(hash) 兜底去重）
				for i := range got {
					store.Record(&got[i])
				}
				if onRecord != nil {
					onRecord()
				}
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
