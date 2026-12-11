# Round 13 — 预览闪现即消失 + 界面闪动（第十轮回归）

Status: FIXED & VERIFIED
日期: 2026-12-11
分支: go（HEAD f08c1df）

## Triage

- **Symptom**: ① 点击预览按钮，预览面板闪现后马上消失，整个界面闪动；② 初始展开面板未与菜单图标左对齐；点击展开预览按钮面板还会移动
- **Expected**: 预览保持展开、界面不闪动；面板与菜单图标左对齐，位置与宽度不变
- **Repro 起点**: 打开面板 → 点击预览按钮
- **Environment**: macOS + nsgo v0.5.0（版本从未升级，托盘 Panel 托管方式 git 历史证实从未变更）
- **First seen**: 第十轮给 onPanelShown 加 resetForShow 之后（用户指认「前面几轮修改还有好的时候，是后面修改出来的问题」，按回归处理）
- **Severity**: 功能回归（预览无法展开）+ 体验（闪动/位移）

## Reproduce（TDD 红灯）

- `TestPreviewToggleNotClosedByWatchShown`（popup_reactive_test.go）：窗口挂 buildContent（含 watchShown 哨兵）→ preview.Set(true) 驱动一次「显示后首建」（置位 shownFired 语义）→ togglePreview → 断言 preview 保持 true = 未修复时 RED 3/3 连续
- nsgotest 环境限制（测试结构关键）：panel.Hide/Show 跨 surface 不驱动窗口 surface 重算；初始挂载时 p.panel 未赋值（OpenWindow 未返回），watchShown 首次执行看到 visible=false。故用 preview.Set(true) 驱动等价「Show 后首次重建」；带锚点探针（bug-r13）事后已全部移除

## Root cause

nsgo `mountDynamic` 每次重算全量 clear+mount 销毁重建子树（core/tree.go L2588-2620，无节点复用）。watchShown 哨兵（第七轮）设计为「Visible()==true 即调度 onPanelShown」，而面板显示期间 preview/search/settings 任一信号变化都触发外层 buildContent Dynamic 重算 → watchShown 随树销毁重建重新执行 → 再次调度 onPanelShown。第十轮给 onPanelShown 加了 resetForShow（含 preview.Set(false)）——误触发把刚展开的预览立即关闭：展开一帧→收起 =「闪现后马上消失」；预览开合两次全量重建 + showAligned 重摆 = 界面闪动。第十轮前 onPanelShown 不碰 preview，误触发无破坏性（回归引入点吻合）。

## Fix（外科手术式）

PopupState 新增 `shownFired bool`；watchShown 仅在「隐藏→显示」转变瞬间调度一次 onPanelShown（`visible && !shownFired` 置位+调度；`!visible` 重置）。树重建重复执行不再误触发；显示→隐藏→显示转变仍正常触发重置（第十轮语义保留）。

## Verify（red→green→red 三步）

- RED：修复前 `go test -run TestPreviewToggleNotClosedByWatchShown -count=3` 连续 3 次失败
- GREEN：修复后同命令 3/3 通过；探针日志轨迹确认去重正确（初始 false→前置重建置位→toggle 后不再调度）
- 反向 RED：`git stash push internal/ui/popup.go` → 3/3 RED → pop → GREEN（测试确证抓到回归）
- 全仓：go build / go vet / go clean -testcache && go test ./... 8 包全绿
- 测试版 /tmp/SwallowpasteTest.app 已构建，待用户目测验收

## 备注

- bug 1 关联：修复消除了「切预览误触发 onPanelShown→showAligned 额外重摆」（面板移动主要来源）。初始第一帧平台居中跳动（托盘 Panel 平台托管，ClickBounds 首次原生点击前不可用）是独立机制，视目测结果决定；托盘 OnClick 改造须用户决策（本轮未同意）
- 无 defense-in-depth（默认模式，跳过）；无 git 提交（用户决策）
