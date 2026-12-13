# Swallowpaste

![Latest Release](https://img.shields.io/github/v/release/Qithking/Swallowpaste?include_prereleases)
![Platform](https://img.shields.io/badge/platform-macOS-lightgrey)

> macOS 剪贴板历史管理工具，基于 [NSGo](https://nsgo.dev) 框架构建，交互模型参照 [Maccy](https://github.com/p0deje/Maccy)。

## 功能特性

- **菜单栏常驻**：托盘图标点击开关面板，支持全局快捷键（默认 ⇧⌘C，可自定义）
- **实时搜索**：精确 / 大小写不敏感 / 正则 / 模糊匹配四种方式过滤历史
- **多类型条目**：文本、图片（PNG/TIFF 统一转 PNG 存储）、文件（含 Finder 多文件复制与「文本+文件」混合条目）
- **键盘优先**：↑↓ 导航、Enter 复制、⌘1–9 快捷选择、置顶条目可分配 ⌥字母 键
- **预览侧栏**：悬停条目自动展开预览面板，显示图片大图 / 文件全路径 / 全文内容
- **点击直接复制**：单击列表行即复制该条目，目标应用 ⌘V 粘贴使用；支持可选自动粘贴回原应用（需辅助功能权限）
- **持久化存储**：SQLite 历史库，重启不丢失；置顶条目优先展示
- **原生外观**：半透明毛玻璃面板，失焦自动隐藏，拖动把手调整面板最大高度（记忆保存）

## 下载安装

1. 前往 [Releases](https://github.com/Qithking/Swallowpaste/releases) 下载最新 `swallowpaste-v*.*.*-macos_universal.dmg`（universal 双架构合一，arm64 + Intel）
2. 打开 dmg，将 Swallowpaste 拖入「应用程序」文件夹并启动
3. 如需「复制后自动粘贴回原应用」，按提示授予辅助功能权限

## 快捷键

| 动作 | 快捷键 |
| --- | --- |
| 开关主面板（全局） | ⇧⌘C（默认，可在偏好设置中录制自定义） |
| 上下导航 | ↑ / ↓ |
| 复制选中条目 | Enter |
| 复制列表前 9 项 | ⌘1–9 |
| 复制置顶条目 | ⌥字母（在条目编辑器中分配） |
| 隐藏面板 | Esc（点击面板外或托盘菜单图标同样生效） |

## 开发与构建

```bash
# 安装 nsgo CLI
curl -fsSL https://nsgo.dev/install.sh | sh

# 开发模式运行（热重载）
nsgo dev

# 运行全部测试（含竞态检测）
go test ./... -race

# 构建 macOS 应用
nsgo build

# 发布：交互菜单（构建 universal dmg / 打 tag 触发 Actions / 推送分支到 main 等）
./release.sh
```

## 项目结构

```
Swallowpaste/
├── app.go                    # 程序入口 main：装配托盘、全局快捷键、面板窗口、启动剪贴板轮询器
├── nsgo.yaml                 # NSGo 应用配置：应用名、bundle id、版本号、应用图标
├── release.sh                # 发布脚本：交互菜单（提交推送/发版/构建 dmg/推送分支到 main）
├── assets/                   # 应用图标（icns/png）与托盘图标（明暗两套）素材
├── docs/                     # UI 交互规范（开发参照，各轮改动均对齐此文档）
├── packaging/macos/          # macOS 打包资源（Info.plist 等）
├── dist/                     # 构建与发布产物输出目录
└── internal/                 # 全部业务代码（Go internal 包，外部不可引用）
    ├── clipboard/            # 【剪贴板轮询器】监听系统剪贴板变化并入库
    │   ├── clipboard.go      #   轮询主循环：序列号门控（内容未变不读数据）、哈希判重、
    │   │                     #   条目构造（预览截断/大小上限）、四种搜索过滤实现
    │   ├── file.go           #   文件条目提取总入口：file:// 文本与 public.file-url 表示、
    │   │                     #   多文件复制、「文本+文件」混合条目、URL 解码本地路径
    │   ├── image.go          #   图片条目提取：PNG 直取 / TIFF 转 PNG、超大图降采样、
    │   │                     #   透明 PNG 打白底、PNG 优先于 TIFF
    │   └── fileref_*.go      #   内核文件引用路径（/.file/id=）解析为真实全路径
    │                         #   （darwin 用 Foundation/fcntl 实现，其他平台返回失败）
    ├── history/history.go    # 【历史存储】SQLite 历史库：去重、置顶、删除/清空、超额裁剪、
    │                         #   列表元数据与图片二进制分离存取（大字段不进列表查询）
    ├── settings/settings.go  # 【用户偏好】YAML 持久化（应用支持目录）：默认值、保存/加载
    ├── paste/paste.go        # 【自动粘贴】复制后向之前聚焦的应用发送 ⌘V（osascript，
    │                         #   需辅助功能权限）
    ├── appicon/appicon.go    # 【来源应用图标】按 bundle id 解析图标为 PNG：磁盘缓存 →
    │                         #   应用目录扫描 → LaunchServices → icns 提取 → sips 转换
    ├── filepreview/          # 【文件缩略图】qlmanage（Quick Look）生成缩略图并落盘缓存
    └── ui/                   # 【界面层】全部用户可见界面
        ├── popup.go          #   主面板装配：状态/Memo 装配、内容构建、页脚、动作分发、配色
        ├── panel.go          #   面板窗口：显示/隐藏与状态重置、对齐锚定、拖动把手
        │                     #   （节流调整最大高度）、高度记忆
        ├── keys.go           #   键盘绑定：↑↓ 导航、Enter/⌘1–9/⌥字母 复制、搜索编辑、循环选择
        ├── rows.go           #   列表行模板：文本/文件/图片三种行、hover 高亮、路径截断显示
        ├── preview.go        #   预览侧栏：内容主体/元数据、自动展开定时器、图片预载
        ├── about.go          #   关于窗口：软件信息、GitHub 链接、检查更新（Releases API）
        ├── prefs.go          #   偏好设置：General/Appearance/Storage/Ignore/Advanced 五标签页
        ├── hotkey.go         #   快捷键录制控件（点击录制组合键，Esc 取消）
        ├── menuicon.go       #   托盘图标切换（应用图标/剪贴板图标/剪刀图标，亮暗自适应）
        ├── tray.go           #   托盘菜单：偏好设置/退出等菜单项与暂停状态管理
        ├── editor.go         #   条目编辑器：Sheet 模态表单，编辑标题、内容与置顶快捷键字母
        └── image_cache.go    #   图片二进制 LRU 缓存：按需加载、超上限淘汰、面板隐藏清空
```

核心包配套单元测试与基于 nsgotest 模拟引擎的响应式 UI 回归测试。

## 数据流

```
系统剪贴板 → clipboard 轮询器（序列号门控 + 哈希判重）
          → history 历史库（SQLite，图片/文件元数据分离）
          → ui 主面板（列表行渲染 ← appicon 来源图标 / filepreview 缩略图 / image_cache）
          → 用户点击 → WriteClipboardItems 写回剪贴板 →（可选）paste 自动粘贴
```

## License

AGPL-3.0（见 [LICENSE](LICENSE)）
