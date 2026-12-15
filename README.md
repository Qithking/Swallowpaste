# Swallowpaste

![Latest Release](https://img.shields.io/github/v/release/Qithking/Swallowpaste?include_prereleases)
![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-lightgrey)

> PC 全端（macOS / Windows / Linux）剪贴板历史管理工具，基于 [NSGo](https://nsgo.dev) 框架构建，交互模型参照 [Maccy](https://github.com/p0deje/Maccy)。

## 功能特性

- **菜单栏 / 系统托盘常驻**：图标点击开关面板，支持全局快捷键（默认 ⇧⌘C / Ctrl+Shift+C，可自定义）
- **实时搜索**：精确 / 大小写不敏感 / 正则 / 模糊匹配四种方式过滤历史
- **多类型条目**：文本、图片（PNG/TIFF 统一转 PNG 存储）、文件（含多文件复制与「文本+文件」混合条目）
- **键盘优先**：↑↓ 导航、Enter 复制、Ctrl/⌘1–9 快捷选择、置顶条目可分配 Alt 字母键
- **预览侧栏**：悬停条目自动展开预览面板，显示图片大图 / 文件全路径 / 全文内容
- **来源应用图标**：条目行首显示复制来源应用图标（macOS 按应用 bundle id 定位，Windows 从 exe 资源提取，Linux 解析 .desktop 与 hicolor 图标）
- **应用内更新**：自动/手动检查新版本，下载进度与更新说明展示，三平台各自静默安装重启（可关闭自动检查）
- **外观设置**：深色 / 浅色 / 跟随系统主题，主界面透明度可调（默认 0.92）；面板拖拽把手按菜单图标位置自动判断向上/向下拉伸
- **点击直接复制**：单击列表行即复制该条目；macOS 支持可选自动粘贴回原应用（需辅助功能权限）
- **隐私控制**：托盘菜单暂停记录、仅忽略下一次复制、忽略列表
- **持久化存储**：SQLite 历史库，重启不丢失；置顶条目优先展示
- **原生外观**：半透明毛玻璃面板，失焦自动隐藏，拖动把手调整面板最大高度（记忆保存）

## 下载安装

前往 [Releases](https://github.com/Qithking/Swallowpaste/releases) 按平台下载：

| 平台 | 资产 | 安装方式 |
| --- | --- | --- |
| macOS | `swallowpaste-<版本>-macos-universal.dmg` | 打开 dmg 拖入「应用程序」（universal 双架构，arm64 + Intel） |
| Windows | `swallowpaste-<版本>-windows-x64/arm64-setup.exe` | 标准向导安装（附 sha256 校验文件）；安装时自动关闭运行中的程序 |
| Linux | `swallowpaste-<版本>-linux_x64/arm64.zip` | 解压得到裸二进制目录（含 .desktop 与图标），按桌面环境自行集成 |

安装后可在「关于」窗口或设置内检查更新；开启「自动检查更新」时，每次打开主界面会静默检查（发现新版本才提示）。

## 快捷键

macOS 使用 ⌘/⌥，Windows/Linux 对应 Ctrl/Alt：

| 动作 | 快捷键 |
| --- | --- |
| 开关主面板（全局） | ⇧⌘C / Ctrl+Shift+C（默认，可在偏好设置中录制自定义） |
| 上下导航 | ↑ / ↓ |
| 复制选中条目 | Enter |
| 复制列表前 9 项 | ⌘1–9 / Ctrl+1–9 |
| 复制置顶条目 | Alt 字母（在条目编辑器中分配，默认 ⌥P 置顶） |
| 预览开关 | ⌃Space |
| 隐藏面板 | Esc（点击面板外或菜单图标同样生效） |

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

# 构建其他平台（CI 同款命令）
nsgo build -target windows_x64 -skip-installers windows   # Windows 产物 + NSIS 向导（packaging/windows-setup.nsi）
nsgo build -target linux_x64 -skip-installers linux       # Linux 裸二进制目录

# 发布：交互菜单（构建 universal dmg / 打 tag 触发 Actions / 推送分支到 main 等）
./release.sh
```

推送 `v*` tag 触发 GitHub Actions 三平台构建并发布 Release（见 `.github/workflows/release.yml`）。

## 项目结构

```
Swallowpaste/
├── app.go                    # 程序入口 main：装配托盘、全局快捷键、面板窗口、启动剪贴板轮询器
├── nsgo.yaml                 # NSGo 应用配置：应用名、bundle id、版本号、应用图标
├── release.sh                # 发布脚本：交互菜单（提交推送/发版/构建 dmg/推送分支到 main）
├── assets/                   # 应用图标（icns/png/ico）与托盘图标（明暗两套）素材
├── docs/                     # UI 交互规范（开发参照，各轮改动均对齐此文档）
├── packaging/                # 打包资源：macos/（Info.plist 等）、windows-setup.nsi（NSIS 向导安装器）
├── .github/workflows/        # release.yml：tag 触发三平台构建发布
├── dist/                     # 构建与发布产物输出目录
└── internal/                 # 全部业务代码（Go internal 包，外部不可引用）
    ├── clipboard/            # 【剪贴板轮询器】监听系统剪贴板变化并入库
    │   ├── clipboard.go      #   轮询主循环：序列号门控（内容未变不读数据）、变化即取前台应用
    │   │                     #   快照（防切窗错记来源）、哈希判重、条目构造、四种搜索过滤实现
    │   ├── file.go           #   文件条目提取总入口：file:// 文本与 public.file-url 表示、
    │   │                     #   多文件复制、「文本+文件」混合条目、URL 解码本地路径
    │   ├── image.go          #   图片条目提取：PNG 直取 / TIFF 转 PNG、超大图降采样、
    │   │                     #   透明 PNG 打白底、PNG 优先于 TIFF
    │   └── fileref_*.go      #   内核文件引用路径（/.file/id=）解析为真实全路径
    │                         #   （darwin 用 Foundation/fcntl 实现，其他平台返回失败）
    ├── history/history.go    # 【历史存储】SQLite 历史库：去重、置顶、删除/清空、超额裁剪、
    │                         #   列表元数据与图片二进制分离存取（大字段不进列表查询）
    ├── settings/settings.go  # 【用户偏好】YAML 持久化（应用支持目录）：默认值、保存/加载
    ├── paste/paste.go        # 【自动粘贴】（仅 macOS）复制后向之前聚焦的应用发送 ⌘V
    │                         #   （osascript，需辅助功能权限）
    ├── updater/              # 【应用内更新】检查 Releases（按平台资产名匹配）→ 下载（进度回调、
    │   ├── updater.go        #   可取消）→ 校验 → 各平台安装重启：darwin dmg 挂载复制、
    │   └── installer_*.go    #   windows NSIS 静默安装、linux 解压替换二进制
    ├── appicon/              # 【来源应用图标】跨平台解析图标为 PNG 并落盘缓存：
    │                         #   darwin 应用目录扫描表 + mdfind（不发 Apple 事件免授权弹窗）→
    │                         #   icns 提取 → sips 转换；windows exe 资源提取（SHDefExtractIcon）；
    │                         #   linux .desktop 扫描 + hicolor 图标查找
    ├── filepreview/          # 【文件缩略图】qlmanage（Quick Look）生成缩略图并落盘缓存
    └── ui/                   # 【界面层】全部用户可见界面
        ├── popup.go          #   主面板装配：状态/Memo 装配、内容构建、页脚、动作分发、配色
        ├── panel.go          #   面板窗口：显示/隐藏与状态重置、对齐锚定、拖动把手
        │                     #   （按展开方向自适应上下拉伸，节流调整最大高度）、高度记忆
        ├── keys.go           #   键盘绑定：↑↓ 导航、Enter/⌘1–9/⌥字母 复制、搜索编辑、循环选择
        ├── rows.go           #   列表行模板：文本/文件/图片三种行、hover 高亮、路径截断显示、
        │                     #   上下渐变阴影分隔
        ├── preview.go        #   预览侧栏：内容主体/元数据、自动展开定时器、图片预载
        ├── update_dialog.go  #   软件更新窗口：版本对比、更新说明（完整显示可滚动）、下载进度、
        │                     #   安装重启流程
        ├── about.go          #   关于窗口：软件信息、GitHub 链接、检查更新入口
        ├── prefs.go          #   偏好设置：General/Appearance/Storage/Ignore/Advanced 五标签页
        │                     #   （主题、透明度、轮询间隔、自动检查更新等）
        ├── hotkey.go         #   快捷键录制控件（点击录制组合键，Esc 取消）
        ├── menuicon.go       #   托盘图标切换（应用图标/剪贴板图标/剪刀图标，亮暗自适应）
        ├── tray.go           #   托盘菜单：偏好设置/暂停记录/退出等菜单项
        ├── editor.go         #   条目编辑器：Sheet 模态表单，编辑标题、内容与置顶快捷键字母
        └── image_cache.go    #   图片二进制 LRU 缓存：按需加载、超上限淘汰、面板隐藏清空
```

核心包配套单元测试与基于 nsgotest 模拟引擎的响应式 UI 回归测试。

## 数据流

```
系统剪贴板 → clipboard 轮询器（序列号门控 + 前台应用快照 + 哈希判重）
          → history 历史库（SQLite，图片/文件元数据分离）
          → ui 主面板（列表行渲染 ← appicon 来源图标 / filepreview 缩略图 / image_cache）
          → 用户点击 → WriteClipboardItems 写回剪贴板 →（可选，macOS）paste 自动粘贴

关于窗口/设置 → updater 检查新版本 → 下载（进度）→ 平台安装器 → 安装重启
```

## License

AGPL-3.0（见 [LICENSE](LICENSE)）
