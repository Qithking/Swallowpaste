# Maccy UI 交互文档（前端复刻与验收规范）

> 依据开源项目 [p0deje/Maccy](https://github.com/p0deje/Maccy)（MIT License 的 macOS 剪贴板管理器）master 分支源码与 README 整理。
> 适用环境：macOS 14（Sonoma）及以上；macOS 26+ 的视觉差异在文中单独标注。
> 文档性质：供前端 / AI 复刻实现使用的行为规范，同时作为验收标准（Acceptance Criteria）。

---

## 1. 文档说明

**覆盖范围**：菜单栏图标、历史弹窗（Header 搜索区、历史列表、预览侧栏、页脚）、条目编辑器、设置窗口 5 个标签页（含 Ignore 三个子页）、全局快捷键体系、弹窗状态机、选择语义矩阵、确认与反馈、无障碍与国际化。

**约定**：

| 记法 | 含义 |
|---|---|
| ⌘ ⌥ ⌃ ⇧ | Command / Option / Control / Shift 修饰键 |
| ⌫ ⏎ ⌅ | Delete / Enter / 小键盘 Enter |
| 「中文（English）」 | 控件中文释义 + 界面英文原文 |
| 默认值 / 范围 | 未改设置时的取值 / 控件允许的输入区间 |
| 条目 | 一条剪贴板历史记录（History Item） |

---

## 2. 产品概述与信息架构

Maccy 后台监听系统剪贴板，把每次复制的内容保存为历史记录，供用户随时唤起弹窗检索并再次复制 / 粘贴。设计原则（README）：轻量快速（Lightweight and fast）、键盘优先（Keyboard-first）、安全私密（Secure and private，历史仅存本地）、原生 UI（Native UI）。

**应用形态**：无 Dock 图标的常驻后台应用（MenuBarExtra），可见界面共 5 类：

| 界面 | 类型 | 出现方式 |
|---|---|---|
| 菜单栏图标（Status Item） | 系统状态栏 | 常驻（可由用户移除） |
| 历史弹窗（History Popup） | 无边框浮窗 FloatingPanel | 快捷键 / 单击菜单栏图标 |
| 设置窗口（Settings） | 标准窗口，5 个标签页 | ⌘, / 页脚「Preferences…」 |
| 条目编辑器（Item Editor） | Sheet 模态表单 | 预览工具栏「编辑」按钮 |
| 关于（About） | 系统标准关于面板 | 页脚「About」 |

另支持 App Intents（Shortcuts 自动化）：Clear、Delete、Get、Select。

**弹窗唤起入口**：
1. 全局快捷键（默认 ⇧⌘C，可在 General 设置中改键或清空）；
2. 单击菜单栏图标（弹窗出现在图标下方位置）；
3. 系统重新激活应用时切换弹窗显隐（applicationShouldHandleReopen）。

---

## 3. 菜单栏图标（Status Item）

| 属性 | 行为 |
|---|---|
| 图标 | 4 种可选（Appearance 设置）：Maccy（默认）/ 剪贴板（clipboard）/ 剪刀（scissors）/ 回形针（paperclip）；模板图像，自动适配明暗模式 |
| 附加文本 | 开启「Show recent copy next to menu icon」后，图标右侧实时显示最近一次复制的内容摘要 |
| 可移除 | 用户可按住 ⌘ 拖出移除；应用监听可见性并同步设置项 |

**点击行为矩阵**：

| 操作 | 结果 |
|---|---|
| 单击 | 切换历史弹窗（在「菜单栏图标」位置弹出） |
| ⌥ + 单击 | 开关「忽略所有新复制」（ignoreEvents）：开启后图标呈禁用态（半透明），VoiceOver 读作「Maccy — clipboard history, paused」 |
| ⌥⇧ + 单击 | 设置「仅忽略下一次复制」（ignoreOnlyNextEvent），复制一条后自动恢复正常记录 |

**禁用态触发条件**：ignoreEvents 开启，或 Storage 中文件 / 图片 / 文本三类全部关闭——图标变灰且不再记录任何内容。

---

## 4. 历史弹窗（History Popup）—— 核心界面

### 4.1 整体布局线框

```
┌──────────────────────────────────────────────────┐
│ Maccy  [ (magnifier) type to search…        (x) ]│  Header（可整体隐藏）
├──────────────────────────────────────────────────┤
│  Paste Stack 粘贴堆栈区（可选，出现于置顶区之上）  │
│  ──────────────────────────────────────────────  │
│  Pinned 置顶区（可选，位于顶部或底部，可拖拽排序） │
│  ──────────────────────────────────────────────  │
│  [App图标][缩略图] 条目标题……              ⌘1   │  滚动列表
│  [App图标] 条目标题……                      ⌘2   │
│  ……（最多 999 条，默认 200 条）                  │
├──────────────────────────────────────────────────┤
│ Clear ⌘⌥⌫ · Preferences… ⌘, · About · Quit ⌘Q  │  Footer（可整体隐藏）
└──────────────────────────────────────────────────┘
```

### 4.2 窗口行为

| 项 | 规范 |
|---|---|
| 窗口类型 | 无边框（borderless）浮窗，背景为毛玻璃材质（NSVisualEffectView；macOS 26+ 为 Glass 液态玻璃） |
| 默认尺寸 | 450 × 800 pt（windowSize），内容变化时高度自适应 |
| 最小高度 | ≥ 3 行条目高度 + Header + Footer；预览侧栏展开时 ≥ 150 pt |
| 弹出位置 | 5 种（Appearance 设置）：光标处（Cursor，默认）/ 菜单栏图标（Menu icon）/ 前台窗口中央（Window center）/ 屏幕中央（Screen center）/ 上次位置（Last position，锚点默认为屏幕上方 80% 处的水平中点）；后三者在多屏时可选择具体屏幕（活动屏幕 / 按名称） |
| 边界约束 | 弹出位置自动收进所在屏幕可视区域，不允许跨屏溢出 |
| 拖动 | 按住列表空白背景可拖动窗口（movable by window background）；预览分隔条可拖动调宽 |
| 失焦关闭 | 点击弹窗外部 / Esc / 再按快捷键 → 关闭；关闭时清空搜索词、重置快捷键监听 |
| 打开时初始状态 | 搜索框自动聚焦；高亮第一条未置顶条目（无未置顶条目时为第一条置顶条目）；进入键盘导航模式 |
| 动画 | 打开 / 关闭用系统默认动画；列表内容增删时以 3 倍速动画过渡；预览侧栏展开 / 收起 0.25 s 动画 |

---

## 5. Header（标题 + 搜索区）

组成（从左到右）：可选的「Maccy」标题（Show title before search field，默认开）→ 搜索框（Show search field，默认开）→ 预览侧栏切换按钮（sidebar.left / sidebar.right 图标，带 tooltip 与快捷键提示）。

**搜索框（Search Field）规范**：

| 项 | 规范 |
|---|---|
| 结构 | 高 23 pt 圆角容器（灰度 0.1 填充）；左侧 11×11 放大镜图标；中间单行文本输入；输入非空时右侧出现清除按钮（xmark.circle.fill，无障碍标签「Clear search」） |
| 占位符 | `type to search…`（中文本地化为「搜索…」） |
| 行为 | 自动纠错关闭；⏎ 提交 = 以**当前按住的修饰键**执行选中（即 ⌥⏎ = 直接粘贴） |
| 显示模式 | Always（默认，常驻）/ During search（输入第一个字符后 Header 淡入，平时隐藏以最大化列表空间） |
| 清空搜索 | 右侧 ✕ 按钮 / ⌃U；退格删除字符见 §12「搜索编辑」 |
| 关窗重置 | 弹窗失焦关闭时搜索词自动清空，下次打开为全量列表 |

---

## 6. 历史列表（History List）

### 6.1 条目行解剖

```
┌──────────────────────────────────────────────────────┐
│ [App 15×15] [缩略图] 标题文本（单行截断）         ⌘1 │ 行高 22pt（macOS 26+ 为 24pt）
└──────────────────────────────────────────────────────┘
  ↑来源应用图标   ↑仅图片条目  ↑图片/文本条目    ↑快捷键徽章
  （默认关闭）    高≤40pt      文本条目显示      （随修饰键变体）
                              hex 色块
```

| 项 | 规范 |
|---|---|
| 内容变体 | 文本（单行省略号截断）/ 图片缩略图（宽 340pt、高上限 = Appearance「Image height」，默认 40pt）/ 文件 URL（标题显示文件名）/ 富文本 / 颜色条目（标题为 hex 值且「Show hex color swatch」开启时，右侧显示对应色块） |
| 特殊符号 | 开启后（默认开）用符号显示换行、Tab、首尾空格等不可见字符 |
| 选中样式 | 强调色 0.8 透明度背景 + 白色前景；行内水平内边距 5 pt；选中圆角 4 pt（macOS 26+ 为 7 pt），相邻多选行圆角上下拼接为整体 |
| 悬停与键盘 | 鼠标移动 → 进入鼠标模式，悬停行高亮；键盘操作 → 高亮条即「当前条目」，两种模式互斥切换 |
| Tooltip | 长条目悬停数秒显示完整内容 |
| 多选（实验特性，代码开关默认关闭） | ⌘ + 点击追加选中；⇧↓ / ⇧↑ 扩展；被选行右侧显示序号胶囊（1、2、3…），VoiceOver 读作「Selected, %d of %d」 |
| ⌘ + 单击（当前版本） | 多选关闭时按 ⌘ 修饰键语义选中（默认配置下 = 复制） |

### 6.2 分区与排序

| 区块 | 规范 |
|---|---|
| 置顶区（Pinned） | 位置由 Appearance「Pin to」决定：顶部（默认）或底部；与普通区之间有分隔线；**拖拽排序**（仅未搜索时可用）；置顶条目可自定义快捷键字母（⌘A、⌘B…，见 §8 编辑器） |
| 粘贴堆栈区（Paste Stack） | 出现于置顶区之上：应用通过全局 ⌘V 按键监听（需辅助功能权限）按序记录最近一次连续粘贴的条目，用于按序重贴；hover 显示「停止粘贴堆栈（Stop paste stack）」按钮可移除该区 |
| 普通区 | 排序依据（Storage 设置）：最近复制时间（默认）/ 首次复制时间 / 复制次数 |
| 重复内容 | 同内容再次复制不新增条目，而是刷新时间戳与复制次数，条目回到顶部（排序为「最近复制」时） |

### 6.3 搜索过滤

| 模式（General 设置） | 行为 |
|---|---|
| Exact（默认） | 不区分大小写子串匹配 |
| Fuzzy | 模糊匹配 + 评分排序（阈值 0.7；超长条目仅前 5000 字符参与匹配） |
| Regex | 正则表达式匹配 |
| Mixed | 依次尝试 子串 → 正则 → 模糊，任一命中即返回 |

**匹配高亮**（Appearance「Highlight matches」）：加粗（Bold，默认）/ 颜色（Color，使用系统查找高亮色）/ 斜体（Italic）/ 下划线（Underline）；高亮仅作用于标题前 500 字符。

---

## 7. 预览侧栏（Preview Slideout）

### 7.1 布局线框（默认右侧展开）

```
┌──────────────────────┬──┬───────────────────────┐
│ Header（搜索区）      │  │ 预览内容区             │
├──────────────────────┤  │  · 图片：自适应圆角图  │
│ 历史列表（滚动）      │⇔ │  · 文本：可滚动阅读   │
│                      │  │──── 分隔线 ────────────│
│                      │  │ Application [icon]    │
│                      │  │ Dimensions 1920×1080  │
├──────────────────────┤  │ Size 2.1 MB           │
│ Footer               │  │ First copy … / Last … │
└──────────────────────┴──┴ Number of copies 3 ───┘
   ↑ 列表区最小 200pt    ↑拖拽分隔条    ↑侧栏默认 400pt（最小 200pt）
   （预览工具栏浮于列表区右上角）
```

| 项 | 规范 |
|---|---|
| 触发方式 | ① Header 右上角侧栏按钮；② 预览快捷键（默认 ⌃Space，可自定义）；③ 自动展开：开启「Open Preview automatically」（默认开）后，键盘高亮停在条目上超过预览延迟时间（默认 1500 ms，范围 200–100000 ms）自动展开 |
| 位置与宽度 | 默认右侧；分隔条可拖拽调整两侧宽度（各自最小 200 pt，总宽不变）；拖动时为列宽调整光标 |
| 内容规则 | 图片条目 → 等比预览图（异步加载，加载中显示进度占位、失败显示感叹图标），下方显示尺寸（像素 W×H）与文件大小；文本条目 → 可滚动完整文本，超过 1000 字节改用大文本视图；纯文本预览上限 10000 字符 |
| 元数据行 | 来源应用（含图标，iCloud 通用剪贴板条目显示「iCloud」）/ 首次复制时间 / 最近复制时间 / 复制次数 |
| 自动收起 | 预览展开时鼠标悬停到 Footer → 自动收起侧栏 |

### 7.2 预览工具栏（选中条目时浮现于列表区右上角）

| 按钮（SF Symbol） | 行为 | 快捷键 |
|---|---|---|
| text.viewfinder | 图片条目复制其内含文本（OCR 提取；无可提取文本时禁用） | — |
| pin / pin.slash.fill | 置顶 / 取消置顶（当前选中集全部已置顶时显示为「取消」图标） | ⌥P |
| pencil.and.list.clipboard | 打开条目编辑器（Sheet）；仅纯文本 / 富文本 / 图片条目可用，多选时禁用 | — |
| trash | 删除选中条目（多选时全部删除） | ⌥⌫ |
| stop | 移除粘贴堆栈 | — |

约束：选中集中「已置顶 + 未置顶」混合时，置顶按钮禁用。

---

## 8. 条目编辑器（Item Editor，Sheet 模态）

| 字段 | 规范 |
|---|---|
| 标题（Alias / Title） | 文本框，默认填条目标题；图片条目禁用（不可改） |
| 快捷键（Key） | 仅置顶条目显示：下拉选择未占用的字母键（A–Z 中空闲者） |
| 内容（Content） | 大文本编辑区（圆角边框容器，≥180 pt 高）；仅纯文本 / 富文本可编辑，图片与文件条目显示「Non-editable content (image or file)」 |
| 警告条 | 「Text contains paragraphs that are too long to edit.」（段落超长不可编辑）或「Editing will discard all formatting.」（富文本编辑将丢失全部格式，橙色三角图标） |
| 按钮 | Cancel（Esc / ⌘.）/ Done（⌘⏎，仅存在未保存修改时可用） |
| 窗口 | 最小 540 × 360 pt，覆盖在弹窗之上 |

---

## 9. 页脚（Footer）

条目从左到右（可通过「Show footer」整体隐藏，默认显示）：

| 条目 | 显示的快捷键 | 行为 |
|---|---|---|
| Clear（清除） | ⌘⌥⌫ | 清除全部**未置顶**条目；tooltip「Clear unpinned items. Select with ⇧ to clear all.」 |
| Clear all（全部清除） | ⌘⌥⇧⌫ | 清除全部条目（含置顶）；平时与 Clear 占同一位置 |
| Preferences…（偏好设置…） | ⌘, | 打开设置窗口 |
| About（关于） | — | 打开系统标准关于面板（含 Website / GitHub / Support 链接与致谢） |
| Quit（退出） | ⌘Q（徽章显示） | 点击条目退出应用（键盘语义详见 §12.4 注） |

**修饰键互换**：按住 Clear all 的修饰键（⌘⌥⇧）时，「Clear」条目原地切换显示为「Clear all」，松开恢复；若键盘焦点恰在「Clear」上则自动转移到「Clear all」。

**危险操作确认**：Clear / Clear all 触发时弹确认对话框——标题「Are you sure you want to clear the history?」，说明「You can't undo this action.」，按钮「Cancel」/「Clear」（红色破坏性）；对话框提供「不再询问」抑制开关（suppressClearAlert，可通过确认框中的开关记住选择）。Footer 隐藏时 General 设置与 ⌘, 仍可打开偏好设置（Appearance 页对隐藏 Footer 给出 ⌘, 的警告提示文字）。

---

## 10. 选择语义矩阵（最核心交互）

选中条目（⏎ / ⌘n / 单击）时执行的动作由「当前按住的修饰键」与两个设置开关（General → Behavior）共同决定。

**默认状态**（Paste automatically 与 Paste without formatting 均关）：

| 操作 | 动作 |
|---|---|
| ⏎ / ⌘n / 单击 | 复制（copy）：写入系统剪贴板，关闭弹窗 |
| ⌥⏎ / ⌥n / ⌥单击 | 复制并粘贴（paste）：写入剪贴板后向之前聚焦的应用发送 ⌘V |
| ⌥⇧⏎ / ⌥⇧n / ⌥⇧单击 | 复制并粘贴纯文本（paste without formatting）：去除富文本格式后粘贴 |

**无修饰键选中**（⏎ / 单击，不按任何修饰键）不走修饰键矩阵，直接由两个设置开关决定：copy →（若开启自动粘贴）→ paste，且「去除格式」开关决定复制时是否剥离格式：

| Paste automatically / Paste without formatting | ⏎ / 单击（无修饰） |
|---|---|
| 关 / 关（默认） | copy（纯复制） |
| 开 / 关 | paste |
| 关 / 开 | copy（去除格式后复制，不粘贴） |
| 开 / 开 | paste w/o formatting |

**按住修饰键选中**（⌘⏎ / ⌥⏎ / ⌥n / ⌘n / ⌥⇧⏎ 等）按动作矩阵执行（列 = 触发修饰键，行 = 开关组合）：

| Paste automatically / Paste without formatting | ⌘ | ⌥ | ⌘⇧ | ⌥⇧ |
|---|---|---|---|---|
| 关 / 关（默认） | copy | paste | — | paste w/o formatting |
| 开 / 关 | paste | copy | paste w/o formatting | — |
| 关 / 开 | copy | paste w/o formatting | — | paste |
| 开 / 开 | paste w/o formatting | copy | paste | — |

「—」表示该修饰键组合未定义动作：按下后选中不生效，弹窗保持打开。General 页 Behavior 区的灰色说明文字会实时列出当前配置下三组动作对应的修饰键（如默认时「⌘ 复制 / ⌥ 粘贴 / ⌥⇧ 去格式粘贴」）。

说明：快捷键徽章随修饰键实时切换（无修饰时显示 ⌘n；按住 ⌥ 时全部行徽章变为 ⌥n；置顶条目同理 ⌘X → ⌥X → ⌥⇧X）。执行成功后关闭弹窗、清空搜索词；条目时间戳刷新，按默认排序回到列表顶部，重复次数 +1。

---

## 11. 弹窗状态机（toggle / cycle 双模式）

快捷键存在三种状态（PopupState）：

| 状态 | 进入条件 | 行为 |
|---|---|---|
| opening | 弹窗关闭时按下快捷键 | 弹窗打开；此后**松开修饰键** → 进入 toggle；**继续连按主键** → 进入 cycle |
| toggle | 默认 | 再按一次完整快捷键 → 关闭弹窗 |
| cycle | 按住修饰键期间重复按主键 | 每按一次主键，高亮下移一条（到底后循环回第一条）；**松开全部修饰键** → 立即按当前修饰键状态选中高亮条并关闭弹窗 |

设计意图：按住 ⇧⌘ 再连按 C 即可「翻页式」快速选条，松手即确认——这是 Maccy 键盘优先的招牌交互，复刻时必须实现。快捷键为空（未录制）时不监听；编辑条目 Sheet 打开期间快捷键全部挂起。

---

## 12. 键盘快捷键总表

### 12.1 全局系统级（任意应用前台均生效）

| 快捷键 | 动作 | 可自定义 |
|---|---|---|
| ⇧⌘C（默认） | 打开 / 关闭历史弹窗 | 是（General → Open:） |

### 12.2 可自定义的弹窗内快捷键（在 General 中录制，仅弹窗聚焦时生效）

| 快捷键 | 动作 |
|---|---|
| ⌥⌫（默认） | 删除高亮条目（Delete: 录制器） |
| ⌥P（默认） | 置顶 / 取消置顶（Pin: 录制器） |
| ⌃Space（默认） | 切换预览侧栏（Preview: 录制器） |

### 12.3 列表导航（弹窗内）

| 按键 | 动作 |
|---|---|
| ↓ / ⌃N / ⌃J | 高亮下一条 |
| ↑ / ⌃P（⌃K 在非首条时等价） | 高亮上一条 |
| ⌘↓ / ⌥↓ / Page Down | 高亮最后一条 |
| ⌘↑ / ⌥↑ / Page Up | 高亮第一条 |
| ⇧↓ / ⇧↑ | 扩展多选至下一条 / 上一条（多选开关开启时，否则等价于移动） |
| ⌘⇧↓ / ⌥⇧↓（⇧⌃N 等） | 扩展多选至最后一条 |
| Esc | 关闭弹窗 |

### 12.4 选择与条目操作

| 按键 | 动作 |
|---|---|
| ⏎ / ⌅ | 以当前修饰键选中（见 §10） |
| ⌥⏎ / ⌥⇧⏎ | 粘贴 / 无格式粘贴（见 §10） |
| ⌘1 … ⌘9 | 选中列表第 n 条（复制语义，随修饰键变体 ⌥n / ⌥⇧n） |
| ⌘A / ⌘B …（置顶条目自定义键） | 选中对应置顶条目（同样支持 ⌥X / ⌥⇧X 变体）。注：搜索框聚焦时 a/c/v/x/y/z 让位给文本编辑（全选/复制/粘贴/剪切/撤销/重做），q 让位给 ⌘Q 退出，实际生效字母为其余 19 个 |
| ⌥⌫ | 删除高亮条目 |
| ⌥P | 置顶 / 取消置顶 |
| ⌃Space | 切换预览侧栏 |
| ⌘, | 打开偏好设置 |
| ⌘⌥⌫ | 清除未置顶条目（Footer「Clear」，有确认） |
| ⌘⌥⇧⌫ | 清除全部条目（Footer「Clear all」，有确认） |
| ⌘Q | 退出应用（页脚 Quit 徽章所显示的快捷键；点击该页脚条目退出） |

### 12.5 搜索编辑（输入态）

| 按键 | 动作 |
|---|---|
| ⌃U | 清空搜索词 |
| ⌃H | 删除搜索词最后一个字符 |
| ⌃W | 删除搜索词最后一个单词（保留结尾空格习惯，兼容 shell 习惯） |

### 12.6 键位布局兼容

快捷键识别按物理键位映射（支持非 QWERTY 布局与多输入法）：⌘ 组合在「Command 切换至 QWERTY」布局下按 QWERTY 键位解释；输入法候选窗打开时导航键忽略，避免冲突。

---

## 13. 设置窗口（Settings，5 个标签页）

入口：⌘, / Footer「Preferences…」。普通标签页宽 450 pt（Appearance 为 650 pt）。结构：

```
Settings
├── General     启动 / 更新 / 四个快捷键录制 / 搜索模式 / 粘贴行为
├── Appearance  弹窗位置 / 置顶位置 / 图片高度 / 预览 / 高亮 / 显示元素开关组
├── Storage     存储类型 / 容量 / 排序
├── Ignore      三个子标签：Applications / Pasteboard types / Regular expressions
└── Advanced   暂停记录 / 退出与清除
```

### 13.1 General（通用）

| 控件（原文） | 类型 | 默认值 | 说明 |
|---|---|---|---|
| Launch at login | 开关 | 关 | 登录时自启 |
| Check for updates automatically / Check now | 开关 + 按钮 | 开 | 自动检查更新（Sparkle）/ 立即检查 |
| Open: | 快捷键录制器 | ⇧⌘C | 打开弹窗全局快捷键；可清空；tooltip 说明 cycle 模式（「按住修饰键重复按主键选择下一条，松开确认」） |
| Pin: | 快捷键录制器 | ⌥P | 置顶快捷键 |
| Delete: | 快捷键录制器 | ⌥⌫ | 删除快捷键 |
| Preview: | 快捷键录制器 | ⌃Space | 预览开关快捷键 |
| Search: | 单选下拉 | Exact | Exact / Fuzzy / Regex / Mixed 四种搜索模式（见 §6.3） |
| Paste automatically | 开关 | 关 | 选中即粘贴（改变 §10 矩阵） |
| Paste without formatting | 开关 | 关 | 默认去除格式粘贴 |
| （灰色说明文字） | 静态文本 | — | 实时显示当前三组动作对应修饰键（copy / paste / paste w/o formatting） |
| Notifications and sounds | 链接 | — | 跳转系统通知设置 |

### 13.2 Appearance（外观）

| 控件（原文） | 类型 | 默认值 | 说明 |
|---|---|---|---|
| Popup at: | 单选 | Cursor | Cursor / Menu icon / Window center / Screen center / Last position；多屏时可选屏幕（活动屏幕或具名屏幕）；Last position 旁带「重置位置」圆按钮 |
| Pin to: | 单选 | Top | 置顶区位于顶部 / 底部 |
| Image height: | 数字框 + 步进器 | 40 | 范围 1–200 pt；tooltip 提示设 16 可与文本行等高 |
| Open Preview automatically | 开关 | 开 | 键盘高亮停留后自动展开预览 |
| Preview delay: | 数字框 + 步进器 | 1500 | 范围 200–100000 ms |
| Highlight matches: | 单选 | Bold | Color / Bold / Italic / Underline |
| Show special symbols | 开关 | 开 | 显示换行 / Tab / 首尾空格符号 |
| Show menu icon | 开关 | 开 | 菜单栏图标开关 |
| （图标选择器） | 图片下拉 | Maccy | 四种图标，紧随开关，关闭时禁用 |
| Show recent copy next to menu icon | 开关 | 关 | 图标旁显示最近复制内容 |
| Show search field | 开关 | 开 | 搜索框开关 |
| （搜索显示模式） | 下拉 | Always | Always / During search |
| Show title before search field | 开关 | 开 | Header 中「Maccy」标题 |
| Show application icons | 开关 | 关 | 条目行左侧来源应用图标 |
| Show hex color swatch | 开关 | 开 | hex 颜色条目显示色块 |
| Show footer | 开关 | 开 | 页脚开关；隐藏时显示 ⌘, 警告文字「Press ⌘, (command+comma) to open preferences when footer is hidden.」 |

### 13.3 Storage（存储）

| 控件（原文） | 类型 | 默认值 | 说明 |
|---|---|---|---|
| Save: Files / Images / Text | 三个开关 | 全开 | 分别对应 fileURL / png+tiff+jpeg+heic / html+rtf+string 粘贴板类型；全关 = 菜单栏图标进入禁用态 |
| Size: | 数字框 + 步进器 | 200 | 范围 1–999 条；右侧灰字实时显示当前磁盘占用 |
| Sort by: | 单选 | Time of last copy | 最近复制时间 / 首次复制时间 / 复制次数 |

### 13.4 Ignore（忽略规则，内含三个子标签）

**子标签 1：Applications（应用）**
- 列表：被忽略应用的图标 + 名称行；「+」按钮弹出文件选择器（默认目录 /Applications）选择 .app 加入（按 bundle identifier 记录，重复不加入）；「−」删除选中行；选中行后按 ⌫ 亦可删除。
- 开关「Ignore all applications except listed」：反向模式（默认关）——只记录列表内应用。
- 说明灰字：按应用忽略并非万无一失，能用粘贴板类型时优先用类型。

**子标签 2：Pasteboard types（粘贴板类型）**
- 可编辑字符串列表，默认忽略类型：

```
Pasteboard generator type
com.agilebits.onepassword
com.typeit4me.clipping
de.petermaurer.TransientPasteboardType
net.antelle.keeweb
```
- 同时默认遵循 nspasteboard 约定类型：`org.nspasteboard.TransientType` / `org.nspasteboard.ConcealedType` / `org.nspasteboard.AutoGeneratedType`（密码管理器等标记的临时 / 保密内容一律不记录）。
- 「+」新增占位类型 `xxx.yyy.zzz` 并进入编辑；「−」删除；「Reset」恢复默认集合。

**子标签 3：Regular expressions（正则）**
- 正则字符串列表；「+」新增模板 `^[a-zA-Z0-9]{50}$`（拦截 50 位随机串，如密钥）；「−」删除；回车提交。

### 13.5 Advanced（高级）

| 控件（原文） | 类型 | 默认值 | 说明 |
|---|---|---|---|
| Turn off | 开关 | 关 | 暂停记录所有新复制（ignoreEvents）；下方灰色展示等价 CLI：`defaults write org.p0deje.Maccy ignoreEvents true` … `false`，以及「⌥ 单击菜单栏图标切换 / ⌥⇧ 单击仅忽略下一次」说明与 ignoreOnlyNextEvent 脚本 |
| Clear history on quit | 开关 | 关 | 退出前清除全部未置顶条目 |
| Clear the system clipboard too | 开关 | 关 | 清除历史时同时清空系统剪贴板 |

高级项（CLI-only，不在 GUI 中）：剪贴板轮询间隔 `defaults write org.p0deje.Maccy clipboardCheckInterval 0.5`（默认 0.5 秒）。

---

## 14. 通知、声音与反馈

- 复制 / 粘贴事件可发出系统通知与提示音（General 页底部「Notifications and sounds」链接跳系统设置管理）。
- 危险操作（Clear / Clear all）一律确认对话框 + 可抑制（见 §9）。
- 删除、置顶等无确认、即时生效且可逆（置顶可取消；删除不可逆但影响小）。
- 空状态：历史为空时列表区空白但保留 Header / Footer 结构与最小高度。

---

## 15. 无障碍（Accessibility）与国际化（i18n）

- 列表行为合并的无障碍元素：标签 = 「标题, 来源应用, Pinned（已固定）, Selected, %d of %d」或「图像，%d×%d」；选中态通报 isSelected。
- 转子（Actions）：每条目提供「Pin / Unpin（固定 / 取消固定）」「Delete（删除）」。
- 菜单栏图标：标签「Maccy — clipboard history」，禁用时附加「paused」。
- 搜索清除按钮、预览切换按钮、工具栏按钮均有 label / tooltip（含快捷键文案，如「Open preview (⌃Space)」）。
- 本地化 40+ 语言（含简体 / 繁体中文），托管于 Weblate；复刻时界面文案应可替换。

---

## 16. 验收清单（Acceptance Checklist）

**入口与菜单栏**
- [ ] ⇧⌘C 可在任意应用前台时打开 / 关闭弹窗；单击菜单栏图标同样切换
- [ ] ⌥ 单击图标 = 暂停 / 恢复记录，图标变禁用态；⌥⇧ 单击 = 仅忽略下一次
- [ ] 三类存储全关时图标呈禁用态且不记录

**弹窗与窗口行为**
- [ ] 默认 450×800，高度随内容自适应且不小于 3 行 + Header + Footer
- [ ] 五种弹出位置生效且不越出所在屏幕；失焦 / Esc / 快捷键再按均关闭
- [ ] 打开即聚焦搜索框并高亮第一条未置顶条目；关闭后搜索词被清空

**搜索**
- [ ] 占位符「type to search…」；非空时显示清除按钮；⌃U / ⌃H / ⌃W 生效
- [ ] 四种搜索模式与四种高亮样式正确；During search 模式下未输入时 Header 隐藏

**列表与条目**
- [ ] 行高 22 pt；文本单行截断；图片缩略图高 ≤ 设置值；hex 条目显示色块
- [ ] 置顶区可拖拽排序且位于所配置位置；分隔线正确
- [ ] ⌘1–9、置顶条目自定义键可选中；徽章随按住的修饰键切换显示
- [ ] 删除（⌥⌫）即时生效；置顶（⌥P）状态切换正确

**预览**
- [ ] ⌃Space / 工具栏按钮切换侧栏；分隔条可拖动（两侧 ≥200 pt）
- [ ] 自动展开延迟生效（默认 1500 ms）；hover Footer 自动收起
- [ ] 图片显示尺寸 / 大小元数据；文本可滚动；元数据行（应用 / 时间 / 次数）完整
- [ ] 编辑器：标题与内容可改并保存；富文本警告出现；图片条目仅可改键

**选择语义**
- [ ] §10 四格矩阵全部组合正确执行 copy / paste / paste w/o formatting
- [ ] cycle 模式：按住修饰键连按主键循环下移，松开即选中并关闭

**页脚与确认**
- [ ] 五个页脚条目与快捷键对应；按住 ⌘⌥⇧ 时 Clear 原位变 Clear all
- [ ] 清除确认对话框出现，且可抑制；Quit 退出应用

**设置**
- [ ] 五标签页齐全，控件 / 默认值 / 范围与 §13 表一致，修改即时生效
- [ ] Ignore 三子页增删正常；Pasteboard types 可 Reset
- [ ] Advanced 暂停开关与 CLI 行为一致；Clear on quit 生效

**反馈与边界**
- [ ] 通知 / 声音链接可跳系统设置
- [ ] 空历史、单条目、999 条、超长文本、非英文键盘布局下交互正常
- [ ] VoiceOver 可朗读列表 / 图标 / 按钮并执行 Pin / Delete 转子动作

---

## 附录 A：术语表

| 中文 | English | 说明 |
|---|---|---|
| 历史弹窗 | History Popup / FloatingPanel | 主界面浮窗 |
| 条目 | History Item | 一条剪贴板记录 |
| 置顶 | Pin | 固定在置顶区的条目，可自定义快捷键 |
| 粘贴堆栈 | Paste Stack | 依序记录最近一次连续粘贴的序列 |
| 无格式粘贴 | Paste without formatting | 去除富文本格式后粘贴 |
| 连按选择 | Cycle mode | 按住修饰键连按主键循环高亮、松开确认 |
| 粘贴板类型 | Pasteboard type | NSPasteboard 的 UTI 类型标识 |
| 抑制确认 | Suppress confirmation | 记住「不再询问」 |

## 附录 B：数据与来源

- 交互细节与默认值依据仓库源码：`Maccy/Views/*`（界面结构）、`Maccy/KeyChord.swift`（键位映射）、`Maccy/HistoryItemAction.swift`（修饰键矩阵）、`Maccy/Settings/*`（设置页控件）、`Maccy/Extensions/Defaults.Keys+Names.swift`（全部默认值）、`Maccy/Popup.swift`（toggle/cycle 状态机）、英文界面文案取自 `Maccy/en.lproj/Localizable.strings` 与 `Maccy/Settings/en.lproj/*.strings`，中文对照参考 `zh-Hans.lproj`。
- 行为描述（粘贴机制、忽略类型、安装方式 `brew install maccy`）来自项目 README。
