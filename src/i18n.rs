//! 中英文案表与语言解析（设计文档 §3 / §8）。
//!
//! 设置中的 `Language::Auto` 在运行时解析为具体语言：读系统 `LANG`，
//! 以 `zh` 开头视为中文，否则回退英文。

use crate::services::settings::Language;

/// 解析后的界面语言。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Lang {
    Zh,
    En,
}

/// 将设置中的语言解析为具体语言（Auto 跟随系统，回退英文）。
pub fn resolve(lang: Language) -> Lang {
    match lang {
        Language::Zh => Lang::Zh,
        Language::En => Lang::En,
        Language::Auto => {
            let sys = std::env::var("LANG").unwrap_or_default().to_lowercase();
            if sys.starts_with("zh") {
                Lang::Zh
            } else {
                Lang::En
            }
        }
    }
}

/// 文案条目。
#[derive(Debug, Clone, Copy)]
pub enum Key {
    SettingsTitle,
    SearchHint,
    HistoryLimit,
    CheckInterval,
    Hotkey,
    PasteOnSelect,
    Language,
    Recording,
    LangAuto,
    LangZh,
    LangEn,
    TrayShow,
    TraySettings,
    TrayClear,
    TrayQuit,
    MenuAbout,
    EmptyHistory,
    // 预览面板（设计文档 §5）：工具按钮与元信息
    ToolbarPin,
    ToolbarUnpin,
    ToolbarEdit,
    ToolbarDelete,
    EditSave,
    EditCancel,
    MetaSource,
    MetaFirstCopied,
    MetaLastCopied,
    MetaCopyCount,
    MetaFileSize,
    PreviewNone,
    PreviewImageUnavailable,
}

/// 取文案（中英对照，新增条目需同时补两种语言）。
pub fn t(lang: Lang, key: Key) -> &'static str {
    let (zh, en) = match key {
        Key::SettingsTitle => ("设置", "Settings"),
        Key::SearchHint => ("输入以搜索…", "type to search..."),
        Key::HistoryLimit => ("历史上限", "History limit"),
        Key::CheckInterval => ("检查间隔（毫秒）", "Check interval (ms)"),
        Key::Hotkey => ("呼出热键", "Hotkey"),
        Key::PasteOnSelect => ("选中后粘贴回原应用", "Paste on select"),
        Key::Language => ("语言", "Language"),
        Key::Recording => ("按下新组合键…（Esc 取消）", "Press new shortcut… (Esc to cancel)"),
        Key::LangAuto => ("跟随系统", "System"),
        Key::LangZh => ("中文", "中文"),
        Key::LangEn => ("English", "English"),
        Key::TrayShow => ("显示弹层", "Show popup"),
        Key::TraySettings => ("设置…", "Settings…"),
        Key::TrayClear => ("清空未固定项", "Clear unpinned"),
        Key::TrayQuit => ("退出", "Quit"),
        Key::MenuAbout => ("关于", "About"),
        Key::EmptyHistory => ("暂无剪贴板历史", "No clipboard history"),
        Key::ToolbarPin => ("固定", "Pin"),
        Key::ToolbarUnpin => ("取消固定", "Unpin"),
        Key::ToolbarEdit => ("编辑", "Edit"),
        Key::ToolbarDelete => ("删除", "Delete"),
        Key::EditSave => ("保存", "Save"),
        Key::EditCancel => ("取消", "Cancel"),
        Key::MetaSource => ("来源应用", "Source"),
        Key::MetaFirstCopied => ("首次复制", "First copied"),
        Key::MetaLastCopied => ("上次复制", "Last copied"),
        Key::MetaCopyCount => ("复制次数", "Copies"),
        Key::MetaFileSize => ("文件大小", "File size"),
        Key::PreviewNone => ("选择左侧列表项以预览", "Select an item to preview"),
        Key::PreviewImageUnavailable => ("图片无法显示", "Image unavailable"),
    };
    match lang {
        Lang::Zh => zh,
        Lang::En => en,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 显式语言直接解析；Auto 按系统语言（测试环境下 LANG 不以 zh 开头即英文）。
    #[test]
    fn resolve_language() {
        assert_eq!(resolve(Language::Zh), Lang::Zh);
        assert_eq!(resolve(Language::En), Lang::En);
        // 测试进程的 LANG 无法保证，但结果必为二选一
        assert!(matches!(resolve(Language::Auto), Lang::Zh | Lang::En));
    }

    /// 所有条目中英文案均非空。
    #[test]
    fn all_texts_non_empty() {
        let all = [
            Key::SettingsTitle,
            Key::SearchHint,
            Key::HistoryLimit,
            Key::CheckInterval,
            Key::Hotkey,
            Key::PasteOnSelect,
            Key::Language,
            Key::Recording,
            Key::LangAuto,
            Key::LangZh,
            Key::LangEn,
            Key::TrayShow,
            Key::TraySettings,
            Key::TrayClear,
            Key::TrayQuit,
            Key::MenuAbout,
            Key::EmptyHistory,
            Key::ToolbarPin,
            Key::ToolbarUnpin,
            Key::ToolbarEdit,
            Key::ToolbarDelete,
            Key::EditSave,
            Key::EditCancel,
            Key::MetaSource,
            Key::MetaFirstCopied,
            Key::MetaLastCopied,
            Key::MetaCopyCount,
            Key::MetaFileSize,
            Key::PreviewNone,
            Key::PreviewImageUnavailable,
        ];
        for key in all {
            assert!(!t(Lang::Zh, key).is_empty());
            assert!(!t(Lang::En, key).is_empty());
        }
    }
}
