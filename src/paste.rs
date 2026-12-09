//! 复制到系统剪贴板（arboard）与模拟粘贴（enigo），含平台降级（设计文档 §7）。
//!
//! 模拟粘贴失败（macOS 未授辅助功能权限、Linux Wayland 不可用等）时返回 Err，
//! 调用方自动降级为「仅复制」。
//!
//! 注意：本模块有真实副作用（写剪贴板 / 模拟按键），除纯函数外不做单元测试，
//! 按设计文档 §9 以编译冒烟 + 手动验证覆盖。

use arboard::Clipboard;
use enigo::{Direction, Enigo, Key, Keyboard, Settings};

/// 复制文本到系统剪贴板。
pub fn copy_text(text: &str) -> Result<(), String> {
    Clipboard::new()
        .and_then(|mut cb| cb.set_text(text))
        .map_err(|e| format!("复制文本失败: {e}"))
}

/// 复制图片到系统剪贴板。
pub fn copy_image(rgba: &[u8], width: usize, height: usize) -> Result<(), String> {
    let data = arboard::ImageData {
        width,
        height,
        bytes: rgba.into(),
    };
    Clipboard::new()
        .and_then(|mut cb| cb.set_image(data))
        .map_err(|e| format!("复制图片失败: {e}"))
}

/// 模拟「⌘V / Ctrl+V」粘贴回原应用。
/// 需要焦点已回到目标应用（调用方先隐藏弹层）。
pub fn simulate_paste() -> Result<(), String> {
    let mut enigo = Enigo::new(&Settings::default())
        .map_err(|e| format!("模拟粘贴初始化失败: {e}"))?;
    let modifier = modifier_key();
    enigo
        .key(modifier, Direction::Press)
        .map_err(|e| format!("按下修饰键失败: {e}"))?;
    enigo
        .key(Key::Unicode('v'), Direction::Click)
        .map_err(|e| format!("点击 V 键失败: {e}"))?;
    enigo
        .key(modifier, Direction::Release)
        .map_err(|e| format!("释放修饰键失败: {e}"))?;
    Ok(())
}

/// 粘贴组合键的修饰键：macOS ⌘，其余平台 Ctrl（设计文档 §7）。
fn modifier_key() -> Key {
    if cfg!(target_os = "macos") {
        Key::Meta
    } else {
        Key::Control
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 修饰键与平台约定一致（macOS ⌘ / 其余 Ctrl）。
    #[test]
    fn modifier_key_follows_platform() {
        let expected = if cfg!(target_os = "macos") {
            Key::Meta
        } else {
            Key::Control
        };
        assert_eq!(modifier_key(), expected);
    }
}
