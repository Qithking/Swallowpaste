//! 剪贴板历史模型与 SQLite 存取（设计文档 §4）。
//!
//! - 同 hash 的内容再次复制时不新增行，而是更新时间戳移到顶部；
//! - 列表按「固定区置顶 + 最近使用在前」排序；
//! - 裁剪只删除最旧的未固定项。

use rusqlite::{params, Connection, Row};
use sha2::{Digest, Sha256};
use std::path::Path;
use std::time::{SystemTime, UNIX_EPOCH};

/// 剪贴板条目内容类型。
#[derive(Debug, Clone, PartialEq)]
pub enum ItemKind {
    Text { text: String },
    Image { rgba: Vec<u8>, width: usize, height: usize },
}

/// 一条历史记录。
#[derive(Debug, Clone, PartialEq)]
pub struct ClipboardItem {
    pub id: i64,
    pub kind: ItemKind,
    /// 列表预览：文本取首行（截断），图片为占位描述。
    pub preview: String,
    /// 内容指纹，用于去重。
    pub hash: String,
    pub pinned: bool,
    pub created_at: i64,
    pub updated_at: i64,
}

impl ClipboardItem {
    /// 搜索用的完整文本（图片无文本，返回空串）。
    pub fn searchable_text(&self) -> &str {
        match &self.kind {
            ItemKind::Text { text } => text,
            ItemKind::Image { .. } => "",
        }
    }
}

/// 由内容生成去重指纹（sha256 前 16 字节的 hex）。
pub fn content_hash(bytes: &[u8]) -> String {
    let digest = Sha256::digest(bytes);
    hex(&digest[..16])
}

/// 简易 hex 编码（避免仅为格式化引入 hex crate）。
fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|b| format!("{:02x}", b)).collect()
}

/// 当前 Unix 时间（毫秒）。
pub fn now_ms() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0)
}

/// 文本预览：取首行，超长截断。
fn text_preview(text: &str) -> String {
    let first_line = text.lines().next().unwrap_or("");
    let mut s: String = first_line.chars().take(80).collect();
    if first_line.chars().count() > 80 {
        s.push('…');
    }
    s
}

const IMG_PREVIEW: &str = "[图片]";

/// SQLite 历史存储。
pub struct HistoryStore {
    conn: Connection,
}

impl HistoryStore {
    /// 打开（或创建）数据库文件并建表。
    pub fn open(path: &Path) -> rusqlite::Result<Self> {
        let conn = Connection::open(path)?;
        Self::init(conn)
    }

    /// 内存数据库（测试与一次性用途）。
    pub fn open_in_memory() -> rusqlite::Result<Self> {
        Self::init(Connection::open_in_memory()?)
    }

    fn init(conn: Connection) -> rusqlite::Result<Self> {
        conn.execute_batch(
            "CREATE TABLE IF NOT EXISTS items (
                id         INTEGER PRIMARY KEY AUTOINCREMENT,
                kind       TEXT    NOT NULL,
                text       TEXT,
                image      BLOB,
                img_w      INTEGER,
                img_h      INTEGER,
                preview    TEXT    NOT NULL DEFAULT '',
                hash       TEXT    NOT NULL UNIQUE,
                pinned     INTEGER NOT NULL DEFAULT 0,
                created_at INTEGER NOT NULL,
                updated_at INTEGER NOT NULL
            );
            CREATE INDEX IF NOT EXISTS idx_items_updated ON items(pinned DESC, updated_at DESC);",
        )?;
        Ok(Self { conn })
    }

    /// 记录一次复制。内容已存在时更新时间戳并返回已有 id（不新增行）。
    pub fn record(&self, kind: &ItemKind) -> rusqlite::Result<i64> {
        // 单调时间戳：同一毫秒内连续写入时保证「重新复制的条目必然移到顶部」，
        // 否则 updated_at 相同时靠 id 次序键无法区分先后（同毫秒排序坑）
        let last: i64 = self.conn.query_row(
            "SELECT COALESCE(MAX(updated_at), 0) FROM items",
            [],
            |r| r.get(0),
        )?;
        let now = now_ms().max(last + 1);
        // 统一两分支的列值类型，便于复用同一条 upsert 语句
        let (db_kind, text, image, w, h, preview, hash): (
            &str, &str, Option<Vec<u8>>, Option<i64>, Option<i64>, String, String,
        ) = match kind {
            ItemKind::Text { text } => (
                "text",
                text.as_str(),
                None,
                None,
                None,
                text_preview(text),
                content_hash(text.as_bytes()),
            ),
            ItemKind::Image { rgba, width, height } => (
                "image",
                "",
                Some(rgba.clone()),
                Some(*width as i64),
                Some(*height as i64),
                IMG_PREVIEW.into(),
                content_hash(rgba),
            ),
        };
        self.conn.execute(
            "INSERT INTO items (kind, text, image, img_w, img_h, preview, hash, pinned, created_at, updated_at)
             VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, 0, ?8, ?8)
             ON CONFLICT(hash) DO UPDATE SET updated_at = excluded.updated_at",
            params![db_kind, text, image, w, h, preview, hash, now],
        )?;
        Ok(self.conn.query_row("SELECT id FROM items WHERE hash = ?1", params![hash], |r| r.get(0))?)
    }

    /// 按展示顺序读取：固定区置顶，其余按最近使用在前。
    pub fn list(&self, limit: usize) -> rusqlite::Result<Vec<ClipboardItem>> {
        let mut stmt = self.conn.prepare(
            "SELECT id, kind, text, image, img_w, img_h, preview, hash, pinned, created_at, updated_at
             FROM items ORDER BY pinned DESC, updated_at DESC, id DESC LIMIT ?1",
        )?;
        let rows = stmt.query_map(params![limit as i64], Self::map_row)?;
        rows.collect()
    }

    /// 按 id 取单条（回粘贴时取完整内容）。
    // 票 7 复制/粘贴接入后启用
    #[allow(dead_code)]
    pub fn by_id(&self, id: i64) -> rusqlite::Result<Option<ClipboardItem>> {
        let mut stmt = self.conn.prepare(
            "SELECT id, kind, text, image, img_w, img_h, preview, hash, pinned, created_at, updated_at
             FROM items WHERE id = ?1",
        )?;
        let mut rows = stmt.query_map(params![id], Self::map_row)?;
        match rows.next() {
            Some(row) => Ok(Some(row?)),
            None => Ok(None),
        }
    }

    fn map_row(row: &Row<'_>) -> rusqlite::Result<ClipboardItem> {
        let db_kind: String = row.get("kind")?;
        let kind = match db_kind.as_str() {
            "image" => ItemKind::Image {
                rgba: row.get::<_, Option<Vec<u8>>>("image")?.unwrap_or_default(),
                width: row.get::<_, Option<i64>>("img_w")?.unwrap_or(0) as usize,
                height: row.get::<_, Option<i64>>("img_h")?.unwrap_or(0) as usize,
            },
            _ => ItemKind::Text {
                text: row.get::<_, Option<String>>("text")?.unwrap_or_default(),
            },
        };
        Ok(ClipboardItem {
            id: row.get("id")?,
            kind,
            preview: row.get("preview")?,
            hash: row.get("hash")?,
            pinned: row.get::<_, i64>("pinned")? != 0,
            created_at: row.get("created_at")?,
            updated_at: row.get("updated_at")?,
        })
    }

    /// 固定 / 取消固定。
    pub fn set_pinned(&self, id: i64, pinned: bool) -> rusqlite::Result<()> {
        self.conn.execute(
            "UPDATE items SET pinned = ?1 WHERE id = ?2",
            params![pinned as i64, id],
        )?;
        Ok(())
    }

    /// 删除单条。
    pub fn delete(&self, id: i64) -> rusqlite::Result<()> {
        self.conn.execute("DELETE FROM items WHERE id = ?1", params![id])?;
        Ok(())
    }

    /// 清空。`include_pinned` 为 true 时连固定项一起删除（对应 Maccy ⌥ 清空）。
    /// 返回删除条数。
    pub fn clear(&self, include_pinned: bool) -> rusqlite::Result<usize> {
        let n = if include_pinned {
            self.conn.execute("DELETE FROM items", [])?
        } else {
            self.conn.execute("DELETE FROM items WHERE pinned = 0", [])?
        };
        Ok(n)
    }

    /// 按 `limit` 裁剪最旧的未固定项，返回删除条数。
    pub fn trim(&self, limit: usize) -> rusqlite::Result<usize> {
        let n = self.conn.execute(
            "DELETE FROM items
             WHERE pinned = 0
               AND id NOT IN (
                   SELECT id FROM items WHERE pinned = 0
                   ORDER BY updated_at DESC, id DESC LIMIT ?1
               )",
            params![limit as i64],
        )?;
        Ok(n)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn store() -> HistoryStore {
        HistoryStore::open_in_memory().unwrap()
    }

    fn text(s: &str) -> ItemKind {
        ItemKind::Text { text: s.into() }
    }

    fn img(w: u8, h: u8) -> ItemKind {
        ItemKind::Image { rgba: vec![w, h, 1, 2], width: 2, height: 2 }
    }

    /// 同文本重复复制不新增行。
    #[test]
    fn record_dedups_by_hash() {
        let s = store();
        let id1 = s.record(&text("hello")).unwrap();
        let id2 = s.record(&text("hello")).unwrap();
        assert_eq!(id1, id2);
        assert_eq!(s.list(100).unwrap().len(), 1);
    }

    /// 不同文本各自成行。
    #[test]
    fn record_keeps_distinct_texts() {
        let s = store();
        s.record(&text("a")).unwrap();
        s.record(&text("b")).unwrap();
        assert_eq!(s.list(100).unwrap().len(), 2);
    }

    /// 列表按最近使用在前；重复复制会把它移到最前。
    #[test]
    fn list_is_most_recent_first() {
        let s = store();
        s.record(&text("first")).unwrap();
        s.record(&text("second")).unwrap();
        assert_eq!(s.list(10).unwrap()[0].preview, "second");
        s.record(&text("first")).unwrap();
        assert_eq!(s.list(10).unwrap()[0].preview, "first");
    }

    /// 文本预览取首行并截断到 80 字符（含省略号）。
    #[test]
    fn text_preview_first_line_truncated() {
        let s = store();
        let long = "x".repeat(120);
        s.record(&text(&format!("line1\nline2"))).unwrap();
        s.record(&text(&long)).unwrap();
        let items = s.list(10).unwrap();
        assert_eq!(items[1].preview, "line1");
        assert_eq!(items[0].preview.chars().count(), 81); // 80 + '…'
    }

    /// 固定项始终位于常规项之前。
    #[test]
    fn pinned_items_sort_first() {
        let s = store();
        s.record(&text("old")).unwrap();
        s.record(&text("new")).unwrap();
        let old_id = s.list(10).unwrap().iter().find(|i| i.preview == "old").unwrap().id;
        s.set_pinned(old_id, true).unwrap();
        let list = s.list(10).unwrap();
        assert_eq!(list[0].preview, "old");
        assert!(list[0].pinned);
    }

    /// 裁剪只删最旧的未固定项，固定项保留。
    #[test]
    fn trim_keeps_pinned_and_latest() {
        let s = store();
        s.record(&text("a")).unwrap();
        s.record(&text("b")).unwrap();
        s.record(&text("c")).unwrap();
        let a_id = s.list(10).unwrap().iter().find(|i| i.preview == "a").unwrap().id;
        s.set_pinned(a_id, true).unwrap();
        // 限制 2 条：未固定只剩 b、c 两条，a 虽最旧但被固定保留
        let removed = s.trim(2).unwrap();
        assert_eq!(removed, 0);
        // 限制 1 条：删除 b（未固定中最旧）
        let removed = s.trim(1).unwrap();
        assert_eq!(removed, 1);
        let previews: Vec<_> = s.list(10).unwrap().into_iter().map(|i| i.preview).collect();
        assert_eq!(previews, vec!["a", "c"]);
    }

    /// 清空未固定时保留固定项；全清时删除全部。
    #[test]
    fn clear_respects_pinned() {
        let s = store();
        s.record(&text("a")).unwrap();
        s.record(&text("b")).unwrap();
        let a_id = s.list(10).unwrap()[1].id;
        s.set_pinned(a_id, true).unwrap();

        assert_eq!(s.clear(false).unwrap(), 1);
        assert_eq!(s.list(10).unwrap().len(), 1);
        assert_eq!(s.clear(true).unwrap(), 1);
        assert_eq!(s.list(10).unwrap().len(), 0);
    }

    /// 删除单条。
    #[test]
    fn delete_single_item() {
        let s = store();
        let id = s.record(&text("a")).unwrap();
        s.delete(id).unwrap();
        assert!(s.list(10).unwrap().is_empty());
        assert!(s.by_id(id).unwrap().is_none());
    }

    /// 图片：内容存取往返一致，重复复制去重。
    #[test]
    fn image_roundtrip_and_dedup() {
        let s = store();
        let kind = img(1, 2);
        let id = s.record(&kind).unwrap();
        s.record(&kind).unwrap();
        assert_eq!(s.list(10).unwrap().len(), 1);
        let item = s.by_id(id).unwrap().unwrap();
        match item.kind {
            ItemKind::Image { rgba, width, height } => {
                assert_eq!(rgba, vec![1, 2, 1, 2]);
                assert_eq!(width, 2);
                assert_eq!(height, 2);
            }
            other => panic!("应为图片类型，实际: {other:?}"),
        }
        assert_eq!(item.preview, IMG_PREVIEW);
    }

    /// by_id 取回完整文本。
    #[test]
    fn by_id_returns_full_text() {
        let s = store();
        let id = s.record(&text("multi\nline")).unwrap();
        let item = s.by_id(id).unwrap().unwrap();
        assert_eq!(item.searchable_text(), "multi\nline");
    }

    /// 文件数据库：open 可重复（幂等建表）。
    #[test]
    fn file_store_reopen() {
        let dir = tempfile::TempDir::new().unwrap();
        let path = dir.path().join("history.db");
        {
            let s = HistoryStore::open(&path).unwrap();
            s.record(&text("persisted")).unwrap();
        }
        let s = HistoryStore::open(&path).unwrap();
        assert_eq!(s.list(10).unwrap()[0].preview, "persisted");
    }
}
