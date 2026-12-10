# Round 8 — 悬停闪动 / 预览向左扩展 / 宽度调整

Status: FIXED & VERIFIED
日期: 2026-12-10
分支: go（HEAD 0f0db05）

## Triage

- **Symptom**: ① 鼠标悬停复制列表项时主界面内容闪动；② 预览展开时主界面跟着移动（期望主界面不动、预览向左扩展）；③ 主界面宽应为 350、预览面板宽应为 300（当前 450/190）
- **Expected**: 静止悬停无重渲染；主列左缘始终与菜单图标左缘重合，预览列向左扩展；宽 350+300
- **Repro 起点**: 打开面板 → 悬停列表行（静止）；点击预览展开按钮
- **Environment**: macOS + nsgo v0.5.0
- **First seen**: 第七轮引入悬停跟随（OnMouseEnter→SetCursor）与左对齐后
- **Severity**: 影响体验（视觉闪动 / 布局移动）

## Reproduce（TDD 红灯）

- `TestHoverSameRowSkipsCursorUpdate`（popup_reactive_test.go）：probe Dynamic 跟踪读 `selector.Cursor()`（version），同值悬停后计数 2→3 = RED（运行时复现）
- `TestLeftAlignedAnchorPreviewExtend`：3 参签名不存在 = 编译 RED
- `TestPreviewColumnWidth`（previewWidthPt==300）/ `TestDefault`（PopupWidth==350）= 断言 RED

## Root cause

1. **闪动**: base/selection.go:119-124 `SetCursor` 无条件 `changed()` bump version（**同值也通知**）；hoverFollow 不做同值判断。行选中态/预览内容全列表 tracked 读 version → 一次同值 SetCursor 全列表重渲染；静止悬停重复 mouseEntered 即反复触发（闪动）。
2. **主列移动**: refit（core/tree.go `fitted`→WindowFitSize）只发新尺寸，平台按 ShowAt 记忆锚点重摆（driver/services.go:187「keeping the edge it is placed by」）——650 宽面板沿 icon 居中 → 主列右移 150；showAligned 也只传 panelW=PopupWidth（未含预览列）。
3. **宽度**: settings 默认 PopupWidth=450、previewWidthPt=190；且 PanelOptions.Width 是 FitContent 钳制上限（fitted: `min(内容, fit)`），不抬上限预览开会钳回主列宽挤压主界面。

## Fix（外科手术式）

| 问题 | 改动 |
|---|---|
| 1 | hoverFollow 开头同值跳过 `if p.selector.Cursor() == it.ID { return }` |
| 2 | `leftAlignedAnchor(icon, panelW, leftExtend)`：`anchor.X = icon.X - extend + (panelW-iconW)/2`；`panelMetrics()` 按预览态给 (主列宽+预览列宽, previewW)；新增 `togglePreview()`（Set 后立即按新宽度 ShowAt 重摆锚点），按钮 / ⌃Space / 自动展开三条路径统一走它 |
| 3 | settings 默认 PopupWidth 350；previewWidthPt 300；buildContent maxWidth 基数 350（预览开=650）；PanelOptions.Width 上限 = PopupWidth+previewWidthPt |

## Verify（red→green→red 三步）

- RED：3 个新测试 + settings 断言失败（hover 为运行时 RED 2→3 次）
- GREEN：逐批修复后 `go build ./...` + `go vet ./...` 零告警 + `go test ./...` 8 包全绿
- 反向 RED（Step 7b）：`git stash push -- internal/ui/popup.go internal/settings/settings.go` 保留测试 → ui 编译 RED + settings 断言 RED → pop → GREEN（测试确证抓到 bug）

## 备注

- `TestLeftAlignedAnchor`（第七轮）适配 3 参签名（extend=0，语义不变）
- 预览关闭态面板=主列宽 350（内容 MaxWidth 决定，上限 650 仅钳预览开）；锚点偏移推导见 popup.go leftAlignedAnchor 注释
- 无 defense-in-depth（默认模式，跳过）；无 git 提交（用户决策）
