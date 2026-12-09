//! 设置模块（设计文档 §8）。
//!
//! 设置持久化为 JSON，位于平台配置目录 `swallowpaste/settings.json`；
//! 文件不存在或损坏时回退默认值。

use serde::{Deserialize, Serialize};
use std::fs;
use std::path::PathBuf;

/// 界面语言。`Auto` 跟随系统语言。
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Language {
    Auto,
    Zh,
    En,
}

/// 应用设置。
// f32 字段不实现 Eq，仅保留 PartialEq
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Settings {
    /// 历史条数上限（超过时从最旧的未固定项开始裁剪）
    pub history_limit: usize,
    /// 剪贴板轮询间隔（毫秒）
    pub check_interval_ms: u64,
    /// 呼出热键（global-hotkey 语法，如 "shift+cmd+c"）
    pub hotkey: String,
    /// 选中历史项后是否模拟粘贴回原应用
    pub paste_on_select: bool,
    /// 界面语言
    pub language: Language,
    /// 列表区高度（拖动弹层底缘调整，与 Maccy 一致；默认约 9 行）
    pub list_height: f32,
}

impl Default for Settings {
    fn default() -> Self {
        Self {
            history_limit: 999,
            check_interval_ms: 500,
            hotkey: default_hotkey(),
            paste_on_select: true,
            language: Language::Auto,
            list_height: 280.0,
        }
    }
}

/// 平台默认呼出热键（与 Maccy ⇧⌘C 对应）。
pub fn default_hotkey() -> String {
    if cfg!(target_os = "macos") {
        "shift+cmd+c".into()
    } else {
        "ctrl+shift+c".into()
    }
}

/// 默认设置文件路径。
pub fn config_path() -> Option<PathBuf> {
    dirs::config_dir().map(|d| d.join("swallowpaste").join("settings.json"))
}

impl Settings {
    /// 从默认路径加载；失败时返回默认设置。
    pub fn load() -> Self {
        match config_path() {
            Some(path) => Self::load_from(&path),
            None => Self::default(),
        }
    }

    /// 从指定路径加载；文件不存在或解析失败均回退默认值。
    pub fn load_from(path: &std::path::Path) -> Self {
        fs::read_to_string(path)
            .ok()
            .and_then(|s| serde_json::from_str(&s).ok())
            .unwrap_or_default()
    }

    /// 保存到默认路径。
    // 票 8 设置窗口接入后启用
    #[allow(dead_code)]
    pub fn save(&self) -> std::io::Result<()> {
        let path = config_path().ok_or_else(|| {
            std::io::Error::other("无法确定配置目录")
        })?;
        self.save_to(&path)
    }

    /// 保存到指定路径（自动创建父目录）。
    // 票 8 设置窗口接入后启用
    #[allow(dead_code)]
    pub fn save_to(&self, path: &std::path::Path) -> std::io::Result<()> {
        if let Some(parent) = path.parent() {
            fs::create_dir_all(parent)?;
        }
        fs::write(path, serde_json::to_string_pretty(self)?)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use tempfile::TempDir;

    /// 默认值符合设计文档 §8。
    #[test]
    fn default_values() {
        let s = Settings::default();
        assert_eq!(s.history_limit, 999);
        assert_eq!(s.check_interval_ms, 500);
        assert!(s.paste_on_select);
        assert_eq!(s.language, Language::Auto);
        // 列表默认高度（约 9 行）
        assert!((s.list_height - 280.0).abs() < f32::EPSILON);
        // 平台默认热键非空且含修饰键
        assert!(!s.hotkey.is_empty());
        assert!(s.hotkey.contains('+'));
    }

    /// 保存后再加载，字段保持一致。
    #[test]
    fn save_then_load_roundtrip() {
        let dir = TempDir::new().unwrap();
        let path = dir.path().join("settings.json");
        let mut s = Settings::default();
        s.history_limit = 100;
        s.check_interval_ms = 200;
        s.hotkey = "ctrl+alt+v".into();
        s.paste_on_select = false;
        s.language = Language::Zh;
        s.list_height = 350.0;

        s.save_to(&path).unwrap();
        assert_eq!(Settings::load_from(&path), s);
    }

    /// 父目录不存在时保存应自动创建。
    #[test]
    fn save_creates_parent_dirs() {
        let dir = TempDir::new().unwrap();
        let path = dir.path().join("a/b/c/settings.json");
        Settings::default().save_to(&path).unwrap();
        assert!(path.exists());
    }

    /// 文件不存在时回退默认值。
    #[test]
    fn load_missing_file_falls_back_to_default() {
        let dir = TempDir::new().unwrap();
        let path = dir.path().join("no_such_file.json");
        assert_eq!(Settings::load_from(&path), Settings::default());
    }

    /// 文件损坏时回退默认值，不 panic。
    #[test]
    fn load_corrupted_file_falls_back_to_default() {
        let dir = TempDir::new().unwrap();
        let path = dir.path().join("settings.json");
        std::fs::write(&path, "{ not valid json !!!").unwrap();
        assert_eq!(Settings::load_from(&path), Settings::default());
    }

    /// 未知的额外字段被忽略（前向兼容）。
    #[test]
    fn load_tolerates_unknown_fields() {
        let dir = TempDir::new().unwrap();
        let path = dir.path().join("settings.json");
        std::fs::write(
            &path,
            r#"{"history_limit": 50, "future_field": 1}"#,
        )
        .unwrap();
        let s = Settings::load_from(&path);
        assert_eq!(s.history_limit, 50);
        // 其余字段取默认
        assert_eq!(s.language, Language::Auto);
    }
}
