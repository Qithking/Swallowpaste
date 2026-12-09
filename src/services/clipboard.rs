//! 剪贴板轮询线程（设计文档 §6）：周期读取系统剪贴板，内容变化时发事件。
//!
//! 线程不直接写库：内容经 mpsc 发给主循环，由 App 统一入库（SQLite 单写者）；
//! 发送成功后 `ctx.request_repaint()` 唤醒主循环。线程内自持上次内容指纹做去重。

use crate::events::{AppEvent, EventSender};
use crate::services::history::{content_hash, ItemKind};
use arboard::{Clipboard, ImageData};
use eframe::egui;
use std::path::PathBuf;
use std::sync::mpsc::Sender;
use std::thread;
use std::time::Duration;

#[cfg(target_os = "macos")]
use crate::services::macos_files;

/// 转换 arboard 读取结果为历史条目内容。
///
/// 优先级：文本 > 文件 > 图片。
/// - 非空文本直接作为 `Text` 变体；
/// - 无文本时检查文件列表（macOS 复制文件走 `public.file-url` pasteboard type，
///   `arboard::get().text()` 读不到，必须用 `file_list()` 读取）；
/// - 无文本也无文件时检查图片。
///
/// （纯函数，便于单元测试）
pub fn to_item_kind(
    text: Option<String>,
    files: Option<Vec<PathBuf>>,
    image: Option<ImageData<'static>>,
) -> Option<ItemKind> {
    // 文本优先
    if let Some(t) = text.filter(|t| !t.is_empty()) {
        return Some(ItemKind::Text { text: t });
    }
    // 其次文件：取第一个文件（多文件复制暂只记第一个）
    if let Some(paths) = files.filter(|v| !v.is_empty()) {
        let path = paths[0].to_string_lossy().to_string();
        let size = std::fs::metadata(&paths[0]).map(|m| m.len()).unwrap_or(0);
        return Some(ItemKind::File { path, size });
    }
    // 最后图片
    image.map(|img| ItemKind::Image {
        // 入库链路携带完整数据（列表态经 list() 查询时才为 None）
        rgba: Some(img.bytes.into_owned()),
        width: img.width,
        height: img.height,
    })
}

/// 内容指纹（轮询线程去重用，与存储端 hash 语义一致）。
pub fn kind_hash(kind: &ItemKind) -> String {
    match kind {
        ItemKind::Text { text } => content_hash(text.as_bytes()),
        // None 仅出现在列表态，轮询线程恒为 Some；None 兜底空指纹不会入库
        ItemKind::Image { rgba, .. } => content_hash(rgba.as_deref().unwrap_or_default()),
        // 文件用路径字节做指纹（同路径去重）
        ItemKind::File { path, .. } => content_hash(path.as_bytes()),
    }
}

/// 启动轮询线程（设计文档 §6，间隔来自设置 `check_interval_ms`）。
pub fn spawn(interval_ms: u64, tx: EventSender, ctx: egui::Context) {
    thread::Builder::new()
        .name("clipboard-poller".into())
        .spawn(move || poll_loop(Duration::from_millis(interval_ms), tx, ctx))
        .expect("剪贴板轮询线程启动失败");
}

/// 轮询主循环：文本优先、其次文件、最后图片；内容指纹变化才发事件。
fn poll_loop(interval: Duration, tx: Sender<AppEvent>, ctx: egui::Context) {
    // 剪贴板不可用（如 Wayland 受限）时线程退出；平台降级提示在票 9 处理
    let Ok(mut clipboard) = Clipboard::new() else {
        return;
    };
    let mut last_hash = String::new();
    loop {
        let text = clipboard.get().text().ok();
        // macOS: Finder 复制文件写入 alias record，arboard 的 file_list() 读不到
        // 用原生 NSPasteboard + Carbon FSResolveAlias 读取
        #[cfg(target_os = "macos")]
        let files = if text.is_some() {
            None
        } else {
            macos_files::read_clipboard_files()
        };
        #[cfg(not(target_os = "macos"))]
        let files = if text.is_some() {
            None
        } else {
            clipboard.get().file_list().ok()
        };
        let image = if text.is_some() || files.is_some() {
            None
        } else {
            clipboard.get().image().ok()
        };
        if let Some(kind) = to_item_kind(text, files, image) {
            let hash = kind_hash(&kind);
            if hash != last_hash {
                last_hash = hash;
                if tx.send(AppEvent::ClipboardChanged(kind)).is_ok() {
                    ctx.request_repaint();
                }
            }
        }
        thread::sleep(interval);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::borrow::Cow;

    #[test]
    fn text_content_converts_to_item() {
        let kind = to_item_kind(Some("hello".into()), None, None).unwrap();
        assert_eq!(
            kind,
            ItemKind::Text {
                text: "hello".into()
            }
        );
    }

    #[test]
    fn empty_text_is_ignored() {
        assert!(to_item_kind(Some(String::new()), None, None).is_none());
        assert!(to_item_kind(None, None, None).is_none());
    }

    #[test]
    fn image_content_converts_to_item() {
        let img = ImageData {
            width: 2,
            height: 2,
            bytes: Cow::Owned(vec![0; 16]),
        };
        let kind = to_item_kind(None, None, Some(img)).unwrap();
        match kind {
            ItemKind::Image { rgba, width, height } => {
                assert_eq!((width, height, rgba.as_ref().unwrap().len()), (2, 2, 16));
            }
            other => panic!("应为图片条目，实际 {other:?}"),
        }
    }

    #[test]
    fn text_takes_priority_over_image() {
        let img = ImageData {
            width: 1,
            height: 1,
            bytes: Cow::Owned(vec![1, 2, 3, 4]),
        };
        let kind = to_item_kind(Some("t".into()), None, Some(img)).unwrap();
        assert!(matches!(kind, ItemKind::Text { .. }));
    }

    #[test]
    fn hash_matches_history_content_hash_semantics() {
        let kind = ItemKind::Text {
            text: "abc".into(),
        };
        assert_eq!(kind_hash(&kind), content_hash(b"abc"));
        let img_kind = ItemKind::Image {
            rgba: Some(vec![9, 9, 9, 9]),
            width: 1,
            height: 1,
        };
        assert_eq!(kind_hash(&img_kind), content_hash(&[9, 9, 9, 9]));
        // 同内容不同类型包装 → 指纹一致（用于轮询去重）
        let same = ItemKind::Text {
            text: "abc".into(),
        };
        assert_eq!(kind_hash(&kind), kind_hash(&same));
    }

    /// 文件列表转换为 File 变体：第一个文件路径 + 文件大小。
    /// 使用测试临时文件确保 `std::fs::metadata` 能读取到真实大小。
    #[test]
    fn file_list_converts_to_file_item() {
        let dir = tempfile::TempDir::new().unwrap();
        let file_path = dir.path().join("test.zip");
        std::fs::write(&file_path, b"hello world").unwrap();
        let paths = vec![file_path.clone()];
        let kind = to_item_kind(None, Some(paths), None).unwrap();
        match kind {
            ItemKind::File { path, size } => {
                assert_eq!(path, file_path.to_string_lossy().to_string());
                assert_eq!(size, 11); // "hello world" = 11 bytes
            }
            other => panic!("应为文件条目，实际 {other:?}"),
        }
    }

    /// 文件列表优先于图片（无文本时）。
    #[test]
    fn file_list_takes_priority_over_image() {
        let dir = tempfile::TempDir::new().unwrap();
        let file_path = dir.path().join("doc.pdf");
        std::fs::write(&file_path, b"pdf").unwrap();
        let img = ImageData {
            width: 1,
            height: 1,
            bytes: Cow::Owned(vec![1, 2, 3, 4]),
        };
        let kind = to_item_kind(None, Some(vec![file_path]), Some(img)).unwrap();
        assert!(matches!(kind, ItemKind::File { .. }));
    }

    /// 空文件列表视为无内容（返回 None）。
    #[test]
    fn empty_file_list_is_ignored() {
        assert!(to_item_kind(None, Some(vec![]), None).is_none());
    }

    /// 多文件只记第一个。
    #[test]
    fn multiple_files_records_first() {
        let dir = tempfile::TempDir::new().unwrap();
        let f1 = dir.path().join("a.txt");
        let f2 = dir.path().join("b.txt");
        std::fs::write(&f1, b"a").unwrap();
        std::fs::write(&f2, b"bb").unwrap();
        let kind = to_item_kind(None, Some(vec![f1.clone(), f2]), None).unwrap();
        match kind {
            ItemKind::File { path, size } => {
                assert_eq!(path, f1.to_string_lossy().to_string());
                assert_eq!(size, 1);
            }
            other => panic!("应为文件条目，实际 {other:?}"),
        }
    }

    /// 文件不存在时 size 为 0（不 panic）。
    #[test]
    fn missing_file_size_is_zero() {
        let paths = vec![PathBuf::from("/nonexistent/path/to/file.zip")];
        let kind = to_item_kind(None, Some(paths), None).unwrap();
        match kind {
            ItemKind::File { path, size } => {
                assert_eq!(path, "/nonexistent/path/to/file.zip");
                assert_eq!(size, 0);
            }
            other => panic!("应为文件条目，实际 {other:?}"),
        }
    }
}
