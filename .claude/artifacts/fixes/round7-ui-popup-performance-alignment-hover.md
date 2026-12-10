# Fix: 第七轮 UI 3 项（面板慢+左对齐 / 预览慢 / 悬停跟随+首开置顶）

- **Date**: 2026-12-10
- **Mode**: default
- **Status**: FIXED & VERIFIED（单测覆盖 + 反向证明；性能/视觉项待用户目测）

## Triage

- **Symptom**: 1.点击托盘图标面板响应慢（很长时间才显示），且面板未与图标左对齐；2.点击预览展开图标响应慢；3.预览面板打开后鼠标悬停列表不跟随显示，首次打开不显示最近一次复制
- **Expected**: 面板秒开且左缘对齐图标左缘；预览面板秒开；悬停行→预览跟随该行内容；首次打开光标置顶显示最近复制
- **Repro 起点**: 复制若干文件/文本后点击托盘图标、点击预览展开图标、悬停列表行
- **Environment**: macOS / nsgo v0.5.0 / Swallowpaste（Go）
- **First seen**: 第六轮交付后日常使用（第六轮修的是对齐回退位置与图标缺失，本轮是性能与交互）
- **Severity**: 影响核心体验（性能）+ 交互缺陷

## Root Causes（逐项）

### 问题1a 面板打开慢 → 渲染路径同步子进程
- **Evidence**: internal/ui/popup.go sourceIcon → appicon.PNG → `sync.Once buildScanTable`：数百 .app × plutil 子进程全盘扫描，秒级，**每进程重启重建**；托盘 Panel 直显路径（TrayOptions.Panel 平台托管开合）绕过 Go 侧 Toggle，首次渲染被扫描阻塞 → 点击后长时间空白
- **Fix**（internal/appicon/appicon.go 重构）：
  - 扫描表持久化 JSON（~/Library/Caches/dev.thking.swallowpaste/appicons/scan_table.json）：重启毫秒级读盘复用，不再重建
  - 无持久化表时后台 goroutine 异步构建 + `SetReadyCallback` 就绪回调；表未就绪时 PNG/locateApp **立即返回空**（渲染路径永不阻塞，也不执行 osascript 兜底）
  - UI 接线：PopupState.iconReady 信号，sourceIcon 跟踪读取；回调经 `cx.Post` 切回主循环 Set（Set 仅限主循环）；app.go 启动 `appicon.Warmup()` 预热
- **Test**: TestScanTablePersistence（round-trip/损坏/缺失）、TestPNGWithReadyTableSkipsScan（500ms 快速断言）、TestPNGIntegration/TestScanLocateApp 适配异步语义（Warmup + 50ms 条件轮询，60s deadline）

### 问题1b 未左对齐 → PlaceBottom 居中公式
- **Evidence**: internal/driver/geometry.go L54 `panel.X = anchor.X + (anchorW - panelW)/2`（沿边居中 + clamp），锚点即图标矩形时面板沿图标居中而非左对齐
- **Fix**: `leftAlignedAnchor` 反解锚点 `anchor.X = icon.X + (panelW - iconW)/2`（core.Points 类型换算），showAligned 统一走左对齐路径；watchShown 的 onPanelShown 显示后重摆兜底覆盖平台默认
- **Test**: TestLeftAlignedAnchor（平台公式反算 panelX == icon.X）

### 问题2 预览展开慢 → qlmanage 同步阻塞渲染
- **Evidence**: filePreviewNode / previewBody → filepreview.Thumb 全同步：未缓存时 qlmanage 每文件至多 5s，且全局 mu 串行（输出名取基名防冲突），多文件条目时预览面板首次渲染阻塞
- **Fix**（internal/filepreview/filepreview.go）：
  - `ThumbCached`：只读缓存不生成（渲染路径毫秒级）
  - `ThumbAsync`：未命中后台生成，同 key in-flight map 去重合并等待者；生成逻辑提取为 generate（mu 串行 + 双检缓存）
  - UI 接线：PopupState.thumbBump bump 信号，filePreviewNode/previewBody 跟踪读取 + miss 时 requestThumb；回调经 `cx.Post` 递增触发重渲染补画；**生成失败（nil）不 bump**，防「失败→重渲染→再生成」循环
- **Test**: TestThumbCachedMissDoesNotGenerate（200ms 快速断言）、TestThumbCachedHit、TestThumbAsyncCacheHitIsImmediate、TestThumbAsyncGeneratesEventually（并发同 key 两回调 + 生成后缓存存在）

### 问题3a 悬停不跟随 → 行无鼠标回调（功能缺失）
- **Evidence**: nsgo core.View 有 `OnMouseEnter`/`OnMouseLeave`（nsgotest pointer.go 派发 EventMouseEnter，app.Hover 可测），但行 View 未使用；第六轮仅实现了光标置顶
- **Fix**: rowView 加 onEnter 参数；buildRow/buildFileRow 传 `p.hoverFollow(it)`（`selector.SetCursor(it.ID)`，事件回调在图形循环内直接调用，同 OnPress 模式）；buildImageRow View 字面量加 OnMouseEnter；行加 TestID "row-N" 供测试定位
- **Test**: TestPreviewFollowsHover（Hover row-1 → 预览显示第二条全文「全文内容乙乙乙」，Text≠Preview 保证断言只命中预览正文）

### 问题3b 首开不显示最近复制 → 托盘 Panel 直显无 Go 回调
- **Evidence**: core/window.go L708-715 Panel 选项由平台托管开合（"shows under the icon on a primary click, and hides on the next"），OnClick 仅无 Panel 时触发 → 托盘点击路径不执行 refresh/SetCursor
- **Fix**: `watchShown` 哨兵挂 buildContent 末尾——core.Dynamic 跟踪 `panel.Visible()` 信号，显示瞬间 `AfterFunc(0)` 调度 `onPanelShown`（refresh + SetCursor(firstItemID) + showAligned），统一托盘/热键/循环三条打开路径，幂等重复执行无害；保留 Panel 选项（删它才能收到 OnClick，但失去平台托管动画与 blur 行为，不可取）
- **Test**: 间接由 TestPreviewFollowsHover/既有流程覆盖（哨兵逻辑为显示时副作用，单测以目测验收为主）

## Verify

- red→green：8 个新测试 RED→GREEN（T1 红灯在实现前确认）
- Step 7b 反向证明：`git stash push -- popup.go appicon.go filepreview.go` 保留测试 → 编译 RED（ThumbCached/leftAlignedAnchor/iconReady/thumbBump 符号缺失）→ `stash pop` 恢复 GREEN
- `go build ./...` + `go vet ./...` 零告警 + `go test ./...` 8 包全绿
- 构建部署 /tmp/SwallowpasteTest.app 重启（PID 1727）
- 额外：修复 windows.go `prefsState.save()` 引用未定义 p（第六轮遗留半成品，阻塞 main 构建），按文件既有模式补 `save(p *PopupState)` 参数传递

## Defense-in-depth

不适用（default 模式跳过）。经验：appicon 测试适配异步语义用「Warmup + 条件轮询」而非固定 sleep，符合 dev-fix 禁 sleep 门槛；go test 缓存可能掩盖包级编译失败（stash pop 后 main 构建才暴露 windows.go 错误），全量验证必须含 `go build ./...` 强制重编译。

## 遗留

- 性能与视觉项（面板秒开/左对齐/预览秒开/悬停跟随/首开置顶）待用户目测验收
- stash 期间观察到 go build 缓存与工作区状态不一致的边角：验证一律以强制重编译结果为准
