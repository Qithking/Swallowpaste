// Package clipboard polls the system clipboard for changes and records new
// items into the history store.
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

// StartPoller begins polling the clipboard at the configured interval.
func StartPoller(cx *core.Scope, s settings.Settings, store *history.Store) {
	lastHash := ""
	interval := time.Duration(s.CheckIntervalMS) * time.Millisecond

	var mu sync.Mutex

	ticker := time.NewTicker(interval)
	go func() {
		for range ticker.C {
			item, hash, ok := readClipboard()
			if !ok {
				continue
			}
			mu.Lock()
			if hash == lastHash {
				mu.Unlock()
				continue
			}
			lastHash = hash
			mu.Unlock()

			itemCopy := item
			cx.Post(func() {
				store.Record(&itemCopy)
			})
		}
	}()
}

// contentHash returns a hex SHA-256 hash.
func contentHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// readClipboard reads the current clipboard content.
func readClipboard() (history.Item, string, bool) {
	text, textOK := readPasteboardString()
	if textOK && text != "" {
		hash := contentHash([]byte(text))
		preview := truncate(text, 80)
		return history.Item{
			Kind:    history.KindText,
			Text:    text,
			Preview: preview,
			Hash:    hash,
		}, hash, true
	}
	return history.Item{}, "", false
}

// truncate returns s truncated to maxChars with an ellipsis.
func truncate(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars-1]) + "…"
}

// readPasteboardString reads a UTF-8 string from the system pasteboard.
func readPasteboardString() (string, bool) {
	return readMacPasteboardStringNative()
}
