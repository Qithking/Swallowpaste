//! 预览面板视图：工具栏、标题、内容预览、元信息沉底与编辑模式。

use super::*;

impl PopupApp {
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
    pub(crate) fn draw_preview_panel(&mut self, ui: &mut egui::Ui, lang: crate::i18n::Lang) {
        let panel_top = ui.min_rect().top();
        self.draw_toolbar(ui);
        ui.separator();

        let vi = self.preview_target();
        let editing = self.editing;

        // 需求 3：预览面板中间部分只显示复制内容，不存在标题与内容的区分，
        // 只有一份复制内容。原标题区（文本首行粗体大字）已移除，内容区直接显示全文。

        // 元信息：来源应用（带图标）/ 首次复制 / 上次复制 / 复制次数 / 文件大小（仅文件类），沉底到面板底部。
        // 先拷贝元数据，避开 items 不可变借用与图标纹理缓存的 &mut self 冲突
        let meta = vi.map(|i| {
            let file_size: Option<u64> = match &self.items[i].kind {
                ItemKind::File { size, .. } => Some(*size),
                _ => None,
            };
            (
                self.items[i].source_app.clone(),
                fmt_time(self.items[i].created_at),
                fmt_time(self.items[i].updated_at),
                self.items[i].copy_count,
                file_size,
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
            // 文件类条目在内容区显示文件路径（需求 2：列表中显示省略路径，预览面板显示完整路径）
            let text: Option<String> = vi.and_then(|i| match &self.items[i].kind {
                ItemKind::Text { text } => Some(text.clone()),
                ItemKind::Image { .. } => None,
                ItemKind::File { path, .. } => Some(path.clone()),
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
        if let Some((source, created, updated, count, file_size)) = meta {
            ui.separator();
            let source_tex = source
                .as_ref()
                .and_then(|s| self.source_icon_for(&s.bundle_id, ui.ctx()));
            // 文件类条目多一行文件大小，Grid 预留高度增加一行
            let grid_h = if file_size.is_some() {
                PREVIEW_META_GRID_HEIGHT + 18.0
            } else {
                PREVIEW_META_GRID_HEIGHT
            };
            ui.allocate_ui(
                egui::vec2(ui.available_width(), grid_h),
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
                            // 文件大小行（仅文件类条目）
                            if let Some(size) = file_size {
                                ui.label(
                                    egui::RichText::new(crate::i18n::t(
                                        lang,
                                        crate::i18n::Key::MetaFileSize,
                                    ))
                                    .weak(),
                                );
                                ui.label(fmt_file_size(size));
                                ui.end_row();
                            }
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

/// 文件大小人类可读格式（预览面板元信息，需求 1）。
/// < 1 KiB 显示字节；< 1 MiB 显示 KiB；< 1 GiB 显示 MiB；否则显示 GiB。
fn fmt_file_size(bytes: u64) -> String {
    const KIB: u64 = 1024;
    const MIB: u64 = KIB * 1024;
    const GIB: u64 = MIB * 1024;
    if bytes < KIB {
        format!("{bytes} B")
    } else if bytes < MIB {
        format!("{:.1} KiB", bytes as f64 / KIB as f64)
    } else if bytes < GIB {
        format!("{:.1} MiB", bytes as f64 / MIB as f64)
    } else {
        format!("{:.1} GiB", bytes as f64 / GIB as f64)
    }
}

/// 预览正文逐行渲染所需的额外间距 = 目标行距（倍率×字号）− 字体固有行高；
/// 固有行高已超目标时补 0（不收紧）。
fn preview_line_spacing(row_height: f32, font_size: f32) -> f32 {
    (PREVIEW_LINE_FACTOR * font_size - row_height).max(0.0)
}

/// 预览文本是否为链接（http/https 开头），用于行首链接图标。
pub(crate) fn is_link_preview(preview: &str) -> bool {
    let p = preview.trim_start();
    p.starts_with("http://") || p.starts_with("https://")
}

#[cfg(test)]
mod tests {
    use super::*;
    use super::super::tests::app_with;

    /// 链接预览判定：http/https 开头（含前导空白）。
    #[test]
    fn link_preview_detection() {
        assert!(is_link_preview("https://github.com/p0deje/Maccy"));
        assert!(is_link_preview("http://example.com"));
        assert!(is_link_preview("  https://a.b"));
        assert!(!is_link_preview("git@github.com:x/y"));
        assert!(!is_link_preview("普通文本"));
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

    /// 文件大小格式化（需求 1 预览面板元信息）。
    #[test]
    fn fmt_file_size_formats_correctly() {
        assert_eq!(fmt_file_size(0), "0 B");
        assert_eq!(fmt_file_size(512), "512 B");
        assert_eq!(fmt_file_size(1024), "1.0 KiB");
        assert_eq!(fmt_file_size(1536), "1.5 KiB");
        assert_eq!(fmt_file_size(1_048_576), "1.0 MiB");
        assert_eq!(fmt_file_size(1_073_741_824), "1.0 GiB");
        assert_eq!(fmt_file_size(2_500_000), "2.4 MiB");
    }
}
