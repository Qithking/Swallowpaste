//! 弹层工具栏/操作按钮的矢量图标绘制（避免依赖系统 emoji 字体）。

use eframe::egui;

/// 预览面板切换图标（仿 SF Symbols sidebar.split）：外框圆角矩形 + 中缝竖线 + 左半区填充。
pub(crate) fn paint_sidebar_icon(p: &egui::Painter, rect: egui::Rect, color: egui::Color32) {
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
pub(crate) fn icon_button(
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
pub(crate) fn paint_pin_icon(p: &egui::Painter, rect: egui::Rect, color: egui::Color32, slashed: bool) {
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
pub(crate) fn paint_pencil_icon(p: &egui::Painter, rect: egui::Rect, color: egui::Color32) {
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
pub(crate) fn paint_trash_icon(p: &egui::Painter, rect: egui::Rect, color: egui::Color32) {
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
