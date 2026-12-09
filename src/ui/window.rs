//! 弹层窗口的平台集成：屏幕定位、光标/前台应用采集与毛玻璃背景安装。

use eframe::egui;

/// 安装毛玻璃背景（macOS）：NSVisualEffectView（behindWindow blending，menu 材质）
/// 挂入渲染视图的父容器（themeFrame），作为兄弟视图排在渲染视图之下——
/// 材质位于 GL 内容之下，egui 面板仅留极淡底色（见 ui() 中 bg_alpha）。
/// 注意（两条失败路径都实测过）：
/// 1. 不能把毛玻璃作为渲染视图的子视图：子视图永远盖在父视图自身内容之上，
///    材质会盖住全部 egui 内容（空白面板）；
/// 2. 不能用 setContentView 把渲染视图摘下再挂回：NSOpenGLContext 的 drawable
///    会在视图离开窗口时被自动清除（clearDrawable），之后无人重新绑定，
///    GL 输出永久丢失（同样空白面板）。
/// 返回是否安装成功；非 macOS 或句柄不可用时返回 false（回退普通半透明底色）。
#[cfg(target_os = "macos")]
pub(crate) fn install_vibrancy(frame: &eframe::Frame) -> bool {
    use objc2::MainThreadMarker;
    use objc2_app_kit::{
        NSAutoresizingMaskOptions, NSColor, NSView, NSVisualEffectBlendingMode,
        NSVisualEffectMaterial, NSVisualEffectState, NSVisualEffectView, NSWindowOrderingMode,
    };
    use raw_window_handle::{HasWindowHandle, RawWindowHandle};

    // NSVisualEffectView/窗口操作仅限主线程
    let Some(mtm) = MainThreadMarker::new() else {
        return false;
    };
    // eframe Frame → 原生 contentView（AppKit 句柄即 NSView，渲染视图）→ NSWindow
    let Ok(handle) = frame.window_handle() else {
        return false;
    };
    let RawWindowHandle::AppKit(ak) = handle.as_raw() else {
        return false;
    };
    let render_view: &NSView = unsafe { &*(ak.ns_view.cast::<NSView>().as_ptr()) };
    let Some(window) = render_view.window() else {
        return false;
    };
    // 容器 = 渲染视图的父视图（AppKit 窗口的 themeFrame）：
    // 毛玻璃与其成为兄弟并排在之下，渲染视图全程不动（GL 上下文不失效）
    // （superview 与上文指针转换同源，主线程内调用安全）
    let Some(container) = (unsafe { render_view.superview() }) else {
        return false;
    };

    let effect = NSVisualEffectView::new(mtm);
    // menu 材质（与 Maccy 弹层观感一致）；behindWindow 从窗口后方取样模糊
    // Popover 材质比 Menu 更薄更透（弹层语义），暗壁纸下透光感与 Maccy 一致
    effect.setMaterial(NSVisualEffectMaterial::Popover);
    effect.setBlendingMode(NSVisualEffectBlendingMode::BehindWindow);
    effect.setState(NSVisualEffectState::Active);
    effect.setFrame(container.bounds());
    // 跟随窗口尺寸（弹层高度随列表行数自适应时由窗口布局驱动）
    effect.setAutoresizingMask(
        NSAutoresizingMaskOptions::ViewWidthSizable
            | NSAutoresizingMaskOptions::ViewHeightSizable,
    );
    // 圆角与 egui 面板一致（10pt）；masksToBounds 让材质真正按圆角裁剪
    effect.setWantsLayer(true);
    if let Some(layer) = effect.layer() {
        layer.setCornerRadius(10.0);
        layer.setMasksToBounds(true);
    }

    // 排在渲染视图之下（兄弟层级）：材质在内容之下且 GL 上下文不受影响
    container.addSubview_positioned_relativeTo(
        &effect,
        NSWindowOrderingMode::Below,
        Some(&render_view),
    );
    // GL 渲染视图自身按圆角裁剪：GL 输出的黑色 clear 像素若不裁，
    // 会从毛玻璃圆角外露出四个黑色直角
    if let Some(layer) = render_view.layer() {
        layer.setCornerRadius(10.0);
        layer.setMasksToBounds(true);
    }
    // 放开不透明度并清空窗口背景色，让 behindWindow 材质透出
    window.setOpaque(false);
    window.setBackgroundColor(Some(&NSColor::clearColor()));
    true
}

/// 非 macOS：无 vibrancy 能力，恒返回 false（维持普通半透明底色）。
#[cfg(not(target_os = "macos"))]
pub(crate) fn install_vibrancy(_frame: &eframe::Frame) -> bool {
    false
}

/// 屏幕信息：CG 全局逻辑坐标（主屏左上原点、y 向下）的矩形 + 该屏缩放比。
#[derive(Clone, Copy, Debug, PartialEq)]
pub(crate) struct ScreenInfo {
    pub(crate) rect: egui::Rect,
    pub(crate) scale: f32,
}

/// AppKit 屏幕 frame 列表（origin.x, origin.y, width, height, scale；主屏在前，
/// y 向上、主屏左下原点）→ CG 逻辑屏幕信息（主屏左上原点、y 向下）。
fn build_screen_infos(frames: &[(f32, f32, f32, f32, f32)]) -> Vec<ScreenInfo> {
    let main_height = frames.first().map(|f| f.3).unwrap_or(0.0);
    frames
        .iter()
        .map(|&(x, y, w, h, scale)| ScreenInfo {
            rect: egui::Rect::from_min_size(egui::pos2(x, main_height - y - h), egui::vec2(w, h)),
            scale,
        })
        .collect()
}

/// 物理点（CG 全局）归属屏幕：按候选屏自身 scale 试算逻辑点并判断包含关系。
/// 物理坐标按所在屏缩放比编码，只有正确屏幕的试算结果才会落在其 bounds 内。
pub(crate) fn screen_for_physical_point<'a>(
    screens: &'a [ScreenInfo],
    pt: egui::Pos2,
) -> Option<&'a ScreenInfo> {
    screens
        .iter()
        .find(|s| s.rect.contains(egui::pos2(pt.x / s.scale, pt.y / s.scale)))
}

/// 逻辑点（CG 全局）归属屏幕；都不包含时回退主屏（首屏）。
pub(crate) fn screen_containing<'a>(screens: &'a [ScreenInfo], pt: egui::Pos2) -> Option<&'a ScreenInfo> {
    screens
        .iter()
        .find(|s| s.rect.contains(pt))
        .or_else(|| screens.first())
}

/// 弹层窗口位置（设计文档 §5 + Maccy 托盘对齐样式）：
/// - 热键呼出（from_tray=false）：光标右下偏移 12px；
/// - 托盘呼出（from_tray=true）：锚点为图标左下角，左缘与图标对齐、顶部贴菜单栏下缘。
/// 均 clamp 在锚点所在屏内（窗口完整可见）；屏幕小于窗口时贴屏幕原点。
pub(crate) fn popup_origin(
    anchor: egui::Pos2,
    window: egui::Vec2,
    screen: egui::Rect,
    from_tray: bool,
) -> egui::Pos2 {
    let (dx, dy) = if from_tray { (0.0, 0.0) } else { (12.0, 12.0) };
    egui::pos2(
        (anchor.x + dx).clamp(screen.min.x, (screen.max.x - window.x).max(screen.min.x)),
        (anchor.y + dy).clamp(screen.min.y, (screen.max.y - window.y).max(screen.min.y)),
    )
}

/// 光标的全局屏幕坐标（逻辑点，y 向下；egui ViewportCommand 同坐标系）。
/// 平台未实现时返回 None。
#[cfg(target_os = "macos")]
pub(crate) fn cursor_screen_point() -> Option<egui::Pos2> {
    // NSEvent::mouseLocation 为 y 向上坐标（主屏左下角原点），转为 y 向下
    let p = objc2_app_kit::NSEvent::mouseLocation();
    // 主屏 frame 原点为 (0,0)，其 maxY 即屏幕高度（CGRect 无 maxY 方法，手动相加）
    let frame = main_screen().frame();
    let height = frame.origin.y + frame.size.height;
    Some(egui::pos2(p.x as f32, height as f32 - p.y as f32))
}

#[cfg(not(target_os = "macos"))]
pub(crate) fn cursor_screen_point() -> Option<egui::Pos2> {
    None // Windows/Linux 呼出定位留待对应平台实现（MVP 仅 macOS）
}

/// 主屏幕（macOS：screens 的第一个；系统保证至少一块屏幕）。
#[cfg(target_os = "macos")]
fn main_screen() -> objc2::rc::Retained<objc2_app_kit::NSScreen> {
    let mtm = objc2::MainThreadMarker::new().expect("光标/屏幕查询须在主线程");
    objc2_app_kit::NSScreen::screens(mtm).objectAtIndexedSubscript(0)
}

/// 全部屏幕（CG 逻辑坐标：主屏左上原点、y 向下），首屏为主屏。
#[cfg(target_os = "macos")]
pub(crate) fn screen_infos() -> Option<Vec<ScreenInfo>> {
    let mtm = objc2::MainThreadMarker::new().expect("屏幕查询须在主线程");
    let screens = objc2_app_kit::NSScreen::screens(mtm);
    if screens.is_empty() {
        return None; // 系统保证至少一块屏幕，防御性处理
    }
    let frames: Vec<_> = (0..screens.len())
        .map(|i| {
            let screen = screens.objectAtIndexedSubscript(i);
            let frame = screen.frame();
            let scale = screen.backingScaleFactor();
            (
                frame.origin.x as f32,
                frame.origin.y as f32,
                frame.size.width as f32,
                frame.size.height as f32,
                scale as f32,
            )
        })
        .collect();
    Some(build_screen_infos(&frames))
}

#[cfg(not(target_os = "macos"))]
pub(crate) fn screen_infos() -> Option<Vec<ScreenInfo>> {
    None // Windows/Linux 呼出定位留待对应平台实现（MVP 仅 macOS）
}

/// 激活应用（macOS Accessory 应用不被系统自动激活，呼出弹层需主动激活才能聚焦）。
#[cfg(target_os = "macos")]
pub(crate) fn activate_app() {
    if let Some(mtm) = objc2::MainThreadMarker::new() {
        objc2_app_kit::NSApplication::sharedApplication(mtm).activate();
    }
}

#[cfg(not(target_os = "macos"))]
pub(crate) fn activate_app() {}

/// 采集复制来源应用：取当前前台应用（预览面板元信息，设计文档 §4/§5）。
/// 事件在主循环（主线程）处理，AppKit 依赖 MainThreadMarker；
/// 采集失败（无前台应用，如 Swallowpaste 自身聚焦）返回 None。
#[cfg(target_os = "macos")]
pub(crate) fn frontmost_app() -> Option<crate::services::history::SourceApp> {
    objc2::MainThreadMarker::new()?;
    let app = objc2_app_kit::NSWorkspace::sharedWorkspace().frontmostApplication()?;
    let name = app.localizedName()?.to_string();
    let bundle_id = app.bundleIdentifier()?.to_string();
    Some(crate::services::history::SourceApp { bundle_id, name })
}

#[cfg(not(target_os = "macos"))]
pub(crate) fn frontmost_app() -> Option<crate::services::history::SourceApp> {
    None // Windows/Linux 来源采集留待对应平台实现
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 弹层定位：热键锚定光标右下；托盘左缘对齐图标、顶贴菜单栏；clamp 在锚点屏幕内。
    #[test]
    fn popup_origin_follows_cursor_and_clamps() {
        let screen = egui::Rect::from_min_size(egui::pos2(0.0, 0.0), egui::vec2(1440.0, 900.0));
        let win = egui::vec2(420.0, 200.0);
        // 热键：光标在屏幕中部 → 右下偏移
        let origin = popup_origin(egui::pos2(500.0, 300.0), win, screen, false);
        assert_eq!(origin, egui::pos2(512.0, 312.0));
        // 托盘：锚点是图标左下角（不是点击位置），左缘与图标对齐、顶部贴菜单栏下缘
        let origin = popup_origin(egui::pos2(800.0, 24.0), win, screen, true);
        assert_eq!(origin, egui::pos2(800.0, 24.0));
        // 光标贴近右下角：clamp 保证窗口完整可见
        let origin = popup_origin(egui::pos2(1430.0, 890.0), win, screen, false);
        assert_eq!(origin, egui::pos2(1020.0, 700.0));
        // 屏幕小于窗口：clamp 到贴屏幕原点
        let small = egui::Rect::from_min_size(egui::pos2(0.0, 0.0), egui::vec2(300.0, 150.0));
        let origin = popup_origin(egui::pos2(50.0, 50.0), win, small, false);
        assert_eq!(origin, egui::pos2(0.0, 0.0));
    }

    /// 多屏：clamp 在锚点所在屏（含负坐标偏移的副屏），不落到主屏坐标系。
    #[test]
    fn popup_origin_clamps_within_anchor_screen() {
        let win = egui::vec2(420.0, 200.0);
        // 副屏在主屏左侧（CG x 为负），锚点在其左缘之外 → 贴副屏左缘
        let second =
            egui::Rect::from_min_size(egui::pos2(-1440.0, 0.0), egui::vec2(1440.0, 900.0));
        let origin = popup_origin(egui::pos2(-1500.0, 24.0), win, second, true);
        assert_eq!(origin, egui::pos2(-1440.0, 24.0));
        // 光标贴近副屏右下角：clamp 保证窗口完整可见（右缘 0 → 左缘 -420）
        let origin = popup_origin(egui::pos2(-10.0, 890.0), win, second, false);
        assert_eq!(origin, egui::pos2(-420.0, 700.0));
    }

    /// AppKit 屏幕 frame（主屏左下原点、y 向上）→ CG 逻辑屏幕矩形（主屏左上原点、y 向下）。
    #[test]
    fn build_screen_infos_converts_appkit_frames() {
        // 主屏 Retina 2x；副屏 1x 在左侧、顶边对齐（AppKit 底边 y = 180）
        let infos = build_screen_infos(&[
            (0.0, 0.0, 1920.0, 1080.0, 2.0),
            (-1440.0, 180.0, 1440.0, 900.0, 1.0),
        ]);
        assert_eq!(infos[0], ScreenInfo {
            rect: egui::Rect::from_min_size(egui::pos2(0.0, 0.0), egui::vec2(1920.0, 1080.0)),
            scale: 2.0,
        });
        // CG 顶边 y = 1080 - 180 - 900 = 0
        assert_eq!(infos[1], ScreenInfo {
            rect: egui::Rect::from_min_size(egui::pos2(-1440.0, 0.0), egui::vec2(1440.0, 900.0)),
            scale: 1.0,
        });
    }

    /// 图标物理点归属：按候选屏自身 scale 试算，不同缩放比的屏幕互不串扰。
    #[test]
    fn screen_for_physical_point_uses_anchor_screen_scale() {
        let screens = &build_screen_infos(&[
            (0.0, 0.0, 1920.0, 1080.0, 2.0),
            (-1440.0, 180.0, 1440.0, 900.0, 1.0),
        ])[..];
        // 主屏 Retina：物理 (3800, 40) → 逻辑 (1900, 20)，落在主屏
        let hit = screen_for_physical_point(screens, egui::pos2(3800.0, 40.0)).unwrap();
        assert_eq!(hit.scale, 2.0);
        // 副屏（顶边对齐，CG y ∈ [0,900]）：物理 (-800, 40) → 逻辑 (-800, 40)，落在副屏
        let hit = screen_for_physical_point(screens, egui::pos2(-800.0, 40.0)).unwrap();
        assert_eq!(hit.scale, 1.0);
        // 两屏都不包含（试算后均在屏外）→ None，由调用方回退主屏
        assert!(screen_for_physical_point(screens, egui::pos2(5000.0, 5000.0)).is_none());
    }
}
