// Package history 在 SQLite 中存储剪贴板历史条目（Item 模型与 Store 存取层）。数据库位于 ~/Library/Application Support/swallowpaste/history.db，打开失败降级内存库；Store 全方法经 mu 互斥可安全并发调用。
package history

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// ItemKind 标识条目内容类型。
type ItemKind int

const (
	KindText  ItemKind = iota // plain text
	KindImage                 // PNG/TIFF image bytes
	KindFile                  // file URL / path
)

// Item 是一条剪贴板历史记录。
type Item struct {
	ID         int64
	Kind       ItemKind
	Text       string // for KindText；混合条目（KindFile 且 Text 非空）= 伴随文本
	ImageData  []byte // for KindImage (PNG bytes)
	ImageW     int
	ImageH     int
	FilePath   string   // for KindFile（多文件时的首个路径）
	Files      []string // for KindFile：全部文件路径（单文件为 [FilePath]）
	FileSize   int64    // for KindFile
	Preview    string   // display title (truncated text or file name)
	Hash       string   // content hash for dedup
	Pinned     bool
	PinKey     string // 置顶条目自定义快捷键字母（A–Z，仅置顶时有效）
	CopyCount  int
	SourceApp  string // bundle identifier of source app
	SourceName string // display name of source app
	Sensitive  bool   // 敏感数据防护命中标记（能力扩展 15）：展示层打码渲染
	CreatedAt  int64  // unix millis
	UpdatedAt  int64  // unix millis
}

// Paths 返回文件条目的全部路径：多文件取 Files，单文件或旧数据回退 [FilePath]。
func (it Item) Paths() []string {
	if len(it.Files) > 0 {
		return it.Files
	}
	if it.FilePath == "" {
		return nil
	}
	return []string{it.FilePath}
}

// IsMixed 报告「文本 + 文件」混合条目：两者分开存（文本在 Text、路径在 Files），复制时再一起写回剪贴板；纯文件条目 Text 为空。
func (it Item) IsMixed() bool {
	return it.Kind == KindFile && it.Text != "" && len(it.Paths()) > 0
}

// Store 是线程安全的 SQLite 历史存储（内容字段 AES-256-GCM 加密，hash 等元数据明文保留）。
type Store struct {
	mu          sync.Mutex
	db          *sql.DB
	max         int
	key         []byte // 数据库密钥（32B）：内容字段加解密用
	openWarning string // 降级内存库原因（空表示正常打开）
	migrateWarn string // 迁移收尾 VACUUM 失败告警（后台 goroutine 写，加锁）
	// ListMeta 结果缓存（P5-6.1）：写方法用 defer 置 metaDirty 失效，新增写方法须同样置位；初始为脏（缓存未建立）
	metaCache     []Item
	metaCachedLim int  // 缓存对应的 limit
	metaDirty     bool // 任一写操作后置位，下次 ListMeta 重建
}

// OpenWarning 返回打开失败降级内存库的原因（空串表示正常打开）。
func (s *Store) OpenWarning() string { return s.openWarning }

// MigrateWarning 返回加密迁移收尾 VACUUM 失败的告警（空串表示无告警），供关于页展示。
func (s *Store) MigrateWarning() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.migrateWarn
}

// OpenStore 打开或创建历史库（用户配置目录下，失败降级内存库并记录原因）。
func OpenStore(maxItems int) *Store {
	dir, err := userConfigDir() // 经 var 注入，测试可隔离到临时目录
	if err != nil {
		dir = os.TempDir()
	}
	path := filepath.Join(dir, "swallowpaste", "history.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return openStoreAtWarn(":memory:", maxItems, fmt.Sprintf("创建数据目录失败，历史仅保存在内存：%v", err))
	}
	return OpenStoreAt(path, maxItems)
}

// OpenStoreAt 在指定路径打开或创建历史库（测试等隔离场景用；传 ":memory:" 即内存库）。
func OpenStoreAt(path string, maxItems int) *Store {
	return openStoreAtWarn(path, maxItems, "")
}

func openStoreAtWarn(path string, maxItems int, warning string) *Store {
	key := loadKeyFn()
	if key == nil {
		warning = addWarn(warning, "数据库密钥不可用，历史仅保存在内存")
		path = ":memory:"
	}
	return openStoreWithKeyWarn(path, maxItems, key, warning)
}

// addWarn 取首个非空告警：降级原因保留最早记录，后续失败不覆盖。
func addWarn(base, add string) string {
	if base != "" {
		return base
	}
	return add
}

// openStoreWithKey 供测试注入固定密钥；key 非法时兜底一次性随机密钥（内存库数据不落盘）。
func openStoreWithKey(path string, maxItems int, key []byte) *Store {
	return openStoreWithKeyWarn(path, maxItems, key, "")
}

func openStoreWithKeyWarn(path string, maxItems int, key []byte, warning string) *Store {
	if len(key) != keyLen {
		warning = addWarn(warning, "数据库密钥无效，历史仅保存在内存")
		path = ":memory:"
		key = make([]byte, keyLen)
		_, _ = rand.Read(key) // crypto/rand 极少失败；失败时零密钥仅用于不落盘的内存库
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		warning = addWarn(warning, fmt.Sprintf("打开历史库失败，已降级内存库：%v", err))
		db = openMemDB()
	}
	s := &Store{db: db, max: maxItems, key: key, openWarning: warning, metaDirty: true}
	if err := s.migrate(); err != nil {
		if db != nil {
			_ = db.Close()
		}
		warning = addWarn(warning, fmt.Sprintf("初始化历史库失败，已降级内存库：%v", err))
		s = &Store{db: openMemDB(), max: maxItems, key: key, openWarning: warning, metaDirty: true}
		_ = s.migrate()
	}
	return s
}

// openMemDB 打开内存兜底库；打开失败时返回 nil（驱动级故障，migrate 的 nil 守卫会拦截）。
func openMemDB() *sql.DB {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		db, err = sql.Open("sqlite", "file::memory:?cache=shared")
	}
	if err != nil {
		return nil
	}
	return db
}

func (s *Store) migrate() error {
	// 兜底内存库打开失败（驱动级故障，实践不可达）时的守卫：构造期不再 nil panic
	if s.db == nil {
		return errors.New("历史库不可用：数据库驱动打开失败")
	}
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS items (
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
		sensitive   INTEGER NOT NULL DEFAULT 0,
		created_at  INTEGER,
		updated_at  INTEGER
	)`); err != nil {
		return err
	}
	// 迁移：旧库无 pin_key 列时补上（失败即真实故障，仅记日志不中断后续迁移）
	if !s.hasColumn("items", "pin_key") {
		if _, err := s.db.Exec(`ALTER TABLE items ADD COLUMN pin_key TEXT`); err != nil {
			log.Printf("[history] 迁移 pin_key 列失败: %v", err)
		}
	}
	// 迁移：旧库无 sensitive 列时补上（敏感数据防护标记）
	if !s.hasColumn("items", "sensitive") {
		if _, err := s.db.Exec(`ALTER TABLE items ADD COLUMN sensitive INTEGER NOT NULL DEFAULT 0`); err != nil {
			log.Printf("[history] 迁移 sensitive 列失败: %v", err)
		}
	}
	// 迁移：旧库无 file_paths 列时补上（多文件路径，\n 分隔）
	if !s.hasColumn("items", "file_paths") {
		if _, err := s.db.Exec(`ALTER TABLE items ADD COLUMN file_paths TEXT`); err != nil {
			log.Printf("[history] 迁移 file_paths 列失败: %v", err)
		}
	}
	// IF NOT EXISTS 已兜底索引已存在场景，失败即真实故障，仅记日志不中断迁移
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_items_updated ON items(pinned DESC, updated_at DESC)`); err != nil {
		log.Printf("[history] 创建索引 idx_items_updated 失败: %v", err)
	}
	// 加密状态标记：未标记（旧明文库）时执行明文→密文迁移（幂等，中断可续）
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT)`); err != nil {
		return err
	}
	// D7 拆分标记：旧 enc=1 视为已完成；否则按需执行行迁移与 VACUUM 清理
	if s.metaGet("enc") != "1" && s.metaGet("enc_vac") != "1" {
		s.maintainEncryption()
	}
	return nil
}

// hasColumn 报告表是否存在指定列（旧库迁移用）。
func (s *Store) hasColumn(table, column string) bool {
	// table 来自代码内常量，仍加白名单防护防注入
	if !isValidIdentifier(table) {
		return false
	}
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

// metaGet / metaSet 读写 meta 表键值（加密状态标记等）。
func (s *Store) metaGet(k string) string {
	var v string
	s.db.QueryRow(`SELECT v FROM meta WHERE k = ?`, k).Scan(&v)
	return v
}

func (s *Store) metaSet(k, v string) error {
	// VACUUM goroutine 内调用时与主 goroutine 写操作并发，可能 SQLITE_BUSY：短暂重试兜底
	var lastErr error
	for i := 0; i < 3; i++ {
		if _, lastErr = s.db.Exec(`INSERT INTO meta (k, v) VALUES (?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`, k, v); lastErr == nil {
			return nil
		}
		if i < 2 {
			time.Sleep(50 * time.Millisecond)
		}
	}
	log.Printf("[history] metaSet(%s) 重试 3 次仍失败: %v", k, lastErr)
	return lastErr
}

// encryptMigrate 把旧明文库逐行加密：取行内首个非空字段试解密，GCM 校验通过视为已加密行跳过，否则判定为明文行并整体加密写回；完成后写 enc_rows 标记。单行 UPDATE 原子，中断重启可续（幂等）。
func (s *Store) encryptMigrate() {
	rows, err := s.db.Query(`SELECT id, text, image, file_path, file_paths, preview, source_app, source_name FROM items`)
	if err != nil {
		return
	}
	type row struct {
		id                                           int64
		text, image, path, paths, preview, app, name []byte
	}
	var batch []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.text, &r.image, &r.path, &r.paths, &r.preview, &r.app, &r.name); err != nil {
			// scan 失败放弃本轮迁移不写 enc 标记，防被跳过的明文行被标记固化，下次启动重跑
			rows.Close()
			return
		}
		batch = append(batch, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return
	}
	rows.Close()
	for _, r := range batch {
		probe := firstNonEmpty(r.text, r.image, r.paths, r.path, r.preview, r.app, r.name)
		if len(probe) > 0 {
			if _, err := decrypt(s.key, probe); err == nil {
				continue // 已加密行
			}
		}
		s.db.Exec(`UPDATE items SET text=?, image=?, file_path=?, file_paths=?, preview=?, source_app=?, source_name=? WHERE id=?`,
			s.encBytes(r.text), s.encBytes(r.image), s.encBytes(r.path), s.encBytes(r.paths),
			s.encBytes(r.preview), s.encBytes(r.app), s.encBytes(r.name), r.id)
	}
	// 旧明文页仍残留在主文件/WAL 中（UPDATE 只覆盖活页）：checkpoint 截断 WAL；VACUUM 清残留交由 encryptVacuum（D7 拆分标记）。
	s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	if err := s.metaSet("enc_rows", "1"); err != nil {
		log.Printf("[history] enc_rows 标记写入失败，下次启动将重跑迁移: %v", err)
	}
}

// maintainEncryption 维护加密状态（D7）：enc_rows 未完成才整表扫描迁移；VACUUM 清理独立执行、失败退避，消除「标记写失败→每次启动重复全表扫描+VACUUM」。
func (s *Store) maintainEncryption() {
	if s.metaGet("enc_rows") != "1" {
		s.encryptMigrate()
		if s.metaGet("enc_rows") != "1" {
			return // 扫描失败或标记未写：下次启动整体重试（幂等）
		}
	}
	s.encryptVacuum()
}

// encryptVacuum 用 VACUUM 重建文件清除明文残留页；大库可能阻塞数秒故异步避免卡启动，vac_next 退避窗口内跳过。
// enc_vac 须在 VACUUM 完成后写：先标记会把明文残留页固化。
func (s *Store) encryptVacuum() {
	if next, _ := strconv.ParseInt(s.metaGet("vac_next"), 10, 64); next > time.Now().Unix() {
		return
	}
	if s.dbSizeBytes() > 10*1024*1024 {
		go func() {
			s.mu.Lock()
			_, err := s.db.Exec(`VACUUM`)
			s.mu.Unlock()
			s.finishEncryptVacuum(err)
		}()
		return
	}
	_, err := s.db.Exec(`VACUUM`)
	s.finishEncryptVacuum(err)
}

// finishEncryptVacuum 成功写 enc_vac 并复位退避；失败按指数退避（1h 起翻倍、封顶 168h）安排重试并置关于页告警。
func (s *Store) finishEncryptVacuum(vacErr error) {
	if vacErr == nil {
		vacErr = s.metaSet("enc_vac", "1")
	}
	if vacErr == nil {
		s.metaSet("vac_try", "0")
		s.metaSet("vac_next", "0")
		return
	}
	log.Printf("[history] 加密迁移收尾 VACUUM 失败: %v", vacErr)
	try, _ := strconv.Atoi(s.metaGet("vac_try"))
	var hours int64
	if try >= 8 { // 1<<8=256 已超 168h 上限，直接封顶，避免移位溢出
		hours = 168
	} else {
		hours = int64(1) << try
	}
	s.metaSet("vac_try", strconv.FormatInt(int64(try)+1, 10))
	s.metaSet("vac_next", strconv.FormatInt(time.Now().Add(time.Duration(hours)*time.Hour).Unix(), 10))
	s.mu.Lock()
	s.migrateWarn = fmt.Sprintf("历史库明文残留清理失败（%d 小时后自动重试）: %v", hours, vacErr)
	s.mu.Unlock()
}

// dbSizeBytes 通过 PRAGMA page_count * page_size 估算数据库文件大小（字节）。
func (s *Store) dbSizeBytes() int64 {
	var pageCount, pageSize int64
	s.db.QueryRow(`PRAGMA page_count`).Scan(&pageCount)
	s.db.QueryRow(`PRAGMA page_size`).Scan(&pageSize)
	return pageCount * pageSize
}

// firstNonEmpty 返回第一个非空切片。
func firstNonEmpty(vs ...[]byte) []byte {
	for _, v := range vs {
		if len(v) > 0 {
			return v
		}
	}
	return nil
}

// encStr / encBytes 把入库值加密为密文（失败写 NULL：宁缺勿泄，实际失败仅内存分配类）。
func (s *Store) encStr(v string) any { return s.encBytes([]byte(v)) }

func (s *Store) encBytes(v []byte) any {
	ct, err := encrypt(s.key, v)
	if err != nil {
		return nil
	}
	return ct
}

// decStr / decBytes 读出解密（失败返回零值：密钥不符时不向 UI 泄露内容）。
func (s *Store) decStr(b []byte) string {
	pt, err := decrypt(s.key, b)
	if err != nil {
		return ""
	}
	return string(pt)
}

func (s *Store) decBytes(b []byte) []byte {
	pt, err := decrypt(s.key, b)
	if err != nil {
		return nil
	}
	return pt
}

// now 返回当前 Unix 毫秒时间。
func now() int64 { return time.Now().UnixMilli() }

// isValidIdentifier 报告 s 是否为合法 SQLite 标识符（字母数字下划线，防 PRAGMA 注入）。
func isValidIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// joinPaths 把路径列表序列化为入库文本（\n 分隔）。
func joinPaths(paths []string) string { return strings.Join(paths, "\n") }

// splitPaths 把入库文本反序列化为路径列表（空值返回 nil）。
func splitPaths(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// Record 插入新条目或按 hash 冲突更新（updated_at 刷新、copy_count+1，置顶状态不变）。
func (s *Store) Record(it *Item) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏

	now := now()
	// 条目自带时间戳则用之，否则用当前时间
	ca := it.CreatedAt
	if ca == 0 {
		ca = now
	}
	ua := it.UpdatedAt
	if ua == 0 {
		ua = now
	}
	sensitive := 0
	if it.Sensitive {
		sensitive = 1
	}
	res, err := s.db.Exec(`INSERT INTO items (kind, text, image, img_w, img_h, file_path, file_paths, file_size, preview, hash, pinned, copy_count, source_app, source_name, sensitive, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?, ?, ?, ?)
		ON CONFLICT(hash) DO UPDATE SET
			updated_at = excluded.updated_at,
			copy_count = copy_count + 1`,
		it.Kind, s.encStr(it.Text), s.encBytes(it.ImageData), it.ImageW, it.ImageH,
		s.encStr(it.FilePath), s.encStr(joinPaths(it.Files)), it.FileSize,
		s.encStr(it.Preview), it.Hash, s.encStr(it.SourceApp), s.encStr(it.SourceName), sensitive, ca, ua)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()

	// 裁剪超额未置顶条目（保留置顶与最近 max 条）；id DESC 为同毫秒写入的稳定次序（时钟粒度竞态）
	s.db.Exec(`DELETE FROM items WHERE id IN (
		SELECT id FROM items WHERE pinned = 0 ORDER BY updated_at DESC, id DESC LIMIT -1 OFFSET ?
	)`, s.max)
	return id, nil
}

// decodeTextFields 解密并赋值六个文本字段（text/file_path/file_paths/preview/source_app/source_name）。
func (s *Store) decodeTextFields(it *Item, text, filePath, filePaths, preview, sourceApp, sourceName []byte) {
	it.Text = s.decStr(text)
	it.FilePath = s.decStr(filePath)
	it.Files = splitPaths(s.decStr(filePaths))
	it.Preview = s.decStr(preview)
	it.SourceApp = s.decStr(sourceApp)
	it.SourceName = s.decStr(sourceName)
}

// applyPinMeta 应用置顶状态与快捷键（pinned/pin_key 为 scan 中转类型）。
func applyPinMeta(it *Item, pinned int, pinKey sql.NullString) {
	it.Pinned = pinned != 0
	it.PinKey = pinKey.String
}

// applySensitiveMeta 应用敏感标记（sensitive 为 scan 中转类型）。
func applySensitiveMeta(it *Item, sensitive int) {
	it.Sensitive = sensitive != 0
}

// List 返回至多 limit 条，置顶优先再按时间倒序。
func (s *Store) List(limit int) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT id, kind, text, image, img_w, img_h, file_path, file_paths, file_size, preview, hash, pinned, pin_key, copy_count, source_app, source_name, sensitive, created_at, updated_at
		FROM items ORDER BY pinned DESC, updated_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		log.Printf("历史库 List 查询失败: %v", err)
		return nil
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var it Item
		var pinned, sensitive int
		var pinKey sql.NullString
		var text, image, filePath, filePaths, preview, sourceApp, sourceName []byte
		if err := rows.Scan(&it.ID, &it.Kind, &text, &image, &it.ImageW, &it.ImageH,
			&filePath, &filePaths, &it.FileSize, &preview, &it.Hash, &pinned, &pinKey, &it.CopyCount,
			&sourceApp, &sourceName, &sensitive, &it.CreatedAt, &it.UpdatedAt); err != nil {
			log.Printf("历史库 List 行解码失败: %v", err)
			continue
		}
		s.decodeTextFields(&it, text, filePath, filePaths, preview, sourceApp, sourceName)
		it.ImageData = s.decBytes(image)
		applyPinMeta(&it, pinned, pinKey)
		applySensitiveMeta(&it, sensitive)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		log.Printf("历史库 List 遍历错误: %v", err)
	}
	return items
}

// Get 按 ID 返回单条。
func (s *Store) Get(id int64) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var it Item
	var pinned int
	var pinKey sql.NullString
	var text, image, filePath, filePaths, preview, sourceApp, sourceName []byte
	var sensitive int
	err := s.db.QueryRow(`SELECT id, kind, text, image, img_w, img_h, file_path, file_paths, file_size, preview, hash, pinned, pin_key, copy_count, source_app, source_name, sensitive, created_at, updated_at
		FROM items WHERE id = ?`, id).Scan(
		&it.ID, &it.Kind, &text, &image, &it.ImageW, &it.ImageH,
		&filePath, &filePaths, &it.FileSize, &preview, &it.Hash, &pinned, &pinKey, &it.CopyCount,
		&sourceApp, &sourceName, &sensitive, &it.CreatedAt, &it.UpdatedAt)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) { // 查无此条为合法路径，其余错误记日志（L10）
			log.Printf("历史库 Get 查询失败: %v", err)
		}
		return Item{}, false
	}
	s.decodeTextFields(&it, text, filePath, filePaths, preview, sourceApp, sourceName)
	it.ImageData = s.decBytes(image)
	applyPinMeta(&it, pinned, pinKey)
	applySensitiveMeta(&it, sensitive)
	return it, true
}

// ListMeta 类似 List 但不含 image 二进制（只取宽高占位），图片按需经 GetImage 加载避免图片字节常驻内存。
func (s *Store) ListMeta(limit int) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()

	// P5-6.1：命中缓存直接返回副本，避免每次面板刷新全量查询+解密六字段
	if !s.metaDirty && s.metaCachedLim == limit {
		out := make([]Item, len(s.metaCache))
		copy(out, s.metaCache)
		return out
	}

	rows, err := s.db.Query(`SELECT id, kind, text, img_w, img_h, file_path, file_paths, file_size, preview, hash, pinned, pin_key, copy_count, source_app, source_name, sensitive, created_at, updated_at
		FROM items ORDER BY pinned DESC, updated_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		log.Printf("历史库 ListMeta 查询失败: %v", err)
		return nil
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var it Item
		var pinned, sensitive int
		var pinKey sql.NullString
		var text, filePath, filePaths, preview, sourceApp, sourceName []byte
		if err := rows.Scan(&it.ID, &it.Kind, &text, &it.ImageW, &it.ImageH,
			&filePath, &filePaths, &it.FileSize, &preview, &it.Hash, &pinned, &pinKey, &it.CopyCount,
			&sourceApp, &sourceName, &sensitive, &it.CreatedAt, &it.UpdatedAt); err != nil {
			log.Printf("历史库 ListMeta 行解码失败: %v", err)
			continue
		}
		s.decodeTextFields(&it, text, filePath, filePaths, preview, sourceApp, sourceName)
		applyPinMeta(&it, pinned, pinKey)
		applySensitiveMeta(&it, sensitive)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		log.Printf("历史库 ListMeta 遍历错误: %v", err)
	}
	// 重建缓存（独立副本，调用方持有的切片不受后续失效影响）
	s.metaCache = append([]Item(nil), items...)
	s.metaCachedLim = limit
	s.metaDirty = false
	return items
}

// GetImage 按需加载单条图片二进制（配合 UI 侧 LRU 缓存避免常驻）。
func (s *Store) GetImage(id int64) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var img []byte
	err := s.db.QueryRow(`SELECT image FROM items WHERE id = ?`, id).Scan(&img)
	if err != nil {
		return nil, false
	}
	img = s.decBytes(img)
	if len(img) == 0 {
		return nil, false
	}
	return img, true
}

// Delete 按 ID 删除条目。
func (s *Store) Delete(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("DELETE FROM items WHERE id = ?", id)
	return err
}

// DeleteMany 按 ID 批量删除（r132 ③ 多选批量）：占位符由 len 生成，值全走参数。空切片直接返回。
func (s *Store) DeleteMany(ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("DELETE FROM items WHERE id IN ("+placeholders(len(ids))+")", idArgs(ids)...)
	return err
}

// SetPinnedMany 批量置顶/取消置顶（r132 ③ 多选批量）。空切片直接返回。
func (s *Store) SetPinnedMany(ids []int64, pinned bool) error {
	if len(ids) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("UPDATE items SET pinned = ? WHERE id IN ("+placeholders(len(ids))+")",
		append([]any{pinned}, idArgs(ids)...)...)
	return err
}

// placeholders 生成 n 个 SQLite 占位符（?, ?...），n <= 0 时返回空串。
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// idArgs 把 id 切片转为 SQL 参数。
func idArgs(ids []int64) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}

// Clear 清除全部未置顶条目。
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("DELETE FROM items WHERE pinned = 0")
	return err
}

// ClearOlderThan 删除 updated_at 早于 cutoffMillis 的未置顶条目（退出清理用），返回删除数。
func (s *Store) ClearOlderThan(cutoffMillis int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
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

// ClearAll 清除全部条目（含置顶）。
func (s *Store) ClearAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("DELETE FROM items")
	return err
}

// TogglePin 翻转置顶状态。
func (s *Store) TogglePin(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("UPDATE items SET pinned = 1 - pinned WHERE id = ?", id)
	return err
}

// SetPinKey 设置置顶条目的自定义快捷键字母（A–Z，空串清除）。
func (s *Store) SetPinKey(id int64, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("UPDATE items SET pin_key = ? WHERE id = ?", key, id)
	return err
}

// Update 更新条目标题（Preview）、文本与置顶键（条目编辑器保存用，§8）；pinKey 为空串时清除自定义键。
func (s *Store) Update(id int64, preview, text, pinKey string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("UPDATE items SET preview = ?, text = ?, pin_key = ? WHERE id = ?",
		s.encStr(preview), s.encStr(text), pinKey, id)
	return err
}

// Touch 记一次「重新复制」：刷新 updated_at、copy_count 加一，来源字段保持不变。
func (s *Store) Touch(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.metaDirty = true }() // 后注册先执行：锁内置脏
	_, err := s.db.Exec("UPDATE items SET updated_at = ?, copy_count = copy_count + 1 WHERE id = ?", now(), id)
	return err
}

// Close 关闭数据库（幂等加锁防并发）。
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		_ = s.db.Close()
	}
}
