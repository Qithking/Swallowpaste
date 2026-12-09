# Bug: 预览元信息未沉底 + 展开后列表右缘被裁（修复无效复盘）

> Status: FIXED
> Mode: default
> Severity: functional
> Author: user
> Last updated: 2026-12-09

## Symptom

上一轮修复合入后用户实机运行反馈「还是一样的问题啥都没有解决」：
① 图片预览时来源应用等元信息不沉底、跟随内容移动；② 展开面板后右侧列表快捷键列被窗口裁切。

## Expected

元信息固定在预览面板最底部；展开后列表区宽度与收起态一致（334），右缘完整。

## Reproduction

- 步骤：展开预览面板 → 悬停/选中图片项 → 观察元信息位置与列表右缘
- 测试位置：`src/app.rs` tests::list_width_stays_constant_when_preview_expands
- 复现稳定性：修复前测试稳定失败（350.0 ≠ 334.0），非 flaky

## Hypotheses & diagnosis

| # | Hypothesis | Verdict | Evidence |
|---|---|---|---|
| H1 | 用户运行的二进制早于修复代码（旧构建） | **confirmed（问题 1 根因）** | `stat` 对比：src/app.rs mtime 21:52:15，target/debug/swallowpaste 21:43——二进制比源码旧 9 分钟 |
| H2 | 上一轮问题 2 修复公式错误：窗口加宽 2×GAP_X 正确，但列表宽度公式 `available − 306` 未同步扣除间距，把补偿的 16px 又吃回去，总占宽恒超内容区 16px | **confirmed（问题 2 根因）** | 新回归测试修复前 RED：expanded=350.0 vs collapsed=334.0，差值恰为 2×GAP_X |
| H3 | 图片分支沉底代码本身有缺陷 | eliminated | 逐行复核 L1239/L1254 allocate_ui(content_h) 与 L1161 content_h 公式，head 实测 + tail 预算逻辑自洽，未发现新缺陷 |

## Root cause

两个独立原因叠加造成「啥都没有解决」的观感：
1. **旧构建**：修复代码写入（21:52）晚于用户构建运行（21:43），问题 1 的修复根本没被执行。
2. **公式错误**：展开总宽 672（350+6+300+2×8）补偿了两处 item_spacing.x，但列表宽公式仍减 `PREVIEW_SEPARATOR_WIDTH + PREVIEW_WIDTH`（306）→ 列表块从 334 变 350，总占宽 322+350=672 > 内容区 656，仍超裁 16px——修复前后视觉完全相同。

## Fix

- 改动文件：`src/app.rs` L545-563（list_width 方法）、L1890-1894（绘制侧改调方法）、L2459-2476（回归测试）
- 一句话：把列表区宽度公式提取为 `list_width(available, expanded)`（展开时扣除 分隔线+预览面板+2×GAP_X），绘制侧与测试共用同一公式

## Verification

- V-1: 修复前 `cargo test list_width_stays_constant` → RED（350.0 ≠ 334.0）✓
- V-2: 修复后该测试 → GREEN ✓（red-first 顺序，等效 Step 7b stash 反向证明）
- V-3: 全量 `cargo test` → 80 passed / 0 failed ✓

## Regression test

- 路径：`src/app.rs` tests::list_width_stays_constant_when_preview_expands
- 名称：list_width_stays_constant_when_preview_expands（展开后列表区宽度必须与收起态一致）

## Pattern analysis

| 搜索方式 | 命中数 | 是否同类隐患 |
|---|---|---|
| `grep -n "available_width() -" src/app.rs` | 若干 | 否——其余均为单栏内的正常扣减，不涉及跨元素 spacing 预算 |

布局宽度/高度预算与绘制不一致是本仓已知风险模式（此前 footer/搜索块高度预算同型缺陷），本次把公式收敛到单一方法 `list_width` 降低再次漂移的概率。

## Open questions / Follow-ups

- 问题 1（沉底）无需改代码，用户重新构建后验证即可。
- 教训：GUI 布局「宽度/高度预算恒等式」应有回归测试锁定；本轮已为列表宽度建立，高度预算（window_height）已有 popup_height 测试覆盖。
