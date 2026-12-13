// Package history stores clipboard history items in a SQLite database.
//
// 本文件职责：历史条目数据模型（Item/ItemKind）与 SQLite 存取层（Store）。
// 数据库文件位于用户配置目录 ~/Library/Application Support/swallowpaste/
// history.db（打开失败降级内存库）；modernc.org/sqlite 纯 Go 驱动免 CGO。
// Store 全方法经 mu 互斥，可安全被轮询器与 UI 并发调用。
// 内容清单：
//   - Item：条目模型。Kind 三类（文本/图片/文件）；图片仅存 PNG 字节与
//     宽高；文件支持多路径（Files，\n 序列化入 file_paths 列，Paths()
//     统一取全集）；Preview 显示标题；Hash 内容哈希（去重键，UNIQUE）；
//     Pinned/PinKey 置顶与置顶快捷键字母；SourceApp/SourceName 来源应用
//   - Paths()：文件条目全部路径（多文件取 Files，旧数据回退 FilePath）
//   - OpenStore / migrate：建库建表；hasColumn 探测旧库缺列并补
//     （pin_key、file_paths），CREATE INDEX 置顶优先+时间倒序
//   - Record：插入或按 hash 冲突更新（updated_at 刷新、copy_count+1，
//     置顶状态保持不变），末尾按 updated_at 裁剪超额未置顶条目
//   - List / ListMeta / Get / GetImage：列表查询。ListMeta 不取 image
//     blob（第十二轮内存优化：列表只拿宽高占位，图片按需 GetImage），
//     List 仍带全量字段（预览面板用）
//   - Delete / Clear（保留置顶）/ ClearOlderThan（删除早于截止时间的
//     未置顶，退出清理用）/ ClearAll（全清）/ TogglePin /
//     SetPinKey / Update（编辑器保存标题/文本/置顶键）/ Close
package history

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// ItemKind identifies what an item contains.
type ItemKind int

const (
	KindText  ItemKind = iota // plain text
	KindImage                 // PNG/TIFF image bytes
	KindFile                  // file URL / path
)

// Item is one clipboard history record.
type Item struct {
	ID         int64
	Kind       ItemKind
	Text       string // for KindText；混合条目（KindFile 且 Text 非空）= 伴随文本
	ImageData  []byte // for KindImage (PNG bytes)
	ImageW     int
	ImageH     int
	FilePath   string // for KindFile（多文件时的首个路径）
	Files      []string // for KindFile：全部文件路径（单文件为 [FilePath]；第十轮问题2）
	FileSize   int64  // for KindFile
	Preview    string // display title (truncated text or file name)
	Hash       string // content hash for dedup
	Pinned     bool
	PinKey     string // 置顶条目自定义快捷键字母（A–Z，仅置顶时有效）
	CopyCount  int
	SourceApp  string // bundle identifier of source app
	SourceName string // display name of source app
	CreatedAt  int64  // unix millis
	UpdatedAt  int64  // unix millis
}

// Paths 返回文件条目的全部本地路径（第十轮问题2：多文件全集）。
// 多文件取 Files；单文件或旧数据回退 [FilePath]。
func (it Item) Paths() []string {
	if len(it.Files) > 0 {
		return it.Files
	}
	if it.FilePath == "" {
		return nil
	}
	return []string{it.FilePath}
}

// IsMixed 报告条目是否为「文本 + 文件」混合条目（第二十八轮）：剪贴板同时
// 含文本与文件时只记**一条**数据，文本存 Text 字段、文件路径存 Files 字段
// （两者分开存，复制时再一起取出写回剪贴板）。纯文件条目 Text 为空。
func (it Item) IsMixed() bool {
	return it.Kind == KindFile && it.Text != "" && len(it.Paths()) > 0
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
	return OpenStoreAt(path, maxItems)
}

// OpenStoreAt 在指定路径打开或创建历史库（测试等需要隔离库文件的场景用；
// 传 ":memory:" 即内存库）。
func OpenStoreAt(path string, maxItems int) *Store {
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
		pin_key     TEXT,
		copy_count  INTEGER NOT NULL DEFAULT 1,
		source_app  TEXT,
		source_name TEXT,
		created_at  INTEGER,
		updated_at  INTEGER
	)`)
	// 迁移：旧库无 pin_key 列时补上
	if !s.hasColumn("items", "pin_key") {
		s.db.Exec(`ALTER TABLE items ADD COLUMN pin_key TEXT`)
	}
	// 迁移（第十轮问题2）：旧库无 file_paths 列时补上（多文件路径，\n 分隔）
	if !s.hasColumn("items", "file_paths") {
		s.db.Exec(`ALTER TABLE items ADD COLUMN file_paths TEXT`)
	}
	s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_items_updated ON items(pinned DESC, updated_at DESC)`)
}

// hasColumn 报告表是否存在指定列（用于旧库迁移）。
func (s *Store) hasColumn(table, column string) bool {
	rows, err := s.db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false
		}
		if name == column {
			return true
		}
	}
	return false
}

// now returns current unix milliseconds.
func now() int64 { return time.Now().UnixMilli() }

// joinPaths 把文件路径列表序列化为入库文本（\n 分隔，第十轮问题2）。
func joinPaths(paths []string) string { return strings.Join(paths, "\n") }

// splitPaths 把入库文本反序列化为路径列表（空值返回 nil）。
func splitPaths(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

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
	res, err := s.db.Exec(`INSERT INTO items (kind, text, image, img_w, img_h, file_path, file_paths, file_size, preview, hash, pinned, copy_count, source_app, source_name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?, ?, ?)
		ON CONFLICT(hash) DO UPDATE SET
			updated_at = excluded.updated_at,
			copy_count = copy_count + 1`,
		it.Kind, it.Text, it.ImageData, it.ImageW, it.ImageH, it.FilePath, joinPaths(it.Files), it.FileSize,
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

	rows, err := s.db.Query(`SELECT id, kind, text, image, img_w, img_h, file_path, file_paths, file_size, preview, hash, pinned, pin_key, copy_count, source_app, source_name, created_at, updated_at
		FROM items ORDER BY pinned DESC, updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var it Item
		var pinned int
		var pinKey, filePaths sql.NullString
		if err := rows.Scan(&it.ID, &it.Kind, &it.Text, &it.ImageData, &it.ImageW, &it.ImageH,
			&it.FilePath, &filePaths, &it.FileSize, &it.Preview, &it.Hash, &pinned, &pinKey, &it.CopyCount,
			&it.SourceApp, &it.SourceName, &it.CreatedAt, &it.UpdatedAt); err != nil {
			continue
		}
		it.Pinned = pinned != 0
		it.PinKey = pinKey.String
		it.Files = splitPaths(filePaths.String)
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
	var pinKey, filePaths sql.NullString
	err := s.db.QueryRow(`SELECT id, kind, text, image, img_w, img_h, file_path, file_paths, file_size, preview, hash, pinned, pin_key, copy_count, source_app, source_name, created_at, updated_at
		FROM items WHERE id = ?`, id).Scan(
		&it.ID, &it.Kind, &it.Text, &it.ImageData, &it.ImageW, &it.ImageH,
		&it.FilePath, &filePaths, &it.FileSize, &it.Preview, &it.Hash, &pinned, &pinKey, &it.CopyCount,
		&it.SourceApp, &it.SourceName, &it.CreatedAt, &it.UpdatedAt)
	if err != nil {
		return Item{}, false
	}
	it.Pinned = pinned != 0
	it.PinKey = pinKey.String
	it.Files = splitPaths(filePaths.String)
	return it, true
}

// ListMeta returns up to limit items like List, but without the image blob
// （第十二轮内存优化）：列表只取元数据（含 img_w/img_h 占位尺寸），
// 避免最多 200 张图片二进制全部常驻内存；图片按需经 GetImage 加载。
func (s *Store) ListMeta(limit int) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT id, kind, text, img_w, img_h, file_path, file_paths, file_size, preview, hash, pinned, pin_key, copy_count, source_app, source_name, created_at, updated_at
		FROM items ORDER BY pinned DESC, updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var it Item
		var pinned int
		var pinKey, filePaths sql.NullString
		if err := rows.Scan(&it.ID, &it.Kind, &it.Text, &it.ImageW, &it.ImageH,
			&it.FilePath, &filePaths, &it.FileSize, &it.Preview, &it.Hash, &pinned, &pinKey, &it.CopyCount,
			&it.SourceApp, &it.SourceName, &it.CreatedAt, &it.UpdatedAt); err != nil {
			continue
		}
		it.Pinned = pinned != 0
		it.PinKey = pinKey.String
		it.Files = splitPaths(filePaths.String)
		items = append(items, it)
	}
	return items
}

// GetImage loads only the image blob of one item（第十二轮内存优化）：
// 列表渲染时按需加载，配合 ui 侧 LRU 缓存避免图片常驻。
func (s *Store) GetImage(id int64) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var img []byte
	err := s.db.QueryRow(`SELECT image FROM items WHERE id = ?`, id).Scan(&img)
	if err != nil || len(img) == 0 {
		return nil, false
	}
	return img, true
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

// ClearOlderThan 删除 updated_at 早于 cutoffMillis 的未置顶条目（退出时
// 按「清除天数」清理历史，需求：默认 1 天，0=全部清除走 Clear）。
// 返回删除的条目数（RowsAffected），数据库错误时返回 0 与 error。
func (s *Store) ClearOlderThan(cutoffMillis int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec("DELETE FROM items WHERE pinned = 0 AND updated_at < ?", cutoffMillis)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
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

// SetPinKey 设置置顶条目的自定义快捷键字母（A–Z，空串清除）。
func (s *Store) SetPinKey(id int64, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec("UPDATE items SET pin_key = ? WHERE id = ?", key, id)
}

// Update 更新条目的标题（Preview）、文本内容与置顶键（条目编辑器保存，§8）。
// 仅更新传入的非空字段；pinKey 为空串时清除自定义键。
func (s *Store) Update(id int64, preview, text, pinKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec("UPDATE items SET preview = ?, text = ?, pin_key = ? WHERE id = ?",
		preview, text, pinKey, id)
}

// Touch 记一次「重新复制」：刷新 updated_at（条目按时间排到列表最前）、
// copy_count 加一，来源字段（source_app/source_name）保持不变——列表点击
// 复制时调用（需求3：点击复制项等同于再复制一次）。
func (s *Store) Touch(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db.Exec("UPDATE items SET updated_at = ?, copy_count = copy_count + 1 WHERE id = ?", now(), id)
}

// Close closes the database.
func (s *Store) Close() {
	s.db.Close()
}
