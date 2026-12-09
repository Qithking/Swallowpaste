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
///
/// 图片的 `rgba` 为 `None` 表示「仅元数据」（列表态，内存优化：不加载 BLOB，
/// 见执行文档 2026-12-09 内存优化）；完整数据经 `by_id` 按需读取，
/// 只有 `record` 入库链路（轮询线程事件）携带完整数据。
///
/// `File` 变体用于通过 file:// URL 识别的文件复制条目，携带文件路径和文件大小。
#[derive(Debug, Clone, PartialEq)]
pub enum ItemKind {
    Text { text: String },
    Image { rgba: Option<Vec<u8>>, width: usize, height: usize },
    /// 文件类条目（通过 file:// URL 识别）。
    /// `path` 为文件本地路径（如 `/Users/thking/Downloads/archive.zip`），
    /// `size` 为文件字节大小（复制时从文件系统读取）。
    File { path: String, size: u64 },
}

/// 来源应用信息（复制发生时的前台应用；非 macOS 平台为 None，不入库）。
#[derive(Debug, Clone, PartialEq)]
pub struct SourceApp {
    /// 应用 bundle 标识（如 com.apple.Safari），预留图标等扩展。
    pub bundle_id: String,
    /// 应用显示名称（如 Safari）。
    pub name: String,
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
    /// 复制次数：首次复制为 1，同 hash 去重再次复制时累加（预览面板元信息）。
    pub copy_count: u32,
    /// 来源应用（最近一次复制时的前台应用）。
    pub source_app: Option<SourceApp>,
}

impl ClipboardItem {
    /// 搜索用的完整文本（图片与文件无文本，返回空串）。
    pub fn searchable_text(&self) -> &str {
        match &self.kind {
            ItemKind::Text { text } => text,
            ItemKind::Image { .. } => "",
            ItemKind::File { .. } => "",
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
const FILE_PREVIEW_MAX_CHARS: usize = 80;

/// RGBA 图片盒式降采样（流式版）：等比缩小到最长边不超过 `max_dim`（只缩小不放大），
/// 从 `src`（Read+Seek，恰好为 宽×高×4 的未预乘 RGBA 数据）逐源行读取，
/// 全程只物化「单行像素 + 输出纹理」两块小内存——供显示路径使用，
/// 避免一次性读出全尺寸位图（4K 图 ≈ 96MB）。
/// 源行归属目标行的划分、盒式均值口径与逐像素版语义一致；
/// 调用方须保证 `src` 长度恰好 `w * h * 4`。返回 `(rgba, width, height)`。
fn downsample_streaming<R: std::io::Read + std::io::Seek>(
    src: &mut R,
    w: usize,
    h: usize,
    max_dim: f32,
) -> (Vec<u8>, usize, usize) {
    use std::io::{Read, SeekFrom};
    if w == 0 || h == 0 || (w.max(h) as f32) <= max_dim {
        // 小图：原样流式读出（与逐像素版「不放大」口径一致）
        let data = src
            .bytes()
            .collect::<std::io::Result<Vec<u8>>>()
            .unwrap_or_default();
        return (data, w, h);
    }
    let scale = max_dim / w.max(h) as f32;
    let tw = ((w as f32 * scale).round() as usize).clamp(1, w);
    let th = ((h as f32 * scale).round() as usize).clamp(1, h);
    let mut out = vec![0u8; tw * th * 4];
    let mut sums = vec![0u64; tw * 4]; // 当前目标行的通道累计
    let mut buf = vec![0u8; w * 4]; // 单行像素缓冲（峰值内存关键：只有一行）
    let mut cur: Option<usize> = None; // 正在累计的目标行
    let mut cur_rows = 0usize; // 该目标行已累计的源行数
    for sy in 0..h {
        let ty = sy * th / h;
        if cur != Some(ty) {
            if let Some(t) = cur {
                flush_box_mean(&mut out, &sums, t, tw, w, cur_rows);
            }
            sums.fill(0);
            cur = Some(ty);
            cur_rows = 0;
        }
        // 精确定位第 sy 行后整行读入（流式核心：随机访问单行）
        src.seek(SeekFrom::Start((sy * w * 4) as u64))
            .and_then(|_| src.read_exact(&mut buf))
            .ok();
        cur_rows += 1;
        for tx in 0..tw {
            let sx0 = tx * w / tw;
            let sx1 = ((tx + 1) * w / tw).max(sx0 + 1);
            for sx in sx0..sx1 {
                let o = sx * 4;
                for (c, s) in sums[tx * 4..tx * 4 + 4].iter_mut().enumerate() {
                    *s += u64::from(buf[o + c]);
                }
            }
        }
    }
    if let Some(t) = cur {
        flush_box_mean(&mut out, &sums, t, tw, w, cur_rows);
    }
    (out, tw, th)
}

/// 把一个目标行的通道累计除以像素数后写入输出（n = 源行数 × 每列覆盖源像素数）。
fn flush_box_mean(
    out: &mut [u8],
    sums: &[u64],
    ty: usize,
    tw: usize,
    w: usize,
    src_rows: usize,
) {
    for tx in 0..tw {
        let sx0 = tx * w / tw;
        let sx1 = ((tx + 1) * w / tw).max(sx0 + 1);
        let n = u64::from(src_rows as u32) * u64::from((sx1 - sx0) as u32);
        if n == 0 {
            continue;
        }
        let base = (ty * tw + tx) * 4;
        for c in 0..4 {
            out[base + c] = (sums[tx * 4 + c] / n) as u8;
        }
    }
}

/// 文件预览：路径过长时省略中间部分（需求 2），尽可能保留文件名。
fn file_preview(path: &str) -> String {
    abbreviate_path(path, FILE_PREVIEW_MAX_CHARS)
}

/// 文件路径省略显示：路径过长时省略中间部分，尽可能保留文件名。
/// 规则：
/// - 路径字符数 ≤ max_chars 时原样返回；
/// - 超长时保留路径前缀（前 `prefix_keep` 字符）+ "/…/" + 文件名部分，
///   使总长度尽量不超过 max_chars。
/// 例：`abbreviate_path("/Users/thking/Downloads/archive.zip", 30)` → `/Users/…/archive.zip`
pub fn abbreviate_path(path: &str, max_chars: usize) -> String {
    let chars: Vec<char> = path.chars().collect();
    if chars.len() <= max_chars {
        return path.to_string();
    }
    // 取最后一段（文件名）：从最后一个 '/' 之后开始；无 '/' 时整个字符串为文件名
    let last_slash = chars.iter().rposition(|&c| c == '/');
    let (prefix_chars, filename): (Vec<char>, Vec<char>) = match last_slash {
        Some(idx) => (chars[..idx].to_vec(), chars[idx + 1..].to_vec()),
        None => (Vec::new(), chars.clone()),
    };
    let fname_len = filename.len();
    // 文件名本身超长时只能截断文件名（极少见，但防御）
    if fname_len >= max_chars {
        return filename[..max_chars.saturating_sub(1)]
            .iter()
            .collect::<String>()
            + "…";
    }
    // 结构 "/…/" 占 3 字符（'/' '…' '/'），前缀保留量 = 总额度 − 3 − 文件名长度
    // 无前缀时（无 '/' 的纯文件名）不需要 "/…/" 前缀，直接截断文件名
    if prefix_chars.is_empty() {
        return filename[..max_chars.saturating_sub(1)]
            .iter()
            .collect::<String>()
            + "…";
    }
    let prefix_keep = max_chars.saturating_sub(3 + fname_len);
    if prefix_keep == 0 {
        // 额度不足以保留任何前缀：仅显示 …/文件名
        return format!("…/{}", filename.iter().collect::<String>());
    }
    let prefix: String = prefix_chars[..prefix_keep.min(prefix_chars.len())]
        .iter()
        .collect();
    format!("{prefix}/…/{}", filename.iter().collect::<String>())
}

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
                updated_at INTEGER NOT NULL,
                copy_count INTEGER NOT NULL DEFAULT 1,
                source_bundle_id TEXT,
                source_name      TEXT,
                file_path  TEXT,
                file_size  INTEGER
            );
            CREATE INDEX IF NOT EXISTS idx_items_updated ON items(pinned DESC, updated_at DESC);",
        )?;
        Self::migrate(&conn)?;
        Ok(Self { conn })
    }

    /// 旧版本数据库迁移：items 缺列时 ALTER TABLE 补齐（新增列取默认值，旧行有效）。
    fn migrate(conn: &Connection) -> rusqlite::Result<()> {
        let cols: Vec<String> = {
            let mut stmt = conn.prepare("SELECT name FROM pragma_table_info('items')")?;
            let rows = stmt.query_map([], |r| r.get::<_, String>(0))?;
            rows.collect::<Result<_, _>>()?
        };
        // 每个新列独立检测：兼容任意历史版本升级路径
        let missing: &[(&str, &str)] = &[
            ("copy_count", "INTEGER NOT NULL DEFAULT 1"),
            ("source_bundle_id", "TEXT"),
            ("source_name", "TEXT"),
            ("file_path", "TEXT"),
            ("file_size", "INTEGER"),
        ];
        for (name, decl) in missing {
            if !cols.iter().any(|c| c == name) {
                conn.execute_batch(&format!("ALTER TABLE items ADD COLUMN {name} {decl};"))?;
            }
        }
        Ok(())
    }

    /// 记录一次复制（无来源，非 macOS 平台）。内容已存在时更新时间戳并返回已有 id。
    /// 生产链路走 `record_with_source`；本方法仅测试便捷引用，bin 构建无调用方。
    #[allow(dead_code)]
    pub fn record(&self, kind: &ItemKind) -> rusqlite::Result<i64> {
        self.record_inner(kind, None)
    }

    /// 记录一次复制并携带来源应用（macOS 主循环采集前台应用后调用）。
    pub fn record_with_source(
        &self,
        kind: &ItemKind,
        source: Option<&SourceApp>,
    ) -> rusqlite::Result<i64> {
        self.record_inner(kind, source)
    }

    fn record_inner(&self, kind: &ItemKind, source: Option<&SourceApp>) -> rusqlite::Result<i64> {
        // 单调时间戳：同一毫秒内连续写入时保证「重新复制的条目必然移到顶部」，
        // 否则 updated_at 相同时靠 id 次序键无法区分先后（同毫秒排序坑）
        let last: i64 = self.conn.query_row(
            "SELECT COALESCE(MAX(updated_at), 0) FROM items",
            [],
            |r| r.get(0),
        )?;
        let now = now_ms().max(last + 1);
        // 统一两分支的列值类型，便于复用同一条 upsert 语句
        let (db_kind, text, image, w, h, preview, hash, file_path, file_size): (
            &str, &str, Option<&[u8]>, Option<i64>, Option<i64>, String, String, Option<&str>, Option<i64>,
        ) = match kind {
            ItemKind::Text { text } => (
                "text",
                text.as_str(),
                None,
                None,
                None,
                text_preview(text),
                content_hash(text.as_bytes()),
                None,
                None,
            ),
            ItemKind::Image { rgba, width, height } => (
                "image",
                "",
                // 借用写库不复制（内存优化：避免 96MB 级 rgba 再 clone 一份的写库峰值）
                rgba.as_deref(),
                Some(*width as i64),
                Some(*height as i64),
                IMG_PREVIEW.into(),
                content_hash(rgba.as_deref().unwrap_or_default()),
                None,
                None,
            ),
            ItemKind::File { path, size } => (
                "file",
                "",
                None,
                None,
                None,
                file_preview(path),
                content_hash(path.as_bytes()),
                Some(path.as_str()),
                Some(*size as i64),
            ),
        };
        // 来源为 None 时写 NULL；去重更新时来源一并替换为最近复制者
        let (bundle, name): (Option<&str>, Option<&str>) = source
            .map(|s| (Some(s.bundle_id.as_str()), Some(s.name.as_str())))
            .unwrap_or((None, None));
        self.conn.execute(
            "INSERT INTO items (kind, text, image, img_w, img_h, preview, hash, pinned, created_at, updated_at, source_bundle_id, source_name, file_path, file_size)
             VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, 0, ?8, ?8, ?9, ?10, ?11, ?12)
             ON CONFLICT(hash) DO UPDATE SET
                updated_at = excluded.updated_at,
                copy_count = copy_count + 1,
                source_bundle_id = excluded.source_bundle_id,
                source_name = excluded.source_name",
            params![db_kind, text, image, w, h, preview, hash, now, bundle, name, file_path, file_size],
        )?;
        Ok(self.conn.query_row("SELECT id FROM items WHERE hash = ?1", params![hash], |r| r.get(0))?)
    }

    /// SELECT 列清单（list 用）：图片 BLOB 以 NULL 占位——列表态不加载图片数据
    /// （内存优化），map_row 得到 rgba=None；完整数据走 `by_id`。
    const SELECT_COLS: &str = "SELECT id, kind, text, NULL AS image, img_w, img_h, preview, hash, pinned, created_at, updated_at, copy_count, source_bundle_id, source_name, file_path, file_size";
    /// SELECT 列清单（by_id 用）：含完整图片 BLOB。
    const SELECT_COLS_FULL: &str = "SELECT id, kind, text, image, img_w, img_h, preview, hash, pinned, created_at, updated_at, copy_count, source_bundle_id, source_name, file_path, file_size";

    /// 按展示顺序读取：固定区置顶，其余按最近使用在前。
    pub fn list(&self, limit: usize) -> rusqlite::Result<Vec<ClipboardItem>> {
        let mut stmt = self.conn.prepare_cached(&format!(
            "{} FROM items ORDER BY pinned DESC, updated_at DESC, id DESC LIMIT ?1",
            Self::SELECT_COLS
        ))?;
        let rows = stmt.query_map(params![limit as i64], Self::map_row)?;
        rows.collect()
    }

    /// 按 id 取单条（回粘贴时取完整内容，含图片 BLOB）。
    pub fn by_id(&self, id: i64) -> rusqlite::Result<Option<ClipboardItem>> {
        let mut stmt = self
            .conn
            .prepare_cached(&format!("{} FROM items WHERE id = ?1", Self::SELECT_COLS_FULL))?;
        let mut rows = stmt.query_map(params![id], Self::map_row)?;
        match rows.next() {
            Some(row) => Ok(Some(row?)),
            None => Ok(None),
        }
    }

    /// 按需读取图片条目完整数据（列表态不加载 BLOB，渲染缩略图/预览/复制前调用）。
    /// 返回 `(rgba, width, height)`；条目不存在或非图片时为 None。
    /// 按需读取图片并降采样到最长边不超过 `max_dim`（显示用，内存优化）：
    /// 经 SQLite BLOB 流式逐行读取，全程不物化原始全尺寸位图
    /// （峰值 ≈ 单行像素 + 输出纹理，替代原先一次性读出全图 ≈ 宽×高×4 的峰值）。
    /// 返回 `(rgba, width, height)`（降采样后）；条目不存在 / 非图片 / 无效尺寸为 None。
    pub fn load_image_downsampled(
        &self,
        id: i64,
        max_dim: f32,
    ) -> rusqlite::Result<Option<(Vec<u8>, usize, usize)>> {
        let mut stmt = self.conn.prepare_cached(
            "SELECT image, img_w, img_h FROM items WHERE id = ?1 AND kind = 'image'",
        )?;
        let mut rows = stmt.query_map(params![id], |r| {
            Ok((
                r.get::<_, Option<i64>>("img_w")?.unwrap_or(0) as usize,
                r.get::<_, Option<i64>>("img_h")?.unwrap_or(0) as usize,
            ))
        })?;
        let Some((width, height)) = rows.next().transpose()? else {
            return Ok(None); // 条目不存在或非图片
        };
        if width == 0 || height == 0 {
            return Ok(None);
        }
        if (width.max(height) as f32) <= max_dim {
            // 不超限：数据本身很小（≤ max_dim² × 4），普通查询整段读出即可
            let mut stmt = self.conn.prepare_cached(
                "SELECT image FROM items WHERE id = ?1 AND kind = 'image'",
            )?;
            let data: Option<Vec<u8>> = stmt.query_row(params![id], |r| r.get("image"))?;
            return Ok(Some((data.unwrap_or_default(), width, height)));
        }
        let mut blob = self
            .conn
            .blob_open("main", "items", "image", id, false)?;
        Ok(Some(downsample_streaming(&mut blob, width, height, max_dim)))
    }

    fn map_row(row: &Row<'_>) -> rusqlite::Result<ClipboardItem> {
        let db_kind: String = row.get("kind")?;
        let kind = match db_kind.as_str() {
            // 列表查询（SELECT_COLS）image 为 NULL → None（仅元数据态）
            "image" => ItemKind::Image {
                rgba: row.get("image")?,
                width: row.get::<_, Option<i64>>("img_w")?.unwrap_or(0) as usize,
                height: row.get::<_, Option<i64>>("img_h")?.unwrap_or(0) as usize,
            },
            "file" => {
                let path: String = row
                    .get::<_, Option<String>>("file_path")?
                    .unwrap_or_default();
                let size: u64 = row
                    .get::<_, Option<i64>>("file_size")?
                    .unwrap_or(0) as u64;
                ItemKind::File { path, size }
            }
            _ => ItemKind::Text {
                text: row.get::<_, Option<String>>("text")?.unwrap_or_default(),
            },
        };
        let source_app = {
            let bundle: Option<String> = row.get("source_bundle_id")?;
            let name: Option<String> = row.get("source_name")?;
            match (bundle, name) {
                (Some(bundle_id), Some(name)) => Some(SourceApp { bundle_id, name }),
                _ => None,
            }
        };
        Ok(ClipboardItem {
            id: row.get("id")?,
            kind,
            preview: row.get("preview")?,
            hash: row.get("hash")?,
            pinned: row.get::<_, i64>("pinned")? != 0,
            created_at: row.get("created_at")?,
            updated_at: row.get("updated_at")?,
            copy_count: row.get::<_, i64>("copy_count")? as u32,
            source_app,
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

    /// 编辑文本条目内容（预览面板工具按钮，仅文本条目）：
    /// 更新文本/预览/指纹，保持原排序位置（编辑不视为重新复制）。
    /// 编辑后内容与已有条目相同时合并：删除被编辑条目，返回已有条目 id；
    /// 就地更新时返回 None。
    pub fn update_text(&self, id: i64, new_text: &str) -> rusqlite::Result<Option<i64>> {
        let hash = content_hash(new_text.as_bytes());
        let existing: Option<i64> = self
            .conn
            .query_row(
                "SELECT id FROM items WHERE hash = ?1 AND id != ?2",
                params![hash, id],
                |r| r.get(0),
            )
            .ok();
        if let Some(target) = existing {
            self.delete(id)?;
            return Ok(Some(target));
        }
        self.conn.execute(
            "UPDATE items SET text = ?1, preview = ?2, hash = ?3 WHERE id = ?4",
            params![new_text, text_preview(new_text), hash, id],
        )?;
        Ok(None)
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
        ItemKind::Image { rgba: Some(vec![w, h, 1, 2]), width: 2, height: 2 }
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

    /// 同 hash 重复复制时 copy_count 累加（预览面板元信息）。
    #[test]
    fn copy_count_increments_on_dedup() {
        let s = store();
        let id = s.record(&text("hello")).unwrap();
        assert_eq!(s.by_id(id).unwrap().unwrap().copy_count, 1);
        s.record(&text("hello")).unwrap();
        s.record(&text("hello")).unwrap();
        assert_eq!(s.by_id(id).unwrap().unwrap().copy_count, 3);
    }

    /// 旧版本数据库（无 copy_count / 来源应用列）打开时自动迁移，迁移后去重累加正常。
    #[test]
    fn migrate_adds_missing_columns() {
        let dir = tempfile::TempDir::new().unwrap();
        let path = dir.path().join("legacy.db");
        // 手工建旧 schema（与迁移前的表结构一致）并插入一条历史数据
        {
            let conn = Connection::open(&path).unwrap();
            conn.execute_batch(
                "CREATE TABLE items (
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
                );",
            )
            .unwrap();
            // hash 必须与真实内容指纹一致，迁移后 record 同内容才能命中去重
            let h = content_hash(b"legacy");
            conn.execute(
                "INSERT INTO items (kind, text, preview, hash, pinned, created_at, updated_at)
                 VALUES ('text', 'legacy', 'legacy', ?1, 0, 1, 1)",
                params![h],
            )
            .unwrap();
        }
        let s = HistoryStore::open(&path).unwrap();
        let items = s.list(10).unwrap();
        assert_eq!(items.len(), 1);
        assert_eq!(items[0].copy_count, 1);
        assert!(items[0].source_app.is_none());
        // 迁移后同内容再次复制：命中去重并累加次数
        let id = s.record(&text("legacy")).unwrap();
        assert_eq!(id, items[0].id);
        assert_eq!(s.by_id(id).unwrap().unwrap().copy_count, 2);
    }

    /// 来源应用持久化往返：record_with_source 写入后读取一致。
    #[test]
    fn record_with_source_app_roundtrip() {
        let s = store();
        let src = SourceApp { bundle_id: "com.apple.Safari".into(), name: "Safari".into() };
        let id = s.record_with_source(&text("hello"), Some(&src)).unwrap();
        let item = s.by_id(id).unwrap().unwrap();
        assert_eq!(item.source_app.as_ref().unwrap().name, "Safari");
        assert_eq!(item.source_app.as_ref().unwrap().bundle_id, "com.apple.Safari");
    }

    /// 同内容去重再次复制时，来源应用更新为最近复制者（次数累加、时间戳更新）。
    #[test]
    fn dedup_updates_source_to_latest() {
        let s = store();
        let a = SourceApp { bundle_id: "a".into(), name: "AppA".into() };
        let b = SourceApp { bundle_id: "b".into(), name: "AppB".into() };
        let id = s.record_with_source(&text("x"), Some(&a)).unwrap();
        s.record_with_source(&text("x"), Some(&b)).unwrap();
        let item = s.by_id(id).unwrap().unwrap();
        assert_eq!(item.source_app.unwrap().name, "AppB");
    }

    /// 无来源记录（非 macOS 平台）：source_app 为 None。
    #[test]
    fn record_without_source_is_none() {
        let s = store();
        let id = s.record(&text("x")).unwrap();
        assert!(s.by_id(id).unwrap().unwrap().source_app.is_none());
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

    /// 编辑文本：就地更新内容/预览/指纹，保持原排序位置。
    #[test]
    fn update_text_in_place() {
        let s = store();
        s.record(&text("first")).unwrap();
        let id = s.record(&text("old content")).unwrap();
        let updated_before = s.by_id(id).unwrap().unwrap().updated_at;
        // 中间插入一条，便于验证编辑后位置不变
        s.record(&text("third")).unwrap();

        assert_eq!(s.update_text(id, "edited content").unwrap(), None);
        let item = s.by_id(id).unwrap().unwrap();
        assert_eq!(item.searchable_text(), "edited content");
        assert_eq!(item.preview, "edited content");
        assert_eq!(item.updated_at, updated_before);
        let previews: Vec<_> = s.list(10).unwrap().into_iter().map(|i| i.preview).collect();
        assert_eq!(previews, vec!["third", "edited content", "first"]);
    }

    /// 编辑为已有内容时合并：被编辑条目删除，返回已有条目 id。
    #[test]
    fn update_text_merges_on_duplicate_content() {
        let s = store();
        s.record(&text("first")).unwrap();
        let id = s.record(&text("edited")).unwrap();
        assert_eq!(s.update_text(id, "first").unwrap(), Some(1));
        let items = s.list(10).unwrap();
        assert_eq!(items.len(), 1);
        assert_eq!(items[0].searchable_text(), "first");
        assert!(s.by_id(id).unwrap().is_none());
    }

    /// 图片：入库按需读取往返一致，重复复制去重。
    /// 列表态（list）不含图片数据（rgba=None），完整数据仅经 by_id 读取。
    #[test]
    fn image_roundtrip_and_dedup() {
        let s = store();
        let kind = img(1, 2);
        let id = s.record(&kind).unwrap();
        s.record(&kind).unwrap();
        assert_eq!(s.list(10).unwrap().len(), 1);
        // 列表态：宽高正确但不含 BLOB
        let listed = &s.list(10).unwrap()[0];
        match &listed.kind {
            ItemKind::Image { rgba, width, height } => {
                assert_eq!((*width, *height), (2, 2));
                assert!(rgba.is_none(), "列表态不应加载图片 BLOB");
            }
            other => panic!("应为图片类型，实际: {other:?}"),
        }
        // 完整读取：by_id 含完整 BLOB
        let item = s.by_id(id).unwrap().unwrap();
        match item.kind {
            ItemKind::Image { rgba, width, height } => {
                assert_eq!(rgba, Some(vec![1, 2, 1, 2]));
                assert_eq!(width, 2);
                assert_eq!(height, 2);
            }
            other => panic!("应为图片类型，实际: {other:?}"),
        }
        assert_eq!(item.preview, IMG_PREVIEW);
    }

    /// load_image_downsampled：条目不存在 / 文本条目 / 无效尺寸返回 None。
    #[test]
    fn load_image_downsampled_returns_none_for_missing_or_text() {
        let s = store();
        let id = s.record(&text("plain")).unwrap();
        assert!(s.load_image_downsampled(id, 8.0).unwrap().is_none());
        assert!(s.load_image_downsampled(999, 8.0).unwrap().is_none());
    }

    /// load_image_downsampled：超限图片降采样为 1×1 均值色（BLOB 流式路径）。
    #[test]
    fn load_image_downsampled_scales_blob() {
        let s = store();
        // 2×2：左半红右半蓝 → max_dim 1 → 1×1 紫色均值
        let mut rgba = vec![0u8; 2 * 2 * 4];
        for (i, px) in rgba.chunks_exact_mut(4).enumerate() {
            let color = if i % 2 == 0 { [255, 0, 0, 255] } else { [0, 0, 255, 255] };
            px.copy_from_slice(&color);
        }
        let id = s
            .record(&ItemKind::Image { rgba: Some(rgba), width: 2, height: 2 })
            .unwrap();
        let (out, tw, th) = s.load_image_downsampled(id, 1.0).unwrap().unwrap();
        assert_eq!((tw, th), (1, 1));
        assert_eq!(&out[..4], &[127, 0, 127, 255]); // 整数除法 510/4 = 127，与逐像素版口径一致
    }

    /// load_image_downsampled：不超限的小图原样返回（不放大）。
    #[test]
    fn load_image_downsampled_keeps_small_image() {
        let s = store();
        let id = s.record(&img(1, 2)).unwrap();
        assert_eq!(
            s.load_image_downsampled(id, 8.0).unwrap().unwrap(),
            (vec![1, 2, 1, 2], 2, 2)
        );
    }

    /// 流式降采样：等比缩到最长边 max_dim 内（4:3 → 一半）。
    #[test]
    fn streaming_downsample_scales_proportionally() {
        let rgba = vec![128u8; 8 * 6 * 4];
        let (out, tw, th) =
            downsample_streaming(&mut std::io::Cursor::new(rgba), 8, 6, 4.0);
        assert_eq!((tw, th), (4, 3));
        assert_eq!(out.len(), 4 * 3 * 4);
    }

    /// 流式降采样：不超过 max_dim 的小图原样返回（不放大）。
    #[test]
    fn streaming_downsample_keeps_small_images_unchanged() {
        let rgba = vec![9u8; 4 * 3 * 4];
        let (out, tw, th) =
            downsample_streaming(&mut std::io::Cursor::new(rgba.clone()), 4, 3, 16.0);
        assert_eq!((tw, th), (4, 3));
        assert_eq!(out, rgba);
    }

    /// 流式降采样：纯色区域均值保持纯色。
    #[test]
    fn streaming_downsample_preserves_solid_color() {
        let mut rgba = vec![0u8; 2 * 2 * 4];
        for px in rgba.chunks_exact_mut(4) {
            px.copy_from_slice(&[255, 0, 0, 255]);
        }
        let (out, tw, th) = downsample_streaming(&mut std::io::Cursor::new(rgba), 2, 2, 1.0);
        assert_eq!((tw, th), (1, 1));
        assert_eq!(&out[..4], &[255, 0, 0, 255]);
    }

    /// 流式降采样：源→目标行划分不整除时仍取均值（5×4 → 3×2，行/列覆盖不均匀）。
    #[test]
    fn streaming_downsample_handles_uneven_partition() {
        // 整图为固定灰阶 100 → 任意划分均值都应保持 100
        let rgba = vec![100u8; 5 * 4 * 4];
        let (out, tw, th) = downsample_streaming(&mut std::io::Cursor::new(rgba), 5, 4, 3.0);
        assert_eq!(th, 2); // round(4 × 3/5) = round(2.4) = 2，与既有逐像素版口径一致
        assert_eq!(tw, 3); // round(5 × 3/5) = 3
        assert!(out.chunks_exact(4).all(|px| px == [100, 100, 100, 100]));
    }

    /// 流式降采样：混色像素取区域均值（红/蓝各半 → 紫）。
    #[test]
    fn streaming_downsample_averages_mixed_pixels() {
        let mut rgba = vec![0u8; 1 * 2 * 4];
        rgba[0..4].copy_from_slice(&[255, 0, 0, 255]);
        rgba[4..8].copy_from_slice(&[0, 0, 255, 255]);
        let (out, tw, th) = downsample_streaming(&mut std::io::Cursor::new(rgba), 1, 2, 1.0);
        assert_eq!((tw, th), (1, 1));
        assert_eq!(&out[..4], &[127, 0, 127, 255]);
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

    /// 文件类条目入库与读取往返：路径、文件大小正确持久化。
    #[test]
    fn file_item_roundtrip() {
        let s = store();
        let kind = ItemKind::File {
            path: "/Users/thking/Downloads/archive.zip".into(),
            size: 1_048_576,
        };
        let id = s.record(&kind).unwrap();
        // list 读取
        let listed = &s.list(10).unwrap()[0];
        match &listed.kind {
            ItemKind::File { path, size } => {
                assert_eq!(path, "/Users/thking/Downloads/archive.zip");
                assert_eq!(*size, 1_048_576);
            }
            other => panic!("应为文件类型，实际: {other:?}"),
        }
        // by_id 读取
        let item = s.by_id(id).unwrap().unwrap();
        match item.kind {
            ItemKind::File { path, size } => {
                assert_eq!(path, "/Users/thking/Downloads/archive.zip");
                assert_eq!(size, 1_048_576);
            }
            other => panic!("应为文件类型，实际: {other:?}"),
        }
        // preview 应为省略后的路径
        assert!(listed.preview.contains("archive.zip"));
    }

    /// 文件类条目去重：同路径重复复制不新增行，copy_count 累加。
    #[test]
    fn file_item_dedup_by_path() {
        let s = store();
        let kind = ItemKind::File {
            path: "/tmp/test.zip".into(),
            size: 100,
        };
        let id1 = s.record(&kind).unwrap();
        let id2 = s.record(&kind).unwrap();
        assert_eq!(id1, id2);
        assert_eq!(s.list(10).unwrap().len(), 1);
        assert_eq!(s.by_id(id1).unwrap().unwrap().copy_count, 2);
    }

    /// 文件预览：短路径原样显示，长路径省略中间。
    #[test]
    fn file_preview_abbreviates_long_path() {
        assert_eq!(file_preview("/tmp/a.zip"), "/tmp/a.zip");
        // 路径超过 80 字符才省略
        let long = "/Users/thking/Downloads/very/long/path/to/some/deep/directory/structure/with/many/components/archive.zip";
        assert!(long.chars().count() > 80, "测试路径应超过 80 字符");
        let preview = file_preview(long);
        assert!(preview.contains("…"), "长路径应省略中间: {preview}");
        assert!(preview.ends_with("archive.zip"));
    }
}
