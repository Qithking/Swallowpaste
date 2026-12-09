//! 弹层主视图：单行条目绘制、底部菜单、窗口尺寸同步与拖拽调高。

use super::preview_view::is_link_preview;
use super::*;

impl PopupApp {
    /// 窗口尺寸随列表行数与预览展开状态自适应（与 window_width/height 同一公式）。
    /// pending_viewport_size 滞后保护（防闪动）：刚发过 resize 命令但 egui 尚未
    /// 感知到新尺寸（screen_rect 仍是旧值）时不回发，等新尺寸生效后解除保护。
    pub(crate) fn sync_window_size(&mut self, ctx: &egui::Context) {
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
    pub(crate) fn draw_row(&mut self, ui: &mut egui::Ui, pos: usize, vi: usize) {
        let is_selected = self.selected == Some(pos);
        let pinned = self.items[vi].pinned;
        let preview = self.items[vi].preview.clone(); // 克隆以避免与后续可变借用冲突
        let is_image = matches!(self.items[vi].kind, ItemKind::Image { .. });
        let is_file = matches!(self.items[vi].kind, ItemKind::File { .. });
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
            } else if is_file {
                // 文件类型：F 字母标记（区别于文本类的 T）
                ui.painter().text(
                    icon_center,
                    egui::Align2::CENTER_CENTER,
                    "F",
                    egui::FontId::proportional(11.0),
                    hint_color,
                );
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

    /// 底部菜单（Maccy 样式）：清除 / 偏好设置 / 关于 / 退出，右侧快捷键提示。
    /// 返回 true 表示用户点了「退出」。
    pub(crate) fn draw_footer(&mut self, ui: &mut egui::Ui) -> bool {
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
}

/// 底部菜单右侧快捷键提示（顺序：清除 / 偏好设置 / 关于 / 退出）。
#[cfg(target_os = "macos")]
const FOOTER_SHORTCUTS: [&str; 4] = ["⌥⌘⌫", "⌘,", "", "⌘Q"];
#[cfg(not(target_os = "macos"))]
const FOOTER_SHORTCUTS: [&str; 4] = ["Ctrl+Alt+Del", "Ctrl+,", "", "Ctrl+Q"];

/// 「关于」：用系统默认浏览器打开项目仓库主页。
fn open_about() {    const URL: &str = "https://github.com/Qithking/Swallowpaste";
    #[cfg(target_os = "macos")]
    let _ = std::process::Command::new("open").arg(URL).spawn();
    #[cfg(target_os = "windows")]
    let _ = std::process::Command::new("cmd").args(["/c", "start", "", URL]).spawn();
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    let _ = std::process::Command::new("xdg-open").arg(URL).spawn();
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

/// 拖动底缘调整列表高度：向下拖（delta>0）增高，clamp 在 [3 行, 上限]。
pub(crate) fn drag_list_height(current: f32, delta_y: f32) -> f32 {
    (current + delta_y).clamp(LIST_MIN_HEIGHT, LIST_MAX_HEIGHT)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 直选快捷键提示：macOS 显示 ⌘n（其他平台 Ctrl+n）。
    #[test]
    fn shortcut_hint_format() {
        #[cfg(target_os = "macos")]
        assert_eq!(shortcut_hint(1), "⌘1");
        #[cfg(not(target_os = "macos"))]
        assert_eq!(shortcut_hint(9), "Ctrl+9");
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
}
