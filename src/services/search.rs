//! 搜索过滤（设计文档 §5）：大小写不敏感的子串匹配，结果保持历史顺序。
//!
//! Maccy 的搜索语义：输入即过滤，匹配对象是条目的完整文本。

use crate::services::history::ClipboardItem;

/// `text` 是否包含查询词（大小写不敏感）。空查询匹配一切。
pub fn matches(text: &str, query: &str) -> bool {
    if query.is_empty() {
        return true;
    }
    let q = query.to_lowercase();
    text.to_lowercase().contains(&q)
}

/// 过滤历史列表。图片条目没有文本，仅在空查询时保留。
/// 输出保持传入顺序（调用方传入的列表已按「固定置顶 + 最近在前」排好）。
// 弹层按下标过滤（app.rs），本函数保留为通用 API
#[allow(dead_code)]
pub fn filtered<'a>(items: &'a [ClipboardItem], query: &str) -> Vec<&'a ClipboardItem> {
    items
        .iter()
        .filter(|item| matches(item.searchable_text(), query))
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::services::history::{ClipboardItem, ItemKind};
    use std::time::{SystemTime, UNIX_EPOCH};

    fn item(id: i64, text: &str) -> ClipboardItem {
        ClipboardItem {
            id,
            kind: ItemKind::Text { text: text.into() },
            preview: text.into(),
            hash: format!("h{id}"),
            pinned: false,
            created_at: 0,
            updated_at: SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .unwrap()
                .as_millis() as i64
                + id,
            copy_count: 1,
            source_app: None,
        }
    }

    #[test]
    fn empty_query_returns_all() {
        let items = vec![item(1, "hello"), item(2, "world")];
        assert_eq!(filtered(&items, "").len(), 2);
    }

    #[test]
    fn case_insensitive_substring() {
        assert!(matches("Hello World", "hello"));
        assert!(matches("Hello World", "WORLD"));
        assert!(!matches("Hello World", "xyz"));
    }

    #[test]
    fn filters_by_full_text_not_preview_only() {
        // 预览只有首行，但查询应命中第二行（搜索对象是完整文本）
        let mut it = item(1, "first line\nSECRET line");
        it.preview = "first line".into();
        let items = vec![it];
        assert_eq!(filtered(&items, "secret").len(), 1);
    }

    #[test]
    fn preserves_input_order() {
        let items = vec![item(1, "apple juice"), item(2, "banana apple"), item(3, "cherry")];
        let out = filtered(&items, "apple");
        let ids: Vec<_> = out.iter().map(|i| i.id).collect();
        assert_eq!(ids, vec![1, 2]);
    }

    #[test]
    fn image_items_only_match_empty_query() {
        let mut items = vec![item(1, "text")];
        items.push(ClipboardItem {
            id: 2,
            kind: ItemKind::Image { rgba: Some(vec![0]), width: 1, height: 1 },
            preview: "[图片]".into(),
            hash: "h2".into(),
            pinned: false,
            created_at: 0,
            updated_at: 0,
            copy_count: 1,
            source_app: None,
        });
        assert_eq!(filtered(&items, "").len(), 2);
        assert_eq!(filtered(&items, "text").len(), 1);
        assert_eq!(filtered(&items, "图").len(), 0);
    }
}
