# Bug: 第十轮——面板重开状态不重置 / 多文件复制不显示全路径 / 点击复制缺文件支持

> Status: FIXED
> Mode: (default)
> Severity: functional
> Author: user
> Last updated: 2026-12-10

## Symptom
1. 面板关闭再打开，展开状态（预览面板等）保持上次的状态，未重置为初始状态
2. Finder 复制多个文件后应用不显示文件复制条目
3. 复制列表点击：文件条目点击无任何动作；文本条目可复制但文件无法复制

## Expected
1. 每次打开面板：搜索词清空、预览收起、编辑器关闭、光标置顶
2. 文件复制条目显示每个文件的完整 file:/// 全路径（每文件一行，不省略）
3. 点击文本条目复制其文本；点击文件条目复制文件本身（内部标识 Kind 分派）

## Reproduction
- 步骤1：展开预览 → 关闭面板 → 再打开 → 预览仍展开
- 步骤2：Finder 多选 5 个文件 ⌘C → 应用无文件条目
- 步骤3：点击文件条目 → 剪贴板无变化
- 测试位置：popup_reactive_test.go TestResetForShow / TestMultiFileRowShowsAllPaths / TestClickFileItemCopiesFiles；file_test.go TestExtractItemsMultiFiles 等 3 个；history_test.go TestRecordMultiFiles
- 复现稳定性：3/3 reliably fails（stash 实现保测试 → 编译红灯，恢复 → 绿）

## Hypotheses & diagnosis
| # | Hypothesis | Verdict | Evidence |
|---|---|---|---|
| H1 | 问题2：poller 只读 items[0]（Finder 多文件 = NSPasteboard 多 item 各含 public.file-url，nsgo macos/clipboard.go pasteboardItems 逐 item 返回）且 parseFileURL 拒绝多行文本 | confirmed (root cause) | clipboard.go:62 `extractItem(items[0].Representations)`；macos/clipboard.go readClipboardItems 实现 |
| H2 | 问题3：performAction 前置 `target.Text == "" return`，文件条目 Text 为空直接返回无动作 | confirmed (root cause) | popup.go performAction:1581 |
| H3 | 问题1：onPanelShown 只 refresh+光标置顶+左对齐，不清 search/preview/editor；hidePanel 只清搜索词不收预览 | confirmed (root cause) | popup.go onPanelShown / hidePanel |

## Root cause
- 问题2：多文件复制在 NSPasteboard 是多个 item（每个文件一个 public.file-url），提取逻辑只处理第一个 item 且文本表示（多行 URL）被多行拒绝规则挡掉 → 多文件复制整体不可识别
- 问题3：复制动作仅按文本内容实现（SetClipboard(Text)），文件条目无 Text 字段即无动作路径；nsgo 已有 WriteClipboardFiles API（macOS 默认 ClipboardFiles:true）未被使用
- 问题1：面板显示统一钩子 onPanelShown 只做数据刷新与光标重置，未把 UI 展开状态（search/preview/editor）归零

## Fix
- internal/history/history.go：Item 加 Files []string + DB 列 file_paths（\n 分隔，迁移同 pin_key）+ Paths() 方法；Record/List/Get 读写
- internal/clipboard/file.go+image.go+clipboard.go：extractItems(全部 items)——收集所有 item 的 public.file-url 与纯 URL 文本行（去重保序）；普通文本优先；buildFileItem 回填 Files、新增 buildMultiFileItems（预览「N 个文件」，哈希按路径列表）
- internal/ui/popup.go：resetForShow()（search 清空 + preview 收起 + closeEditor）挂 onPanelShown；buildFileRow 用 fileRowLines（每文件一条完整 file:/// 全路径，行高自适应 rowViewH）；previewBody 文件分支显示全部路径；performAction 按 Kind 分派（KindFile → WriteClipboardFiles(paths)）
- 删除 fileURLPreview 省略函数（用户要求全路径不省略）

## Verification
- V-1: failing test → GREEN ✓（history/clipboard/ui 三步红→绿）
- V-2: stash 实现保测试 → RED ✓（undefined 编译红灯 ×3 包），恢复 → GREEN ✓
- V-3: go build / go vet / go clean -testcache && go test ./... → 8 包全绿 ✓
- V-4: 测试版 /tmp/SwallowpasteTest.app 已构建重启 ✓

## Regression test
- history_test.go:424 TestRecordMultiFiles（多文件入库回读 + 单文件回退）
- file_test.go:104 TestExtractItemsMultiFiles / :146 TestExtractItemsSingleFileText / :163 TestExtractItemsTextWinsOverFiles
- popup_reactive_test.go TestResetForShow / TestMultiFileRowShowsAllPaths / TestClickFileItemCopiesFiles（nsgotest app.ClipboardFiles 断言）
- popup_test.go TestFileRowLines（全路径不省略）

## Pattern analysis
| 搜索方式 | 命中数 | 是否本次同类隐患 |
|---|---|---|
| `grep -n "items\[0\]" internal/` | 0（已改） | 否 |
| `grep -n "MaxLines: 1" internal/ui/popup.go` | 2（文本/图片行，单行显示合理） | 否 |

## Open questions / Follow-ups
- 多文件条目 Preview 为「N 个文件」，搜索过滤基于 Preview——后续可扩展为按各文件名匹配
- paste.Paste() 的 ⌘V 对 Finder 粘贴文件已可用（系统级剪贴板写入），如遇目标应用不支持需验证

## RCA
- 何时引入：多文件支持自始未实现（extractItem 设计为单 item），文件条目点击动作为文本时代的遗留前置条件
- 为什么没被发现：clipboard 包测试只覆盖单 item 提取；ui 测试无点击文件条目路径
- 预防措施：本轮回归测试覆盖多 item 提取、多文件渲染、Kind 分派复制三层
