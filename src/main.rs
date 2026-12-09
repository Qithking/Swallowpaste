//! Swallowpaste 入口：单实例检查 → 无 Dock 配置 → 加载设置 → 打开历史库 → 启动弹层窗口。
//! 热键注册与托盘创建均由 App 内完成（主线程）。

mod app;
mod app_icons;
mod clipboard;
mod events;
mod history;
mod i18n;
mod paste;
mod search;
mod settings;
mod tray;

use eframe::egui;

/// 单实例保护端口（ADR-006：绑定本地固定端口，占用即视为已有实例）。
pub const SINGLE_INSTANCE_PORT: u16 = 41777;

fn main() -> eframe::Result<()> {
    // 单实例保护（ADR-006）：端口已被占用 → 已有实例在运行，直接退出
    let Some(_instance_guard) = bind_single_instance(SINGLE_INSTANCE_PORT) else {
        eprintln!("Swallowpaste 已在运行（端口 {SINGLE_INSTANCE_PORT} 被占用），本次退出");
        return Ok(());
    };
    // macOS：不进 Dock（Accessory 应用，仅托盘常驻，设计文档 §7）
    hide_from_dock();

    let settings = settings::Settings::load();
    let store = open_store();
    let options = eframe::NativeOptions {
        viewport: egui::ViewportBuilder::default()
            .with_title("Swallowpaste")
            .with_inner_size([420.0, 460.0])
            // 弹层形态（设计文档 §5）：无边框、置顶、透明配合圆角面板
            .with_decorations(false)
            .with_always_on_top()
            // 纯菜单应用：启动时不显示弹层，仅由托盘/热键呼出
            .with_visible(false)
            .with_transparent(true),
        ..Default::default()
    };
    eframe::run_native(
        "Swallowpaste",
        options,
        Box::new(|cc| {
            configure_fonts(&cc.egui_ctx);
            // 明暗主题跟随系统（与 Maccy 一致）
            cc.egui_ctx.set_theme(egui::ThemePreference::System);
            // 剪贴板轮询线程（设计文档 §6）：事件经 mpsc 汇聚到主循环；
            // tx 另一份给弹层（托盘动作与设置回传用），rx 由弹层接收
            let (tx, rx) = std::sync::mpsc::channel();
            clipboard::spawn(settings.check_interval_ms, tx.clone(), cc.egui_ctx.clone());
            Ok(Box::new(app::PopupApp::new(store, settings, rx, tx)))
        }),
    )
}

/// 绑定单实例端口（127.0.0.1，ADR-006）；成功返回 listener（须保活至进程结束），
/// 失败 = 端口被占用 = 已有实例在运行。
fn bind_single_instance(port: u16) -> Option<std::net::TcpListener> {
    std::net::TcpListener::bind(("127.0.0.1", port)).ok()
}

/// macOS：设为 Accessory 应用（不进 Dock、无菜单栏，与 Maccy 一致，设计文档 §7）。
/// 必须在主线程调用（main() 满足）。
#[cfg(target_os = "macos")]
fn hide_from_dock() {
    use objc2_app_kit::{NSApplication, NSApplicationActivationPolicy};
    let Some(mtm) = objc2::MainThreadMarker::new() else {
        return;
    };
    let app = NSApplication::sharedApplication(mtm);
    let _ = app.setActivationPolicy(NSApplicationActivationPolicy::Accessory);
}

/// 非 macOS：任务栏隐藏留待对应平台实现（MVP 仅 macOS，编译通过即可）。
#[cfg(not(target_os = "macos"))]
fn hide_from_dock() {}

/// 打开历史库（`dirs::data_dir()/swallowpaste/history.db`，设计文档 §4）；
/// 打开失败时退化为内存库，应用仍可用、仅不持久化。
fn open_store() -> history::HistoryStore {
    let path = dirs::data_dir()
        .unwrap_or_else(std::env::temp_dir)
        .join("swallowpaste")
        .join("history.db");
    if let Some(dir) = path.parent() {
        let _ = std::fs::create_dir_all(dir);
    }
    history::HistoryStore::open(&path)
        .unwrap_or_else(|_| history::HistoryStore::open_in_memory().expect("内存库打开失败"))
}

/// 加载系统中文字体作为回退（egui 默认字体无 CJK 字形，列表预览/hint 需要中文渲染）。
#[cfg(target_os = "macos")]
fn configure_fonts(ctx: &egui::Context) {
    let Ok(bytes) = std::fs::read("/System/Library/Fonts/PingFang.ttc") else {
        return;
    };
    let mut fonts = egui::FontDefinitions::default();
    fonts
        .font_data
        .insert("pingfang".into(), std::sync::Arc::new(egui::FontData::from_owned(bytes)));
    // 追加为各字族回退：拉丁字形仍用默认字体，中文走 PingFang
    for family in [egui::FontFamily::Proportional, egui::FontFamily::Monospace] {
        if let Some(list) = fonts.families.get_mut(&family) {
            list.push("pingfang".into());
        }
    }
    ctx.set_fonts(fonts);
}

/// 非 macOS 平台的字体配置（票 9 系统集成时按平台补充）。
#[cfg(not(target_os = "macos"))]
fn configure_fonts(_ctx: &egui::Context) {}

#[cfg(test)]
mod tests {
    use super::*;

    /// 各平台默认热键串均可被 global-hotkey 解析（托盘与设置窗口依赖此约定）。
    #[test]
    fn default_hotkey_parses() {
        let parsed = settings::default_hotkey().parse::<global_hotkey::hotkey::HotKey>();
        assert!(parsed.is_ok());
    }

    /// 单实例保护：首次绑定成功（listener 保活期间），释放后可再次绑定。
    #[test]
    fn single_instance_bind_and_release() {
        // 随机高位端口避免与真实运行实例/其他测试冲突
        let port = 39000 + (std::process::id() % 2000) as u16;
        let guard = bind_single_instance(port).expect("空闲端口首次绑定应成功");
        assert!(bind_single_instance(port).is_none(), "占用期间二次绑定应失败");
        drop(guard);
        assert!(bind_single_instance(port).is_some(), "释放后应可重新绑定");
    }
}
