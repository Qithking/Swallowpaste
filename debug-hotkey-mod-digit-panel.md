# 调试记录：⌘1-9 面板内快捷键真机无效

- 会话 ID：`hotkey-mod-digit-panel`
- PROJECT_ROOT：`/Users/thking/code/codeBuddy/Swallowpaste`
- DEBUG_EVIDENCE_DIR：`/private/tmp/swallowpaste-dbg/hotkey-mod-digit-panel`
- 证据查询：`curl -s http://127.0.0.1:7777/logs`
- 症状：主面板打开（搜索框聚焦）按 ⌘1-⌘9 无反应。两次静态分析修复（r42 KeyAlways、r43 Title+Priority）均被真机证伪，静态推演不可靠，进入运行时证据采集。

## 假设表（可证伪）

| ID | 假设 | 观察点 | 状态 |
|----|------|--------|------|
| H1 | 面板窗口上窗口级 keymap 绑定完全没有派发路径（连 ⌘, 也不触发） | DP2（⌘, 入口）与 DP3（⌘1 入口）均无日志 | INCONCLUSIVE |
| H2 | ⌘1 已触发但 activateIndex 内部失败（索引越界/列表空） | DP3 有日志、DP4 无 activated 日志 | INCONCLUSIVE |
| H3 | 用户运行的是旧二进制（r43 修复未进运行版本） | 无 DP0（bindKeys 注册标记 dbg1）日志 | INCONCLUSIVE |
| H4 | 修饰键组合可派发，但 ⌘+数字 的 press 命名与 "mod+N" 不匹配（驱动层数字键特有问题） | DP2 有日志而 DP3 无日志 | INCONCLUSIVE |

## 插桩点（验证后全部删除）

- DP0：bindKeys ⌘1-9 注册完成后 → `bindKeys-registered`（marker=dbg1）
- DP2：⌘, handler 入口 → `prefs-cmdcomma-fired`
- DP3：⌘1-9 handler 入口 → `digit-hotkey-fired`（含 n）
- DP4：activateIndex 进入/越界/激活 → `activateIndex-enter/oob/activated`

## 用户复现步骤（唯一需用户执行的动作）

1. 运行调试构建 `/private/tmp/swallowpaste-dbg/swallowpaste-dbg`（菜单栏出图标）
2. 用全局快捷键 ⇧⌘C 打开面板
3. 按 ⌘1（预期无反应）
4. 按 ⌘,（看偏好设置窗口是否打开）
5. 关闭偏好设置，关闭面板，告知已复现完成

## 进展

- progress_status: awaiting_user_reproduction
