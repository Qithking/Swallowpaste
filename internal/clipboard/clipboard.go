// Package clipboard polls the system clipboard for changes and records new
// items into the history store. It uses NSGo's native ClipboardChangeCount
// API instead of shelling out to pbpaste, which fails under app sandbox.
package clipboard

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// StartPoller watches the clipboard via NSGo's native ClipboardChangeCount.
// onRecord is called on the UI goroutine after each new item is stored,
// so the UI can refresh its list.
func StartPoller(cx *core.Scope, s settings.Settings, store *history.Store, onRecord func()) {
	var mu sync.Mutex
	lastCount := int64(-1)
	interval := time.Duration(s.CheckIntervalMS) * time.Millisecond
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}

	// check is the polling function; it reads the clipboard change count
	// and re-schedules itself via AfterFunc.
	var check func()
	check = func() {
		if cx.Disposed() {
			return
		}
		cx.ClipboardChangeCount(func(count int64) {
			if count < 0 {
				return
			}
			changed := false
			mu.Lock()
			if count != lastCount {
				lastCount = count
				changed = true
			}
			mu.Unlock()

			if !changed {
				return
			}

			// Read the clipboard text on the UI goroutine
			cx.ReadClipboard(func(text string) {
				if text == "" {
					return
				}
				hash := contentHash([]byte(text))
				preview := truncate(text, 80)
				item := history.Item{
					Kind:    history.KindText,
					Text:    text,
					Preview: preview,
					Hash:    hash,
				}
				store.Record(&item)
				if onRecord != nil {
					onRecord()
				}
			})
		})
		// Re-schedule next poll
		cx.AfterFunc(interval, check)
	}

	// Kick off the first check after the interval
	cx.AfterFunc(interval, check)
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
