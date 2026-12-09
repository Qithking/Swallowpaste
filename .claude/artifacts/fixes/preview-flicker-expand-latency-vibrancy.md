# Fix: 预览闪动/移出清空 + 展开响应迟钝 + 毛玻璃透明度

**Status: FIXED**（89 项测试全过；GUI 效果待用户重新构建实机验证）
**Date: 2026-12-09** | **Mode: dev-fix 默认** | 文件：src/app.rs（单文件）

## Triage

- **Symptom**（用户原话三条）：1. 点击展开图标响应比较慢；2. 展开预览面板后鼠标在复制列表上移动时面板内容闪动，且鼠标移出列表时预览应保持最后悬停项、不能置空；3. 面板透明度不高，与 macOS 实际毛玻璃差异大。
- **Repro 起点**：呼出弹层 → 展开预览 → 鼠标滑过列表行 / 移出列表；观察展开点击响应与面板观感。
- **Severity**：影响功能（闪动/状态丢失）+ 视觉（毛玻璃）+ 交互（响应延迟）。

## Reproduce（failing test 入仓，RED 实证）

| 测试 | RED 证据 |
|---|---|
| `preview_target_converts_selected_through_view` | 断言 Some(2) 实得 Some(1)——过滤后回落选中项显示错行（索引混用实锤） |
| `preview_target_drops_out_of_range_hover` | 断言 None 实得 Some(5)——越界悬停下标未防御（消费者 `self.items[i]` 会 panic） |
| `clear_color_transparent_only_with_vibrancy` | 断言 [0,0,0,0] 实得 [0.031,0.031,0.031,0.706]（= rgba(8,8,8,180)，eframe 默认 70% 不透明清屏） |

「每帧重置 hover_preview」与「release 触发」位于 egui 绘制闭包内，无法单测，靠实机验证。

## Root Cause（逐个，代码实证）

1. **问题 2 闪动+移出清空**：列表块开头每帧 `hover_preview = None`，仅行 hovered 时重标记——鼠标经过行间空隙/移出列表的帧无任何行 hovered → 预览回落 selected（≠ 最后悬停行）→ 行间移动时在悬停行与选中项间来回跳变（闪动）；从未点击时 selected=None → 移出列表即置空。
2. **问题 2 伴随缺陷（索引混用）**：`preview_target` 返回 `hover_preview.or(selected)`——hover 存 items 下标、selected 存 view 下标，消费者 `self.items[i]` 按 items 下标用。无过滤时 view 恒等 0..len 不暴露；搜索过滤后回落选中项显示错行。
3. **问题 1 展开慢**：`bresp.clicked()` 在 pointer release 才触发，白等人工按住时长（~100ms+）。
4. **问题 3 毛玻璃偏淡**：eframe 0.38 `App::clear_color` 默认返回 rgba(8,8,8,180)（约 70% 不透明深色），glow 后端每帧 GL 清屏层叠在 NSVisualEffectView（毛玻璃）上方 → 系统材质被明显淡化。install_vibrancy 实现本身完整无缺陷。

## Fix

全部在 src/app.rs：

1. 删除列表块开头每帧 `self.hover_preview = None`（悬停行由列表行按当前鼠标覆盖；列表重建时由 apply_filter 统一失效）→ 鼠标经行间空隙/移出列表保持最后悬停项，消除回落跳变（问题 2）。
2. `preview_target` 统一返回 items 下标：selected 经 `view.get(s).copied()` 转换 + hover 越界 `filter(|&vi| vi < self.items.len())`（问题 2 伴随缺陷）。
3. `apply_filter` 末尾清 `hover_preview`（view 重建后旧悬停下标对应关系失效）。
4. 展开按钮改 press 边沿触发：新增 `sidebar_btn_down: bool` 字段，`is_pointer_button_down_on()` + 上帧状态做边沿检测替换 `clicked()`——按下即展开，不等 release（问题 1）。
5. `PopupApp` 覆写 `clear_color`：vibrancy_installed → `[0,0,0,0]` 全透明（毛玻璃完整透出）；未安装保留 eframe 默认兜底（问题 3）。
6. 连带必需：clear_color 对所有 viewport 全局生效 → 设置窗口 viewport 加 `.with_transparent(true)` 并在 `settings_viewport_ui` 自画不透明 panel_fill 底色，防止不透明窗口取 RGB(0,0,0) 渲染黑底回归。

## Verify

- RED：3 新测试按预期失败（见上表）。
- GREEN：修复后 `cargo test` **89 项全过、零警告**（86 基线 + 3 新）。
- 待实机验证：展开点击按下即响应；行间滑动/移出列表预览不闪动、保持最后悬停项；毛玻璃观感接近原生；设置窗口无黑底。

## RCA / 备注

- 问题 1 的 macOS 窗口服务器 resize 往返（InnerSize+OuterPosition 两次提交）无法原子，代码层面已无可消除部分；press 边沿已消除人工按住延迟。
- 问题 3 若透明清屏后观感仍与原生有差距，下一杠杆是材质对比（当前 Popover，Maccy 为 NSMenu 形态可用 Menu 材质）——待实机反馈再议。
- 本轮工作区内另一条需求线「内存优化（图片惰性加载+降采样）」的半成品编译破损，经用户确认后在并行会话中自行收尾完成（86 项基线全过），本轮修复从其可编译基线开始。
