// Package clipboard polls the system clipboard for changes and records new
// items into the history store. It uses NSGo's native ReadClipboard API
// and content hash comparison to detect changes, instead of
// ClipboardChangeCount which depends on the clipboardItems environment
// flag (unavailable on some platforms).
package clipboard

import (
	"crypto/sha256"
	"encoding/hex"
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
// This approach avoids ClipboardChangeCount, which returns -1 when the
// clipboardItems environment flag is false (the default on some platforms).
// ReadClipboard works regardless of that flag.
func StartPoller(cx *core.Scope, s settings.Settings, store *history.Store, onRecord func()) {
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
				// 提取文本或图片条目（文件 URL 等暂不支持）
				item, ok := extractItem(items[0].Representations)
				if !ok {
					return
				}
				// 记录复制时的前端应用（bundle id + 名称），用于来源图标
				if app := cx.FrontmostApp(); app.ID != "" {
					item.SourceApp = app.ID
					item.SourceName = app.Name
				}
				mu.Lock()
				if item.Hash == lastHash {
					mu.Unlock()
					return
				}
				lastHash = item.Hash
				mu.Unlock()

				// Record the new item
				store.Record(&item)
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

// FilterItems returns items whose preview contains the query (case-insensitive).
// When mode is "fuzzy", characters of the query must appear in order.
func FilterItems(items []history.Item, query, mode string) []history.Item {
	q := strings.ToLower(query)
	if q == "" {
		return items
	}
	var result []history.Item
	for _, it := range items {
		text := strings.ToLower(it.Preview)
		if mode == "fuzzy" {
			if fuzzyMatch(text, q) {
				result = append(result, it)
			}
		} else {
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
