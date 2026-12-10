# fix: 第九轮——悬停跨行闪动 / 主列恒宽 / 预览面板结构

Date: 2026-12-10
Status: FIXED
Mode: dev-fix 默认模式（TDD red→green→red + stash 反证）

## Triage

- **Symptom**（用户原文四点）：
  1. 鼠标经过复制列表还是会闪动（第八轮只修了同值悬停，跨行移动仍闪）
  2. 主界面的宽度在任何时候不变
  3. 点击预览按钮基于主界面向左扩展 300 宽度面板，不改变主界面复制列表等内容的宽度
  4. 预览面板不显示标题，直接显示内容，不要编辑按钮，放复制按钮和删除按钮
- **Expected**：跨行悬停零重建；主列恒 350；预览开 = 主列 350 + 左侧预览列 300；预览面板 = 工具栏（复制/删除）+ 内容 + 元数据
- **Repro 起点**：鼠标在复制列表行间移动；点击预览展开按钮
- **Environment**：nsgo v0.5.0（base.List 原生选中机制 + Style.Color 继承）
- **First seen**：第八轮修复后（同值悬停已不闪，跨行仍闪）
- **Severity**：影响功能（闪动/布局不符需求）

## Reproduce（红灯）

internal/ui/popup_reactive_test.go 新增 3 测试，修复前全部稳定 RED：

| 测试 | 断言 | 修复前现象 |
|---|---|---|
| TestHoverAcrossRowsKeepsRowNodes | 跨行悬停后未选中行文字 NodeID 不变 | NodeID 变化（行内容重建） |
| TestMainColumnFixedWidth | 预览关/开主列恒 350、预览列恒 300 | mainColumn 缺失/宽度不符 |
| TestPreviewPanelStructure | 无标题（摘要文本仅 1 处）、有 id:previewCopy / id:previewDelete | 2 处摘要文本、按钮缺失 |

## Hypotheses（侦察确认，置信度 H）

- **H1（问题1）**：第八轮仅跳过同值 SetCursor；跨行移动 = 每行一次不同值 SetCursor，而 `buildRow`/`buildFileRow`/`buildImageRow` 在行内容 `core.Dynamic` 内反应式读 `selector.Cursor()`（计算选中态文字颜色）→ 光标一动**全列表行内容重建**（原生文字视图重建 = 肉眼闪动）。而 base.List 行选中本有原生零重建机制：cell `v.Selected` 走 bindBool（list.go:389）、`PartStates` 走 renderEffect（tree.go:2139，仅重设样式），ItemStyleFunc 的 `Selected` 子样式原生切换。**confirmed**（第八轮同值跳过即可消除静止闪动的既有事实 + 代码路径一致）。
- **H2（问题2+3）**：主列无固定宽（预览关无宽、预览开 FlexGrow）+ FitContent 按内容自然宽取面板宽 → 主列宽度随内容/预览态变化。**confirmed**（代码 + RED 测试宽度不符）。
- **H3（问题4）**：buildPreview 顶部为「标题 + 编辑按钮」行。**confirmed**（RED 测试结构断言）。

## Root cause & Fix

1. **问题1**（popup.go）：文字颜色交给原生机制——ItemStyleFunc 普通样式加 `Color: textPrimary`、`Selected` 子样式加 `Color: accentText`（Style.Color「inherited by descendants that set none」，core/style.go:201）；`buildRow`/`buildFileRow`/`buildImageRow` 去掉 `selector.Cursor()` 读取与显式文字色（Text 不设 Color 走继承）；`filePreviewNode` 去掉 selected 参数、图标恒辅助色；徽章恒 `textBadge` 灰；删除 `rowColors`。
2. **问题2+3**（popup.go buildContent）：主列包进固定宽 `Width: PopupWidth(350)` 的 `TestID: mainColumn` 容器（两种预览态共用）；预览开 = Row[预览列 300, 主列 350]，root maxWidth 350/650；主列宽度任何时刻不变，预览开仍经 leftAlignedAnchor 向左扩展（第八轮机制不变）。
3. **问题4**（popup.go buildPreview）：删除标题行与编辑按钮；顶部右对齐工具栏 = 复制按钮（`lucide.Copy`，performAction actionCopy 后关面板）+ 删除按钮（`lucide.Trash`，复用 deleteSelected——预览跟随光标，语义一致）；previewBody 直接显示内容；previewMeta 保留；编辑器 Dialog 代码保留（仅按钮入口移除，最小外科手术，openEditor 成无调用者方法）。

## Defense-in-depth

默认模式跳过。

## Verify

- red→green→red：3 测试 RED → 修复 GREEN → stash popup.go（撤实现保测试）RED → 恢复 GREEN ✓
- `go build ./...` ✓ / `go vet ./...` ✓ / `go test ./...` 8 包全绿 ✓
- 测试版 /tmp/SwallowpasteTest.app 已重启，待用户目测验收（4 项见 .work/待办计划.md）

## Test adaptations（非语义）

- newTestPopupState 补 `PopupWidth: 350`（主列固定宽依赖该默认值；真实路径 settings.Load 提供）
- TestPreviewFollowsHover / TestPreviewPanelStructure 补 `Resize(800, 600)`（预览开总宽 650，nsgotest 默认视口不足，真实面板经 FitContent 恒为 650）

## 已知取舍

- 徽章颜色不再区分选中态（恒灰）——彻底消除行内容对光标的反应式依赖（问题1 根因），选中行蓝底灰徽章对比度可接受
- `openEditor`/`buildEditorDialog` 保留但按钮入口移除（用户仅要求预览面板不放编辑按钮；编辑器能力未来可从其他入口触发）
