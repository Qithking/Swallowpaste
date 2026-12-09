//! 弹层 UI（设计文档 §5）：搜索框 + 历史列表 + 键盘导航 + 固定区。
//!
//! 状态逻辑（过滤/选中/增删固定）与 egui 绘制分离：前者可单元测试，后者是薄胶水层。
//! 键盘映射与 Maccy 一致：↑/↓ 移动、⌘1..9 直选、⌥Delete 删除、⌥P 固定、
//! ⌥⌘Delete 清空未固定、Esc 隐藏。Enter/⌥Enter 的复制与粘贴在票 7 接入。

use crate::events::{AppEvent, EventSender};
use crate::services::history::{ClipboardItem, HistoryStore, ItemKind};
use crate::services::search;
use crate::services::settings::Settings;
use crate::services::tray::TrayAction;
use eframe::egui;
use global_hotkey::hotkey::HotKey;
use global_hotkey::{GlobalHotKeyEvent, GlobalHotKeyManager, HotKeyState};
use std::collections::HashMap;
use std::sync::mpsc::Receiver;
use crate::ui::icons::{
    icon_button, paint_pin_icon, paint_pencil_icon, paint_sidebar_icon, paint_trash_icon,
};
use crate::ui::settings_window::{settings_viewport_id, settings_viewport_ui, SettingsUi};
use crate::ui::window::{
    activate_app, cursor_screen_point, frontmost_app, install_vibrancy, popup_origin,
    screen_containing, screen_for_physical_point, screen_infos,
};

/// 弹层视图子模块：单行/底部菜单、预览面板、纹理缓存
mod popup_view;
mod preview_view;
mod textures;

use popup_view::drag_list_height;

// 布局常量（复刻 Maccy 弹层比例，设计文档 §5）
const WINDOW_WIDTH: f32 = 350.0;
/// 右侧预览面板宽度（展开总宽 = 列表区 + 分隔线 + 预览面板）
const PREVIEW_WIDTH: f32 = 300.0;
/// 展开态左右栏间竖分隔线宽度（计入展开窗口总宽，保证列表区宽度展开前后恒定）
const PREVIEW_SEPARATOR_WIDTH: f32 = 6.0;
/// 列表区高度上限（拖动底缘可调的最大值）
const LIST_MAX_HEIGHT: f32 = 760.0;
/// 列表区高度下限（至少 3 行）
const LIST_MIN_HEIGHT: f32 = 78.0;
/// 行内缩略图纹理最大边长（行高 26px，2x Retina 足够清晰；内存优化：按显示尺寸上传）
const THUMB_MAX_DIM: f32 = 96.0;
/// 预览面板大图纹理最大边长（预览宽 300 + 高度余量；纹理与显示尺寸一致，视觉无差异）
const PREVIEW_MAX_DIM: f32 = 400.0;
/// 图片纹理缓存条数上限（每条 ≤ 400²×4 ≈ 0.6MB，封顶 ≈ 40MB 防累积；满则整体清空）
const TEXTURE_CACHE_CAP: usize = 64;
/// 弹层底缘拖拽热区高度（拖动调整列表高度，与 Maccy 一致）
const DRAG_HANDLE_HEIGHT: f32 = 6.0;
/// 列表区搜索块垂直预算：搜索框 + 间距 + 分隔线 + 间距（与绘制侧严格一致）
const SEARCH_BLOCK: f32 = SEARCH_HEIGHT + GAP_Y + SEPARATOR_H + GAP_Y;
/// 列表区底部块垂直预算：间距 + 分隔线 + 间距 + footer 四行 + 间距 + 拖拽条
const FOOTER_BLOCK: f32 =
    GAP_Y + SEPARATOR_H + GAP_Y + FOOTER_HEIGHT + GAP_Y + DRAG_HANDLE_HEIGHT;
/// 预览面板元信息 Grid 固定块高（4 行 × ~18 行高 + 3×3 行距 + 余量，与字体度量解耦）
const PREVIEW_META_GRID_HEIGHT: f32 = 84.0;
/// 元信息沉底总预留：间距 + 分隔线 + 间距 + Grid 固定块
const PREVIEW_META_TAIL: f32 = GAP_Y + SEPARATOR_H + GAP_Y + PREVIEW_META_GRID_HEIGHT;
/// 预览面板编辑态按钮行固定高（按钮在其中垂直居中）
const PREVIEW_EDIT_BTN_ROW: f32 = 24.0;
const ROW_HEIGHT: f32 = 26.0;
const SEARCH_HEIGHT: f32 = 32.0;
const MARGIN: f32 = 8.0;
/// egui 默认垂直 item_spacing.y（style 默认 vec2(8.0, 4.0)），高度预算与绘制共用同一值
const GAP_Y: f32 = 4.0;
/// egui 默认水平 item_spacing.x（style 默认 vec2(8.0, 4.0)），展开宽度预算与绘制共用同一值
const GAP_X: f32 = 8.0;
/// egui 默认分隔线占用高度（SeparatorStyle::spacing 默认 6.0）
const SEPARATOR_H: f32 = 6.0;
/// 底部菜单区高度（4 行×24 + 3×4 行距 = 108，与绘制侧 allocate_exact_size 逐行一致）
const FOOTER_HEIGHT: f32 = 108.0;
const FOOTER_ROW_HEIGHT: f32 = 24.0;
/// 选中行高亮色：macOS 系统强调蓝（与 Maccy 菜单选中一致）
const ACCENT: egui::Color32 = egui::Color32::from_rgb(0x0A, 0x60, 0xFF);
/// 预览面板正文字号（与列表行一致；用户确认保持 13pt）
const PREVIEW_FONT_SIZE: f32 = 13.0;
/// 预览正文行距目标倍率（用户确认 1.5 倍；egui 默认约 1.15 倍，中文观感偏挤）
const PREVIEW_LINE_FACTOR: f32 = 1.5;

/// 弹层应用：持有历史存储与列表视图状态。
/// 弹层应用：持有历史存储与列表视图状态。
pub struct PopupApp {
    store: HistoryStore,
    settings: Settings,
    /// 搜索框内容（输入即过滤）
    query: String,
    /// 全量列表（固定置顶 + 最近在前），来自存储
    items: Vec<ClipboardItem>,
    /// 过滤命中条目在 items 中的下标
    view: Vec<usize>,
    /// 选中项在 view 中的下标；None = 未选中（与 Maccy 一致，呼出时不预选）
    selected: Option<usize>,
    /// 选中项变化后滚动到可见（仅本帧有效）
    follow_selection: bool,
    /// 后台事件接收端（剪贴板轮询 / 热键 / 托盘 → 主循环）
    rx: Receiver<AppEvent>,
    /// 事件发送端（托盘动作转发回主循环用）
    tx: EventSender,
    /// 托盘句柄（首帧创建后保持存活；None = 创建失败或未创建）
    tray: Option<crate::services::tray::Tray>,
    /// 全局热键管理器（保活；None = 注册失败或未注册，可经托盘呼出）
    hotkey_manager: Option<GlobalHotKeyManager>,
    /// 本会话已尝试注册热键（失败不逐帧重试）
    hotkey_attempted: bool,
    /// 设置窗口是否打开（deferred viewport 每帧注册，关闭后不再注册即销毁）
    settings_open: bool,
    /// 设置窗口跨帧共享状态（打开期间持有；关闭时清除）
    settings_state: Option<std::sync::Arc<std::sync::Mutex<SettingsUi>>>,
    /// 图片条目缩略图纹理缓存（key = 条目 id；内容经 hash 去重不可变，可安全缓存）
    thumb_textures: HashMap<i64, egui::TextureHandle>,
    /// 图片条目预览大图纹理缓存（key = 条目 id；与缩略图分开按显示尺寸降采样）
    preview_textures: HashMap<i64, egui::TextureHandle>,
    /// 上一帧弹层是否聚焦（失焦沿检测用，设计文档 §5 失焦自动隐藏）
    was_focused: bool,
    /// 列表高度拖动后待持久化标记（拖动过程不写盘，松手一次保存）
    list_height_dirty: bool,
    /// 预览面板编辑模式（工具按钮「编辑」，仅文本条目）
    editing: bool,
    /// 编辑缓冲区（进入编辑时载入选中文本，保存时写库）
    edit_buffer: String,
    /// 预览面板是否展开（默认收起为单栏列表，与 Maccy 一致；点搜索框右侧图标切换）
    preview_open: bool,
    /// 来源应用图标纹理缓存（key = bundle_id；懒加载，首次显示时采集）
    app_icons: HashMap<String, egui::TextureHandle>,
    /// 毛玻璃材质是否已安装（首帧一次；非 macOS 或安装失败时为 false，用普通半透明底色）
    vibrancy_installed: bool,
    /// 弹层当前是否显示（App 层自维护，用于隐藏期间的低频事件自驱）
    popup_visible: bool,
    /// 启动期已发过一次立即重绘（用于抵消 eframe 首帧强制显示窗口，只发一次）
    startup_hide_echoed: bool,
    /// 已发出但 egui 尚未感知的窗口目标尺寸（resize 命令滞后保护，防来回切换闪动）
    pending_viewport_size: Option<egui::Vec2>,
    /// 最近悬停的列表行（items 下标，预览面板跟随显示；移出列表保持不变）：
    /// 预览面板先于列表绘制，读到的是上一帧值；列表重建时由 apply_filter 统一失效
    hover_preview: Option<usize>,
    /// 展开按钮上一帧是否被按住（press 边沿检测：按下即触发，不等 release）
    sidebar_btn_down: bool,
}

impl PopupApp {
    pub fn new(
        store: HistoryStore,
        settings: Settings,
        rx: Receiver<AppEvent>,
        tx: EventSender,
    ) -> Self {
        let mut app = Self {
            store,
            settings,
            query: String::new(),
            items: Vec::new(),
            view: Vec::new(),
            selected: None,
            follow_selection: false,
            rx,
            tx,
            tray: None,
            hotkey_manager: None,
            hotkey_attempted: false,
            settings_open: false,
            settings_state: None,
            thumb_textures: HashMap::new(),
            preview_textures: HashMap::new(),
            was_focused: false,
            list_height_dirty: false,
            editing: false,
            edit_buffer: String::new(),
            preview_open: false,
            app_icons: HashMap::new(),
            vibrancy_installed: false,
            popup_visible: false,
            startup_hide_echoed: false,
            pending_viewport_size: None,
            hover_preview: None,
            sidebar_btn_down: false,
        };
        app.reload();
        app
    }

    /// 处理后台事件：剪贴板入库、托盘动作、热键呼出、设置变更。
    /// 在 `ui`（窗口可见）与 `logic`（窗口隐藏）两处都会被调用。
    fn drain_events(&mut self, ctx: &egui::Context) {
        let mut changed = false;
        let mut quit = false;
        while let Ok(event) = self.rx.try_recv() {
            match event {
                AppEvent::ClipboardChanged(kind) => {
                    // 事件在主循环（主线程）处理，可安全采集前台应用作为来源
                    let source = frontmost_app();
                    if self.store.record_with_source(&kind, source.as_ref()).is_ok() {
                        let _ = self.store.trim(self.settings.history_limit);
                        changed = true;
                    }
                }
                AppEvent::ShowPopupAt { x, y } => self.show_tray_popup(ctx, x, y),
                AppEvent::TrayAction(TrayAction::ShowPopup) => self.show_popup(ctx, true),
                AppEvent::TrayAction(TrayAction::OpenSettings) => self.settings_open = true,
                AppEvent::TrayAction(TrayAction::ClearUnpinned) => self.clear_unpinned(),
                AppEvent::TrayAction(TrayAction::Quit) => quit = true,
                AppEvent::SettingsChanged(new_settings) => {
                    // 热键变化 → 重新注册；语言变化 → 重建托盘（文案切换）；
                    // 上限变化 → reload 重新裁剪列表
                    let hotkey_changed = new_settings.hotkey != self.settings.hotkey;
                    let lang_changed = new_settings.language != self.settings.language;
                    self.settings = new_settings;
                    if hotkey_changed {
                        let hk = self.settings.hotkey.clone();
                        self.register_hotkey(&hk);
                    }
                    if lang_changed {
                        self.tray = None;
                    }
                    self.reload();
                }
                AppEvent::SettingsClosed => {
                    self.settings_open = false;
                    self.settings_state = None;
                }
            }
        }
        // 全局热键轮询（设计文档 §6）：按下时呼出弹层
        while let Ok(event) = GlobalHotKeyEvent::receiver().try_recv() {
            if event.state == HotKeyState::Pressed {
                self.show_popup(ctx, false);
            }
        }
        if changed {
            self.reload();
        }
        if quit {
            ctx.send_viewport_cmd(egui::ViewportCommand::Close);
        }
    }

    /// 呼出弹层：显式设定尺寸 → 锚定位置 → 显示 → 激活应用并聚焦。
    /// from_tray=true（托盘菜单呼出）时锚定当前光标；false（全局热键）时锚定光标右下。
    /// 托盘图标点击走 `show_tray_popup`，直接使用图标矩形而非光标。
    pub fn show_popup(&mut self, ctx: &egui::Context, from_tray: bool) {
        let origin = self.popup_anchor(from_tray);
        self.show_popup_with_origin(ctx, origin);
    }

    /// 托盘图标呼出：事件坐标是物理像素（按图标所在屏缩放比编码），
    /// 先定位图标所在屏，再以该屏 scale 换算逻辑点、以该屏 bounds clamp——
    /// 跨屏或两屏缩放比不同都不会错位。
    fn show_tray_popup(&mut self, ctx: &egui::Context, x: f64, y: f64) {
        let pt = egui::pos2(x as f32, y as f32);
        let screens = screen_infos();
        let info = screens
            .as_deref()
            .and_then(|s| screen_for_physical_point(s, pt).or_else(|| s.first()))
            .copied();
        let origin = info.map(|info| {
            let anchor = egui::pos2(pt.x / info.scale, pt.y / info.scale);
            popup_origin(
                anchor,
                egui::vec2(self.window_width(), self.window_height()),
                info.rect,
                true,
            )
        });
        self.show_popup_with_origin(ctx, origin);
    }

    fn show_popup_with_origin(&mut self, ctx: &egui::Context, origin: Option<egui::Pos2>) {
        self.set_query("");
        self.popup_visible = true;
        // 呼出即设定正确尺寸，不依赖后续帧的尺寸同步（避免残留空列表时的小高度）
        ctx.send_viewport_cmd(egui::ViewportCommand::InnerSize(egui::vec2(
            self.window_width(),
            self.window_height(),
        )));
        if let Some(origin) = origin {
            ctx.send_viewport_cmd(egui::ViewportCommand::OuterPosition(origin));
        }
        ctx.send_viewport_cmd(egui::ViewportCommand::Visible(true));
        ctx.send_viewport_cmd(egui::ViewportCommand::Focus);
        activate_app();
    }

    /// 隐藏弹层（回纯后台状态）：统一出口，同步 App 层可见性标记。
    /// 展开态下同步收回预览面板并复位编辑态（需求 2：点击面板外关闭时自动收回，
    /// 下次呼出恢复单栏列表），预置收起后的窗口尺寸避免呼出帧尺寸跳变。
    fn hide_popup(&mut self, ctx: &egui::Context) {
        self.popup_visible = false;
        if self.preview_open {
            self.preview_open = false;
            self.editing = false;
            let size = egui::vec2(WINDOW_WIDTH, self.window_height());
            self.pending_viewport_size = Some(size);
            ctx.send_viewport_cmd(egui::ViewportCommand::InnerSize(size));
        }
        ctx.send_viewport_cmd(egui::ViewportCommand::Visible(false));
    }

    /// 计算弹层呼出位置：按呼出来源锚定、clamp 在光标所在屏；无屏幕信息返回 None。
    fn popup_anchor(&self, from_tray: bool) -> Option<egui::Pos2> {
        let cursor = cursor_screen_point()?;
        let window = egui::vec2(self.window_width(), self.window_height());
        let screens = screen_infos()?;
        let screen = screen_containing(&screens, cursor)?.rect;
        Some(popup_origin(cursor, window, screen, from_tray))
    }

    /// 弹层总宽 = 列表区（收起）或 列表区 + 分隔线 + 预览面板（展开）；
    /// 分隔线与左右栏间两处 item_spacing.x 计入总宽（horizontal 自动插入间距），
    /// 保证列表区宽度展开前后恒定、右缘不被窗口裁切（原面板大小不变）。
    fn window_width(&self) -> f32 {
        if self.preview_open {
            WINDOW_WIDTH + PREVIEW_SEPARATOR_WIDTH + PREVIEW_WIDTH + 2.0 * GAP_X
        } else {
            WINDOW_WIDTH
        }
    }

    /// 列表区宽度（可测，绘制侧与测试共用同一公式）：expanded 按实际窗口宽度判定
    /// （切换当帧窗口物理宽度未变，按实际宽度画避免挤压变形）。
    /// 展开时让出 分隔线 + 预览面板 + horizontal 自动插入的两处 item_spacing.x，
    /// 列表区宽度展开前后恒定、右缘不被窗口裁切。available 为内容区宽（窗口宽−边距）。
    fn list_width(&self, available: f32, expanded: bool) -> f32 {
        if expanded {
            available - PREVIEW_SEPARATOR_WIDTH - PREVIEW_WIDTH - 2.0 * GAP_X
        } else {
            available
        }
    }

    /// 切换预览面板展开/收起（搜索框右侧分栏图标按钮）。
    /// 右上角锚定：记录当前窗口右缘与顶缘，改尺寸后把左上角设到 (右缘-新宽, 顶缘)
    /// ——原面板（列表区）位置大小都不动，扩展部分（预览面板）向左扩展出现；
    /// 同帧命令 FIFO 先 InnerSize 再 OuterPosition。
    pub fn toggle_preview(&mut self, ctx: &egui::Context) {
        let anchor = ctx
            .input(|i| i.viewport().outer_rect.map(|r| (r.min.y, r.max.x)));
        self.preview_open = !self.preview_open;
        // 立即设定新尺寸，不依赖下帧 sync_window_size（避免切换瞬间旧宽度闪现）；
        // 同时记录目标尺寸：macOS 上 Resized 事件与重绘顺序不保证，egui 感知到
        // 新尺寸前 sync_window_size 不回发旧尺寸，否则新旧宽度来回切换造成闪动
        let w = self.window_width();
        let size = egui::vec2(w, self.window_height());
        self.pending_viewport_size = Some(size);
        ctx.send_viewport_cmd(egui::ViewportCommand::InnerSize(size));
        // 主动请求重绘：等待 Resized 事件触发可能隔一拍，主动请求缩短展开延迟
        ctx.request_repaint();
        if let Some((top, right)) = anchor {
            ctx.send_viewport_cmd(egui::ViewportCommand::OuterPosition(egui::pos2(
                right - w,
                top,
            )));
        }
    }

    /// 来源应用图标纹理（懒加载：首次显示时经 app_icons 采集 NSImage→RGBA 并按
    /// bundle_id 缓存）。采集失败（应用已卸载/非主线程）返回 None，调用方回退类型图标。
    fn source_icon_for(
        &mut self,
        bundle_id: &str,
        ctx: &egui::Context,
    ) -> Option<egui::TextureHandle> {
        if let Some(tex) = self.app_icons.get(bundle_id) {
            return Some(tex.clone());
        }
        let (w, h, rgba) = crate::services::app_icons::icon_rgba(bundle_id, 32)?;
        let image = egui::ColorImage::from_rgba_unmultiplied([w, h], &rgba);
        let tex = ctx.load_texture(
            format!("app-icon-{bundle_id}"),
            image,
            egui::TextureOptions::LINEAR,
        );
        self.app_icons.insert(bundle_id.to_string(), tex.clone());
        Some(tex)
    }

    /// 当前弹层逻辑高度 = 边距 + 搜索块 + 列表区 + 底部块（分隔线+菜单+拖拽条）。
    /// 列表区 = 行数与用户拖动设定高度（settings.list_height）取小；
    /// 空列表保留一行占位高度（不再收缩到只有搜索框）。
    fn window_height(&self) -> f32 {
        let rows = self.view.len().max(1) as f32;
        let cap = self.settings.list_height.clamp(LIST_MIN_HEIGHT, LIST_MAX_HEIGHT);
        let list = (rows * ROW_HEIGHT).min(cap);
        MARGIN * 2.0 + SEARCH_BLOCK + list + FOOTER_BLOCK
    }

    /// Enter / ⌥Enter（与 Maccy 一致）：复制选中项并隐藏弹层；
    /// ⌥Enter 再模拟粘贴回原应用（受 paste_on_select 开关控制，
    /// 模拟失败自动降级为仅复制，设计文档 §7）。
    fn enter_select(&mut self, ctx: &egui::Context, paste: bool) {
        let Some(item) = self.selected_item().cloned() else { return };
        let copied = match &item.kind {
            ItemKind::Text { text } => crate::services::paste::copy_text(text),
            // 图片列表态不含 BLOB：按需读库，复制保持原分辨率
            ItemKind::Image { .. } => self.copy_image_by_id(item.id),
            // 文件类条目：复制文件路径文本到剪贴板（便于在其他应用粘贴路径）
            ItemKind::File { path, .. } => crate::services::paste::copy_text(path),
        };
        if let Err(e) = copied {
            eprintln!("{e}");
        }
        if paste && self.settings.paste_on_select {
            // 先隐藏弹层让焦点回到原应用，稍候再模拟按键
            // （sleep 为一次性操作的简单实现；精确时序在票 9 呼出定位时复核）
            self.hide_popup(ctx);
            std::thread::sleep(std::time::Duration::from_millis(80));
            if let Err(e) = crate::services::paste::simulate_paste() {
                eprintln!("粘贴降级为仅复制: {e}");
            }
        } else {
            self.hide_popup(ctx);
        }
    }

    /// 复制图片条目：按需从库读取原图数据（列表态不含 BLOB），复制结果保持原分辨率。
    fn copy_image_by_id(&self, id: i64) -> Result<(), String> {
        match self.store.by_id(id).map_err(|e| e.to_string())? {
            Some(item) => match item.kind {
                ItemKind::Image { rgba, width, height } => {
                    // by_id 走全列查询恒有数据；None 防御兜底空数据（len 校验会拒绝）
                    match rgba {
                        Some(data) => crate::services::paste::copy_image(&data, width, height),
                        None => Err("图片数据缺失".into()),
                    }
                }
                ItemKind::Text { text } => crate::services::paste::copy_text(&text),
                ItemKind::File { path, .. } => crate::services::paste::copy_text(&path),
            },
            None => Err(format!("图片条目 {id} 已不存在")),
        }
    }

    /// 失焦自动隐藏（设计文档 §5）：在「聚焦 → 失焦」沿上隐藏一次。
    /// 隐藏后 input 保持最后可见帧数据（focused=false），沿检测保证不再重复发命令。
    fn hide_if_unfocused(&mut self, ctx: &egui::Context) {
        let focused = ctx.input(|i| i.viewport().focused);
        let (hide, now_focused) = focus_edge_should_hide(self.was_focused, focused);
        if hide {
            self.hide_popup(ctx);
        }
        self.was_focused = now_focused;
    }

    /// 首帧创建托盘（macOS 要求事件循环运行后创建，设计文档 §3）；语言变化后重建。
    fn ensure_tray(&mut self, ctx: &egui::Context) {
        if self.tray.is_some() {
            return;
        }
        let lang = crate::i18n::resolve(self.settings.language);
        match crate::services::tray::Tray::new(self.tx.clone(), ctx.clone(), lang) {
            Ok(tray) => self.tray = Some(tray),
            Err(e) => eprintln!("托盘创建失败: {e}"),
        }
    }

    /// 注册全局呼出热键（如 "shift+cmd+c"）；失败仅告警（应用仍可经托盘呼出）。
    /// macOS 要求主线程创建——仅在 logic/ui 调用栈内执行。
    fn register_hotkey(&mut self, hotkey: &str) {
        // 先 drop 旧 manager（注销旧热键），再注册新的
        self.hotkey_manager = None;
        self.hotkey_attempted = true;
        let hk = match hotkey.parse::<HotKey>() {
            Ok(hk) => hk,
            Err(e) => {
                eprintln!("热键解析失败 '{hotkey}': {e}");
                return;
            }
        };
        let manager = match GlobalHotKeyManager::new() {
            Ok(m) => m,
            Err(e) => {
                eprintln!("热键管理器创建失败: {e}");
                return;
            }
        };
        if let Err(e) = manager.register(hk) {
            eprintln!("热键注册失败 '{hotkey}': {e}");
            return;
        }
        self.hotkey_manager = Some(manager);
    }

    /// 首帧注册全局热键（与 ensure_tray 同模式；失败不重试）。
    fn ensure_hotkey(&mut self) {
        if !self.hotkey_attempted {
            let hk = self.settings.hotkey.clone();
            self.register_hotkey(&hk);
        }
    }

    /// 设置窗口（deferred viewport）：独立于弹层渲染，即使弹层隐藏也可交互。
    /// 状态（`settings_state`）在打开期间跨帧持久；每项变更立即保存并回发 SettingsChanged。
    fn draw_settings(&mut self, ctx: &egui::Context) {
        // 打开时初始化共享状态（recording 等交互态跨帧保持）
        let state = self
            .settings_state
            .get_or_insert_with(|| {
                std::sync::Arc::new(std::sync::Mutex::new(SettingsUi {
                    settings: self.settings.clone(),
                    recording: false,
                    lang: crate::i18n::resolve(self.settings.language),
                    tx: self.tx.clone(),
                }))
            })
            .clone();
        // 窗口标题按当前语言（先取值再构造 builder，避免锁的临时借用跨越 move 闭包）
        let title_lang = state.lock().unwrap().lang;
        let title = crate::i18n::t(title_lang, crate::i18n::Key::SettingsTitle).to_string();
        ctx.show_viewport_deferred(
            settings_viewport_id(),
            egui::ViewportBuilder::default()
                .with_title(title)
                .with_inner_size([380.0, 220.0])
                // clear_color 全局透明（见 PopupApp::clear_color）：设置窗口也需透明
                // GL surface，否则不透明窗口取 RGB(0,0,0) 渲染黑底（底色自画于
                // settings_viewport_ui）
                .with_transparent(true),
            move |ui, _class| settings_viewport_ui(ui, &state),
        );
    }

    /// 从存储重载列表，按 id 保持选中项（固定/取消固定后条目会移动）。
    /// 注意：必须在替换 items 之前先取选中 id，否则下标映射错位。
    pub fn reload(&mut self) {
        let selected_id = self.selected_item().map(|i| i.id);
        self.items = self
            .store
            .list(self.settings.history_limit)
            .unwrap_or_default();
        self.apply_filter(selected_id);
    }

    /// 重新过滤；按 `selected_id` 恢复选中，找不到则取消选中。
    fn apply_filter(&mut self, selected_id: Option<i64>) {
        self.view = (0..self.items.len())
            .filter(|&i| search::matches(self.items[i].searchable_text(), &self.query))
            .collect();
        self.selected = selected_id
            .and_then(|id| self.view.iter().position(|&vi| self.items[vi].id == id));
        // view 重建后旧悬停下标与列表的对应关系失效，统一失效（防错行/越界）
        self.hover_preview = None;
    }

    pub fn set_query(&mut self, query: &str) {
        self.query = query.into();
        let selected_id = self.selected_item().map(|i| i.id);
        self.apply_filter(selected_id);
    }

    /// 当前选中条目。
    pub fn selected_item(&self) -> Option<&ClipboardItem> {
        let i = self.selected?;
        self.view.get(i).map(|&vi| &self.items[vi])
    }

    /// ↓：从无选中到第一项，到底停住。
    pub fn move_down(&mut self) {
        if self.view.is_empty() {
            return;
        }
        self.selected = Some(match self.selected {
            Some(s) => (s + 1).min(self.view.len() - 1),
            None => 0,
        });
        self.follow_selection = true;
    }

    /// ↑：从无选中到第一项，到顶停住。
    pub fn move_up(&mut self) {
        if self.view.is_empty() {
            return;
        }
        self.selected = Some(self.selected.map_or(0, |s| s.saturating_sub(1)));
        self.follow_selection = true;
    }

    /// ⌘n 直选第 n 项（1 起），超出范围忽略。
    pub fn select_nth(&mut self, n: usize) {
        if n >= 1 && n <= self.view.len() {
            self.selected = Some(n - 1);
            self.follow_selection = true;
        }
    }

    /// ⌥Delete：删除选中项，选中位置由后继条目补位。
    pub fn delete_selected(&mut self) {
        let Some(pos) = self.selected else { return };
        let Some(item) = self.selected_item().cloned() else { return };
        let _ = self.store.delete(item.id);
        self.selected = None;
        self.items = self
            .store
            .list(self.settings.history_limit)
            .unwrap_or_default();
        self.apply_filter(None);
        self.selected = (!self.view.is_empty()).then(|| pos.min(self.view.len() - 1));
    }

    /// ⌥P：固定 / 取消固定选中项，选中跟随该条目。
    pub fn toggle_pin_selected(&mut self) {
        let Some(item) = self.selected_item().cloned() else { return };
        let _ = self.store.set_pinned(item.id, !item.pinned);
        self.reload();
    }

    /// 进入编辑模式（预览面板工具按钮，仅文本条目）：取选中项全文进缓冲区。
    pub fn begin_edit(&mut self) {
        let Some(item) = self.selected_item().cloned() else { return };
        if let ItemKind::Text { text } = &item.kind {
            self.edit_buffer = text.clone();
            self.editing = true;
        }
    }

    /// 提交编辑：写库并刷新列表。编辑为已有内容时合并到已有条目并选中它。
    pub fn commit_edit(&mut self) {
        let Some(item) = self.selected_item().cloned() else { return };
        let merged = self
            .store
            .update_text(item.id, &self.edit_buffer)
            .ok()
            .flatten();
        self.cancel_edit();
        self.reload();
        if let Some(target) = merged {
            // 合并：原条目被删除，选中已有条目
            if let Some(pos) = self.items.iter().position(|i| i.id == target) {
                self.selected = Some(pos);
            }
        }
    }

    /// 取消编辑：丢弃缓冲区。
    pub fn cancel_edit(&mut self) {
        self.editing = false;
        self.edit_buffer.clear();
    }

    /// ⌥⌘Delete：清空未固定项（固定项保留），取消选中。
    pub fn clear_unpinned(&mut self) {
        let _ = self.store.clear(false);
        self.reload();
        self.selected = None;
    }

    /// 处理弹层快捷键；返回是否有快捷键命中（用于还原文本框误吞的字符，如 ⌥P → "π"）。
    /// 直接遍历原始事件队列，不受 TextEdit 消费影响。
    fn handle_shortcuts(&mut self, ui: &egui::Ui) -> bool {
        let mut fired = false;
        let mut hide = false;
        let editing = self.editing;
        ui.input(|i| {
            for event in &i.events {
                if let egui::Event::Key { key, pressed: true, repeat: false, modifiers, .. } = event
                {
                    let key = *key;
                    let m = *modifiers;
                    // 编辑模式：Enter/↑↓ 等让位给编辑框（换行与移动光标），仅 Esc 取消编辑
                    if editing {
                        if key == egui::Key::Escape {
                            self.cancel_edit();
                            fired = true;
                        }
                        continue;
                    }
                    match key {
                        egui::Key::Enter if m.alt => self.enter_select(ui.ctx(), true),
                        egui::Key::Enter => self.enter_select(ui.ctx(), false),
                        egui::Key::ArrowDown if !m.alt && !m.command && !m.ctrl => self.move_down(),
                        egui::Key::ArrowUp if !m.alt && !m.command && !m.ctrl => self.move_up(),
                        egui::Key::Escape => hide = true,
                        egui::Key::Delete if m.alt && m.command => {
                            self.clear_unpinned();
                            fired = true;
                        }
                        egui::Key::Delete if m.alt => {
                            self.delete_selected();
                            fired = true;
                        }
                        egui::Key::P if m.alt => {
                            self.toggle_pin_selected();
                            fired = true;
                        }
                        // ⌘,（与 Maccy 一致）：打开设置窗口
                        egui::Key::Comma if m.command || m.ctrl => self.settings_open = true,
                        k if m.command || m.ctrl => {
                            if let Some(n) = digit_of(k) {
                                self.select_nth(n);
                                fired = true;
                            }
                        }
                        _ => {}
                    }
                }
            }
        });
        if hide {
            // 隐藏弹层（设计文档 §5）；失焦自动隐藏在票 9
            self.hide_popup(ui.ctx());
        }
        fired
    }

}

/// ⌘1..9 直选对应的数字键。
fn digit_of(key: egui::Key) -> Option<usize> {
    match key {
        egui::Key::Num1 => Some(1),
        egui::Key::Num2 => Some(2),
        egui::Key::Num3 => Some(3),
        egui::Key::Num4 => Some(4),
        egui::Key::Num5 => Some(5),
        egui::Key::Num6 => Some(6),
        egui::Key::Num7 => Some(7),
        egui::Key::Num8 => Some(8),
        egui::Key::Num9 => Some(9),
        _ => None,
    }
}

/// 失焦沿检测：上一帧聚焦且本帧失焦时应隐藏。
/// focused 为 None（窗口尚未报告状态，如启动早期）视为未聚焦，
/// 配合初始 was_focused=false 保证「启动即隐藏」不会发生。
fn focus_edge_should_hide(was_focused: bool, focused: Option<bool>) -> (bool, bool) {
    let focused = focused.unwrap_or(false);
    (was_focused && !focused, focused)
}

impl eframe::App for PopupApp {
    /// GL 清屏色（需求 3：毛玻璃透明度）：安装系统材质后必须全透明——
    /// eframe 默认返回约 70% 不透明的深色，每帧清屏层叠在 NSVisualEffectView
    /// 上方会把系统毛玻璃明显淡化（与 macOS 原生毛玻璃差异大的根因）；
    /// 未安装时保留默认值兜底（非 macOS / 安装失败路径，底色由面板 Frame fill 提供）。
    /// 注意：该值对弹层与设置窗口全局生效，设置窗口需自画不透明底色。
    fn clear_color(&self, _visuals: &egui::Visuals) -> [f32; 4] {
        if self.vibrancy_installed {
            [0.0, 0.0, 0.0, 0.0]
        } else {
            // eframe 0.38 默认值（epi.rs App::clear_color 默认实现）
            egui::Color32::from_rgba_unmultiplied(8, 8, 8, 180).to_normalized_gamma_f32()
        }
    }

    /// 窗口隐藏时仍被调用（eframe 0.38 logic/ui 双方法模型）：创建托盘并处理后台事件
    /// （热键呼出在窗口隐藏时靠此入口生效）。
    fn logic(&mut self, ctx: &egui::Context, _frame: &mut eframe::Frame) {
        self.ensure_hotkey();
        self.ensure_tray(ctx);
        self.drain_events(ctx);
        self.hide_if_unfocused(ctx);
        // 设置窗口打开期间弹层可能已失焦隐藏（eframe 隐藏时不跑 egui pass）：
        // 持续请求绘制让 ui() 保持被调用，deferred 设置窗口才不会停止渲染
        if self.settings_open {
            ctx.send_viewport_cmd(egui::ViewportCommand::RequestPaintWhileHidden);
        }
        // eframe 0.38 glow 后端首帧渲染后会无条件 set_visible(true)（白闪修复 PR #3631，
        // 覆盖 ViewportBuilder::with_visible(false)）：每帧藏回弹层，实现"仅托盘/热键
        // 呼出才显示"；启动首帧后立即请求重绘一次，把强制显示的闪现压缩到一帧内
        if !self.popup_visible {
            ctx.send_viewport_cmd(egui::ViewportCommand::Visible(false));
            if !self.startup_hide_echoed {
                self.startup_hide_echoed = true;
                ctx.request_repaint();
            } else {
                // 纯后台状态（弹层隐藏）下事件循环会完全空闲：热键/托盘/单实例事件
                // 都只在本方法轮询，必须低频自驱保持轮询，否则隐藏后无法再次呼出
                ctx.request_repaint_after(std::time::Duration::from_millis(150));
            }
        }
    }

    fn ui(&mut self, ui: &mut egui::Ui, frame: &mut eframe::Frame) {
        // 选中行高亮使用系统强调蓝（与 Maccy 菜单选中一致）
        let visuals = ui.visuals_mut();
        visuals.selection.bg_fill = ACCENT;
        visuals.selection.stroke = egui::Stroke::new(1.0, ACCENT);
        // 0) 注册热键（首帧一次）、创建托盘（首帧一次）并处理后台事件
        self.ensure_hotkey();
        self.ensure_tray(ui.ctx());
        self.drain_events(ui.ctx());
        // 0) 首帧安装毛玻璃材质（原生 NSVisualEffectView；一次成功后不再重复）
        if !self.vibrancy_installed {
            self.vibrancy_installed = install_vibrancy(frame);
        }
        // 0.5) 设置窗口（deferred viewport，独立于弹层显示状态持续渲染）
        if self.settings_open {
            self.draw_settings(ui.ctx());
        }

        // 1) 先处理快捷键（原始事件队列，与文本框互不干扰）
        let query_snapshot = self.query.clone();
        let shortcut_fired = self.handle_shortcuts(ui);

        // 2) 窗口高度随列表行数自适应
        self.sync_window_size(ui.ctx());

        // 3) 圆角面板（无边框窗口）。毛玻璃安装成功时不叠底色，纯系统材质透出
        // （Menu 材质自带暗色注入，再叠 fill 会黑成不透明面板）；否则维持原半透明底色
        let bg = ui.visuals().extreme_bg_color;
        let bg_alpha = if self.vibrancy_installed { 0 } else { 220 };
        let bg = egui::Color32::from_rgba_unmultiplied(bg.r(), bg.g(), bg.b(), bg_alpha);
        egui::CentralPanel::default()
            .frame(
                egui::Frame::default()
                    .fill(bg)
                    .corner_radius(10)
                    .inner_margin(MARGIN),
            )
            .show(ui, |ui| {
                // 左右分栏（展开形态）：预览面板在左（扩展部分，随窗口右上角锚定向左
                // 扩展出现）、列表区在右（原面板，位置大小恒定不动）。
                // 注意：egui horizontal 内 ui.available_height() 实测被 cross 轴收缩
                // 为上一兄弟元素内容高（≈64），必须在外层取好再传入
                let body_h = ui.available_height();
                let lang = crate::i18n::resolve(self.settings.language);
                let hint = crate::i18n::t(lang, crate::i18n::Key::SearchHint);
                // 布局跟随实际窗口宽度而非 preview_open 状态：切换当帧窗口尺寸尚未
                // 变化，按状态布局会把列表区挤压变形（闪动中"边距变化"的成分）；
                // 按实际宽度画则布局恒匹配窗口，resize 生效后下一帧自然切换
                let expanded = ui
                    .ctx()
                    .input(|i| i.raw.screen_rect.unwrap_or(egui::Rect::ZERO).width())
                    > WINDOW_WIDTH + PREVIEW_SEPARATOR_WIDTH;
                ui.horizontal(|ui| {
                    // 展开时右侧列表区让出 分隔线+预览面板+两处 item_spacing.x，
                    // 自身宽度与位置不变（窗口同步加宽、右缘锚定）；公式在 list_width
                    // 与测试共用，保证列表区宽度展开前后恒定、右缘不被窗口裁切
                    let list_w = self.list_width(ui.available_width(), expanded);
                    if expanded {
                        // 左：预览面板（工具按钮 + 标题 + 元信息 + 内容预览）。
                        // vertical 必须显式：horizontal 的子 ui 默认 left_to_right(Center)，
                        // 直接绘制会横排且垂直居中（工具按钮跑到面板中部）
                        ui.allocate_ui(egui::vec2(PREVIEW_WIDTH, body_h), |ui| {
                            ui.vertical(|ui| self.draw_preview_panel(ui, lang));
                        });
                        // 左右栏间竖分隔线（egui Separator 仅横线，自绘竖线）
                        let (rect, _) = ui.allocate_exact_size(
                            egui::vec2(PREVIEW_SEPARATOR_WIDTH, body_h),
                            egui::Sense::hover(),
                        );
                        ui.painter().line_segment(
                            [
                                egui::pos2(rect.center().x, rect.top()),
                                egui::pos2(rect.center().x, rect.bottom()),
                            ],
                            egui::Stroke::new(
                                1.0,
                                ui.visuals().widgets.noninteractive.bg_stroke.color,
                            ),
                        );
                    }
                    // 右：搜索框 + 历史列表 + 底部菜单（footer 沉底）
                    ui.allocate_ui(egui::vec2(list_w, body_h), |ui| {
                        ui.vertical(|ui| {
                            // 悬停行不每帧重置（需求 2：鼠标经过行间空隙或移出列表时，
                            // 预览面板保持最后一个悬停项，不回落选中项也不置空，消除闪动）。
                            // 悬停行由下方列表行按当前鼠标位置覆盖；预览面板先绘制，
                            // 读到的是上一帧值
                            // 列表块顶部 y（用于实测搜索区占用，见下方 head_used）
                            let list_top = ui.min_rect().top();
                            // 搜索区（复刻 Maccy）：灰底圆角搜索框 + 框外右侧展开图标
                            //（需求 4：展开图标在输入框外面，不进灰底框）。
                            // 框内内容行高固定为 SEARCH_HEIGHT − 上下内边距 8，
                            // 框总高恒等于 SEARCH_HEIGHT（与窗口高度预算严格一致）
                            ui.horizontal(|ui| {
                                // 框宽 = 整行宽 − 展开图标 16 − 间距 8
                                let frame_w = ui.available_width() - 24.0;
                                ui.allocate_ui(egui::vec2(frame_w, SEARCH_HEIGHT), |ui| {
                                    egui::Frame::default()
                                        .fill(ui.visuals().faint_bg_color)
                                        .corner_radius(6.0)
                                        .inner_margin(egui::Margin::symmetric(6, 4))
                                        .show(ui, |ui| {
                                            ui.allocate_ui(
                                                egui::vec2(
                                                    ui.available_width(),
                                                    SEARCH_HEIGHT - 8.0,
                                                ),
                                                |ui| {
                                                    // 一行布局：放大镜 + 输入框
                                                    ui.horizontal(|ui| {
                                                        // 放大镜图标：自绘（圆 + 手柄），避免 emoji 字体依赖
                                                        let (rect, _) = ui.allocate_exact_size(
                                                            egui::vec2(12.0, 14.0),
                                                            egui::Sense::hover(),
                                                        );
                                                        let icon_color =
                                                            ui.visuals().weak_text_color();
                                                        let c = rect.left_top()
                                                            + egui::vec2(5.0, 5.5);
                                                        let stroke =
                                                            egui::Stroke::new(1.2, icon_color);
                                                        ui.painter()
                                                            .circle_stroke(c, 3.5, stroke);
                                                        ui.painter().line_segment(
                                                            [
                                                                c + egui::vec2(2.7, 2.7),
                                                                c + egui::vec2(5.6, 5.6),
                                                            ],
                                                            stroke,
                                                        );
                                                        // 搜索框：呼出即聚焦，输入即过滤；
                                                        // 宽度填满放大镜之后剩余空间（留 8 余量防溢出）
                                                        let resp = ui.add(
                                                            egui::TextEdit::singleline(
                                                                &mut self.query,
                                                            )
                                                            .hint_text(hint)
                                                            .desired_width(
                                                                ui.available_width() - 8.0,
                                                            )
                                                            .frame(egui::Frame::NONE),
                                                        );
                                                        if ui.memory(|m| {
                                                            m.focused().is_none()
                                                        }) {
                                                            resp.request_focus();
                                                        }
                                                        if resp.changed() {
                                                            let q = self.query.clone();
                                                            self.set_query(&q);
                                                        }
                                                    });
                                                },
                                            );
                                        });
                                });
                                // 预览面板切换按钮（复刻 Maccy 搜索框右侧分栏图标）：
                                // 置于灰底输入框外面；Sense::click 不夺键盘焦点，搜索框保持聚焦
                                let (brect, bresp) = ui.allocate_exact_size(
                                    egui::vec2(16.0, 16.0),
                                    egui::Sense::click(),
                                );
                                let icon_color = if self.preview_open {
                                    ui.visuals().text_color()
                                } else {
                                    ui.visuals().weak_text_color()
                                };
                                if bresp.hovered() {
                                    ui.painter().rect_filled(
                                        brect,
                                        3.0,
                                        ui.visuals().widgets.hovered.bg_fill,
                                    );
                                }
                                paint_sidebar_icon(&ui.painter_at(brect), brect, icon_color);
                                // 按下即触发（press 边沿检测）：clicked 要等 pointer
                                // release，白等人工按住时长导致体感迟钝（需求 1）
                                let down = bresp.is_pointer_button_down_on();
                                if down && !self.sidebar_btn_down {
                                    self.toggle_preview(ui.ctx());
                                }
                                self.sidebar_btn_down = down;
                            });
                            ui.separator();
                            if self.view.is_empty() {
                                let lang = crate::i18n::resolve(self.settings.language);
                                ui.add_space(4.0);
                                ui.label(
                                    egui::RichText::new(crate::i18n::t(
                                        lang,
                                        crate::i18n::Key::EmptyHistory,
                                    ))
                                    .weak(),
                                );
                            }
                            // 视口高度 = 块高 − 搜索区实测占用(head) − 底部块预算(tail)：
                            // head 运行时量测不受字体度量影响，footer 四行与拖拽条恒可见
                            let head_used = ui.cursor().top() - list_top;
                            egui::ScrollArea::vertical()
                                .auto_shrink([false, true])
                                .max_height((body_h - head_used - FOOTER_BLOCK).max(0.0))
                                .show(ui, |ui| {
                                    let positions: Vec<(usize, usize)> =
                                        self.view.iter().copied().enumerate().collect();
                                    let mut prev_pinned = false;
                                    for (pos, vi) in positions {
                                        if prev_pinned && !self.items[vi].pinned {
                                            ui.separator();
                                        }
                                        prev_pinned = self.items[vi].pinned;
                                        self.draw_row(ui, pos, vi);
                                    }
                                });
                            // 底部菜单区（与 Maccy 一致）：清除 / 偏好设置 / 关于 / 退出
                            ui.separator();
                            if self.draw_footer(ui) {
                                ui.ctx().send_viewport_cmd(egui::ViewportCommand::Close);
                            }
                            // 底缘拖拽条：拖动调整列表区高度（Maccy 行为），
                            // 拖动实时生效（窗口尺寸经 sync_window_size 跟随），松手持久化
                            let (drect, dresp) = ui.allocate_exact_size(
                                egui::vec2(ui.available_width(), DRAG_HANDLE_HEIGHT),
                                egui::Sense::drag(),
                            );
                            // on_hover_cursor 消费 self，须接回返回值才能继续判断 dragged
                            let dresp =
                                dresp.on_hover_cursor(egui::CursorIcon::ResizeVertical);
                            if dresp.dragged() {
                                let next = drag_list_height(
                                    self.settings.list_height,
                                    dresp.drag_delta().y,
                                );
                                if (next - self.settings.list_height).abs() > f32::EPSILON {
                                    self.settings.list_height = next;
                                    self.list_height_dirty = true;
                                }
                                ui.ctx().request_repaint();
                            }
                            if dresp.drag_stopped() && self.list_height_dirty {
                                self.list_height_dirty = false;
                                if let Err(e) = self.settings.save() {
                                    eprintln!("设置保存失败: {e}");
                                }
                            }
                            // 悬停/拖动时显示把手提示条
                            if dresp.hovered() || dresp.dragged() {
                                let r = egui::Rect::from_center_size(
                                    drect.center(),
                                    egui::vec2(36.0, 3.0),
                                );
                                ui.painter()
                                    .rect_filled(r, 1.5, ui.visuals().weak_text_color());
                            }
                        });
                    });
                });
            });

        // 4) 快捷键可能让文本框吞入字符（如 ⌥P → "π"）：还原搜索词快照
        if shortcut_fired && self.query != query_snapshot {
            let q = query_snapshot;
            self.set_query(&q);
        }

        self.follow_selection = false;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 构造一个含给定文本历史的弹层应用（内存库，记录顺序 = 参数顺序）。
    pub(crate) fn app_with(texts: &[&str]) -> PopupApp {
        let store = HistoryStore::open_in_memory().unwrap();
        for t in texts {
            store
                .record(&ItemKind::Text { text: (*t).into() })
                .unwrap();
        }
        let (tx, rx) = std::sync::mpsc::channel();
        PopupApp::new(store, Settings::default(), rx, tx)
    }

    /// 当前选中文本（便于断言）。
    fn selected_text(app: &PopupApp) -> Option<String> {
        app.selected_item().map(|i| match &i.kind {
            ItemKind::Text { text } => text.clone(),
            ItemKind::Image { .. } => String::new(),
            ItemKind::File { path, .. } => path.clone(),
        })
    }

    #[test]
    fn loads_history_and_starts_without_selection() {
        let app = app_with(&["a", "b"]);
        assert_eq!(app.view.len(), 2);
        assert_eq!(app.selected, None);
    }

    #[test]
    fn move_down_selects_first_then_advances_and_clamps() {
        let mut app = app_with(&["a", "b", "c"]); // 视图 [c, b, a]
        app.move_down();
        assert_eq!(selected_text(&app).as_deref(), Some("c")); // 最近在前
        app.move_down();
        assert_eq!(selected_text(&app).as_deref(), Some("b"));
        app.move_down();
        app.move_down(); // 到底停住
        assert_eq!(selected_text(&app).as_deref(), Some("a"));
    }

    #[test]
    fn move_up_from_no_selection_selects_first() {
        let mut app = app_with(&["a", "b"]);
        app.move_up();
        assert_eq!(selected_text(&app).as_deref(), Some("b"));
        app.move_up();
        app.move_up(); // 到顶停住
        assert_eq!(selected_text(&app).as_deref(), Some("b"));
    }

    #[test]
    fn navigation_on_empty_list_is_safe() {
        let mut app = app_with(&[]);
        app.move_down();
        app.move_up();
        app.select_nth(1);
        app.delete_selected();
        assert_eq!(app.selected, None);
    }

    #[test]
    fn select_nth_is_one_based_and_ignores_out_of_range() {
        let mut app = app_with(&["a", "b"]); // 视图 [b, a]
        app.select_nth(0);
        assert_eq!(app.selected, None);
        app.select_nth(2);
        assert_eq!(selected_text(&app).as_deref(), Some("a"));
        app.select_nth(3); // 超界忽略
        assert_eq!(selected_text(&app).as_deref(), Some("a"));
        app.select_nth(1);
        assert_eq!(selected_text(&app).as_deref(), Some("b"));
    }

    #[test]
    fn query_filters_and_clears_hidden_selection() {
        let mut app = app_with(&["apple", "banana"]);
        app.move_down(); // 选中 banana
        app.set_query("app"); // banana 被过滤掉
        assert_eq!(app.view.len(), 1);
        assert_eq!(app.selected, None);
        app.set_query(""); // 恢复全部
        assert_eq!(app.view.len(), 2);
        assert_eq!(app.selected, None);
    }

    #[test]
    fn query_keeps_selection_if_still_visible() {
        let mut app = app_with(&["alpha", "beta"]); // 视图 [beta, alpha]
        app.move_down();
        app.move_down(); // 选中 alpha
        app.set_query("al");
        assert_eq!(selected_text(&app).as_deref(), Some("alpha"));
    }

    #[test]
    fn delete_selected_removes_and_selects_successor() {
        let mut app = app_with(&["a", "b", "c"]); // 视图 [c, b, a]
        app.move_down();
        app.move_down(); // 选中 b
        app.delete_selected();
        assert_eq!(app.view.len(), 2);
        assert_eq!(selected_text(&app).as_deref(), Some("a")); // b 的后继
        assert!(app.items.iter().all(|i| i.preview != "b")); // 存储中已删除
    }

    #[test]
    fn delete_without_selection_is_noop() {
        let mut app = app_with(&["a"]);
        app.delete_selected();
        assert_eq!(app.view.len(), 1);
    }

    #[test]
    fn toggle_pin_moves_item_to_top_and_keeps_selection() {
        let mut app = app_with(&["x", "y", "z"]); // 视图 [z, y, x]
        app.move_down();
        app.move_down(); // 选中 y
        app.toggle_pin_selected();
        let first = &app.items[app.view[0]];
        assert!(first.pinned && first.preview == "y"); // y 进入固定区置顶
        assert_eq!(selected_text(&app).as_deref(), Some("y")); // 选中跟随
    }

    #[test]
    fn unpin_restores_normal_order() {
        let mut app = app_with(&["x", "y"]);
        app.move_down(); // 选中 y
        app.toggle_pin_selected(); // 固定
        app.toggle_pin_selected(); // 取消固定
        let first = &app.items[app.view[0]];
        assert!(!first.pinned && first.preview == "y");
    }

    #[test]
    fn clear_unpinned_keeps_pinned_items() {
        let mut app = app_with(&["p", "q"]);
        app.move_down(); // 选中 q（最新）
        app.toggle_pin_selected(); // 固定 q
        app.clear_unpinned();
        let previews: Vec<_> = app.items.iter().map(|i| i.preview.clone()).collect();
        assert_eq!(previews, vec!["q".to_string()]);
        assert_eq!(app.selected, None);
    }

    /// 剪贴板事件入库：同内容去重为单条，且最近在前。
    #[test]
    fn clipboard_events_record_and_dedup() {
        let store = HistoryStore::open_in_memory().unwrap();
        let (tx, rx) = std::sync::mpsc::channel();
        let mut app = PopupApp::new(store, Settings::default(), rx, tx.clone());
        for text in ["hello", "hello", "world"] {
            tx.send(AppEvent::ClipboardChanged(ItemKind::Text { text: text.into() }))
                .unwrap();
        }
        app.drain_events(&egui::Context::default());
        let previews: Vec<_> = app.items.iter().map(|i| i.preview.clone()).collect();
        assert_eq!(previews, vec!["world", "hello"]);
    }

    /// 入库后按设置上限裁剪（未固定项从最旧开始删）。
    #[test]
    fn clipboard_events_respect_history_limit() {
        let store = HistoryStore::open_in_memory().unwrap();
        let settings = Settings {
            history_limit: 1,
            ..Settings::default()
        };
        let (tx, rx) = std::sync::mpsc::channel();
        let mut app = PopupApp::new(store, settings, rx, tx.clone());
        for text in ["a", "b", "c"] {
            tx.send(AppEvent::ClipboardChanged(ItemKind::Text { text: text.into() }))
                .unwrap();
        }
        app.drain_events(&egui::Context::default());
        assert_eq!(app.items.len(), 1);
        assert_eq!(app.items[0].preview, "c");
    }

    /// 托盘「清空未固定项」动作：未固定项清空、固定项保留。
    #[test]
    fn tray_clear_action_keeps_pinned() {        let store = HistoryStore::open_in_memory().unwrap();
        let (tx, rx) = std::sync::mpsc::channel();
        let mut app = PopupApp::new(store, Settings::default(), rx, tx.clone());
        tx.send(AppEvent::ClipboardChanged(ItemKind::Text { text: "a".into() }))
            .unwrap();
        tx.send(AppEvent::ClipboardChanged(ItemKind::Text { text: "b".into() }))
            .unwrap();
        app.drain_events(&egui::Context::default());
        app.select_nth(2); // 视图 [b, a]，选中 a
        app.toggle_pin_selected(); // 固定 a
        tx.send(AppEvent::TrayAction(TrayAction::ClearUnpinned))
            .unwrap();
        app.drain_events(&egui::Context::default());
        let previews: Vec<_> = app.items.iter().map(|i| i.preview.clone()).collect();
        assert_eq!(previews, vec!["a".to_string()]);
    }

    /// 无选中时 Enter/⌥Enter 为 noop：不触碰剪贴板也不模拟按键（无副作用）。
    #[test]
    fn enter_without_selection_is_noop() {
        let mut app = app_with(&[]);
        app.enter_select(&egui::Context::default(), false);
        app.enter_select(&egui::Context::default(), true);
        assert_eq!(app.selected, None);
    }

    /// 托盘「设置…」动作打开设置窗口。
    #[test]
    fn tray_open_settings_action() {
        let mut app = app_with(&[]);
        let _ = app.tx.send(AppEvent::TrayAction(TrayAction::OpenSettings));
        assert!(!app.settings_open);
        app.drain_events(&egui::Context::default());
        assert!(app.settings_open);
    }

    /// SettingsChanged 事件：设置整体替换；热键/语言未变时不触发重注册/重建托盘
    /// （测试环境无热键管理器与托盘，断言其保持 None）。
    #[test]
    fn settings_changed_event_updates_settings() {
        let mut app = app_with(&["a"]);
        let new_settings = Settings {
            history_limit: 50,
            ..Settings::default()
        };
        let _ = app.tx.send(AppEvent::SettingsChanged(new_settings));
        app.drain_events(&egui::Context::default());
        assert_eq!(app.settings.history_limit, 50);
        assert!(app.hotkey_manager.is_none());
        assert!(app.tray.is_none());
    }

    /// 失焦沿检测：仅「聚焦 → 失焦」触发隐藏；None 视为未聚焦（启动时安全）。
    #[test]
    fn focus_edge_hides_only_on_transition() {
        // 启动早期：从未聚焦 → 不隐藏
        assert_eq!(focus_edge_should_hide(false, None), (false, false));
        // 首次聚焦成功：不隐藏
        assert_eq!(focus_edge_should_hide(false, Some(true)), (false, true));
        // 聚焦 → 失焦：隐藏
        assert_eq!(focus_edge_should_hide(true, Some(false)), (true, false));
        // 持续失焦（隐藏后每帧 logic）：不重复隐藏
        assert_eq!(focus_edge_should_hide(false, Some(false)), (false, false));
    }

    /// 弹层高度：空列表保留搜索块、一行占位与底部块；新增行时同步增高。
    /// 期望值 = 边距16 + 搜索块46（搜索框32+间距+分隔线+间距）+ 占位行26
    /// + 底部块132（间距+分隔线+间距+菜单108+间距+拖拽条6）。
    #[test]
    fn popup_height_keeps_chrome_and_expands_with_rows() {
        assert_eq!(app_with(&[]).window_height(), 220.0);
        assert_eq!(app_with(&["a"]).window_height(), 220.0);
        assert_eq!(app_with(&["a", "b"]).window_height(), 246.0);
    }

    /// 预览面板默认收起：宽度仅列表区；展开为 列表区+分隔线+预览面板，再点恢复收起。
    /// 展开宽度含分隔线与左右栏间两处 item_spacing.x（horizontal 自动插入），
    /// 保证列表区宽度展开前后恒定、右缘不被裁切（原面板大小不变）。
    #[test]
    fn preview_collapsed_by_default_and_toggle_expands() {
        let mut app = app_with(&["a"]);
        assert!(!app.preview_open, "默认应收起");
        assert_eq!(app.window_width(), WINDOW_WIDTH);
        app.toggle_preview(&egui::Context::default());
        assert!(app.preview_open);
        assert_eq!(
            app.window_width(),
            WINDOW_WIDTH + PREVIEW_SEPARATOR_WIDTH + PREVIEW_WIDTH + 2.0 * GAP_X
        );
        app.toggle_preview(&egui::Context::default());
        assert!(!app.preview_open);
        assert_eq!(app.window_width(), WINDOW_WIDTH);
    }

    /// 隐藏弹层收回预览面板（需求 2）：展开态下 hide_popup 恢复单栏并复位编辑态，
    /// 窗口宽度回落为收起宽度；防闪动标记同步预置为目标尺寸。
    #[test]
    fn hide_popup_collapses_preview() {
        let mut app = app_with(&["a"]);
        app.select_nth(1);
        app.toggle_preview(&egui::Context::default());
        app.begin_edit();
        assert!(app.preview_open && app.editing);
        app.hide_popup(&egui::Context::default());
        assert!(!app.preview_open, "隐藏弹层应自动收回预览面板");
        assert!(!app.editing, "收回面板应一并复位编辑态");
        assert_eq!(app.window_width(), WINDOW_WIDTH);
        assert_eq!(
            app.pending_viewport_size,
            Some(egui::vec2(WINDOW_WIDTH, app.window_height()))
        );
    }

    /// 毛玻璃清屏（需求 3）：安装系统材质后每帧 GL 清屏必须全透明——
    /// eframe 默认 [12,12,12,180] 会叠一层 70% 不透明底色把毛玻璃淡化；
    /// 未安装时保留默认半透明底色兜底（非 macOS / 安装失败路径）。
    #[test]
    fn clear_color_transparent_only_with_vibrancy() {
        let mut app = app_with(&["a"]);
        let visuals = egui::Visuals::default();
        app.vibrancy_installed = true;
        assert_eq!(
            eframe::App::clear_color(&app, &visuals),
            [0.0, 0.0, 0.0, 0.0],
            "毛玻璃已安装时清屏必须全透明"
        );
        app.vibrancy_installed = false;
        assert_ne!(
            eframe::App::clear_color(&app, &visuals)[3],
            0.0,
            "未安装材质时保留半透明底色兜底"
        );
    }

    /// 列表区宽度展开前后恒定（展开右缘不被裁切）：
    /// 展开态内容区 = 窗口宽(列表+分隔线+预览+2×间距)−边距，列表区再让出
    /// 分隔线+预览面板+两处间距后应恰与收起态等宽。
    #[test]
    fn list_width_stays_constant_when_preview_expands() {
        let mut app = app_with(&["a"]);
        let collapsed = app.list_width(WINDOW_WIDTH - 2.0 * MARGIN, false);
        app.toggle_preview(&egui::Context::default());
        let expanded = app.list_width(app.window_width() - 2.0 * MARGIN, true);
        assert_eq!(
            expanded, collapsed,
            "展开后列表区宽度必须与收起态一致，右缘不能被窗口裁切"
        );
    }

    /// 编辑流程：进入编辑载入全文，保存后就地更新并保持选中。
    #[test]
    fn edit_flow_updates_text_in_place() {
        let mut app = app_with(&["a", "b"]);
        app.select_nth(2); // 视图 [b, a]，选中 a
        app.begin_edit();
        assert!(app.editing);
        app.edit_buffer = "a edited".into();
        app.commit_edit();
        assert!(!app.editing);
        assert!(app.items.iter().any(|i| i.preview == "a edited"));
        assert_eq!(selected_text(&app).as_deref(), Some("a edited"));
    }

    /// 编辑为已有内容时合并：被编辑条目删除，选中目标条目。
    #[test]
    fn edit_merges_into_existing_item() {
        let mut app = app_with(&["a", "b"]);
        app.select_nth(2); // 选中 a
        app.begin_edit();
        app.edit_buffer = "b".into();
        app.commit_edit();
        let previews: Vec<_> = app.items.iter().map(|i| i.preview.clone()).collect();
        assert_eq!(previews, vec!["b"]);
        assert_eq!(selected_text(&app).as_deref(), Some("b"));
    }

    /// 取消编辑：丢弃缓冲区且不改内容。
    #[test]
    fn cancel_edit_discards_changes() {
        let mut app = app_with(&["a"]);
        app.select_nth(1);
        app.begin_edit();
        app.edit_buffer = "changed".into();
        app.cancel_edit();
        assert!(!app.editing);
        assert_eq!(app.items[0].preview, "a");
    }

    /// 编辑置灰约束：图片条目不可编辑（begin_edit 为 noop）。
    #[test]
    fn begin_edit_ignores_image_items() {
        let store = HistoryStore::open_in_memory().unwrap();
        store
            .record(&ItemKind::Image { rgba: Some(vec![1, 2, 3, 4]), width: 1, height: 1 })
            .unwrap();
        let (tx, rx) = std::sync::mpsc::channel();
        let mut app = PopupApp::new(store, Settings::default(), rx, tx);
        app.select_nth(1);
        app.begin_edit();
        assert!(!app.editing);
    }

}
