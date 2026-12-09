//! 服务层：剪贴板监听、历史存储、搜索、粘贴、设置、托盘与应用图标。

pub mod app_icons;
pub mod clipboard;
pub mod history;
#[cfg(target_os = "macos")]
pub mod macos_files;
pub mod paste;
pub mod search;
pub mod settings;
pub mod tray;
