// Package history stores clipboard history items in a SQLite database.
package history

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// ItemKind identifies what an item contains.
type ItemKind int

const (
	KindText  ItemKind = iota // plain text
	KindImage                // PNG/TIFF image bytes
	KindFile                 // file URL / path
)

// Item is one clipboard history record.
type Item struct {
	ID          int64
	Kind        ItemKind
	Text        string // for KindText
	ImageData   []byte // for KindImage (PNG bytes)
	ImageW      int
	ImageH      int
	FilePath    string // for KindFile
	FileSize    int64  // for KindFile
	Preview     string // display title (truncated text or file name)
	Hash        string // content hash for dedup
	Pinned      bool
	CopyCount   int
	SourceApp   string // bundle identifier of source app
	SourceName  string // display name of source app
	CreatedAt   int64  // unix millis
	UpdatedAt   int64  // unix millis
}

// Store is a thread-safe SQLite-backed history store.
type Store struct {
	mu  sync.Mutex
	db  *sql.DB
	max int
}

// OpenStore opens or creates the history database.
func OpenStore(maxItems int) *Store {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	path := filepath.Join(dir, "swallowpaste", "history.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		path = ":memory:"
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		db, _ = sql.Open("sqlite", ":memory:")
	}
	s := &Store{db: db, max: maxItems}
	s.migrate()
	return s
}

func (s *Store) migrate() {
	s.db.Exec(`CREATE TABLE IF NOT EXISTS items (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		kind        INTEGER NOT NULL,
		text        TEXT,
		image       BLOB,
		img_w       INTEGER,
		img_h       INTEGER,
		file_path   TEXT,
		file_size   INTEGER,
		preview     TEXT,
		hash        TEXT UNIQUE,
		pinned      INTEGER NOT NULL DEFAULT 0,
		copy_count  INTEGER NOT NULL DEFAULT 1,
		source_app  TEXT,
		source_name TEXT,
		created_at  INTEGER,
		updated_at  INTEGER
	)`)
	s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_items_updated ON items(pinned DESC, updated_at DESC)`)
}

// now returns current unix milliseconds.
func now() int64 { return time.Now().UnixMilli() }

// Record inserts a new item or updates an existing one (dedup by hash).
func (s *Store) Record(it *Item) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := now()
	// Use item's timestamps if set, otherwise use now
	ca := it.CreatedAt
	if ca == 0 {
		ca = now
	}
	ua := it.UpdatedAt
	if ua == 0 {
		ua = now
	}
	res, err := s.db.Exec(`INSERT INTO items (kind, text, image, img_w, img_h, file_path, file_size, preview, hash, pinned, copy_count, source_app, source_name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?, ?, ?)
		ON CONFLICT(hash) DO UPDATE SET
			updated_at = excluded.updated_at,
			copy_count = copy_count + 1,
			source_app = excluded.source_app,
			source_name = excluded.source_name`,
		it.Kind, it.Text, it.ImageData, it.ImageW, it.ImageH, it.FilePath, it.FileSize,
		it.Preview, it.Hash, it.SourceApp, it.SourceName, ca, ua)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()

	// Trim excess items (keep pinned + most recent max)
	s.db.Exec(`DELETE FROM items WHERE id IN (
		SELECT id FROM items WHERE pinned = 0 ORDER BY updated_at DESC LIMIT -1 OFFSET ?
	)`, s.max)
	return id, nil
}

// List returns up to limit items, pinned first then by most recent.
func (s *Store) List(limit int) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT id, kind, text, image, img_w, img_h, file_path, file_size, preview, hash, pinned, copy_count, source_app, source_name, created_at, updated_at
		FROM items ORDER BY pinned DESC, updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var it Item
		var pinned int
		if err := rows.Scan(&it.ID, &it.Kind, &it.Text, &it.ImageData, &it.ImageW, &it.ImageH,
			&it.FilePath, &it.FileSize, &it.Preview, &it.Hash, &pinned, &it.CopyCount,
			&it.SourceApp, &it.SourceName, &it.CreatedAt, &it.UpdatedAt); err != nil {
			continue
		}
		it.Pinned = pinned != 0
		items = append(items, it)
	}
	return items
}

// Get returns a single item by ID.
func (s *Store) Get(id int64) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var it Item
	var pinned int
	err := s.db.QueryRow(`SELECT id, kind, text, image, img_w, img_h, file_path, file_size, preview, hash, pinned, copy_count, source_app, source_name, created_at, updated_at
		FROM items WHERE id = ?`, id).Scan(
		&it.ID, &it.Kind, &it.Text, &it.ImageData, &it.ImageW, &it.ImageH,
		&it.FilePath, &it.FileSize, &it.Preview, &it.Hash, &pinned, &it.CopyCount,
		&it.SourceApp, &it.SourceName, &it.CreatedAt, &it.UpdatedAt)
	if err != nil {
		return Item{}, false
	}
	it.Pinned = pinned != 0
	return it, true
}

// Delete removes an item by ID.
func (s *Store) Delete(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec("DELETE FROM items WHERE id = ?", id)
}

// Clear removes all unpinned items.
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec("DELETE FROM items WHERE pinned = 0")
}

// ClearAll removes all items including pinned.
func (s *Store) ClearAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec("DELETE FROM items")
}

// TogglePin flips the pinned state of an item.
func (s *Store) TogglePin(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec("UPDATE items SET pinned = 1 - pinned WHERE id = ?", id)
}

// Close closes the database.
func (s *Store) Close() {
	s.db.Close()
}
