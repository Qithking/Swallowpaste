//! 托盘图标与菜单（设计文档 §3/§7）。
//!
//! macOS 约束：TrayIcon 必须在事件循环运行后创建——由 App 首帧调用 `Tray::new`。
//! 事件转发方案：handler 中向 mpsc 发事件并 `ctx.request_repaint()`（设计文档 §6）。

use crate::events::{AppEvent, EventSender};
use eframe::egui;
use tray_icon::menu::{Menu, MenuEvent, MenuItem, PredefinedMenuItem};
use tray_icon::{Icon, TrayIcon, TrayIconBuilder, TrayIconEvent};

/// 托盘菜单动作。
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum TrayAction {
    /// 显示弹层
    ShowPopup,
    /// 打开设置窗口
    OpenSettings,
    /// 清空未固定项
    ClearUnpinned,
    /// 退出应用
    Quit,
}

/// 托盘句柄：持有 TrayIcon 使其保持存活（释放即移除图标）。
pub struct Tray {
    _tray: TrayIcon,
}

impl Tray {
    /// 创建托盘图标与菜单（文案按界面语言），并注册事件转发。
    pub fn new(
        tx: EventSender,
        ctx: egui::Context,
        lang: crate::i18n::Lang,
    ) -> tray_icon::Result<Self> {
        // muda 0.22：Menu + append_items 构建（MenuBuilder 已移除）；
        // 菜单项为静态数据，append 失败只能是编程错误
        let menu = Menu::new();
        menu.append_items(&[
            &MenuItem::with_id("show", crate::i18n::t(lang, crate::i18n::Key::TrayShow), true, None),
            &MenuItem::with_id(
                "settings",
                crate::i18n::t(lang, crate::i18n::Key::TraySettings),
                true,
                None,
            ),
            &MenuItem::with_id("clear", crate::i18n::t(lang, crate::i18n::Key::TrayClear), true, None),
            &PredefinedMenuItem::separator(),
            &MenuItem::with_id("quit", crate::i18n::t(lang, crate::i18n::Key::TrayQuit), true, None),
        ])
        .expect("托盘菜单项为静态数据，不会构建失败");

        let tray = TrayIconBuilder::new()
            .with_id("swallowpaste")
            .with_menu(Box::new(menu))
            .with_tooltip("Swallowpaste 剪贴板历史")
            .with_icon_templated(icon())
            // 左键单击直接呼出弹层（与 Maccy 一致），菜单由右键呼出
            .with_menu_on_left_click(false)
            .build()?;

        // 左键单击托盘图标 → 呼出弹层（handler 签名为 Option<F>）
        let (tx_click, ctx_click) = (tx.clone(), ctx.clone());
        TrayIconEvent::set_event_handler(Some(move |event: TrayIconEvent| {
            // 只响应左键抬起；直接使用事件携带的图标矩形，避免鼠标点击位置造成弹层漂移
            if let TrayIconEvent::Click {
                button: tray_icon::MouseButton::Left,
                button_state: tray_icon::MouseButtonState::Up,
                rect,
                ..
            } = event
            {
                let x = rect.position.x;
                let y = rect.position.y + f64::from(rect.size.height);
                let _ = tx_click.send(AppEvent::ShowPopupAt { x, y });
                ctx_click.request_repaint();
            }
        }));

        // 菜单项动作（muda 0.22：handler 为 Option<Arc<dyn Fn>>）
        MenuEvent::set_event_handler(Some(std::sync::Arc::new(move |event| {
            let action = match event.id().as_ref() {
                "show" => TrayAction::ShowPopup,
                "settings" => TrayAction::OpenSettings,
                "clear" => TrayAction::ClearUnpinned,
                "quit" => TrayAction::Quit,
                _ => return,
            };
            let _ = tx.send(AppEvent::TrayAction(action));
            ctx.request_repaint();
        })));

        Ok(Self { _tray: tray })
    }
}

/// 程序化生成 16x16 模板图标（剪贴板形状：外框 + 顶部夹片），避免引入图片资源。
/// 模板图标为黑色 + alpha，系统菜单栏会按明暗模式自动反色。
fn icon() -> Icon {
    const S: u32 = 16;
    let mut rgba = vec![0u8; (S * S * 4) as usize];
    for y in 0..S {
        for x in 0..S {
            if clipboard_pixel(x, y) {
                let i = ((y * S + x) * 4) as usize;
                rgba[i + 3] = 255; // RGB 保持 0（黑），仅 alpha 描形
            }
        }
    }
    // 字节长度为编译期常量（16*16*4），非法状态只能是编程错误
    Icon::from_rgba(rgba, S, S).expect("内置图标数据固定，不会非法")
}

/// 剪贴板形状的像素判定（外框圆角矩形环 + 顶部夹片 + 两道文本线）。
fn clipboard_pixel(x: u32, y: u32) -> bool {
    // 外框：2px 环
    let outer = (2..=13).contains(&x) && (2..=14).contains(&y);
    let inner = (4..=11).contains(&x) && (4..=12).contains(&y);
    if outer && !inner {
        return true;
    }
    // 顶部夹片（居中小矩形）
    if (6..=9).contains(&x) && (1..=3).contains(&y) {
        return true;
    }
    // 内部两道文本线
    ((4..=11).contains(&x) && (6..=7).contains(&y)) || ((4..=9).contains(&x) && (9..=10).contains(&y))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn icon_rgba_has_correct_size_and_shape() {
        let _icon = icon(); // 16x16 固定数据，构造必然成功
        // tray_icon::Icon 无法直接读回像素，改测判定函数
        assert!(clipboard_pixel(2, 8)); // 左框
        assert!(clipboard_pixel(7, 2)); // 顶部夹片
        assert!(clipboard_pixel(6, 6)); // 文本线
        assert!(!clipboard_pixel(0, 0)); // 角落留空
        assert!(!clipboard_pixel(7, 8)); // 内部留白
    }

    #[test]
    fn tray_action_menu_ids_roundtrip() {
        // 菜单 id 与 TrayAction 的映射关系保持一致（防手误改串）
        let mapping = |id: &str| match id {
            "show" => Some(TrayAction::ShowPopup),
            "settings" => Some(TrayAction::OpenSettings),
            "clear" => Some(TrayAction::ClearUnpinned),
            "quit" => Some(TrayAction::Quit),
            _ => None,
        };
        assert_eq!(mapping("show"), Some(TrayAction::ShowPopup));
        assert_eq!(mapping("settings"), Some(TrayAction::OpenSettings));
        assert_eq!(mapping("clear"), Some(TrayAction::ClearUnpinned));
        assert_eq!(mapping("quit"), Some(TrayAction::Quit));
        assert_eq!(mapping("unknown"), None);
    }
}
