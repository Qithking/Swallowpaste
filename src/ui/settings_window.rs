//! 设置窗口 UI（deferred viewport 回调）：Grid 表单、热键录制与语言切换。

use crate::events::{AppEvent, EventSender};
use crate::services::settings::Settings;
use eframe::egui;

/// 设置窗口的 viewport id（hash 稳定，跨帧一致）。
pub(crate) fn settings_viewport_id() -> egui::ViewportId {
    egui::ViewportId::from_hash_of("settings")
}

/// 设置窗口跨帧共享状态（deferred viewport 回调经 Arc<Mutex> 访问）。
pub(crate) struct SettingsUi {
    pub(crate) settings: Settings,
    /// 热键录制中：下一个按键（Esc 除外）成为新热键
    pub(crate) recording: bool,
    /// 解析后的界面语言（Auto 已解析，供窗口文案即时切换）
    pub(crate) lang: crate::i18n::Lang,
    pub(crate) tx: EventSender,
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
pub(crate) fn settings_viewport_ui(
    ui: &mut egui::Ui,
    state: &std::sync::Arc<std::sync::Mutex<SettingsUi>>,
) {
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
                        (crate::services::settings::Language::Auto, crate::i18n::Key::LangAuto),
                        (crate::services::settings::Language::Zh, crate::i18n::Key::LangZh),
                        (crate::services::settings::Language::En, crate::i18n::Key::LangEn),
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
fn lang_display(setting: crate::services::settings::Language, resolved: crate::i18n::Lang) -> String {
    let t = |k| crate::i18n::t(resolved, k);
    match setting {
        crate::services::settings::Language::Auto => t(crate::i18n::Key::LangAuto).to_string(),
        crate::services::settings::Language::Zh => t(crate::i18n::Key::LangZh).to_string(),
        crate::services::settings::Language::En => t(crate::i18n::Key::LangEn).to_string(),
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

#[cfg(test)]
mod tests {
    use super::*;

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
}
