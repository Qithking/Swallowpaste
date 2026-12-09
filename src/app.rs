//! 弹层 UI（设计文档 §5）：搜索框 + 历史列表 + 键盘导航 + 固定区。
//!
//! 状态逻辑（过滤/选中/增删固定）与 egui 绘制分离：前者可单元测试，后者是薄胶水层。
//! 键盘映射与 Maccy 一致：↑/↓ 移动、⌘1..9 直选、⌥Delete 删除、⌥P 固定、
//! ⌥⌘Delete 清空未固定、Esc 隐藏。Enter/⌥Enter 的复制与粘贴在票 7 接入。

use crate::events::{AppEvent, EventSender};
use crate::history::{ClipboardItem, HistoryStore, ItemKind};
use crate::search;
use crate::settings::Settings;
use crate::tray::TrayAction;
use eframe::egui;
use global_hotkey::hotkey::HotKey;
use global_hotkey::{GlobalHotKeyEvent, GlobalHotKeyManager, HotKeyState};
use std::collections::HashMap;
use std::sync::mpsc::Receiver;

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

/// 设置窗口的 viewport id（hash 稳定，跨帧一致）。
fn settings_viewport_id() -> egui::ViewportId {
    egui::ViewportId::from_hash_of("settings")
}

/// 设置窗口跨帧共享状态（deferred viewport 回调经 Arc<Mutex> 访问）。
struct SettingsUi {
    settings: Settings,
    /// 热键录制中：下一个按键（Esc 除外）成为新热键
    recording: bool,
    /// 解析后的界面语言（Auto 已解析，供窗口文案即时切换）
    lang: crate::i18n::Lang,
    tx: EventSender,
}

impl SettingsUi {
    /// 变更落盘并回发主循环（变更即存，与 Maccy 一致；热键/语言由主循环按需生效）。
    fn commit(&self) {
        if let Err(e) = self.settings.save() {
            eprintln!("设置保存失败: {e}");
        }
        let _ = self.tx.send(AppEvent::SettingsChanged(self.settings.clone()));
    }
}

/// 设置窗口 UI（deferred viewport 回调）。
fn settings_viewport_ui(ui: &mut egui::Ui, state: &std::sync::Arc<std::sync::Mutex<SettingsUi>>) {
    // 清屏为透明（clear_color 全局生效）：设置窗口自画不透明底色防黑底
    ui.painter()
        .rect_filled(ui.max_rect(), 0.0, ui.visuals().panel_fill);
    let mut st = state.lock().unwrap();
    // 文案取词闭包需拷贝语言（避免与 Grid 的可变借用冲突）
    let lang = st.lang;
    let t = move |k| crate::i18n::t(lang, k);

    // 用户点标题栏关闭按钮：通知主循环销毁 viewport（取消系统关闭避免重复回调）
    if ui.ctx().input(|i| i.viewport().close_requested()) {
        let _ = st.tx.send(AppEvent::SettingsClosed);
        ui.ctx()
            .send_viewport_cmd(egui::ViewportCommand::CancelClose);
        return;
    }

    egui::Grid::new("settings_grid")
        .num_columns(2)
        .spacing([16.0, 10.0])
        .show(ui, |ui| {
            // 历史上限
            ui.label(t(crate::i18n::Key::HistoryLimit));
            let mut limit = st.settings.history_limit as i64;
            if ui
                .add(egui::DragValue::new(&mut limit).range(1..=10000))
                .changed()
            {
                st.settings.history_limit = limit as usize;
                st.commit();
            }
            ui.end_row();

            // 检查间隔（毫秒）
            ui.label(t(crate::i18n::Key::CheckInterval));
            let mut interval = st.settings.check_interval_ms as i64;
            if ui
                .add(egui::DragValue::new(&mut interval).range(50..=5000))
                .changed()
            {
                st.settings.check_interval_ms = interval as u64;
                st.commit();
            }
            ui.end_row();

            // 呼出热键（点击进入录制态）
            ui.label(t(crate::i18n::Key::Hotkey));
            if st.recording {
                ui.label(
                    egui::RichText::new(t(crate::i18n::Key::Recording)).weak(),
                );
                // 拦截设置窗口内按键；Esc 取消，其余组装为新热键
                let pressed = ui.ctx().input(|i| {
                    i.events.iter().find_map(|e| match e {
                        egui::Event::Key {
                            key,
                            pressed: true,
                            repeat: false,
                            modifiers,
                            ..
                        } => Some((*modifiers, *key)),
                        _ => None,
                    })
                });
                if let Some((mods, key)) = pressed {
                    if key == egui::Key::Escape {
                        st.recording = false;
                    } else if let Some(hk) = hotkey_string(mods, key) {
                        st.settings.hotkey = hk;
                        st.recording = false;
                        st.commit();
                    }
                }
            } else {
                let hk = st.settings.hotkey.clone();
                if ui.button(hk).clicked() {
                    st.recording = true;
                }
            }
            ui.end_row();

            // 选中后粘贴开关
            ui.label(t(crate::i18n::Key::PasteOnSelect));
            let mut paste = st.settings.paste_on_select;
            if ui.checkbox(&mut paste, "").changed() {
                st.settings.paste_on_select = paste;
                st.commit();
            }
            ui.end_row();

            // 界面语言
            ui.label(t(crate::i18n::Key::Language));
            egui::ComboBox::from_id_salt("language")
                .selected_text(lang_display(st.settings.language, st.lang))
                .show_ui(ui, |ui| {
                    for (opt, key) in [
                        (crate::settings::Language::Auto, crate::i18n::Key::LangAuto),
                        (crate::settings::Language::Zh, crate::i18n::Key::LangZh),
                        (crate::settings::Language::En, crate::i18n::Key::LangEn),
                    ] {
                        if ui
                            .selectable_label(st.settings.language == opt, t(key))
                            .clicked()
                        {
                            st.settings.language = opt;
                            st.lang = crate::i18n::resolve(opt);
                            st.commit();
                        }
                    }
                });
            ui.end_row();
        });
}

/// 语言选项的显示文本（Auto 展示为解析后语言的「跟随系统」）。
fn lang_display(setting: crate::settings::Language, resolved: crate::i18n::Lang) -> String {
    let t = |k| crate::i18n::t(resolved, k);
    match setting {
        crate::settings::Language::Auto => t(crate::i18n::Key::LangAuto).to_string(),
        crate::settings::Language::Zh => t(crate::i18n::Key::LangZh).to_string(),
        crate::settings::Language::En => t(crate::i18n::Key::LangEn).to_string(),
    }
}

/// egui 按键 + 修饰键 → global-hotkey 热键串（如 "shift+cmd+c"）。
/// 规则：功能键（F1..F12）允许无修饰键；其余键须至少带一个修饰键；
/// 纯修饰键组合（egui 不作为 Key 事件上报，防御性处理）与不可映射键返回 None。
/// Esc 不映射——录制中 Esc 表示取消。
fn hotkey_string(modifiers: egui::Modifiers, key: egui::Key) -> Option<String> {
    let key_token = match key {
        egui::Key::ArrowDown => "down",
        egui::Key::ArrowLeft => "left",
        egui::Key::ArrowRight => "right",
        egui::Key::ArrowUp => "up",
        egui::Key::Tab => "tab",
        egui::Key::Backspace => "backspace",
        egui::Key::Delete => "delete",
        egui::Key::Home => "home",
        egui::Key::End => "end",
        egui::Key::PageUp => "pageup",
        egui::Key::PageDown => "pagedown",
        egui::Key::Space => "space",
        egui::Key::Enter => "enter",
        egui::Key::Minus => "-",
        egui::Key::Equals => "=",
        egui::Key::OpenBracket => "[",
        egui::Key::CloseBracket => "]",
        egui::Key::Backtick => "`",
        egui::Key::Backslash => "\\",
        egui::Key::Semicolon => ";",
        egui::Key::Quote => "'",
        egui::Key::Comma => ",",
        egui::Key::Period => ".",
        egui::Key::Slash => "/",
        egui::Key::A => "a",
        egui::Key::B => "b",
        egui::Key::C => "c",
        egui::Key::D => "d",
        egui::Key::E => "e",
        egui::Key::F => "f",
        egui::Key::G => "g",
        egui::Key::H => "h",
        egui::Key::I => "i",
        egui::Key::J => "j",
        egui::Key::K => "k",
        egui::Key::L => "l",
        egui::Key::M => "m",
        egui::Key::N => "n",
        egui::Key::O => "o",
        egui::Key::P => "p",
        egui::Key::Q => "q",
        egui::Key::R => "r",
        egui::Key::S => "s",
        egui::Key::T => "t",
        egui::Key::U => "u",
        egui::Key::V => "v",
        egui::Key::W => "w",
        egui::Key::X => "x",
        egui::Key::Y => "y",
        egui::Key::Z => "z",
        egui::Key::Num0 => "0",
        egui::Key::Num1 => "1",
        egui::Key::Num2 => "2",
        egui::Key::Num3 => "3",
        egui::Key::Num4 => "4",
        egui::Key::Num5 => "5",
        egui::Key::Num6 => "6",
        egui::Key::Num7 => "7",
        egui::Key::Num8 => "8",
        egui::Key::Num9 => "9",
        egui::Key::F1 => "f1",
        egui::Key::F2 => "f2",
        egui::Key::F3 => "f3",
        egui::Key::F4 => "f4",
        egui::Key::F5 => "f5",
        egui::Key::F6 => "f6",
        egui::Key::F7 => "f7",
        egui::Key::F8 => "f8",
        egui::Key::F9 => "f9",
        egui::Key::F10 => "f10",
        egui::Key::F11 => "f11",
        egui::Key::F12 => "f12",
        _ => return None,
    };
    let is_function = matches!(
        key,
        egui::Key::F1
            | egui::Key::F2
            | egui::Key::F3
            | egui::Key::F4
            | egui::Key::F5
            | egui::Key::F6
            | egui::Key::F7
            | egui::Key::F8
            | egui::Key::F9
            | egui::Key::F10
            | egui::Key::F11
            | egui::Key::F12
    );
    let has_modifier =
        modifiers.shift || modifiers.ctrl || modifiers.alt || modifiers.command || modifiers.mac_cmd;
    if !is_function && !has_modifier {
        return None; // 防误触：字母/数字等单键不作为全局热键
    }
    let mut parts = Vec::with_capacity(5);
    if modifiers.shift {
        parts.push("shift");
    }
    if modifiers.ctrl {
        parts.push("ctrl");
    }
    if modifiers.alt {
        parts.push("alt");
    }
    if modifiers.command || modifiers.mac_cmd {
        parts.push("cmd");
    }
    parts.push(key_token);
    Some(parts.join("+"))
}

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
    tray: Option<crate::tray::Tray>,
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
        let (w, h, rgba) = crate::app_icons::icon_rgba(bundle_id, 32)?;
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
            ItemKind::Text { text } => crate::paste::copy_text(text),
            // 图片列表态不含 BLOB：按需读库，复制保持原分辨率
            ItemKind::Image { .. } => self.copy_image_by_id(item.id),
        };
        if let Err(e) = copied {
            eprintln!("{e}");
        }
        if paste && self.settings.paste_on_select {
            // 先隐藏弹层让焦点回到原应用，稍候再模拟按键
            // （sleep 为一次性操作的简单实现；精确时序在票 9 呼出定位时复核）
            self.hide_popup(ctx);
            std::thread::sleep(std::time::Duration::from_millis(80));
            if let Err(e) = crate::paste::simulate_paste() {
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
                        Some(data) => crate::paste::copy_image(&data, width, height),
                        None => Err("图片数据缺失".into()),
                    }
                }
                ItemKind::Text { text } => crate::paste::copy_text(&text),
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
        match crate::tray::Tray::new(self.tx.clone(), ctx.clone(), lang) {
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

    /// 窗口尺寸随列表行数与预览展开状态自适应（与 window_width/height 同一公式）。
    /// pending_viewport_size 滞后保护（防闪动）：刚发过 resize 命令但 egui 尚未
    /// 感知到新尺寸（screen_rect 仍是旧值）时不回发，等新尺寸生效后解除保护。
    fn sync_window_size(&mut self, ctx: &egui::Context) {
        let size = egui::vec2(self.window_width(), self.window_height());
        let current = ctx
            .input(|i| i.raw.screen_rect.unwrap_or(egui::Rect::ZERO).size());
        // 阈值 0.5：拖动底缘时列表高度按 1px 步进变化，1.0 会吞掉整像素差
        if (current - size).abs().max_elem() > 0.5 {
            if self
                .pending_viewport_size
                .is_some_and(|p| (current - p).abs().max_elem() > 0.5)
            {
                return; // 目标尺寸尚未生效，暂不回发
            }
            self.pending_viewport_size = Some(size);
            ctx.send_viewport_cmd(egui::ViewportCommand::InnerSize(size));
        } else {
            self.pending_viewport_size = None; // 尺寸已一致，解除保护
        }
    }

    /// 绘制单行：序号（前 9 项，对应 ⌘n）+ 预览文本/缩略图 + 固定标记，选中/悬停高亮。
    fn draw_row(&mut self, ui: &mut egui::Ui, pos: usize, vi: usize) {
        let is_selected = self.selected == Some(pos);
        let pinned = self.items[vi].pinned;
        let preview = self.items[vi].preview.clone(); // 克隆以避免与后续可变借用冲突
        let is_image = matches!(self.items[vi].kind, ItemKind::Image { .. });
        let texture = if is_image {
            self.thumb_texture_for(vi, ui.ctx())
        } else {
            None
        };
        let visuals = ui.visuals().clone();
        let (rect, resp) =
            ui.allocate_exact_size(egui::vec2(ui.available_width(), ROW_HEIGHT), egui::Sense::click());

        // 选中/悬停背景
        if is_selected || resp.hovered() {
            let fill = if is_selected {
                visuals.selection.bg_fill
            } else {
                visuals.widgets.hovered.bg_fill
            };
            ui.painter().rect_filled(rect, 6.0, fill);
        }

        let cy = rect.center().y;
        // 选中行文字/标记反白（蓝底白字，与 Maccy 选中态一致）
        let hint_color = if is_selected {
            egui::Color32::WHITE
        } else {
            visuals.weak_text_color()
        };
        // 行首槽位：优先来源应用图标（Maccy 同款，懒加载缓存）；无来源回退
        // 固定圆点/链接/文本类型图标（图片行无来源时不画图标）
        let icon_center = egui::pos2(rect.left() + 14.0, cy);
        // 先拷贝 bundle_id，避开 items 不可变借用与图标纹理缓存的 &mut self 冲突
        let source_bundle = self.items[vi]
            .source_app
            .as_ref()
            .map(|s| s.bundle_id.clone());
        let source_tex =
            source_bundle.as_deref().and_then(|bid| self.source_icon_for(bid, ui.ctx()));
        if let Some(tex) = source_tex {
            // 来源应用图标：16x16 居中（纹理已限制到 32px 内）
            let uv = egui::Rect::from_min_size(egui::Pos2::ZERO, egui::vec2(1.0, 1.0));
            ui.painter().image(
                tex.id(),
                egui::Rect::from_center_size(icon_center, egui::vec2(16.0, 16.0)),
                uv,
                egui::Color32::WHITE,
            );
        } else if pinned {
            ui.painter().circle_filled(icon_center, 3.0, hint_color);
        } else if !is_image {
            if is_link_preview(&preview) {
                // 链接类型：双环相扣（仿 SF Symbols link 图标）
                let stroke = egui::Stroke::new(1.1, hint_color);
                ui.painter()
                    .circle_stroke(icon_center + egui::vec2(-2.2, 0.0), 2.8, stroke);
                ui.painter()
                    .circle_stroke(icon_center + egui::vec2(2.2, 0.0), 2.8, stroke);
            } else {
                // 文本类型：T 字母标记
                ui.painter().text(
                    icon_center,
                    egui::Align2::CENTER_CENTER,
                    "T",
                    egui::FontId::proportional(11.0),
                    hint_color,
                );
            }
        }
        // 直选快捷键提示：右侧 ⌘n / Ctrl+n（仅前 9 项，与 Maccy 一致）
        if pos < 9 {
            ui.painter().text(
                egui::pos2(rect.right() - 12.0, cy),
                egui::Align2::RIGHT_CENTER,
                shortcut_hint(pos + 1),
                egui::FontId::proportional(12.0),
                hint_color,
            );
        }
        // 预览内容：图片显示真实缩略图（20px 等比缩放居中），文本显示预览文本
        if let Some(tex) = texture {
            let (w, h) = (tex.resolution()[0] as f32, tex.resolution()[1] as f32);
            const BOX: f32 = 20.0;
            let scale = BOX / w.max(h);
            let size = egui::vec2(w * scale, h * scale);
            let top_left = egui::pos2(
                rect.left() + 30.0 + (BOX - size.x) / 2.0,
                cy - size.y / 2.0,
            );
            let uv = egui::Rect::from_min_size(egui::Pos2::ZERO, egui::vec2(1.0, 1.0));
            ui.painter()
                .image(tex.id(), egui::Rect::from_min_size(top_left, size), uv, egui::Color32::WHITE);
        } else {
            // 预览文本：单行截断省略，右缘不越过快捷键提示区（提示画在 right-12 起，
            // 预留 26px 避让；无快捷键的行留 8px 右边距），超出部分显示 …
            let hint_w = if pos < 9 { 26.0 } else { 8.0 };
            let wrap_width = rect.width() - 30.0 - hint_w;
            let mut job = egui::text::LayoutJob::simple(
                preview,
                egui::FontId::proportional(13.0),
                if is_selected {
                    egui::Color32::WHITE
                } else {
                    visuals.text_color()
                },
                wrap_width,
            );
            // 单行截断省略：max_rows=1 超宽即以 … 收尾（egui 0.38 的 LayoutJob.wrap
            // 为 TextWrapping，Truncate 语义 = max_rows 1 + 省略号）
            job.wrap.max_rows = 1;
            job.wrap.break_anywhere = true;
            job.wrap.overflow_character = Some('…');
            let galley = ui.painter().layout_job(job);
            ui.painter().galley(
                egui::pos2(rect.left() + 30.0, cy - galley.size().y * 0.5),
                galley,
                visuals.text_color(),
            );
        }

        // 悬停行 → 预览面板自动跟随显示该行内容（Maccy 行为；选中仍需点击）
        if resp.hovered() {
            self.hover_preview = Some(vi);
        }

        // 点击即复制（Maccy 行为）：选中并复制到剪贴板，弹层随即关闭隐藏，
        // 可在其他应用直接粘贴使用（需求 5）；不模拟按键粘贴
        if resp.clicked() {
            self.selected = Some(pos);
            self.follow_selection = true;
            self.enter_select(ui.ctx(), false);
        }

        // 键盘移动选中后滚动到可见
        if is_selected && self.follow_selection {
            ui.scroll_to_rect(rect, Some(egui::Align::Center));
        }
    }

    /// 预览面板顶部工具按钮（图标化，复刻 Maccy）：📌 固定/取消固定、✏️ 编辑（仅文本）、
    /// 🗑 删除；无选中置灰，编辑期间全置灰。图标为矢量自绘（见 paint_*_icon），悬停显示文案。
    fn draw_toolbar(&mut self, ui: &mut egui::Ui) {
        let lang = crate::i18n::resolve(self.settings.language);
        let t = |k| crate::i18n::t(lang, k);
        let sel = self.selected_item().cloned();
        let has_sel = sel.is_some();
        let is_text = sel
            .as_ref()
            .is_some_and(|i| matches!(i.kind, ItemKind::Text { .. }));
        let pinned = sel.as_ref().is_some_and(|i| i.pinned);
        ui.horizontal(|ui| {
            let pin_tip = if pinned {
                t(crate::i18n::Key::ToolbarUnpin)
            } else {
                t(crate::i18n::Key::ToolbarPin)
            };
            if icon_button(ui, 22.0, has_sel && !self.editing, pin_tip, |p, r, c| {
                paint_pin_icon(p, r, c, pinned)
            }) {
                self.toggle_pin_selected();
            }
            if icon_button(
                ui,
                22.0,
                has_sel && is_text && !self.editing,
                t(crate::i18n::Key::ToolbarEdit),
                paint_pencil_icon,
            ) {
                self.begin_edit();
            }
            if icon_button(
                ui,
                22.0,
                has_sel && !self.editing,
                t(crate::i18n::Key::ToolbarDelete),
                paint_trash_icon,
            ) {
                self.delete_selected();
            }
        });
    }

    /// 预览面板显示目标（统一返回 items 下标，与消费者 self.items[i] 一致）：
    /// 编辑态锁定选中项（悬停不干扰编辑框）；否则悬停行优先（Maccy 的 hover 预览），
    /// 无悬停回落到选中项。selected 是 view 下标，必须经 view 转换为 items 下标
    /// （否则搜索过滤后回落显示错行）；悬停下标越界（列表变化后残留）视为失效。
    fn preview_target(&self) -> Option<usize> {
        let selected = self.selected.and_then(|s| self.view.get(s).copied());
        if self.editing {
            selected
        } else {
            self.hover_preview
                .filter(|&vi| vi < self.items.len())
                .or(selected)
        }
    }

    /// 左栏预览面板（Maccy 展开形态）：工具栏 / 标题 / 内容预览（占满剩余空间）/
    /// 元信息（来源应用等四项沉底到面板底部）。
    /// lang 由调用方解析传入（与搜索栏同一份，避免重复 resolve）。
    fn draw_preview_panel(&mut self, ui: &mut egui::Ui, lang: crate::i18n::Lang) {
        let panel_top = ui.min_rect().top();
        self.draw_toolbar(ui);
        ui.separator();

        let vi = self.preview_target();
        let editing = self.editing;

        // 面板标题：选中项文本首行（Maccy 左栏顶部大字标题；图片项无标题）
        let title = vi.and_then(|i| match &self.items[i].kind {
            ItemKind::Text { text } => Some(text.lines().next().unwrap_or("").to_string()),
            ItemKind::Image { .. } => None,
        });
        if let Some(t) = title {
            ui.label(egui::RichText::new(t).strong().size(15.0));
            ui.add_space(2.0);
        }

        // 元信息：来源应用（带图标）/ 首次复制 / 上次复制 / 复制次数，沉底到面板底部。
        // 先拷贝元数据，避开 items 不可变借用与图标纹理缓存的 &mut self 冲突
        let meta = vi.map(|i| {
            (
                self.items[i].source_app.clone(),
                fmt_time(self.items[i].created_at),
                fmt_time(self.items[i].updated_at),
                self.items[i].copy_count,
            )
        });

        // 内容区高度 = 面板高 − 顶部实测占用(head) − 沉底组预算(tail)。
        // head 运行时量测不受字体度量影响；tail 为固定预算（分隔线 + 元信息块，
        // 编辑态再加按钮行），保证沉底组恒可见、内容区占满全部剩余空间
        let mut tail = 0.0;
        if editing {
            tail += GAP_Y + PREVIEW_EDIT_BTN_ROW;
        }
        if meta.is_some() {
            tail += PREVIEW_META_TAIL;
        }
        let head_used = ui.cursor().top() - panel_top;
        let content_h = (ui.max_rect().height() - head_used - tail).max(1.0);

        if editing {
            // 编辑模式：多行编辑框占满内容区（扣除沉底按钮行）
            let editor_h = (content_h - PREVIEW_EDIT_BTN_ROW).max(1.0);
            ui.allocate_ui(egui::vec2(ui.available_width(), editor_h), |ui| {
                egui::ScrollArea::vertical()
                    .auto_shrink([false, false])
                    .show(ui, |ui| {
                        egui::TextEdit::multiline(&mut self.edit_buffer)
                            .desired_width(ui.available_width())
                            .show(ui);
                    });
            });
            // 保存/取消按钮行：固定高、右对齐、垂直居中（随元信息一起沉底）
            ui.allocate_ui(
                egui::vec2(ui.available_width(), PREVIEW_EDIT_BTN_ROW),
                |ui| {
                    ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                        if ui
                            .button(crate::i18n::t(lang, crate::i18n::Key::EditSave))
                            .clicked()
                        {
                            self.commit_edit();
                        }
                        if ui
                            .button(crate::i18n::t(lang, crate::i18n::Key::EditCancel))
                            .clicked()
                        {
                            self.cancel_edit();
                        }
                    });
                },
            );
        } else if vi.is_none() {
            // 无选中：占位文案（无元信息沉底组，占位自然置于顶部）
            ui.label(
                egui::RichText::new(crate::i18n::t(lang, crate::i18n::Key::PreviewNone)).weak(),
            );
        } else {
            // 取绘制所需数据：文本克隆（绕开借用冲突），图片经纹理缓存访问（不克隆 rgba）
            let text: Option<String> = vi.and_then(|i| match &self.items[i].kind {
                ItemKind::Text { text } => Some(text.clone()),
                ItemKind::Image { .. } => None,
            });
            let tex: Option<egui::TextureHandle> = match vi {
                Some(i) if matches!(self.items[i].kind, ItemKind::Image { .. }) => {
                    self.preview_texture_for(i, ui.ctx())
                }
                _ => None,
            };
            if let Some(text) = text {
                // 内容区撑满剩余空间且支持滚动（需求 1）：ScrollArea 内全量逐行渲染，
                // 每行横向截断省略，竖向超出可滚动查看；行距用 item_spacing 补足目标
                // 倍率（egui 多行 Label 行距固定为主字体 metrics，无行距 API），
                // 该修改只作用于滚动区内部，不影响沉底组间距与预算
                let row_height = ui.ctx().fonts_mut(|f| {
                    f.row_height(&egui::FontId::proportional(PREVIEW_FONT_SIZE))
                });
                let line_spacing = preview_line_spacing(row_height, PREVIEW_FONT_SIZE);
                ui.allocate_ui(egui::vec2(ui.available_width(), content_h), |ui| {
                    egui::ScrollArea::vertical()
                        .auto_shrink([false, false])
                        .show(ui, |ui| {
                            ui.spacing_mut().item_spacing.y = line_spacing;
                            for line in text.lines() {
                                ui.add(
                                    egui::Label::new(
                                        egui::RichText::new(line).size(PREVIEW_FONT_SIZE),
                                    )
                                    .truncate(),
                                );
                            }
                        });
                });
            } else if let Some(tex) = tex {
                // 大图预览：等比缩放画在内容区顶部（宽与高均不超出，不放大、不滚动）。
                // allocate_exact_size 一次性占满 content_h——父级光标推进恒等于
                // content_h，元信息沉底不受图片实际高度影响。不能用 allocate_ui 包
                // 小图：它是"至少"语义，父级光标按内容实际高度推进，块会收缩，
                // 元信息就会跟着图片走（ScrollArea 因 auto_shrink(false) 恒占满，
                // 所以文本分支沉底正常、图片分支此前不行）
                let (rect, _) = ui.allocate_exact_size(
                    egui::vec2(ui.available_width(), content_h),
                    egui::Sense::hover(),
                );
                let (w, h) = (tex.resolution()[0] as f32, tex.resolution()[1] as f32);
                let scale = (rect.width() / w).min(content_h / h).min(1.0);
                let size = egui::vec2(w * scale, h * scale);
                let uv = egui::Rect::from_min_size(egui::Pos2::ZERO, egui::vec2(1.0, 1.0));
                ui.painter().image(
                    tex.id(),
                    egui::Rect::from_min_size(rect.left_top(), size),
                    uv,
                    egui::Color32::WHITE,
                );
            } else {
                // 预览图不可用：整块占满内容区（元信息沉底位置恒定），提示文本画在块顶
                let (rect, _) = ui.allocate_exact_size(
                    egui::vec2(ui.available_width(), content_h),
                    egui::Sense::hover(),
                );
                ui.painter().text(
                    rect.left_top(),
                    egui::Align2::LEFT_TOP,
                    crate::i18n::t(lang, crate::i18n::Key::PreviewImageUnavailable),
                    egui::FontId::proportional(PREVIEW_FONT_SIZE),
                    ui.visuals().weak_text_color(),
                );
            }
        }

        // 元信息沉底：分隔线 + Grid 固定块高（allocate_ui 强制块高，与预算严格一致）
        if let Some((source, created, updated, count)) = meta {
            ui.separator();
            let source_tex = source
                .as_ref()
                .and_then(|s| self.source_icon_for(&s.bundle_id, ui.ctx()));
            ui.allocate_ui(
                egui::vec2(ui.available_width(), PREVIEW_META_GRID_HEIGHT),
                |ui| {
                    egui::Grid::new("preview_meta")
                        .num_columns(2)
                        .spacing([10.0, 3.0])
                        .show(ui, |ui| {
                            // 来源应用行：应用图标（无来源/采集失败时不画）+ 名称
                            ui.label(
                                egui::RichText::new(crate::i18n::t(
                                    lang,
                                    crate::i18n::Key::MetaSource,
                                ))
                                .weak(),
                            );
                            ui.horizontal(|ui| {
                                if let Some(tex) = source_tex {
                                    ui.add(
                                        egui::Image::new(&tex)
                                            .fit_to_exact_size(egui::vec2(16.0, 16.0)),
                                    );
                                }
                                ui.label(
                                    source
                                        .as_ref()
                                        .map(|s| s.name.clone())
                                        .unwrap_or_else(|| "—".into()),
                                );
                            });
                            ui.end_row();
                            for (label, value) in [
                                (crate::i18n::Key::MetaFirstCopied, created),
                                (crate::i18n::Key::MetaLastCopied, updated),
                                (crate::i18n::Key::MetaCopyCount, count.to_string()),
                            ] {
                                ui.label(
                                    egui::RichText::new(crate::i18n::t(lang, label)).weak(),
                                );
                                ui.label(value);
                                ui.end_row();
                            }
                        });
                },
            );
        }
    }

    /// 底部菜单（Maccy 样式）：清除 / 偏好设置 / 关于 / 退出，右侧快捷键提示。
    /// 返回 true 表示用户点了「退出」。
    fn draw_footer(&mut self, ui: &mut egui::Ui) -> bool {
        let lang = crate::i18n::resolve(self.settings.language);
        let entries = [
            crate::i18n::Key::TrayClear,
            crate::i18n::Key::TraySettings,
            crate::i18n::Key::MenuAbout,
            crate::i18n::Key::TrayQuit,
        ];
        let mut quit = false;
        for (idx, key) in entries.into_iter().enumerate() {
            let (rect, resp) = ui.allocate_exact_size(
                egui::vec2(ui.available_width(), FOOTER_ROW_HEIGHT),
                egui::Sense::click(),
            );
            if resp.hovered() {
                ui.painter()
                    .rect_filled(rect, 4.0, ui.visuals().widgets.hovered.bg_fill);
            }
            let cy = rect.center().y;
            ui.painter().text(
                egui::pos2(rect.left() + 8.0, cy),
                egui::Align2::LEFT_CENTER,
                crate::i18n::t(lang, key),
                egui::FontId::proportional(13.0),
                ui.visuals().text_color(),
            );
            // 右侧快捷键提示（关于无快捷键）
            let sc = FOOTER_SHORTCUTS[idx];
            if !sc.is_empty() {
                ui.painter().text(
                    egui::pos2(rect.right() - 12.0, cy),
                    egui::Align2::RIGHT_CENTER,
                    sc,
                    egui::FontId::proportional(12.0),
                    ui.visuals().weak_text_color(),
                );
            }
            if resp.clicked() {
                match idx {
                    0 => self.clear_unpinned(),
                    1 => self.settings_open = true,
                    2 => open_about(),
                    _ => quit = true,
                }
            }
        }
        quit
    }

    /// 取图片条目纹理：按需读库 + 降采样后上传（内存优化：不缓存原图数据，
    /// 纹理按显示尺寸缩到 max_dim 内，缩略图与预览各自独立缓存）。
    fn image_texture_for(
        &mut self,
        vi: usize,
        ctx: &egui::Context,
        max_dim: f32,
        cache: &mut HashMap<i64, egui::TextureHandle>,
    ) -> Option<egui::TextureHandle> {
        let id = self.items[vi].id;
        if let Some(tex) = cache.get(&id) {
            return Some(tex.clone());
        }
        let ItemKind::Image { .. } = self.items[vi].kind else {
            return None;
        };
        // 列表态不含 BLOB：按需读取，读出即降采样、原图数据立刻释放不回填
        let (rgba, width, height) = match self.store.load_image(id) {
            Ok(Some(data)) => data,
            _ => return None,
        };
        if width == 0 || height == 0 || rgba.len() != width * height * 4 {
            return None;
        }
        let (small, tw, th) = downsample_rgba(&rgba, width, height, max_dim);
        let image = egui::ColorImage::from_rgba_unmultiplied([tw, th], &small);
        let tex = ctx.load_texture(format!("item-{id}-{tw}x{th}"), image, egui::TextureOptions::LINEAR);
        cache.insert(id, tex.clone());
        Some(tex)
    }

    /// 行内缩略图纹理（行高 26px，2x Retina 足够清晰）。
    fn thumb_texture_for(&mut self, vi: usize, ctx: &egui::Context) -> Option<egui::TextureHandle> {
        let mut cache = std::mem::take(&mut self.thumb_textures);
        let tex = self.image_texture_for(vi, ctx, THUMB_MAX_DIM, &mut cache);
        self.thumb_textures = cache;
        tex
    }

    /// 预览面板大图纹理（预览宽 300，max_dim 覆盖高度余量）。
    fn preview_texture_for(&mut self, vi: usize, ctx: &egui::Context) -> Option<egui::TextureHandle> {
        let mut cache = std::mem::take(&mut self.preview_textures);
        let tex = self.image_texture_for(vi, ctx, PREVIEW_MAX_DIM, &mut cache);
        self.preview_textures = cache;
        tex
    }
}

/// 底部菜单右侧快捷键提示（顺序：清除 / 偏好设置 / 关于 / 退出）。
#[cfg(target_os = "macos")]
const FOOTER_SHORTCUTS: [&str; 4] = ["⌥⌘⌫", "⌘,", "", "⌘Q"];
#[cfg(not(target_os = "macos"))]
const FOOTER_SHORTCUTS: [&str; 4] = ["Ctrl+Alt+Del", "Ctrl+,", "", "Ctrl+Q"];

/// RGBA 图片盒式降采样：等比缩小到最长边不超过 `max_dim`（只缩小不放大，小图原样返回）。
/// 内存优化（执行文档 2026-12-09）：纹理按显示尺寸上传，原图数据用完即释放、不常驻内存。
/// 调用方须保证 `rgba.len() == w * h * 4`（与 `texture_for` 的校验共用）。
/// 返回 `(rgba, width, height)`，目标尺寸不小于 1px。
fn downsample_rgba(rgba: &[u8], w: usize, h: usize, max_dim: f32) -> (Vec<u8>, usize, usize) {
    if w == 0 || h == 0 || (w.max(h) as f32) <= max_dim {
        return (rgba.to_vec(), w, h);
    }
    let scale = max_dim / w.max(h) as f32;
    let tw = ((w as f32 * scale).round() as usize).clamp(1, w);
    let th = ((h as f32 * scale).round() as usize).clamp(1, h);
    let mut out = vec![0u8; tw * th * 4];
    for ty in 0..th {
        // 目标行对应的源行范围（盒式均值，至少覆盖 1 行源像素）
        let sy0 = ty * h / th;
        let sy1 = ((ty + 1) * h / th).max(sy0 + 1);
        for tx in 0..tw {
            let sx0 = tx * w / tw;
            let sx1 = ((tx + 1) * w / tw).max(sx0 + 1);
            let (mut r, mut g, mut b, mut a, mut n) = (0u64, 0u64, 0u64, 0u64, 0u64);
            for sy in sy0..sy1 {
                for sx in sx0..sx1 {
                    let o = (sy * w + sx) * 4;
                    r += u64::from(rgba[o]);
                    g += u64::from(rgba[o + 1]);
                    b += u64::from(rgba[o + 2]);
                    a += u64::from(rgba[o + 3]);
                    n += 1;
                }
            }
            let o = (ty * tw + tx) * 4;
            out[o] = (r / n) as u8;
            out[o + 1] = (g / n) as u8;
            out[o + 2] = (b / n) as u8;
            out[o + 3] = (a / n) as u8;
        }
    }
    (out, tw, th)
}

/// 「关于」：用系统默认浏览器打开项目仓库主页。
fn open_about() {    const URL: &str = "https://github.com/Qithking/Swallowpaste";
    #[cfg(target_os = "macos")]
    let _ = std::process::Command::new("open").arg(URL).spawn();
    #[cfg(target_os = "windows")]
    let _ = std::process::Command::new("cmd").args(["/c", "start", "", URL]).spawn();
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    let _ = std::process::Command::new("xdg-open").arg(URL).spawn();
}

/// 毫秒时间戳 → 本地时间显示（预览面板元信息），无效时间戳显示占位符。
fn fmt_time(ms: i64) -> String {
    use chrono::TimeZone;
    chrono::Local
        .timestamp_millis_opt(ms)
        .single()
        .map(|t| t.format("%Y-%m-%d %H:%M").to_string())
        .unwrap_or_else(|| "—".into())
}

/// 预览正文逐行渲染所需的额外间距 = 目标行距（倍率×字号）− 字体固有行高；
/// 固有行高已超目标时补 0（不收紧）。
fn preview_line_spacing(row_height: f32, font_size: f32) -> f32 {
    (PREVIEW_LINE_FACTOR * font_size - row_height).max(0.0)
}

/// 预览文本是否为链接（http/https 开头），用于行首链接图标。
fn is_link_preview(preview: &str) -> bool {
    let p = preview.trim_start();
    p.starts_with("http://") || p.starts_with("https://")
}

/// 预览面板切换图标（仿 SF Symbols sidebar.split）：外框圆角矩形 + 中缝竖线 + 左半区填充。
fn paint_sidebar_icon(p: &egui::Painter, rect: egui::Rect, color: egui::Color32) {
    let r = rect.shrink(2.5);
    let stroke = egui::Stroke::new(1.2, color);
    p.rect_stroke(r, 2.5, stroke, egui::StrokeKind::Inside);
    let split_x = r.left() + r.width() * 0.45;
    p.rect_filled(
        egui::Rect::from_min_max(
            r.left_top() + egui::vec2(1.5, 1.5),
            egui::pos2(split_x - 0.5, r.bottom() - 1.5),
        ),
        1.5,
        color,
    );
}

/// 自绘图标按钮（复刻 Maccy 预览面板顶部工具按钮）。图标由 `paint` 在按钮矩形内矢量绘制
/// （与搜索框放大镜同一策略：避免依赖系统 emoji 字体）；disabled 置灰且不响应点击。
/// 返回是否点击。
fn icon_button(
    ui: &mut egui::Ui,
    size: f32,
    enabled: bool,
    tooltip: &str,
    paint: impl FnOnce(&egui::Painter, egui::Rect, egui::Color32),
) -> bool {
    let (rect, resp) = ui.allocate_exact_size(egui::vec2(size, size), egui::Sense::click());
    let visuals = ui.visuals().clone();
    let fg = if enabled {
        visuals.text_color()
    } else {
        visuals.widgets.inactive.fg_stroke.color
    };
    if enabled && resp.hovered() {
        ui.painter()
            .rect_filled(rect, 4.0, visuals.widgets.hovered.bg_fill);
    }
    // painter_at 限定绘制范围，防止图标溢出按钮矩形
    paint(&ui.painter_at(rect), rect, fg);
    // 先取点击结果（clicked 借用），hover 提示消费 resp
    let clicked = enabled && resp.clicked();
    if enabled {
        resp.on_hover_text(tooltip);
    }
    clicked
}

/// 固定图标（仿 SF Symbols pin）：右上圆头 + 斜向针身指向左下；`slashed` 加删除斜线表示取消固定。
fn paint_pin_icon(p: &egui::Painter, rect: egui::Rect, color: egui::Color32, slashed: bool) {
    let r = rect.shrink(3.0);
    let head = egui::pos2(r.right() - 1.5, r.top() + 1.5);
    let tip = egui::pos2(r.left() + 1.5, r.bottom() - 1.5);
    p.circle_filled(head, 2.6, color);
    p.line_segment([head, tip], egui::Stroke::new(2.0, color));
    if slashed {
        p.line_segment([rect.left_top(), rect.right_bottom()], egui::Stroke::new(1.2, color));
    }
}

/// 编辑图标（仿 SF Symbols pencil）：粗笔身 + 收细笔尖 + 笔尾横挡。
fn paint_pencil_icon(p: &egui::Painter, rect: egui::Rect, color: egui::Color32) {
    let r = rect.shrink(3.0);
    let tail = egui::pos2(r.right() - 2.0, r.top() + 2.0);
    let mid = egui::pos2(r.left() + 4.0, r.bottom() - 4.0);
    let tip = egui::pos2(r.left() + 1.5, r.bottom() - 1.5);
    p.line_segment([tail, mid], egui::Stroke::new(2.4, color));
    p.line_segment([mid, tip], egui::Stroke::new(1.1, color));
    // 笔尾横挡（橡皮端，垂直于笔身的短线）
    p.line_segment(
        [tail + egui::vec2(-1.2, 1.2), tail + egui::vec2(1.2, -1.2)],
        egui::Stroke::new(1.4, color),
    );
}

/// 删除图标（仿 SF Symbols trash）：盖 + 桶身圆角矩形 + 内部两道条纹。
fn paint_trash_icon(p: &egui::Painter, rect: egui::Rect, color: egui::Color32) {
    let r = rect.shrink(2.0);
    let stroke = egui::Stroke::new(1.3, color);
    // 把手 + 盖
    p.line_segment(
        [
            egui::pos2(r.center().x - 2.5, r.top()),
            egui::pos2(r.center().x + 2.5, r.top()),
        ],
        stroke,
    );
    p.line_segment(
        [egui::pos2(r.left(), r.top() + 3.0), egui::pos2(r.right(), r.top() + 3.0)],
        stroke,
    );
    // 桶身
    let body = egui::Rect::from_min_max(
        egui::pos2(r.left() + 2.0, r.top() + 5.5),
        egui::pos2(r.right() - 2.0, r.bottom()),
    );
    p.rect_stroke(body, 2.0, stroke, egui::StrokeKind::Inside);
    // 内部两道条纹
    for fx in [0.38, 0.62] {
        let x = body.left() + body.width() * fx;
        p.line_segment(
            [egui::pos2(x, body.top() + 2.0), egui::pos2(x, body.bottom() - 2.0)],
            stroke,
        );
    }
}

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
fn install_vibrancy(frame: &eframe::Frame) -> bool {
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
fn install_vibrancy(_frame: &eframe::Frame) -> bool {
    false
}

/// 第 n 项直选快捷键提示（macOS ⌘n；其他平台 Ctrl+n），与 Maccy 右侧提示一致。
fn shortcut_hint(n: usize) -> String {
    #[cfg(target_os = "macos")]
    {
        format!("⌘{n}")
    }
    #[cfg(not(target_os = "macos"))]
    {
        format!("Ctrl+{n}")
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
/// 拖动底缘调整列表高度：向下拖（delta>0）增高，clamp 在 [3 行, 上限]。
fn drag_list_height(current: f32, delta_y: f32) -> f32 {
    (current + delta_y).clamp(LIST_MIN_HEIGHT, LIST_MAX_HEIGHT)
}

fn focus_edge_should_hide(was_focused: bool, focused: Option<bool>) -> (bool, bool) {
    let focused = focused.unwrap_or(false);
    (was_focused && !focused, focused)
}

/// 屏幕信息：CG 全局逻辑坐标（主屏左上原点、y 向下）的矩形 + 该屏缩放比。
#[derive(Clone, Copy, Debug, PartialEq)]
struct ScreenInfo {
    rect: egui::Rect,
    scale: f32,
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
fn screen_for_physical_point<'a>(
    screens: &'a [ScreenInfo],
    pt: egui::Pos2,
) -> Option<&'a ScreenInfo> {
    screens
        .iter()
        .find(|s| s.rect.contains(egui::pos2(pt.x / s.scale, pt.y / s.scale)))
}

/// 逻辑点（CG 全局）归属屏幕；都不包含时回退主屏（首屏）。
fn screen_containing<'a>(screens: &'a [ScreenInfo], pt: egui::Pos2) -> Option<&'a ScreenInfo> {
    screens
        .iter()
        .find(|s| s.rect.contains(pt))
        .or_else(|| screens.first())
}

/// 弹层窗口位置（设计文档 §5 + Maccy 托盘对齐样式）：
/// - 热键呼出（from_tray=false）：光标右下偏移 12px；
/// - 托盘呼出（from_tray=true）：锚点为图标左下角，左缘与图标对齐、顶部贴菜单栏下缘。
/// 均 clamp 在锚点所在屏内（窗口完整可见）；屏幕小于窗口时贴屏幕原点。
fn popup_origin(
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
fn cursor_screen_point() -> Option<egui::Pos2> {
    // NSEvent::mouseLocation 为 y 向上坐标（主屏左下角原点），转为 y 向下
    let p = objc2_app_kit::NSEvent::mouseLocation();
    // 主屏 frame 原点为 (0,0)，其 maxY 即屏幕高度（CGRect 无 maxY 方法，手动相加）
    let frame = main_screen().frame();
    let height = frame.origin.y + frame.size.height;
    Some(egui::pos2(p.x as f32, height as f32 - p.y as f32))
}

#[cfg(not(target_os = "macos"))]
fn cursor_screen_point() -> Option<egui::Pos2> {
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
fn screen_infos() -> Option<Vec<ScreenInfo>> {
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
fn screen_infos() -> Option<Vec<ScreenInfo>> {
    None // Windows/Linux 呼出定位留待对应平台实现（MVP 仅 macOS）
}

/// 激活应用（macOS Accessory 应用不被系统自动激活，呼出弹层需主动激活才能聚焦）。
#[cfg(target_os = "macos")]
fn activate_app() {
    if let Some(mtm) = objc2::MainThreadMarker::new() {
        objc2_app_kit::NSApplication::sharedApplication(mtm).activate();
    }
}

#[cfg(not(target_os = "macos"))]
fn activate_app() {}

/// 采集复制来源应用：取当前前台应用（预览面板元信息，设计文档 §4/§5）。
/// 事件在主循环（主线程）处理，AppKit 依赖 MainThreadMarker；
/// 采集失败（无前台应用，如 Swallowpaste 自身聚焦）返回 None。
#[cfg(target_os = "macos")]
fn frontmost_app() -> Option<crate::history::SourceApp> {
    objc2::MainThreadMarker::new()?;
    let app = objc2_app_kit::NSWorkspace::sharedWorkspace().frontmostApplication()?;
    let name = app.localizedName()?.to_string();
    let bundle_id = app.bundleIdentifier()?.to_string();
    Some(crate::history::SourceApp { bundle_id, name })
}

#[cfg(not(target_os = "macos"))]
fn frontmost_app() -> Option<crate::history::SourceApp> {
    None // Windows/Linux 来源采集留待对应平台实现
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
    fn app_with(texts: &[&str]) -> PopupApp {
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
        })
    }

    /// 降采样：4:3 尺寸按最长边缩到 max_dim 内，等比缩到一半。
    #[test]
    fn downsample_scales_proportionally() {
        let rgba = vec![128u8; 8 * 6 * 4];
        let (out, tw, th) = downsample_rgba(&rgba, 8, 6, 4.0);
        assert_eq!((tw, th), (4, 3));
        assert_eq!(out.len(), 4 * 3 * 4);
    }

    /// 降采样：不超过 max_dim 的小图原样返回（不放大）。
    #[test]
    fn downsample_keeps_small_images_unchanged() {
        let rgba = vec![9u8; 4 * 3 * 4];
        let (out, tw, th) = downsample_rgba(&rgba, 4, 3, 16.0);
        assert_eq!((tw, th), (4, 3));
        assert_eq!(out, rgba);
    }

    /// 降采样：纯色区域均值保持纯色（盒式均值正确性）。
    #[test]
    fn downsample_preserves_solid_color() {
        let mut rgba = vec![0u8; 2 * 2 * 4];
        for px in rgba.chunks_exact_mut(4) {
            px.copy_from_slice(&[255, 0, 0, 255]);
        }
        let (out, tw, th) = downsample_rgba(&rgba, 2, 2, 1.0);
        assert_eq!((tw, th), (1, 1));
        assert_eq!(&out[..4], &[255, 0, 0, 255]);
    }

    /// 降采样：混色像素取区域均值（红/蓝各半 → 紫）。
    #[test]
    fn downsample_averages_mixed_pixels() {
        let mut rgba = vec![0u8; 1 * 2 * 4];
        rgba[0..4].copy_from_slice(&[255, 0, 0, 255]);
        rgba[4..8].copy_from_slice(&[0, 0, 255, 255]);
        let (out, tw, th) = downsample_rgba(&rgba, 1, 2, 1.0);
        assert_eq!((tw, th), (1, 1));
        assert_eq!(&out[..4], &[127, 0, 127, 255]);
    }

    /// 降采样：零尺寸输入原样返回（防御，纹理层已过滤无效尺寸）。
    #[test]
    fn downsample_handles_zero_dimensions() {
        assert_eq!(downsample_rgba(&[], 0, 0, 96.0), (Vec::<u8>::new(), 0, 0));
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

    /// 热键串生成：修饰键顺序固定、功能键可单键、字母键须带修饰键、Esc 不映射。
    #[test]
    fn hotkey_string_rules() {
        let cmd_shift = egui::Modifiers {
            shift: true,
            command: true,
            ..egui::Modifiers::default()
        };
        assert_eq!(
            hotkey_string(cmd_shift, egui::Key::C),
            Some("shift+cmd+c".into())
        );
        let none = egui::Modifiers::default();
        // 功能键允许无修饰键
        assert_eq!(hotkey_string(none, egui::Key::F5), Some("f5".into()));
        // 字母键无修饰键拒绝（防误触）
        assert_eq!(hotkey_string(none, egui::Key::C), None);
        // Esc 不映射（录制取消）
        assert_eq!(hotkey_string(cmd_shift, egui::Key::Escape), None);
        // ctrl 组合
        let ctrl_alt = egui::Modifiers {
            ctrl: true,
            alt: true,
            ..egui::Modifiers::default()
        };
        assert_eq!(
            hotkey_string(ctrl_alt, egui::Key::Num7),
            Some("ctrl+alt+7".into())
        );
    }

    /// 链接预览判定：http/https 开头（含前导空白）。
    #[test]
    fn link_preview_detection() {
        assert!(is_link_preview("https://github.com/p0deje/Maccy"));
        assert!(is_link_preview("http://example.com"));
        assert!(is_link_preview("  https://a.b"));
        assert!(!is_link_preview("git@github.com:x/y"));
        assert!(!is_link_preview("普通文本"));
    }

    /// 直选快捷键提示：macOS 显示 ⌘n（其他平台 Ctrl+n）。
    #[test]
    fn shortcut_hint_format() {
        #[cfg(target_os = "macos")]
        assert_eq!(shortcut_hint(1), "⌘1");
        #[cfg(not(target_os = "macos"))]
        assert_eq!(shortcut_hint(9), "Ctrl+9");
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

    /// 预览显示目标：无悬停用选中项；悬停行优先（Maccy hover 预览）；编辑态锁定选中。
    #[test]
    fn preview_target_prefers_hover_and_locks_while_editing() {
        let mut app = app_with(&["a", "b"]);
        app.select_nth(1);
        assert_eq!(app.preview_target(), app.selected);
        app.hover_preview = Some(1); // 与选中项不同
        assert_eq!(app.preview_target(), Some(1), "悬停应优先于选中");
        app.begin_edit();
        assert_eq!(app.preview_target(), app.selected, "编辑态应锁定选中项");
    }

    /// 预览目标下标语义：preview_target 统一返回 items 下标（消费者 self.items[i]）。
    /// selected 是 view 下标，搜索过滤（view ≠ 0..len）后必须经 view 转换，
    /// 否则回落选中项时显示错行。
    #[test]
    fn preview_target_converts_selected_through_view() {
        // 后创建的条目在前：items = [banana, apple2, apple1]
        let mut app = app_with(&["apple1", "apple2", "banana"]);
        app.set_query("apple");
        assert_eq!(app.view, vec![1, 2], "过滤后 view 应为两个 apple 的 items 下标");
        app.select_nth(2); // 第二条可见行 = apple1（items[2]）
        assert_eq!(app.selected, Some(1), "selected 是 view 下标");
        assert_eq!(
            app.preview_target(),
            Some(2),
            "无悬停回落选中项时必须经 view 转换为 items 下标，否则显示错行"
        );
    }

    /// 悬停下标越界防御：列表变化后残留的旧 items 下标必须失效，
    /// 否则 preview_target 的消费者 self.items[i] 会 panic。
    #[test]
    fn preview_target_drops_out_of_range_hover() {
        let mut app = app_with(&["a"]);
        app.hover_preview = Some(5);
        assert_eq!(app.preview_target(), None, "越界悬停下标应失效");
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

    /// 时间格式化：合法时间戳输出含连字符的日期，无效时间戳显示占位符。
    #[test]
    fn fmt_time_formats_or_falls_back() {
        assert!(fmt_time(1_700_000_000_000).contains('-'));
        assert_eq!(fmt_time(i64::MAX), "—");
    }

    /// 预览行距：固有行高不足目标时补差值；已超目标时保持 0（不收紧）。
    #[test]
    fn preview_line_spacing_reaches_target_and_never_shrinks() {
        // 13pt 目标行距 = 1.5 × 13 = 19.5；固有行高（实测）≈ 14.97 → 补 ≈ 4.53
        let spacing = preview_line_spacing(14.96875, PREVIEW_FONT_SIZE);
        assert!((spacing - (PREVIEW_LINE_FACTOR * PREVIEW_FONT_SIZE - 14.96875)).abs() < 1e-4);
        assert!(spacing > 0.0);
        // 固有行高已达标 → 不收紧
        assert_eq!(preview_line_spacing(20.0, PREVIEW_FONT_SIZE), 0.0);
    }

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

    /// 拖动底缘调整列表高度：向下拖增高、向上拖减矮，clamp 到 [3 行, 上限]。
    #[test]
    fn drag_list_height_clamps() {
        let eps = f32::EPSILON;
        // 向下拖 40px 增高
        assert!((drag_list_height(280.0, 40.0) - 320.0).abs() < eps);
        // 向上拖 40px 减矮
        assert!((drag_list_height(280.0, -40.0) - 240.0).abs() < eps);
        // 下限：至少 3 行
        assert!((drag_list_height(100.0, -500.0) - LIST_MIN_HEIGHT).abs() < eps);
        // 上限
        assert!((drag_list_height(700.0, 500.0) - LIST_MAX_HEIGHT).abs() < eps);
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
