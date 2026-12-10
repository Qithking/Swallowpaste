# Fix: 第六轮 UI 4 项 bug（托盘对齐回退 / 来源图标 / 徽章重复 / 预览无效）

- **Date**: 2026-12-10
- **Mode**: default
- **Status**: FIXED & VERIFIED（单测覆盖 + 运行时证据；视觉项待用户目测）

## Triage

- **Symptom**: 1.菜单图标与面板不对齐；2.文件类复制不显示来源应用图标；3.前 9 条快捷键徽章前面几条重复；4.点击预览图标无效
- **Expected**: 面板对齐托盘下方；每行显示来源应用图标；徽章 ⌘1..⌘9 与行号一致；预览按钮切换左侧预览面板
- **Repro 起点**: 按 ⇧⌘C 打开面板观察
- **Environment**: macOS 26 / nsgo v0.5.0 / Swallowpaste（Go）
- **First seen**: 第五轮 UI 交付后日常使用中
- **Severity**: 影响功能（2/3/4）+ 视觉（1）

## Root Causes（逐项）

### Bug3 徽章重复 → H1 confirmed
- **Evidence**: core/list.go newCell（L1055-1086）`t.within(c.scope, ...)` 无 renderEffect，Row 只在 cell 创建时执行一次；bind/reuse（L750-770）按位置复用 cell、仅更新 index 信号。count 恒定时（条目数达 MaxItems）全部 cell 内容停留在创建时快照 → 徽章/文本陈旧重复
- **Test**: internal/ui/popup_reactive_test.go TestListRowUpdatesOnInsert（3 连 RED 确认）
- **Fix**: Row 闭包返回 `core.Dynamic`，跟踪 filtered memo + row.Index()

### Bug4 预览无效 → H1 confirmed
- **Evidence**: core/element.go L25 Func.Render 直接调用（窗口内容只挂载一次）；buildContent L584 `if p.preview.Get()` 为非响应快照读
- **Test**: TestPreviewToggleReacts（RED：press 后 previewPanel 不存在）
- **Fix**: buildContent 包外层 Dynamic（只跟踪 preview）；预览列拆出 buildPreviewCol 内层 Dynamic —— buildPreview body 直接读 filtered.Get()，若混入外层跟踪会在搜索/复制时整体重建（搜索框失焦），内层隔离后搜索输入不触发外层重跑

### Bug2 来源图标缺失 → H1 confirmed（环境证据）
- **Evidence**: osascript "path to application id X" 返回 -1743（未授权发 Apple 事件）——本机实测 com.microsoft.edgemac / com.catpaw.ide / com.microsoft.rdc.macos / com.tencent.xinWeChat 全部失败，仅 cn.trae.app / com.apple.finder 成功；缓存目录此前只有 2 个 PNG；DB 中 SourceApp 字段数据完好（采集链路正常，纯定位失败）
- **Test**: TestScanLocateApp（com.microsoft.edgemac → /Applications/Microsoft Edge.app）
- **Fix**: scanLocateApp 本地扫描（/Applications、/System/Applications、~/Applications 含一层子目录）+ plutil -extract CFBundleIdentifier + CPU 数并发 worker + sync.Once 表缓存；osascript 兜底保留
- **Runtime proof**: 应用重启后缓存目录新增 8 个此前拿不到的应用图标 PNG

### Bug1 托盘对齐回退位置错 → H1 confirmed
- **Evidence**: core/window.go L795-799 注释 "unavailable before a click"——ClickBounds 首次原生点击前返回 !ok → showAligned 走 Show() 默认位置（居中偏左，与菜单栏脱节）
- **Test**: TestFallbackAnchorBounds（主屏右上角锚点 / 无 Main 回退第一块 / 空表不 panic）
- **Fix**: fallbackAnchorBounds(displays) 取主显示器 VisibleFrame 右上角 1×1 锚点 + PlaceBottom；首次点击托盘后 ClickBounds 永久可用自动接管

## Verify

- red→green：T1/T2 修复前 RED（T1 3 连），修复后 GREEN；T3/T4 新函数实现后 GREEN
- `go vet ./...` 零告警；`go test ./...` 8 包全绿
- 构建部署 /tmp/SwallowpasteTest.app 重启验证（正式版已退出）

## Defense-in-depth

不适用（default 模式跳过）。注意 T2 初版场景（count 增长）未抓到 Bug3，已修正为 count 恒定场景 —— 印证「test 必须先 reliably FAIL」门槛。

## 遗留

- confirmClear 异步回调 bug：待用户确认后处理
- 视觉项（对齐/图标/徽章）待用户目测验收
