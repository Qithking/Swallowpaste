//! 应用事件定义与线程通道（设计文档 §6）。
//!
//! 各后台来源（剪贴板轮询 / 热键 / 托盘）通过 mpsc 把事件发到主循环，
//! 由 `App::logic`（窗口隐藏时）或 `App::ui`（窗口可见时）汇聚处理。

use crate::services::history::ItemKind;

/// 汇聚到主循环的应用事件。
pub enum AppEvent {
    /// 剪贴板内容变化（轮询线程发出，内容尚未入库）
    ClipboardChanged(ItemKind),
    /// 托盘左键单击：按图标左下角呼出弹层（物理屏幕坐标，主循环按缩放比换算）
    ShowPopupAt { x: f64, y: f64 },
    /// 托盘菜单动作（显示/设置/清空/退出）
    TrayAction(crate::services::tray::TrayAction),
    /// 设置窗口保存了新设置（弹层据此重注册热键/重建托盘/刷新列表）
    SettingsChanged(crate::services::settings::Settings),
    /// 设置窗口请求关闭
    SettingsClosed,
}

/// 事件发送端（轮询线程 / 热键 / 托盘各持一份）。
pub type EventSender = std::sync::mpsc::Sender<AppEvent>;
