//! 剪贴板轮询线程（设计文档 §6）：周期读取系统剪贴板，内容变化时发事件。
//!
//! 线程不直接写库：内容经 mpsc 发给主循环，由 App 统一入库（SQLite 单写者）；
//! 发送成功后 `ctx.request_repaint()` 唤醒主循环。线程内自持上次内容指纹做去重。

use crate::events::{AppEvent, EventSender};
use crate::services::history::{content_hash, ItemKind};
use arboard::{Clipboard, ImageData};
use eframe::egui;
use std::sync::mpsc::Sender;
use std::thread;
use std::time::Duration;

/// 转换 arboard 读取结果为历史条目内容；空文本忽略，文本优先于图片。
/// （纯函数，便于单元测试）
pub fn to_item_kind(
    text: Option<String>,
    image: Option<ImageData<'static>>,
) -> Option<ItemKind> {
    if let Some(t) = text.filter(|t| !t.is_empty()) {
        return Some(ItemKind::Text { text: t });
    }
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
    }
}

/// 启动轮询线程（设计文档 §6，间隔来自设置 `check_interval_ms`）。
pub fn spawn(interval_ms: u64, tx: EventSender, ctx: egui::Context) {
    thread::Builder::new()
        .name("clipboard-poller".into())
        .spawn(move || poll_loop(Duration::from_millis(interval_ms), tx, ctx))
        .expect("剪贴板轮询线程启动失败");
}

/// 轮询主循环：文本优先、其次图片；内容指纹变化才发事件。
fn poll_loop(interval: Duration, tx: Sender<AppEvent>, ctx: egui::Context) {
    // 剪贴板不可用（如 Wayland 受限）时线程退出；平台降级提示在票 9 处理
    let Ok(mut clipboard) = Clipboard::new() else {
        return;
    };
    let mut last_hash = String::new();
    loop {
        let text = clipboard.get().text().ok();
        let image = if text.is_some() {
            None
        } else {
            clipboard.get().image().ok()
        };
        if let Some(kind) = to_item_kind(text, image) {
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
        let kind = to_item_kind(Some("hello".into()), None).unwrap();
        assert_eq!(
            kind,
            ItemKind::Text {
                text: "hello".into()
            }
        );
    }

    #[test]
    fn empty_text_is_ignored() {
        assert!(to_item_kind(Some(String::new()), None).is_none());
        assert!(to_item_kind(None, None).is_none());
    }

    #[test]
    fn image_content_converts_to_item() {
        let img = ImageData {
            width: 2,
            height: 2,
            bytes: Cow::Owned(vec![0; 16]),
        };
        let kind = to_item_kind(None, Some(img)).unwrap();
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
        let kind = to_item_kind(Some("t".into()), Some(img)).unwrap();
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
}
